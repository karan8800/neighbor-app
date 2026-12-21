package app

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/neighbor-app/server/internal/food/pricing"
)

// The restaurant's side of an order, and the timers that act when nobody does
// (docs/designs/food-delivery-v1.md §8.1, §8.2).

// partnerJSON is what the kitchen sees: what to cook, for whom by first name, and who is coming for the bag.
// Never the customer's phone or address, the customer-side bill, or either hand-over code.
func (o *foodOrderRow) partnerJSON(items []foodOrderItem, customerName, deliveryStatus, riderName string) map[string]any {
	j := map[string]any{
		"id": o.PublicID, "ref": o.ref(), "status": o.Status, "customer": firstName(customerName), "note": o.Note,
		"itemTotalPaise": o.Bill.ItemTotal, "cancelBy": o.CancelBy, "cancelReason": o.CancelReason,
		"placedAt": nullTime(o.PlacedAt), "acceptBy": nullTime(o.AcceptBy), "acceptedAt": nullTime(o.AcceptedAt), "readyAt": nullTime(o.ReadyAt),
		"pickedAt": nullTime(o.PickedAt), "delivery": nil,
		"holdUntil": nullTime(o.HoldUntil), "extendedMin": o.ExtendedMin, "promisedAt": nullTime(o.PromisedAt),
	}
	if deliveryStatus != "" {
		j["delivery"] = map[string]any{"status": deliveryStatus, "rider": firstName(riderName)}
	}
	if items != nil {
		j["items"] = itemsJSON(items)
	}
	return j
}

var partnerOrderTabs = map[string]string{
	"new":    `o.status = 'placed'`,
	"active": `o.status IN ('accepted', 'ready', 'picked_up', 'arrived')`,
	"done":   `o.status IN ('delivered', 'rejected', 'missed', 'cancelled', 'not_found', 'refused', 'failed') AND o.placed_at IS NOT NULL`,
}

