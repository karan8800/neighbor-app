package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/neighbor-app/server/internal/food/pricing"
)

// Food orders (docs/designs/food-delivery-v1.md §7.3, §7.4, §8.1).
//
// One transition = one transaction: lock the order row, check who is asking and the current state, write the
// change (the trigger writes the event), the refund and ledger rows and the notifications, then commit.
// Money rules live in food_order_money.go; this file is the order itself and what the customer may do.

type foodOrderRow struct {
	ID             int64
	PublicID       string
	Number         int64
	CustomerID     int64
	RestaurantID   int64
	RestaurantPID  string
	RestaurantName string
	Status         string
	DropFlat       string
	DropLandmark   string
	DropArea       string
	DropLat        float64
	DropLng        float64
	DistanceM      int
	Note           string
	Bill           pricing.Bill
	RefundedPaise  int64
	Settings       []byte // the pricing.Settings this bill was computed with
	CancelBy       string
	CancelReason   string
	PayBy          time.Time
	AcceptBy       sql.NullTime
	CreatedAt      time.Time
	PlacedAt       sql.NullTime
	AcceptedAt     sql.NullTime
	ReadyAt        sql.NullTime
	PickedAt       sql.NullTime
	ArrivedAt      sql.NullTime
	PromisedAt     sql.NullTime
	ClosedAt       sql.NullTime
	SettledAt      sql.NullTime
	HoldUntil           sql.NullTime // waiting for the customer's choice about a dish that cannot be made
	RemovedPaise        int64        // dishes taken off the bill, with their tax; refunded when they were removed
	ExtendedMin         int
	SourceReelID        sql.NullInt64
	SourceShareUserID   sql.NullInt64
	SourceShareKind     string
	RestaurantPaidOutAt sql.NullTime
}

const foodOrderCols = `o.id, o.public_id, o.number, o.customer_id, o.restaurant_id, r.public_id, r.name, o.status,
	o.drop_flat, o.drop_landmark, o.drop_area, ST_Y(o.drop_loc::geometry), ST_X(o.drop_loc::geometry), o.distance_m, o.note,
	o.item_total_paise, o.delivery_fee_paise, o.food_tax_paise, o.platform_fee_paise, o.platform_gst_paise, o.tip_paise, o.to_pay_paise,
	o.refunded_paise, o.settings, o.cancel_by, o.cancel_reason, o.pay_by, o.accept_by, o.created_at, o.placed_at, o.accepted_at,
	o.ready_at, o.closed_at, o.settled_at, o.picked_at, o.arrived_at, o.promised_at, o.hold_until, o.removed_paise, o.extended_min,
	o.source_reel_id, o.source_share_user_id, o.source_share_kind, o.restaurant_paid_out_at`

const foodOrderFrom = ` FROM food_orders o JOIN restaurants r ON r.id = o.restaurant_id `

