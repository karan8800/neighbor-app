package app

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

// The restaurant's side of an order, and the timers that act when nobody does
// (docs/designs/food-delivery-v1.md §8.1, §8.2).

// partnerJSON is what the kitchen sees: what to cook and for whom by first name. Never the customer's phone,
// address or the customer-side bill.
func (o *foodOrderRow) partnerJSON(items []foodOrderItem, customerName string) map[string]any {
	j := map[string]any{
		"id": o.PublicID, "ref": o.ref(), "status": o.Status, "customer": firstName(customerName), "note": o.Note,
		"itemTotalPaise": o.Bill.ItemTotal, "cancelBy": o.CancelBy, "cancelReason": o.CancelReason,
		"placedAt": nullTime(o.PlacedAt), "acceptBy": nullTime(o.AcceptBy), "acceptedAt": nullTime(o.AcceptedAt), "readyAt": nullTime(o.ReadyAt),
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
	rows, err := a.db.QueryContext(ctx, `SELECT `+foodOrderCols+`, u.name`+foodOrderFrom+` JOIN users u ON u.id = o.customer_id
		WHERE o.restaurant_id = $1 AND `+where+` ORDER BY `+order+` LIMIT 50`, rest.ID)
	if err != nil {
		return err
	}
	type listed struct {
		o    *foodOrderRow
		name string
	}
	var found []listed
	for rows.Next() {
		var name string
		o, err := scanFoodOrder(rows, &name)
		if err != nil {
			rows.Close()
			return err
		}
		found = append(found, listed{o, name})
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
		items = append(items, f.o.partnerJSON(lines, f.name))
	}
	return ok(w, map[string]any{"items": items})
}

// POST /v1/food/partner/restaurants/{id}/orders/{orderId} {action: accept|reject|ready|cancel, reason}
func (a *App) partnerOrderAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason := clean(in.Reason, 200)
	if (in.Action == "reject" || in.Action == "cancel") && len([]rune(reason)) < 3 {
		return badRequest("Tell the customer why, in a few words.")
	}
	me := currentUser(r)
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
	switch in.Action {
	case "accept":
		if o.Status != "placed" {
			return wrongStep
		}
		if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET status = 'accepted', accepted_at = now(), updated_at = now() WHERE id = $1`, o.ID); err != nil {
			return err
		}
		o.Status, o.AcceptedAt = "accepted", sql.NullTime{Time: time.Now(), Valid: true}
		note = foodNote(o, "Order accepted", o.RestaurantName+" is cooking your order "+o.ref()+".")
	case "ready":
		if o.Status != "accepted" {
			return wrongStep
		}
		if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET status = 'ready', ready_at = now(), updated_at = now() WHERE id = $1`, o.ID); err != nil {
			return err
		}
		o.Status, o.ReadyAt = "ready", sql.NullTime{Time: time.Now(), Valid: true}
		note = foodNote(o, "Your food is ready", "Order "+o.ref()+" is packed and sealed.")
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
		if err := a.closeFoodOrderTx(ctx, tx, o, "cancelled", "restaurant", reason, settleRefundAll, &me.ID); err != nil {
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
	return ok(w, map[string]any{"order": o.partnerJSON(nil, "")})
}
