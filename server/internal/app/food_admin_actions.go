package app

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/neighbor-app/server/internal/food/pricing"
)

// What NeighborDoor staff can do to a food order (docs/designs/food-delivery-v1.md §7.4, §8.1, §8.3, §9.5).
//
//   - Every action is one transaction: the staff member's own row is locked and their permission checked again,
//     then the order row, then its delivery task, as in every other transition. The audit row with the reason
//     and the before/after state is written in the same transaction, so an action without its receipt cannot exist.
//   - Nobody acts on an order they are part of: not as its customer, its rider or the restaurant's staff.
//   - Money follows pricing.Close for cancel and fail. A refund after the order closed is two ledger rows that
//     cancel out (the customer gets it, NeighborDoor or the restaurant bears it), so the order still sums to zero.
//   - Staff can unlock code entry but can never see or skip a hand-over code.

// Refund limits per order by role (design §7.4): a support agent ₹500, operations ₹1,000, the Owner any amount.
const (
	supportRefundLimitPaise    = 50_000
	operationsRefundLimitPaise = 100_000
)

func (a *App) staffRefundLimit(u *user) int64 {
	switch a.adminRole(u) {
	case "owner":
		return math.MaxInt64 / 2
	case "operations", "support_lead":
		return operationsRefundLimitPaise
	case "support":
		return supportRefundLimitPaise
	}
	return 0
}

var errOwnOrder = errf(http.StatusForbidden, "own_order", "You can't act on an order you are part of. Ask another staff member.")