// scanFoodOrder reads foodOrderCols, then any extra columns the query selected after them.
func scanFoodOrder(s interface{ Scan(...any) error }, extra ...any) (*foodOrderRow, error) {
	var o foodOrderRow
	err := s.Scan(append([]any{&o.ID, &o.PublicID, &o.Number, &o.CustomerID, &o.RestaurantID, &o.RestaurantPID, &o.RestaurantName, &o.Status,
		&o.DropFlat, &o.DropLandmark, &o.DropArea, &o.DropLat, &o.DropLng, &o.DistanceM, &o.Note,
		&o.Bill.ItemTotal, &o.Bill.DeliveryFee, &o.Bill.FoodTax, &o.Bill.PlatformFee, &o.Bill.PlatformGST, &o.Bill.Tip, &o.Bill.ToPay,
		&o.RefundedPaise, &o.Settings, &o.CancelBy, &o.CancelReason, &o.PayBy, &o.AcceptBy, &o.CreatedAt, &o.PlacedAt, &o.AcceptedAt,
		&o.ReadyAt, &o.ClosedAt, &o.SettledAt, &o.PickedAt, &o.ArrivedAt, &o.PromisedAt, &o.HoldUntil, &o.RemovedPaise, &o.ExtendedMin,
		&o.SourceReelID, &o.SourceShareUserID, &o.SourceShareKind, &o.RestaurantPaidOutAt}, extra...)...)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// loadFoodOrder reads one order by a condition on `o` (for example "o.public_id = $1"). With lock it takes
// the order row FOR UPDATE; the order row is always the first lock of a transition.
func loadFoodOrder(ctx context.Context, q rowQueryer, lock bool, where string, args ...any) (*foodOrderRow, error) {
	query := `SELECT ` + foodOrderCols + foodOrderFrom + ` WHERE ` + where
	if lock {
		query += ` FOR UPDATE OF o`
	}
	o, err := scanFoodOrder(q.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return o, err
}

func (o *foodOrderRow) ref() string { return fmt.Sprintf("ND-%d", o.Number) }

// foodOrderFinal are the states nothing leaves.
var foodOrderFinal = map[string]bool{"delivered": true, "expired": true, "rejected": true, "missed": true, "cancelled": true,
	"not_found": true, "refused": true, "failed": true}

func nullTime(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Format(time.RFC3339)
}

type foodOrderItem struct {
	ID            int64 // the order line
	Removed       bool  // the kitchen could not make it
	ItemID        int64
	ItemPID       string
	Name          string
	Portion       string
	IsVeg         bool
	UnitPaise     int64
	Qty           int
	GSTBps        int
	CommissionBps int
}

func loadFoodOrderItems(ctx context.Context, q queryer, orderID int64) ([]foodOrderItem, error) {
	rows, err := q.QueryContext(ctx, `SELECT x.id, rm.id IS NOT NULL, x.item_id, i.public_id, x.name, x.portion, x.is_veg, x.unit_paise, x.qty, x.gst_bps, x.commission_bps
		FROM food_order_items x JOIN menu_items i ON i.id = x.item_id LEFT JOIN food_order_item_removals rm ON rm.order_item_id = x.id WHERE x.order_id = $1 ORDER BY x.id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []foodOrderItem
	for rows.Next() {
		var x foodOrderItem
		if err := rows.Scan(&x.ID, &x.Removed, &x.ItemID, &x.ItemPID, &x.Name, &x.Portion, &x.IsVeg, &x.UnitPaise, &x.Qty, &x.GSTBps, &x.CommissionBps); err != nil {
			return nil, err
		}
		items = append(items, x)
	}
	return items, rows.Err()
}

func (x foodOrderItem) line() pricing.Line {
	return pricing.Line{UnitPaise: x.UnitPaise, Qty: x.Qty, GSTBps: x.GSTBps, CommissionBps: x.CommissionBps}
}

// splitLines returns the lines the kitchen makes and the ones it could not.
func splitLines(items []foodOrderItem) (kept, removed []pricing.Line) {
	for _, x := range items {
		if x.Removed {
			removed = append(removed, x.line())
		} else {
			kept = append(kept, x.line())
		}
	}
	return kept, removed
}

func itemsJSON(items []foodOrderItem) []map[string]any {
	out := make([]map[string]any, len(items))
	for i, x := range items {
		out[i] = map[string]any{"itemId": x.ItemPID, "name": x.Name, "portion": x.Portion, "isVeg": x.IsVeg,
			"unitPaise": x.UnitPaise, "qty": x.Qty, "totalPaise": x.UnitPaise * int64(x.Qty), "removed": x.Removed}
	}
	return out
}

// customerJSON is the customer's own view: the whole bill, never the split.
func (o *foodOrderRow) customerJSON(items []foodOrderItem) map[string]any {
	j := map[string]any{
		"id": o.PublicID, "ref": o.ref(), "status": o.Status, "restaurant": map[string]any{"id": o.RestaurantPID, "name": o.RestaurantName},
		"address":   map[string]any{"flat": o.DropFlat, "landmark": o.DropLandmark, "area": o.DropArea, "lat": o.DropLat, "lng": o.DropLng},
		"distanceM": o.DistanceM, "note": o.Note, "bill": billJSON(o.Bill), "refundedPaise": o.RefundedPaise, "removedPaise": o.RemovedPaise,
		"cancelBy": o.CancelBy, "cancelReason": o.CancelReason, "createdAt": o.CreatedAt.UTC().Format(time.RFC3339),
		"placedAt": nullTime(o.PlacedAt), "acceptedAt": nullTime(o.AcceptedAt), "readyAt": nullTime(o.ReadyAt), "closedAt": nullTime(o.ClosedAt),
		"pickedAt": nullTime(o.PickedAt), "arrivedAt": nullTime(o.ArrivedAt), "promisedAt": nullTime(o.PromisedAt),
		"holdUntil": nullTime(o.HoldUntil), "extendedMin": o.ExtendedMin,
		"canCancel": o.Status == "pending_payment" || o.Status == "placed" || o.Status == "accepted" || o.Status == "ready",
	}
	if o.Status == "pending_payment" {
		j["payBy"] = o.PayBy.UTC().Format(time.RFC3339)
	}
	if o.RefundedPaise > 0 {
		j["refundNote"] = "Refund started. It usually reaches a UPI account within a few hours; your bank may take up to 5–7 working days."
	}
	if items != nil {
		j["items"] = itemsJSON(items)
	}
	return j
}

var idemKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

var errPayOff = errf(http.StatusServiceUnavailable, "pay_off", "Online payment isn't available right now. Please try again a little later.")

// POST /v1/food/orders {restaurantId, addressId, tipPaise, note, lines: [{itemId, qty}], idempotencyKey}
//
// Creates the order as pending_payment and a Razorpay order for the server's total. Sending the same
// idempotencyKey again returns the same order, so a retry after a lost answer can never order twice.
func (a *App) foodPlaceOrder(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.foodPayOn() {
		allowed, err := a.foodTestPayAllowed(r.Context(), me.ID)
		if err != nil {
			return err
		}
		if !allowed {
			return errPayOff
		}
	}
	if !a.rl.allow("forder:"+me.PublicID, a.foodOrderBurst, 2) {
		return errRate
	}
	var in struct {
		RestaurantID   string        `json:"restaurantId"`
		AddressID      string        `json:"addressId"`
		TipPaise       int64         `json:"tipPaise"`
		Note           string        `json:"note"`
		Lines          []quoteLineIn `json:"lines"`
		IdempotencyKey string        `json:"idempotencyKey"`
		SourceReelID   string        `json:"sourceReelId"`
		ShareRef       string        `json:"shareRef"`
		ShareKind      string        `json:"shareKind"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !idemKeyRe.MatchString(in.IdempotencyKey) {
		return badRequest("Something went wrong placing the order. Please try again.")
	}
	ctx := r.Context()
	o, err := a.createFoodOrder(ctx, me, in.RestaurantID, in.AddressID, in.TipPaise, clean(in.Note, 200), in.Lines, in.IdempotencyKey,
		in.SourceReelID, in.ShareRef, in.ShareKind)
	if err != nil {
		return err
	}
	out, err := a.foodOrderWithCheckout(ctx, o)
	if err != nil {
		return err
	}
	return ok(w, out)
}

// createFoodOrder prices the cart and stores the order, or returns the order this key already created.
func (a *App) createFoodOrder(ctx context.Context, me *user, restaurantID, addressID string, tipPaise int64, note string,
	lines []quoteLineIn, key, sourceReelID, shareRef, shareKind string) (*foodOrderRow, error) {
	tx, err := a.begin(ctx, "")
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	existing, err := loadFoodOrder(ctx, tx, false, `o.customer_id = $1 AND o.idempotency_key = $2`, me.ID, key)
	if err == nil {
		if foodOrderFinal[existing.Status] {
			return nil, conflict("order_closed", "That order has ended. Please start a new one.")
		}
		return existing, nil
	}
	if !errors.Is(err, errNotFound) {
		return nil, err
	}
	addr, err := ownAddress(ctx, tx, me.ID, addressID)
	if err != nil {
		return nil, err
	}
	// Hold the restaurant row while pricing, so "paused" or "closed" cannot slip in between the check and the
	// insert. A shared lock is enough: many customers may order at once.
	var restID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM restaurants WHERE public_id = $1 FOR SHARE`, restaurantID).Scan(&restID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errNotFound
		}
		return nil, err
	}
	fq, err := priceCart(ctx, tx, quoteIn{RestaurantID: restaurantID, Lat: addr.Lat, Lng: addr.Lng, TipPaise: tipPaise, Lines: lines})
	if err != nil {
		return nil, err
	}
	if short := fq.Restaurant.MinOrderPaise - fq.Bill.ItemTotal; short > 0 {
		return nil, conflict("below_minimum", fmt.Sprintf("Add %s more to order from %s.", paiseText(short), fq.Restaurant.Name))
	}
	settings, err := json.Marshal(fq.Settings.Settings)
	if err != nil {
		return nil, err
	}
	b := fq.Bill
	srcReelID, srcShareUID, srcShareKind, err := resolveOrderAttributionTx(ctx, tx, me.ID, restID, sourceReelID, shareRef, shareKind)
	if err != nil {
		return nil, err
	}
	var orderID int64
	err = tx.QueryRowContext(ctx, `INSERT INTO food_orders (public_id, customer_id, restaurant_id, idempotency_key, address_id,
			drop_flat, drop_landmark, drop_area, drop_loc, distance_m, note, item_total_paise, delivery_fee_paise, food_tax_paise,
			platform_fee_paise, platform_gst_paise, tip_paise, to_pay_paise, settings, pay_by,
			source_reel_id, source_share_user_id, source_share_kind)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, ST_SetSRID(ST_MakePoint($9, $10), 4326)::geography, $11, $12, $13, $14, $15, $16, $17, $18, $19,
			$20::jsonb, now() + make_interval(mins => $21), $22, $23, $24)
		ON CONFLICT (customer_id, idempotency_key) DO NOTHING RETURNING id`,
		newPublicID('o'), me.ID, restID, key, addr.ID, addr.Flat, addr.Landmark, addr.Area, addr.Lng, addr.Lat, fq.DistanceM, note,
		b.ItemTotal, b.DeliveryFee, b.FoodTax, b.PlatformFee, b.PlatformGST, b.Tip, b.ToPay, string(settings), fq.Settings.PayMinutes,
		srcReelID, srcShareUID, srcShareKind).Scan(&orderID)
	if errors.Is(err, sql.ErrNoRows) {
		// A parallel request with the same key won the insert; hand back its order.
		_ = tx.Rollback()
		return loadFoodOrder(ctx, a.db, false, `o.customer_id = $1 AND o.idempotency_key = $2`, me.ID, key)
	}
	if err != nil {
		return nil, err
	}
	for i, item := range fq.Items {
		l := fq.Lines[i]
		if _, err := tx.ExecContext(ctx, `INSERT INTO food_order_items (order_id, item_id, name, portion, is_veg, unit_paise, qty, gst_bps, commission_bps)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, orderID, item.ID, item.Name, item.Portion, item.IsVeg, l.UnitPaise, l.Qty, l.GSTBps, l.CommissionBps); err != nil {
			return nil, err
		}
	}
	o, err := loadFoodOrder(ctx, tx, false, `o.id = $1`, orderID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return o, nil
}

// paiseText renders paise as rupees for a message: 6100 → "₹61", 6150 → "₹61.50".
func paiseText(p int64) string {
	if p%100 == 0 {
		return fmt.Sprintf("₹%d", p/100)
	}
	return fmt.Sprintf("₹%d.%02d", p/100, p%100)
}

// GET /v1/food/orders?after=<id of the last order>: the customer's own orders, newest first.
func (a *App) foodMyOrders(w http.ResponseWriter, r *http.Request) error {
	const page = 20
	rows, err := a.db.QueryContext(r.Context(), `SELECT `+foodOrderCols+`,
			EXISTS (SELECT 1 FROM reels rl WHERE rl.source_order_id = o.id AND rl.status <> 'removed')`+foodOrderFrom+`
		WHERE o.customer_id = $1 AND ($2 = '' OR o.id < (SELECT id FROM food_orders WHERE public_id = $2 AND customer_id = $1))
		ORDER BY o.id DESC LIMIT $3`, currentUser(r).ID, r.URL.Query().Get("after"), page+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	next := ""
	for rows.Next() {
		var hasReel bool
		o, err := scanFoodOrder(rows, &hasReel)
		if err != nil {
			return err
		}
		if len(items) == page {
			next = items[len(items)-1]["id"].(string)
			break
		}
		j := o.customerJSON(nil)
		j["hasReel"] = hasReel
		items = append(items, j)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items, "next": next})
}

// GET /v1/food/orders/{id}
func (a *App) foodMyOrder(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if !a.rl.allow("forderget:"+currentUser(r).PublicID, 60, 60) {
		return errRate
	}
	o, err := loadFoodOrder(ctx, a.db, false, `o.public_id = $1 AND o.customer_id = $2`, chi.URLParam(r, "id"), currentUser(r).ID)
	if err != nil {
		return err
	}
	if o.Status == "pending_payment" {
		out, err := a.foodOrderWithCheckout(ctx, o) // lets the app resume a payment it started
		if err != nil {
			return err
		}
		return ok(w, out)
	}
	out, err := a.foodOrderDetail(ctx, o)
	if err != nil {
		return err
	}
	return ok(w, out)
}

// POST /v1/food/orders/{id}/cancel {reason}
//
// Free before the restaurant accepts. After Accept the food is already being cooked: the delivery fee and tip
// come back, the food, its tax and the platform fee do not (design §7.4).
func (a *App) foodCancelOrder(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("fcancel:"+me.PublicID, 10, 5) {
		return errRate
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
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
	ending := settleRefundAll
	cooked := false // the kitchen has the food, so it can go to another customer as a deal
	switch o.Status {
	case "pending_payment", "placed":
	case "accepted", "ready":
		ending, cooked = settleCustomerCancel, true
		// Still no rider long after the kitchen accepted: that is not the customer's doing, so nothing is kept.
		if t, err := loadDeliveryTask(ctx, tx, true, o.ID); err != nil {
			return err
		} else if t != nil && noRiderLong(t) {
			ending = pricing.EndNoRider
		}
	case "cancelled":
		return ok(w, map[string]any{"order": o.customerJSON(nil)}) // a second tap changes nothing
	default:
		return conflict("wrong_step", "This order can't be cancelled now.")
	}
	offered := false
	if cooked {
		if offered, err = a.offerCancelledFoodTx(ctx, tx, o); err != nil {
			return err
		}
	}
	if err := a.closeFoodOrderTx(ctx, tx, o, "cancelled", "customer", clean(in.Reason, 200), ending, &me.ID); err != nil {
		return err
	}
	if o.PlacedAt.Valid { // the kitchen only hears about orders it has seen
		staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
		if err != nil {
			return err
		}
		body := o.ref() + " was cancelled by the customer."
		if offered {
			body += " Please still pack it: it may go to another customer."
		}
		if err := a.enqueuePushTx(ctx, tx, staff, foodNote(o, "Order cancelled", body)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.kickFoodRefunds()
	a.foodChanged(ctx, o.ID)
	return ok(w, map[string]any{"order": o.customerJSON(nil)})
}

// closeFoodOrderTx moves a locked order to a final state, settles its money, ends its delivery and stamps who
// ended it. Every way an order can end goes through here.
func (a *App) closeFoodOrderTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, status, by, reason string, ending pricing.Ending, actor *int64) error {
	if foodOrderFinal[o.Status] {
		return conflict("wrong_step", "This order is already closed.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET status = $2, cancel_by = $3, cancel_reason = $4, hold_until = NULL, closed_at = now(), updated_at = now()
		WHERE id = $1`, o.ID, status, by, reason); err != nil {
		return err
	}
	o.Status, o.CancelBy, o.CancelReason = status, by, reason
	o.HoldUntil = sql.NullTime{}
	o.ClosedAt = sql.NullTime{Time: time.Now(), Valid: true}
	if err := a.settleFoodOrderTx(ctx, tx, o, ending, actor); err != nil {
		return err
	}
	return a.closeDeliveryTaskTx(ctx, tx, o) // after the money: settlement reads who held the order
}

func restaurantStaffIDs(ctx context.Context, q queryer, restaurantID int64) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT user_id FROM restaurant_staff WHERE restaurant_id = $1`, restaurantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// foodNote is a lock-screen notification about one order. Keep the text short: it shows on a locked phone.
func foodNote(o *foodOrderRow, title, body string) pushNote {
	return pushNote{Kind: "deal", Title: title, Body: body, Tag: "food-" + o.PublicID, Data: map[string]string{"foodOrder": o.PublicID}}
}