// GET /v1/food/partner/restaurants/{id}/orders?tab=new|active|done
// Unpaid and expired orders never reach the kitchen.
func (a *App) partnerOrders(w http.ResponseWriter, r *http.Request) error {
	rest, err := a.partnerRestaurant(r, a.db, false, false)
	if err != nil {
		return err
	}
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "new"
	}
	where, known := partnerOrderTabs[tab]
	if !known {
		return badRequest("Unknown list.")
	}
	order := `o.placed_at`
	if tab == "done" {
		order = `o.id DESC`
	}
	ctx := r.Context()
	rows, err := a.db.QueryContext(ctx, `SELECT `+foodOrderCols+`, u.name, COALESCE(t.status, ''), COALESCE(ru.name, '')`+foodOrderFrom+`
		JOIN users u ON u.id = o.customer_id LEFT JOIN delivery_tasks t ON t.order_id = o.id LEFT JOIN users ru ON ru.id = t.rider_id
		WHERE o.restaurant_id = $1 AND `+where+` ORDER BY `+order+` LIMIT 50`, rest.ID)
	if err != nil {
		return err
	}
	type listed struct {
		o                     *foodOrderRow
		name, delivery, rider string
	}
	var found []listed
	for rows.Next() {
		var f listed
		o, err := scanFoodOrder(rows, &f.name, &f.delivery, &f.rider)
		if err != nil {
			rows.Close()
			return err
		}
		f.o = o
		found = append(found, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	items := make([]map[string]any, 0, len(found))
	for _, f := range found {
		lines, err := loadFoodOrderItems(ctx, a.db, f.o.ID)
		if err != nil {
			return err
		}
		j := f.o.partnerJSON(lines, f.name, f.delivery, f.rider)
		// Deals: which packed bag this order takes, or that a cancelled order's bag is still being offered.
		if _, bag, err := orderDeal(ctx, a.db, f.o.ID); err != nil {
			return err
		} else if bag != "" {
			j["bagOf"] = bag
		}
		if f.o.Status == "cancelled" {
			var keep bool
			if err := a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM deals d WHERE d.source_order_id = $1 AND d.ended_at IS NULL AND d.fresh_until > now()
				AND NOT EXISTS (SELECT 1 FROM food_orders b WHERE b.deal_id = d.id AND b.status IN ('picked_up', 'arrived', 'delivered', 'not_found', 'refused', 'failed')))`,
				f.o.ID).Scan(&keep); err != nil {
				return err
			}
			j["keepPacked"] = keep
		}
		items = append(items, j)
	}
	return ok(w, map[string]any{"items": items})
}

// POST /v1/food/partner/restaurants/{id}/orders/{orderId} {action, reason, photoId, otp, itemIds, minutes}
//
//	accept       start cooking; a rider is searched from this moment
//	unavailable  before accepting: itemIds cannot be made; the customer chooses (food_order_changes.go)
//	extend       while cooking, once: minutes (5 or 10) more
//	reject  before accepting, with a reason: full refund
//	ready   packed and sealed: needs photoId, a photo of the sealed bag taken by this staff member
//	pickup  hand the bag to the rider: needs otp, the 4-digit code the rider reads out
//	cancel  after accepting, with a reason: full refund
func (a *App) partnerOrderAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action  string   `json:"action"`
		Reason  string   `json:"reason"`
		PhotoID string   `json:"photoId"`
		OTP     string   `json:"otp"`
		ItemIDs []string `json:"itemIds"`
		Minutes int      `json:"minutes"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason := clean(in.Reason, 200)
	if (in.Action == "reject" || in.Action == "cancel") && len([]rune(reason)) < 3 {
		return badRequest("Tell the customer why, in a few words.")
	}
	if in.Action == "extend" && in.Minutes != 5 && in.Minutes != 10 {
		return badRequest("Add 5 or 10 minutes.")
	}
	if in.Action == "unavailable" && (len(in.ItemIDs) == 0 || len(in.ItemIDs) > pricing.MaxLines) {
		return badRequest("Pick the dish that isn't available.")
	}
	if in.Action == "ready" && !uploadIDRe.MatchString(in.PhotoID) {
		return badRequest("Take a photo of the sealed bag first.")
	}
	me := currentUser(r)
	// A paused account cannot run a kitchen. Handing over a bag that is already packed is still allowed, so food
	// is never stranded on the counter.
	if me.Paused && in.Action != "pickup" {
		return errf(http.StatusForbidden, "paused", "Your account is paused.")
	}
	if !a.rl.allow("forderact:"+me.PublicID, 60, 60) {
		return errRate
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The order row is locked first, as in every transition; membership of the team is checked in the same query.
	o, err := loadFoodOrder(ctx, tx, true, `o.public_id = $1 AND r.public_id = $2 AND o.placed_at IS NOT NULL
		AND EXISTS (SELECT 1 FROM restaurant_staff s WHERE s.restaurant_id = o.restaurant_id AND s.user_id = $3)`,
		chi.URLParam(r, "orderId"), chi.URLParam(r, "id"), me.ID)
	if err != nil {
		return err
	}
	wrongStep := conflict("wrong_step", "This order has moved on. Pull down to refresh.")
	var note pushNote
	now := sql.NullTime{Time: time.Now(), Valid: true}
	switch in.Action {
	case "accept":
		if o.Status != "placed" {
			return wrongStep
		}
		if o.HoldUntil.Valid {
			return errWaitingCustomer
		}
		if err := a.acceptFoodOrderTx(ctx, tx, o); err != nil {
			return err
		}
		note = foodNote(o, "Order accepted", o.RestaurantName+" is cooking your order "+o.ref()+".")
	case "unavailable":
		if note, err = a.itemsUnavailableTx(ctx, tx, o, in.ItemIDs, me.ID); err != nil {
			return err
		}
	case "extend":
		if note, err = extendFoodOrderTx(ctx, tx, o, in.Minutes); err != nil {
			return err
		}
	case "ready":
		if o.Status != "accepted" {
			return wrongStep
		}
		if err := a.addOrderPhotoTx(ctx, tx, o, "seal", in.PhotoID, me.ID, ""); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET status = 'ready', ready_at = now(), updated_at = now() WHERE id = $1`, o.ID); err != nil {
			return err
		}
		o.Status, o.ReadyAt = "ready", now
		note = foodNote(o, "Your food is ready", "Order "+o.ref()+" is packed and sealed.")
	case "pickup":
		if o.Status != "ready" {
			return wrongStep
		}
		t, err := loadDeliveryTask(ctx, tx, true, o.ID)
		if err != nil {
			return err
		}
		if t == nil || (t.Status != "assigned" && t.Status != "at_restaurant") {
			return conflict("no_rider", "No rider has come for this order yet.")
		}
		if err := otpLockedErr(t.PickupLockedUntil); err != nil {
			return err
		}
		if !otpEqual(in.OTP, t.PickupOTP) {
			wrong, err := otpWrongTx(ctx, tx, t.ID, "pickup")
			if err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			return wrong
		}
		// A rider kept waiting at the counter earns the wait bonus, at the rate this order was priced with. The
		// wait counts from when the rider was there AND the food was due: arriving early is not waiting.
		ps, err := o.pricingSettings()
		if err != nil {
			return err
		}
		bonus, after := ps.WaitBonusPaise, ps.WaitBonusAfterMin
		if after <= 0 {
			bonus, after = 0, 1
		}
		if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks t SET status = 'picked_up', picked_at = now(), pickup_tries = 0, updated_at = now(),
				at_restaurant_at = COALESCE(t.at_restaurant_at, now()),
				wait_bonus_paise = CASE WHEN t.at_restaurant_at IS NOT NULL
					AND now() - GREATEST(t.at_restaurant_at, COALESCE(o.ready_by, t.at_restaurant_at)) >= make_interval(mins => $3) THEN $2 ELSE 0 END
			FROM food_orders o WHERE t.id = $1 AND o.id = t.order_id`, t.ID, bonus, after); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET status = 'picked_up', picked_at = now(), updated_at = now() WHERE id = $1`, o.ID); err != nil {
			return err
		}
		o.Status, o.PickedAt = "picked_up", now
		note = foodNote(o, "On the way", "Your rider has picked up order "+o.ref()+".")
	case "reject":
		if o.Status != "placed" {
			return wrongStep
		}
		if err := a.closeFoodOrderTx(ctx, tx, o, "rejected", "restaurant", reason, settleRefundAll, &me.ID); err != nil {
			return err
		}
		note = foodNote(o, "Order "+o.ref()+" not accepted", "Your payment is being refunded in full.")
	case "cancel":
		if o.Status != "accepted" && o.Status != "ready" {
			return wrongStep
		}
		if err := a.closeFoodOrderTx(ctx, tx, o, "cancelled", "restaurant", reason, pricing.EndRestaurantCancel, &me.ID); err != nil {
			return err
		}
		note = foodNote(o, "Order "+o.ref()+" cancelled", "The restaurant cancelled it. Your payment is being refunded in full.")
	default:
		return badRequest("Unknown action.")
	}
	if err := a.enqueuePushTx(ctx, tx, []int64{o.CustomerID}, note); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.kickFoodRefunds()
	a.foodChanged(ctx, o.ID)
	return ok(w, map[string]any{"order": o.partnerJSON(nil, "", "", "")})
}