// POST /v1/admin/food/orders/{id} {action, reason, fault, which, amountPaise, bearer}
//
//	note      leave a note for the next person (reason is the note)
//	reviewed  a refused, not-found or failed order has been looked at
//	cancel    before pickup. After Accept, fault says whose doing it is: customer | restaurant | platform
//	fail      after pickup (accident, spilled food). fault: rider | platform. Full refund, the restaurant is paid
//	reassign  take the order from its rider before pickup and find another
//	unlock    let a hand-over code be entered again. which: pickup | delivery
//	refund    give amountPaise back on a closed order. bearer: platform | restaurant
func (a *App) adminFoodOrderAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action          string `json:"action"`
		Reason          string `json:"reason"`
		Fault           string `json:"fault"`
		Which           string `json:"which"`
		AmountPaise     int64  `json:"amountPaise"`
		Bearer          string `json:"bearer"`
		RequestApproval bool   `json:"requestApproval"` // refund only: ask a second person instead of refunding
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	permission := "manage_orders"
	switch in.Action {
	case "note":
		permission = "view_orders"
	case "refund":
		permission = "refund_orders"
	case "reviewed", "cancel", "fail", "reassign", "unlock":
	default:
		return badRequest("Unknown action.")
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow("adminfood:"+me.PublicID, 30, 30) {
		return errRate
	}
	tx, err := a.adminFoodTx(r, permission)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := loadFoodOrder(ctx, tx, true, `o.public_id = $1`, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	t, err := loadDeliveryTask(ctx, tx, true, o.ID)
	if err != nil {
		return err
	}
	var own bool
	if err := tx.QueryRowContext(ctx, `SELECT $2::bigint = $3::bigint OR EXISTS (SELECT 1 FROM restaurant_staff s WHERE s.restaurant_id = $1 AND s.user_id = $2::bigint)`,
		o.RestaurantID, me.ID, o.CustomerID).Scan(&own); err != nil {
		return err
	}
	if own || (t != nil && t.RiderID.Valid && t.RiderID.Int64 == me.ID) {
		return errOwnOrder
	}
	before := map[string]any{"status": o.Status, "refundedPaise": o.RefundedPaise}
	if t != nil {
		before["delivery"] = t.Status
	}
	detail := map[string]any{"reason": reason, "ref": o.ref(), "before": before}
	var notes []func() error
	push := func(users []int64, n pushNote) {
		notes = append(notes, func() error { return a.enqueuePushTx(ctx, tx, users, n) })
	}
	kitchen := func(title, body string) error {
		if !o.PlacedAt.Valid { // the kitchen only hears about orders it has seen
			return nil
		}
		staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
		if err != nil {
			return err
		}
		push(staff, foodNote(o, title, body))
		return nil
	}
	also := []int64{}
	auditAs := in.Action
	wasRefunded := o.RefundedPaise
	switch in.Action {
	case "note", "reviewed":
		if in.Action == "reviewed" && !foodOrderFinal[o.Status] {
			return conflict("wrong_step", "This order is still going.")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO food_order_notes (order_id, by_id, kind, body) VALUES ($1, $2, $3, $4)`, o.ID, me.ID, in.Action, reason); err != nil {
			return err
		}
	case "cancel":
		ending := settleRefundAll
		kitchenBody := "NeighborDoor support cancelled it."
		switch o.Status {
		case "pending_payment", "placed":
		case "accepted", "ready":
			detail["fault"] = in.Fault
			switch in.Fault {
			case "customer": // the customer asked support to cancel: the same terms as cancelling in the app
				ending = settleCustomerCancel
				if t != nil && noRiderLong(t) {
					ending = pricing.EndNoRider
				}
				kitchenBody += " You are paid for the food."
			case "restaurant":
				ending = pricing.EndRestaurantCancel
			case "platform":
				ending = pricing.EndPlatformCancel
				kitchenBody += " You are paid for the food."
			default:
				return badRequest("Choose who is responsible: the customer, the restaurant or NeighborDoor.")
			}
		case "picked_up", "arrived":
			return conflict("use_fail", "The rider already has the food. Use Fail instead.")
		}
		if err := a.closeFoodOrderTx(ctx, tx, o, "cancelled", "admin", "Cancelled by NeighborDoor support.", ending, &me.ID); err != nil {
			return err
		}
		if o.PlacedAt.Valid || o.RefundedPaise > wasRefunded {
			push([]int64{o.CustomerID}, foodNote(o, "Order "+o.ref()+" cancelled", refundLine(o.RefundedPaise-wasRefunded, o.Bill.ToPay)))
		}
		if err := kitchen("Order "+o.ref()+" cancelled", kitchenBody); err != nil {
			return err
		}
	case "fail":
		if o.Status != "picked_up" && o.Status != "arrived" {
			return conflict("wrong_step", "Fail is for an order the rider has picked up. Use Cancel before that.")
		}
		ending, riderBody := pricing.EndFailed, "You are paid for the ride."
		switch in.Fault {
		case "platform":
		case "rider":
			ending, riderBody = pricing.EndFailedRider, "Support will talk to you about it."
		default:
			return badRequest("Choose who is responsible: the rider or NeighborDoor.")
		}
		detail["fault"] = in.Fault
		if err := a.closeFoodOrderTx(ctx, tx, o, "failed", "admin", "The delivery could not be completed.", ending, &me.ID); err != nil {
			return err
		}
		push([]int64{o.CustomerID}, foodNote(o, "Order "+o.ref()+" could not be delivered", "We're sorry. Your payment is being refunded in full."))
		if err := kitchen("Order "+o.ref()+" was not delivered", "NeighborDoor support closed it. You are paid for the food."); err != nil {
			return err
		}
		if t != nil && t.RiderID.Valid {
			push([]int64{t.RiderID.Int64}, foodNote(o, "Order "+o.ref()+" closed by support", riderBody))
			also = append(also, t.RiderID.Int64)
		}
	case "reassign":
		if t == nil || foodOrderFinal[o.Status] {
			return conflict("wrong_step", "This order has no delivery to move.")
		}
		switch t.Status {
		case "assigned", "at_restaurant":
		case "searching":
			return conflict("no_rider", "No rider has this order. We are still looking for one.")
		default:
			return conflict("use_fail", "The rider already has the food. Use Fail if it can't be delivered.")
		}
		rider := t.RiderID.Int64
		s, err := loadFoodSettings(ctx, tx, false)
		if err != nil {
			return err
		}
		if err := a.releaseDeliveryTx(ctx, tx, o, t, s, "moved by support", false); err != nil {
			return err
		}
		push([]int64{rider}, foodNote(o, "Order "+o.ref()+" moved to another rider", "You don't need to go for this order."))
		also = append(also, rider)
	case "unlock":
		if in.Which != "pickup" && in.Which != "delivery" {
			return badRequest("Choose which code to unlock: pickup or delivery.")
		}
		if t == nil || !deliveryActive(t.Status) {
			return conflict("wrong_step", "No code is being entered for this order right now.")
		}
		detail["which"] = in.Which
		// in.Which is one of two fixed words, never free text
		if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET `+in.Which+`_tries = 0, `+in.Which+`_locked_until = NULL, updated_at = now() WHERE id = $1`, t.ID); err != nil {
			return err
		}
	case "refund":
		if in.RequestApproval {
			auditAs = "refund_request"
			if err := a.refundRequestTx(r, tx, o, in.AmountPaise, in.Bearer, reason, detail, push); err != nil {
				return err
			}
		} else if err := a.staffRefundTx(r, tx, o, in.AmountPaise, in.Bearer, detail, push); err != nil {
			return err
		}
	}
	after := map[string]any{"status": o.Status, "refundedPaise": o.RefundedPaise}
	if t != nil {
		now, err := loadDeliveryTask(ctx, tx, false, o.ID)
		if err != nil || now == nil {
			return errors.Join(err, errNotFound)
		}
		after["delivery"] = now.Status
	}
	detail["after"] = after
	if err := a.auditTx(r, tx, "admin.food.order."+auditAs, o.PublicID, detail); err != nil {
		return err
	}
	for _, send := range notes {
		if err := send(); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if o.RefundedPaise > wasRefunded {
		a.kickFoodRefunds()
	}
	a.foodChanged(ctx, o.ID, also...)
	fresh, err := loadFoodOrder(ctx, a.db, false, `o.id = $1`, o.ID)
	if err != nil {
		return err
	}
	out, err := a.adminFoodOrderJSON(r, fresh)
	if err != nil {
		return err
	}
	return ok(w, out)
}

// refundLine is the lock-screen sentence about the money of a cancelled order.
func refundLine(refund, paid int64) string {
	switch {
	case refund <= 0:
		return "NeighborDoor support cancelled it."
	case refund >= paid:
		return "Your payment is being refunded in full."
	}
	return paiseText(refund) + " is being refunded to you."
}

// staffRefundTx gives part or all of a closed order's money back. The order row is locked. The refund is two
// ledger rows that cancel out, tied to the refund's id, so the order still sums to zero.
func (a *App) staffRefundTx(r *http.Request, tx *sql.Tx, o *foodOrderRow, amount int64, bearer string, detail map[string]any,
	push func([]int64, pushNote)) error {
	ctx, me := r.Context(), currentUser(r)
	if bearer != "platform" && bearer != "restaurant" {
		return badRequest("Choose who bears this refund: NeighborDoor or the restaurant.")
	}
	if amount <= 0 {
		return badRequest("Enter the amount to refund.")
	}
	// Taking money from a restaurant's payout is an operations decision, not a support agent's.
	if bearer == "restaurant" && !a.hasAdminPermission(me, "manage_orders") {
		return errForbidden
	}
	if !foodOrderFinal[o.Status] {
		return conflict("wrong_step", "This order is still going. Cancel it instead.")
	}
	p, err := loadFoodPayment(ctx, tx, o.ID)
	if err != nil {
		return err
	}
	left := foodRefundable(o, p != nil && p.Status == "captured")
	if left == 0 {
		return conflict("nothing_left", "Nothing is left to refund on this order.")
	}
	if amount > left {
		return conflict("over_paid", "Only "+paiseText(left)+" of this order is left to refund.")
	}
	var staffSoFar, restaurantEarned int64
	if err := tx.QueryRowContext(ctx, `SELECT
			(SELECT COALESCE(sum(amount_paise), 0) FROM food_refunds WHERE order_id = $1 AND reason LIKE 'staff\_%'),
			(SELECT COALESCE(sum(amount_paise), 0) FROM food_ledger WHERE order_id = $1 AND party = 'restaurant')`, o.ID).Scan(&staffSoFar, &restaurantEarned); err != nil {
		return err
	}
	if limit := a.staffRefundLimit(me); staffSoFar+amount > limit {
		return errf(http.StatusForbidden, "over_limit", fmt.Sprintf("You can refund up to %s on one order. Ask for approval for more.", paiseText(limit)))
	}
	if bearer == "restaurant" && amount > restaurantEarned {
		return conflict("over_earned", "The restaurant earned only "+paiseText(max(restaurantEarned, 0))+" on this order.")
	}
	refundID := newPublicID('f')
	if _, err := tx.ExecContext(ctx, `INSERT INTO food_refunds (public_id, order_id, payment_id, amount_paise, reason, decided_by)
		VALUES ($1, $2, $3, $4, $5, $6)`, refundID, o.ID, p.ID, amount, "staff_"+bearer, me.ID); err != nil {
		return err
	}
	if err := ledgerTx(ctx, tx, o.ID, "customer", "refund", amount, o.CustomerID, &me.ID, refundID); err != nil {
		return err
	}
	if bearer == "restaurant" {
		err = ledgerTx(ctx, tx, o.ID, "restaurant", "refund_deduction", -amount, o.RestaurantID, &me.ID, refundID)
	} else {
		err = ledgerTx(ctx, tx, o.ID, "platform", "refund_cost", -amount, nil, &me.ID, refundID)
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET refunded_paise = refunded_paise + $2, updated_at = now() WHERE id = $1`, o.ID, amount); err != nil {
		return err
	}
	o.RefundedPaise += amount
	var sum int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount_paise), 0) FROM food_ledger WHERE order_id = $1`, o.ID).Scan(&sum); err != nil {
		return err
	}
	if sum != 0 {
		return fmt.Errorf("order %s: ledger is off by %d paise after a staff refund", o.PublicID, sum)
	}
	detail["amountPaise"], detail["bearer"], detail["refund"] = amount, bearer, refundID
	push([]int64{o.CustomerID}, foodNote(o, "Refund for order "+o.ref(), paiseText(amount)+" is on its way back to you."))
	if bearer == "restaurant" {
		staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
		if err != nil {
			return err
		}
		push(staff, foodNote(o, paiseText(amount)+" deducted for "+o.ref(), "NeighborDoor support refunded the customer. Use Help if you disagree."))
	}
	return nil
}

// POST /v1/admin/food/refunds/{id}/retry {reason}: send a refund Razorpay kept refusing once more.
func (a *App) adminFoodRefundRetry(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow("adminfood:"+me.PublicID, 30, 30) {
		return errRate
	}
	tx, err := a.adminFoodTx(r, "refund_orders")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	var status, lastErr string
	if err := tx.QueryRowContext(ctx, `SELECT id, status, last_error FROM food_refunds WHERE public_id = $1 FOR UPDATE`, chi.URLParam(r, "id")).Scan(&id, &status, &lastErr); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	if status != "failed" {
		return conflict("wrong_step", "This refund is not stuck.")
	}
	// tries restarts at 1, not 0: the sender then first asks Razorpay whether an earlier try got through, so a
	// refund is never paid twice.
	if _, err := tx.ExecContext(ctx, `UPDATE food_refunds SET status = 'pending', tries = 1, next_try_at = now(), updated_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.food.refund.retry", chi.URLParam(r, "id"), map[string]any{"reason": reason, "lastError": lastErr}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.kickFoodRefunds()
	return ok(w, map[string]any{"id": chi.URLParam(r, "id"), "status": "pending"})
}
