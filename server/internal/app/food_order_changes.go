package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
	"github.com/neighbor-app/server/internal/food/pricing"
)

// What can change on an order after it was paid, and the kitchen's busy mode
// (docs/designs/food-delivery-v1.md §7.4 "One item unavailable", §8.1, §8.2).
//
//   - A dish cannot be made: the kitchen says which, before accepting. The order stays `placed` with
//     hold_until set and the kitchen's own timer stops. The customer chooses in time: "send the rest" (the dish
//     and its tax are refunded at once, and the kitchen starts cooking: reporting a missing dish is the promise
//     to make the others) or "cancel" (full refund). No answer cancels with a full refund, and is not a miss.
//   - More time: once per order, 5 or 10 minutes, while cooking. The customer's promised time moves. The
//     rider's wait is still counted from the kitchen's first promise, so asking for time never costs a rider.
//   - Busy mode: 10 or 20 extra minutes on every order accepted in the next hour. It ends by itself.

var errWaitingCustomer = conflict("waiting_customer", "Waiting for the customer's answer about the missing dish.")

// acceptFoodOrderTx moves a locked `placed` order to `accepted`, fixes the promised time (design §8.3: cooking
// + the ride at the settings speed + 5 minutes) and starts the search for a rider.
func (a *App) acceptFoodOrderTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow) error {
	s, err := loadFoodSettings(ctx, tx, false)
	if err != nil {
		return err
	}
	ride := int(math.Ceil(float64(o.DistanceM) * 60 / (float64(s.RideSpeedKmph) * 1000)))
	if err := tx.QueryRowContext(ctx, `UPDATE food_orders o SET status = 'accepted', accepted_at = now(), updated_at = now(),
			ready_by = now() + make_interval(mins => r.prep_minutes + CASE WHEN r.busy_until > now() THEN r.busy_extra_min ELSE 0 END),
			promised_at = now() + make_interval(mins => r.prep_minutes + CASE WHEN r.busy_until > now() THEN r.busy_extra_min ELSE 0 END + $2 + 5)
		FROM restaurants r WHERE o.id = $1 AND r.id = o.restaurant_id RETURNING o.promised_at`, o.ID, ride).Scan(&o.PromisedAt); err != nil {
		return err
	}
	o.Status, o.AcceptedAt = "accepted", sql.NullTime{Time: time.Now(), Valid: true}
	// A cancelled order's bag is already cooked: nothing to wait for but its own ready time and the ride.
	if err := tx.QueryRowContext(ctx, `UPDATE food_orders o SET ready_by = GREATEST(now(), d.ready_at),
			promised_at = GREATEST(now(), d.ready_at) + make_interval(mins => $2 + 5)
		FROM deals d WHERE o.id = $1 AND d.id = o.deal_id AND d.kind = 'cancelled' RETURNING o.promised_at`, o.ID, ride).Scan(&o.PromisedAt); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return a.startDeliveryTx(ctx, tx, o, s)
}

// itemsUnavailableTx records the dishes the kitchen cannot make on a locked `placed` order and starts the
// customer's time to choose. It can be done once per order, and at least one dish must remain: a kitchen
// that can make nothing rejects the order. The dishes are also switched off on the menu, so the next
// customer is not sold the same thing.
func (a *App) itemsUnavailableTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, itemIDs []string, by int64) (pushNote, error) {
	var none pushNote
	if o.HoldUntil.Valid {
		return none, errWaitingCustomer
	}
	if o.Status != "placed" {
		return none, conflict("wrong_step", "This order has moved on. Pull down to refresh.")
	}
	items, err := loadFoodOrderItems(ctx, tx, o.ID)
	if err != nil {
		return none, err
	}
	want := map[string]bool{} // dish → found on the order
	for _, id := range itemIDs {
		want[id] = false
	}
	var lineIDs, menuIDs []int64
	var names []string
	for _, x := range items {
		if _, asked := want[x.ItemPID]; asked {
			lineIDs, menuIDs, names = append(lineIDs, x.ID), append(menuIDs, x.ItemID), append(names, x.Name)
			want[x.ItemPID] = true
		}
	}
	for _, found := range want {
		if !found {
			return none, badRequest("That dish isn't on this order.")
		}
	}
	if len(lineIDs) == len(items) {
		return none, conflict("all_gone", "If nothing can be made, reject the order instead.")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO food_order_item_removals (order_id, order_item_id, by_user)
		SELECT $1, unnest($2::bigint[]), $3`, o.ID, pq.Array(lineIDs), by); err != nil {
		return none, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE menu_items SET available = false, updated_at = now() WHERE id = ANY($1)`, pq.Array(menuIDs)); err != nil {
		return none, err
	}
	var minutes int
	if err := tx.QueryRowContext(ctx, `UPDATE food_orders SET updated_at = now(),
			hold_until = now() + make_interval(mins => (SELECT item_choice_minutes FROM food_settings WHERE id = 1))
		WHERE id = $1 RETURNING hold_until, (SELECT item_choice_minutes FROM food_settings WHERE id = 1)`, o.ID).Scan(&o.HoldUntil, &minutes); err != nil {
		return none, err
	}
	return foodNote(o, strings.Join(names, ", ")+" isn't available",
		fmt.Sprintf("Open order %s and choose within %d minutes: get the rest, or cancel for a full refund.", o.ref(), minutes)), nil
}

// extendFoodOrderTx gives a locked order that is being cooked 5 or 10 more minutes, once.
func extendFoodOrderTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, minutes int) (pushNote, error) {
	var none pushNote
	if o.Status != "accepted" {
		return none, conflict("wrong_step", "This order has moved on. Pull down to refresh.")
	}
	if o.ExtendedMin != 0 {
		return none, conflict("extended_once", "You can add time only once per order.")
	}
	if err := tx.QueryRowContext(ctx, `UPDATE food_orders SET extended_min = $2, promised_at = promised_at + make_interval(mins => $2), updated_at = now()
		WHERE id = $1 RETURNING promised_at`, o.ID, minutes).Scan(&o.PromisedAt); err != nil {
		return none, err
	}
	o.ExtendedMin = minutes
	return foodNote(o, fmt.Sprintf("%d more minutes", minutes), o.RestaurantName+" needs a little longer for order "+o.ref()+"."), nil
}

// POST /v1/food/orders/{id}/choice {choice: send_rest | cancel}
//
// The customer's answer when a dish cannot be made. Works while `food` is off, like cancel.
func (a *App) foodOrderChoice(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("fcancel:"+me.PublicID, 10, 5) {
		return errRate
	}
	var in struct {
		Choice string `json:"choice"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Choice != "send_rest" && in.Choice != "cancel" {
		return badRequest("Choose to get the rest or to cancel.")
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := loadFoodOrder(ctx, tx, true, `o.public_id = $1 AND o.customer_id = $2`, chi.URLParam(r, "id"), me.ID)
	if err != nil {
		return err
	}
	if o.Status != "placed" || !o.HoldUntil.Valid {
		return conflict("wrong_step", "There's nothing to choose on this order now.")
	}
	staffNote := foodNote(o, "Order cancelled", o.ref()+" was cancelled by the customer.")
	if in.Choice == "cancel" {
		if err := a.closeFoodOrderTx(ctx, tx, o, "cancelled", "customer", "A dish wasn't available.", settleRefundAll, &me.ID); err != nil {
			return err
		}
	} else {
		if !o.HoldUntil.Time.After(time.Now()) {
			return conflict("choice_gone", "The time to choose has ended. Your payment is being refunded in full.")
		}
		if err := a.sendRestTx(ctx, tx, o, &me.ID); err != nil {
			return err
		}
		staffNote = foodNote(o, "Cook the rest of "+o.ref(), "The customer wants the other dishes. Start cooking.")
	}
	staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
	if err != nil {
		return err
	}
	if err := a.enqueuePushTx(ctx, tx, staff, staffNote); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.kickFoodRefunds()
	a.foodChanged(ctx, o.ID)
	out, err := a.foodOrderDetail(ctx, o)
	if err != nil {
		return err
	}
	return ok(w, out)
}

// sendRestTx takes the missing dishes off a locked order's bill, refunds them with their tax, and accepts the
// order for the kitchen. The refund row and its ledger row are written here, so the order's books still sum
// to zero when it is settled on the smaller bill.
func (a *App) sendRestTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, actor *int64) error {
	items, err := loadFoodOrderItems(ctx, tx, o.ID)
	if err != nil {
		return err
	}
	kept, removed := splitLines(items)
	smaller, refund := pricing.Remove(o.Bill, removed)
	if len(kept) == 0 || refund <= 0 || smaller.ItemTotal <= 0 {
		return fmt.Errorf("order %s: nothing left after removing %d lines", o.PublicID, len(removed))
	}
	p, err := loadFoodPayment(ctx, tx, o.ID)
	if err != nil {
		return err
	}
	if p == nil || p.Status != "captured" {
		return fmt.Errorf("order %s: placed without a captured payment", o.PublicID)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET item_total_paise = $2, food_tax_paise = $3, to_pay_paise = $4,
			removed_paise = removed_paise + $5, refunded_paise = refunded_paise + $5, hold_until = NULL, updated_at = now()
		WHERE id = $1`, o.ID, smaller.ItemTotal, smaller.FoodTax, smaller.ToPay, refund); err != nil {
		return err
	}
	o.Bill, o.HoldUntil = smaller, sql.NullTime{}
	o.RemovedPaise += refund
	o.RefundedPaise += refund
	refundID := newPublicID('f')
	if _, err := tx.ExecContext(ctx, `INSERT INTO food_refunds (public_id, order_id, payment_id, amount_paise, reason, decided_by)
		VALUES ($1, $2, $3, $4, 'item_unavailable', $5)`, refundID, o.ID, p.ID, refund, actor); err != nil {
		return err
	}
	if err := ledgerTx(ctx, tx, o.ID, "customer", "refund", refund, o.CustomerID, actor, refundID); err != nil {
		return err
	}
	return a.acceptFoodOrderTx(ctx, tx, o)
}

// PUT /v1/food/partner/restaurants/{id}/busy {extraMinutes: 0 | 10 | 20}
//
// Busy mode: every order accepted in the next hour is promised extraMinutes later. 0 switches it off.
func (a *App) partnerSetBusy(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		ExtraMinutes *int `json:"extraMinutes"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.ExtraMinutes == nil || (*in.ExtraMinutes != 0 && *in.ExtraMinutes != 10 && *in.ExtraMinutes != 20) {
		return badRequest("Add 10 or 20 minutes, or switch busy mode off.")
	}
	if currentUser(r).Paused {
		return errf(http.StatusForbidden, "paused", "Your account is paused.")
	}
	ctx := r.Context()
	x, err := a.partnerRestaurant(r, a.db, false, true)
	if err != nil {
		return err
	}
	var until sql.NullTime
	if err := a.db.QueryRowContext(ctx, `UPDATE restaurants SET busy_extra_min = $2, updated_at = now(),
			busy_until = CASE WHEN $2 > 0 THEN now() + interval '1 hour' END
		WHERE id = $1 RETURNING busy_until`, x.ID, *in.ExtraMinutes).Scan(&until); err != nil {
		return err
	}
	return ok(w, map[string]any{"busyExtraMin": *in.ExtraMinutes, "busyUntil": nullTime(until)})
}
