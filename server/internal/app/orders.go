package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// Bazaar orders: a customer buys from one shop per order (Blinkit/Swiggy style).
//
// Flow
//   placed ──► accepted ──► ready ──► out ──► delivered        (delivery orders)
//   placed ──► accepted ──► ready ──► delivered                (pickup orders)
//   placed/accepted ──► cancelled (customer)   placed/accepted/ready ──► rejected (seller)
//
// Rules the server enforces (clients only make screens friendlier):
//   * every price comes from the products table at the moment of ordering, never from the client;
//   * stock is reserved inside the same transaction with the product rows locked, so two customers
//     can't both buy the last packet; cancel/reject gives it back;
//   * a delivery order needs a drop point within 5 km of the shop and a 4-digit OTP the customer
//     tells whoever delivers (the seller today, a delivery partner later);
//   * the customer side places/cancels, the shop side accepts/prepares/delivers (see modes.go);
//   * every change is pushed to the other party and recorded in order_events by a trigger.

const (
	orderMaxLines     = 30
	orderMaxQty       = 50
	orderDeliveryKm   = 5.0
	orderCancelWindow = 2 * time.Minute // after "accepted", the customer gets 2 more minutes to cancel
	orderOTPTries     = 5               // delivery-code tries per order before the wait...
	orderOTPPerMin    = 0.2             // ...then one more try every 5 minutes
)

var orderPayments = set("cash", "upi")

// ---------- rows ----------

type orderLine struct {
	ProductPub, Name, Unit, Photo string
	Price, Qty, LineTotal         int
}

type orderRow struct {
	ID, Number, ShopID, CustomerID          int64
	Status, Fulfilment, PayMethod, PayState string
	Subtotal, DeliveryFee, AppFee, Total    int
	Address, Landmark, Note, OTP            string
	DropLat, DropLng                        sql.NullFloat64
	RiderID                                 sql.NullInt64
	CancelReason, CancelledBy               string
	PaidAt, AcceptedAt, ReadyAt, OutAt      sql.NullTime
	DeliveredAt, ClosedAt                   sql.NullTime
	CreatedAt, UpdatedAt                    time.Time
	ShopPub, ShopName, ShopLogo, ShopArea   string
	ShopAddress, ShopUPI, ShopCode          string
	ShopLat, ShopLng                        float64
	CustomerName, CustomerArea              string
	Items                                   []orderLine
}

func (o *orderRow) ref() string { return fmt.Sprintf("ND-%d", o.Number) }
func (o *orderRow) open() bool  { return !o.ClosedAt.Valid }
func orderRefNumber(ref string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(ref)), "ND-"), 10, 64)
	return n, err == nil && n > 0
}

const orderCols = `o.id, o.number, o.shop_id, o.customer_id, o.status, o.fulfilment, o.payment_method, o.payment_state,
	o.subtotal, o.delivery_fee, o.app_fee, o.total, o.address, o.landmark, o.note, o.delivery_otp,
	ST_Y(o.drop_loc::geometry), ST_X(o.drop_loc::geometry), o.rider_id, o.cancel_reason, o.cancelled_by,
	o.paid_at, o.accepted_at, o.ready_at, o.out_at, o.delivered_at, o.closed_at, o.created_at, o.updated_at,
	s.public_id, s.name, s.logo, s.area, s.address, COALESCE(so.upi, ''), ST_Y(s.loc::geometry), ST_X(s.loc::geometry), s.shop_type || '-' || s.shop_no,
	c.name, c.area
	FROM orders o JOIN shops s ON s.id = o.shop_id JOIN users so ON so.id = s.owner_id JOIN users c ON c.id = o.customer_id`

func scanOrder(sc rowScanner) (*orderRow, error) {
	o := &orderRow{}
	err := sc.Scan(&o.ID, &o.Number, &o.ShopID, &o.CustomerID, &o.Status, &o.Fulfilment, &o.PayMethod, &o.PayState,
		&o.Subtotal, &o.DeliveryFee, &o.AppFee, &o.Total, &o.Address, &o.Landmark, &o.Note, &o.OTP,
		&o.DropLat, &o.DropLng, &o.RiderID, &o.CancelReason, &o.CancelledBy,
		&o.PaidAt, &o.AcceptedAt, &o.ReadyAt, &o.OutAt, &o.DeliveredAt, &o.ClosedAt, &o.CreatedAt, &o.UpdatedAt,
		&o.ShopPub, &o.ShopName, &o.ShopLogo, &o.ShopArea, &o.ShopAddress, &o.ShopUPI, &o.ShopLat, &o.ShopLng, &o.ShopCode,
		&o.CustomerName, &o.CustomerArea)
	return o, err
}

func (a *App) loadItems(ctx context.Context, q queryer, orders []*orderRow) error {
	if len(orders) == 0 {
		return nil
	}
	ids := make([]int64, len(orders))
	byID := map[int64]*orderRow{}
	for i, o := range orders {
		ids[i] = o.ID
		byID[o.ID] = o
	}
	rows, err := q.QueryContext(ctx, `SELECT i.order_id, p.public_id, i.name, i.unit, i.photo, i.price, i.qty, i.line_total
		FROM order_items i JOIN products p ON p.id = i.product_id WHERE i.order_id = ANY($1) ORDER BY i.id`, pq.Array(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var oid int64
		var l orderLine
		if err := rows.Scan(&oid, &l.ProductPub, &l.Name, &l.Unit, &l.Photo, &l.Price, &l.Qty, &l.LineTotal); err != nil {
			return err
		}
		byID[oid].Items = append(byID[oid].Items, l)
	}
	return rows.Err()
}

// orderJSON is what both sides see; customerJSON/sellerJSON add their own private bits.
func (o *orderRow) json() map[string]any {
	items := make([]map[string]any, 0, len(o.Items))
	for _, l := range o.Items {
		items = append(items, map[string]any{"product": l.ProductPub, "name": l.Name, "unit": l.Unit, "photo": l.Photo,
			"price": l.Price, "qty": l.Qty, "lineTotal": l.LineTotal})
	}
	return map[string]any{
		"id": o.ref(), "status": o.Status, "fulfilment": o.Fulfilment, "open": o.open(),
		"subtotal": o.Subtotal, "deliveryFee": o.DeliveryFee, "appFee": o.AppFee, "total": o.Total,
		"payment": map[string]any{"method": o.PayMethod, "state": o.PayState, "paidAt": nullMs(o.PaidAt)},
		"items":   items, "note": o.Note, "cancelReason": o.CancelReason, "cancelledBy": o.CancelledBy,
		"createdAt": o.CreatedAt.UnixMilli(), "acceptedAt": nullMs(o.AcceptedAt), "readyAt": nullMs(o.ReadyAt),
		"outAt": nullMs(o.OutAt), "deliveredAt": nullMs(o.DeliveredAt), "closedAt": nullMs(o.ClosedAt),
		"shop": map[string]any{"id": o.ShopPub, "name": o.ShopName, "logo": o.ShopLogo, "area": o.ShopArea, "code": o.ShopCode},
	}
}

// the customer sees the shop's address (for pickup), the UPI to pay to, and their delivery OTP
func (o *orderRow) customerJSON() map[string]any {
	m := o.json()
	m["shop"].(map[string]any)["address"] = o.ShopAddress
	if o.PayMethod == "upi" && o.PayState == "unpaid" {
		m["payTo"] = o.ShopUPI
	}
	if o.Fulfilment == "delivery" {
		m["address"], m["landmark"] = o.Address, o.Landmark
		if o.open() {
			m["otp"] = o.OTP // "Share this code when your order arrives"
		}
	}
	m["canCancel"] = o.customerCanCancel(time.Now())
	return m
}

// the seller sees the customer's first name and area and, for delivery, the drop address; never a phone
func (o *orderRow) sellerJSON() map[string]any {
	m := o.json()
	m["customer"] = map[string]any{"name": firstName(o.CustomerName), "area": o.CustomerArea}
	if o.Fulfilment == "delivery" {
		m["address"], m["landmark"] = o.Address, o.Landmark
		if o.DropLat.Valid && o.DropLng.Valid {
			m["dropLat"], m["dropLng"] = o.DropLat.Float64, o.DropLng.Float64
			m["distanceM"] = int(haversineKm(o.ShopLat, o.ShopLng, o.DropLat.Float64, o.DropLng.Float64) * 1000)
		}
	}
	m["actions"] = o.sellerActions()
	return m
}

// customerCanCancel: while the shop hasn't started, plus a short grace period after it accepted.
func (o *orderRow) customerCanCancel(now time.Time) bool {
	switch o.Status {
	case "placed":
		return true
	case "accepted":
		return o.AcceptedAt.Valid && now.Sub(o.AcceptedAt.Time) < orderCancelWindow
	}
	return false
}

// sellerActions: the buttons the Seller Hub shows for this order's state.
func (o *orderRow) sellerActions() []string {
	var acts []string
	switch o.Status {
	case "placed":
		acts = []string{"accept", "reject"}
	case "accepted":
		acts = []string{"ready", "reject"}
	case "ready":
		if o.Fulfilment == "delivery" {
			acts = []string{"out", "reject"}
		} else {
			acts = []string{"delivered", "reject"}
		}
	case "out":
		acts = []string{"delivered"}
	}
	if o.PayState == "unpaid" && o.Status != "cancelled" && o.Status != "rejected" && (o.Status == "delivered" || o.Status == "out" || o.Status == "ready") {
		acts = append(acts, "paid")
	}
	if acts == nil {
		acts = []string{}
	}
	return acts
}

// ---------- the cart, priced by the server ----------

type cartIn struct {
	Shop  string `json:"shop"`
	Items []struct {
		Product string `json:"product"`
		Qty     int    `json:"qty"`
	} `json:"items"`
	Fulfilment string  `json:"fulfilment"` // delivery | pickup
	Payment    string  `json:"payment"`    // cash | upi
	Address    string  `json:"address"`
	Landmark   string  `json:"landmark"`
	Lat        float64 `json:"lat"`
	Lng        float64 `json:"lng"`
	Note       string  `json:"note"`
	// the subtotal the customer last saw (POST /orders only; older apps leave it out): a different server
	// subtotal means prices changed meanwhile, so the order is refused instead of charging the new price
	ExpectSubtotal int `json:"expectSubtotal"`
}

type quotedLine struct {
	p         *productRow
	qty       int
	available bool
	problem   string // "", out_of_stock, only_n_left, removed
}

// quoteCart loads the shop and products (locked when tx is a transaction), checks each line and
// prices the order. Problems are reported per line so the cart screen can fix itself.
func (a *App) quoteCart(ctx context.Context, q queryer, lock bool, in cartIn) (*shopRow, bool, []quotedLine, int, error) {
	if len(in.Items) == 0 {
		return nil, false, nil, 0, badRequest("Your cart is empty.")
	}
	if len(in.Items) > orderMaxLines {
		return nil, false, nil, 0, badRequest(fmt.Sprintf("You can order up to %d different items at once.", orderMaxLines))
	}
	var paused bool
	s, err := scanShop(q.QueryRowContext(ctx, `SELECT `+shopCols+`, o.paused FROM shops s JOIN users o ON o.id = s.owner_id WHERE s.public_id = $1`, in.Shop), &paused)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil, 0, errNotFound
	}
	if err != nil {
		return nil, false, nil, 0, err
	}
	shopLive := s.Status == "active" && !paused
	pubs := make([]string, 0, len(in.Items))
	seen := map[string]bool{}
	for _, it := range in.Items {
		if it.Qty < 1 || it.Qty > orderMaxQty {
			return nil, false, nil, 0, badRequest(fmt.Sprintf("Quantity must be between 1 and %d.", orderMaxQty))
		}
		if seen[it.Product] {
			return nil, false, nil, 0, badRequest("The same item is in your cart twice.")
		}
		seen[it.Product] = true
		pubs = append(pubs, it.Product)
	}
	suffix := ""
	if lock {
		suffix = " FOR UPDATE OF p"
	}
	rows, err := q.QueryContext(ctx, `SELECT `+productCols+` FROM products p WHERE p.public_id = ANY($1) AND p.shop_id = $2`+suffix, pq.Array(pubs), s.ID)
	if err != nil {
		return nil, false, nil, 0, err
	}
	byPub := map[string]*productRow{}
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			rows.Close()
			return nil, false, nil, 0, err
		}
		byPub[p.PublicID] = p
	}
	rows.Close()
	lines := make([]quotedLine, 0, len(in.Items))
	subtotal := 0
	for _, it := range in.Items {
		p := byPub[it.Product]
		if p == nil {
			return nil, false, nil, 0, badRequest("One of the items isn't from this shop any more. Please check your cart.")
		}
		l := quotedLine{p: p, qty: it.Qty, available: true}
		switch {
		case p.Status != "active":
			l.available, l.problem = false, "removed"
		case !p.InStock || (p.Stock.Valid && p.Stock.Int64 == 0):
			l.available, l.problem = false, "out_of_stock"
		case p.Stock.Valid && int(p.Stock.Int64) < it.Qty:
			l.available, l.problem = false, fmt.Sprintf("only_%d_left", p.Stock.Int64)
		}
		if l.available {
			subtotal += p.Price * it.Qty
		}
		lines = append(lines, l)
	}
	return s, shopLive, lines, subtotal, nil
}

// deliveryFee is the customer's delivery charge. Surge pricing and distance bands plug in here later.
func (a *App) deliveryFee(fulfilment string) int {
	if fulfilment != "delivery" {
		return 0
	}
	return a.cfg.OrderDeliveryFee
}

func quoteJSON(s *shopRow, live bool, lines []quotedLine, subtotal, fee int) map[string]any {
	items := make([]map[string]any, 0, len(lines))
	ok := live
	for _, l := range lines {
		m := l.p.json()
		m["qty"], m["available"], m["lineTotal"] = l.qty, l.available, l.p.Price*l.qty
		if l.problem != "" {
			m["problem"] = l.problem
		}
		if !l.available {
			ok = false
		}
		items = append(items, m)
	}
	return map[string]any{"shop": map[string]any{"id": s.PublicID, "name": s.Name, "isOpen": s.IsOpen, "live": live},
		"items": items, "subtotal": subtotal, "deliveryFee": fee, "appFee": 0, "total": subtotal + fee, "ok": ok && s.IsOpen}
}

// quoteOrder: POST /v1/orders/quote — price the cart and flag items that can't be bought right now.
func (a *App) quoteOrder(w http.ResponseWriter, r *http.Request) error {
	var in cartIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Fulfilment == "" {
		in.Fulfilment = "delivery"
	}
	if in.Fulfilment != "delivery" && in.Fulfilment != "pickup" {
		return badRequest("Choose delivery or pickup.")
	}
	if !a.rl.allow(fmt.Sprintf("quote:%d", currentUser(r).ID), 30, 60) {
		return errRate
	}
	s, live, lines, subtotal, err := a.quoteCart(r.Context(), a.db, false, in)
	if err != nil {
		return err
	}
	return ok(w, quoteJSON(s, live, lines, subtotal, a.deliveryFee(in.Fulfilment)))
}

// placeOrder: POST /v1/orders — the real purchase. Everything is re-checked inside one transaction.
func (a *App) placeBazaarOrder(w http.ResponseWriter, r *http.Request) error {
	var in cartIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if me.Paused {
		return errPaused
	}
	if in.Fulfilment != "delivery" && in.Fulfilment != "pickup" {
		return badRequest("Choose delivery or pickup.")
	}
	if !orderPayments[in.Payment] {
		return badRequest("Choose how you'll pay: cash or UPI.")
	}
	address, landmark, note := clean(in.Address, 200), clean(in.Landmark, 80), clean(in.Note, 200)
	if in.Fulfilment == "delivery" {
		if len([]rune(address)) < 5 {
			return badRequest("Add your delivery address.")
		}
		if !okLatLng(in.Lat, in.Lng) {
			return badRequest("Set your delivery location on the map.")
		}
	}
	if !a.rl.allow(fmt.Sprintf("order:%d", me.ID), 10, 10) {
		return errRate
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, live, lines, subtotal, err := a.quoteCart(ctx, tx, true, in)
	if err != nil {
		return err
	}
	if !live {
		return errNotFound
	}
	if !s.IsOpen {
		return conflict("shop_closed", "This shop is closed right now. Try again when it opens.")
	}
	if s.OwnerID == me.ID {
		return conflict("own_shop", "You can't order from your own shop.")
	}
	for _, l := range lines {
		if !l.available {
			return conflict("cart_changed", "Some items in your cart aren't available any more. Please check your cart.")
		}
	}
	if in.ExpectSubtotal > 0 && in.ExpectSubtotal != subtotal {
		return conflict("cart_changed", "Prices changed since you opened your cart. Check the new total and place the order again.")
	}
	margin := 0 // NeighborDoor's part of catalogue lines; the shop gets the rest
	for _, l := range lines {
		if l.p.Catalog && l.p.ShopPrice.Valid {
			margin += (l.p.Price - int(l.p.ShopPrice.Int64)) * l.qty
		}
	}
	if in.Fulfilment == "delivery" && haversineKm(s.Lat, s.Lng, in.Lat, in.Lng) > orderDeliveryKm {
		return conflict("too_far", fmt.Sprintf("%s delivers within %d km. Choose pickup or a closer shop.", s.Name, int(orderDeliveryKm)))
	}
	fee := a.deliveryFee(in.Fulfilment)
	otp := ""
	var dropLat, dropLng any
	if in.Fulfilment == "delivery" {
		otp = randomDigits(4)
		dropLat, dropLng = in.Lat, in.Lng
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO orders (shop_id, customer_id, fulfilment, subtotal, delivery_fee, app_fee, total, payment_method,
			address, landmark, drop_loc, note, delivery_otp, catalog_margin)
		VALUES ($1, $2, $3, $4, $5, 0, $6, $7, $8, $9, CASE WHEN $10::float8 IS NULL THEN NULL ELSE ST_SetSRID(ST_MakePoint($11::float8, $10::float8), 4326)::geography END, $12, $13, $14)
		RETURNING id`,
		s.ID, me.ID, in.Fulfilment, subtotal, fee, subtotal+fee, in.Payment, address, landmark, dropLat, dropLng, note, otp, margin).Scan(&id); err != nil {
		return err
	}
	for _, l := range lines {
		if _, err := tx.ExecContext(ctx, `INSERT INTO order_items (order_id, product_id, name, unit, photo, price, qty, line_total, shop_price) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			id, l.p.ID, l.p.Name, l.p.Unit, firstOf(append(l.p.Photos, "")...), l.p.Price, l.qty, l.p.Price*l.qty, l.p.ShopPrice); err != nil {
			return err
		}
		// reserve tracked stock; the rows are locked, so this can't go below zero
		if _, err := tx.ExecContext(ctx, `UPDATE products SET stock = stock - $2, updated_at = now() WHERE id = $1 AND stock IS NOT NULL`, l.p.ID, l.qty); err != nil {
			return err
		}
	}
	o, err := a.loadOrder(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := a.enqueuePushTx(ctx, tx, []int64{s.OwnerID}, pushNote{Kind: "deal", Tag: "order-" + o.ref(),
		Title: "🛒 New order " + o.ref() + " · " + rupees(o.Total),
		Body:  fmt.Sprintf("%s ordered %d item(s) from %s. Open your shop to accept it.", firstName(me.Name), len(o.Items), s.Name),
		Data:  map[string]string{"type": "order", "order": o.ref(), "side": "shop"}}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.orderChanged(ctx, o)
	return ok(w, o.customerJSON())
}

func (a *App) loadOrder(ctx context.Context, q queryer, id int64) (*orderRow, error) {
	o, err := scanOrder(q.QueryRowContext(ctx, `SELECT `+orderCols+` WHERE o.id = $1`, id))
	if err != nil {
		return nil, err
	}
	return o, a.loadItems(ctx, q, []*orderRow{o})
}

func (a *App) loadOrderByRef(ctx context.Context, q queryer, ref string, lock bool) (*orderRow, error) {
	n, okRef := orderRefNumber(ref)
	if !okRef {
		return nil, errNotFound
	}
	suffix := ""
	if lock {
		suffix = " FOR UPDATE OF o"
	}
	o, err := scanOrder(q.QueryRowContext(ctx, `SELECT `+orderCols+` WHERE o.number = $1`+suffix, n))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	return o, a.loadItems(ctx, q, []*orderRow{o})
}

// orderChanged tells both parties' devices to refresh (customer app and Seller Hub).
func (a *App) orderChanged(ctx context.Context, o *orderRow) {
	var owner int64
	if err := a.db.QueryRowContext(ctx, `SELECT owner_id FROM shops WHERE id = $1`, o.ShopID).Scan(&owner); err != nil {
		return
	}
	a.publish(ctx, event{Type: "order", Post: o.ref(), Users: []int64{o.CustomerID, owner}})
}

// restoreStock gives reserved stock back when an order is cancelled or rejected.
func restoreStock(ctx context.Context, tx *sql.Tx, orderID int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE products p SET stock = p.stock + i.qty, updated_at = now()
		FROM order_items i WHERE i.order_id = $1 AND i.product_id = p.id AND p.stock IS NOT NULL`, orderID)
	return err
}

// ---------- customer side ----------

func (a *App) myOrders(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	rows, err := a.db.QueryContext(ctx, `SELECT `+orderCols+` WHERE o.customer_id = $1 ORDER BY o.id DESC LIMIT 100`, me.ID)
	if err != nil {
		return err
	}
	var orders []*orderRow
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			rows.Close()
			return err
		}
		orders = append(orders, o)
	}
	rows.Close()
	if err := a.loadItems(ctx, a.db, orders); err != nil {
		return err
	}
	items := make([]map[string]any, 0, len(orders))
	for _, o := range orders {
		items = append(items, o.customerJSON())
	}
	return ok(w, map[string]any{"items": items})
}

func (a *App) myOrder(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	o, err := a.loadOrderByRef(ctx, a.db, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	if o.CustomerID != me.ID {
		return errNotFound
	}
	return ok(w, o.customerJSON())
}

// cancelBazaarOrder: POST /v1/orders/{id}/cancel — only before the shop has started packing.
func (a *App) cancelBazaarOrder(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := a.loadOrderByRef(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if o.CustomerID != me.ID {
		return errNotFound
	}
	if !o.open() {
		return conflict("closed", "This order is already finished.")
	}
	if !o.customerCanCancel(time.Now()) {
		// there is no shop chat on orders yet, so point to the one place that can help
		return conflict("too_late", "The shop has already started on your order, so it can't be cancelled now. Need help? Message Support from Chats.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE orders SET status = 'cancelled', cancelled_by = 'customer', cancel_reason = $2, closed_at = now(), updated_at = now() WHERE id = $1`,
		o.ID, clean(in.Reason, 200)); err != nil {
		return err
	}
	if err := restoreStock(ctx, tx, o.ID); err != nil {
		return err
	}
	var owner int64
	if err := tx.QueryRowContext(ctx, `SELECT owner_id FROM shops WHERE id = $1`, o.ShopID).Scan(&owner); err != nil {
		return err
	}
	if err := a.enqueuePushTx(ctx, tx, []int64{owner}, pushNote{Kind: "deal", Tag: "order-" + o.ref(),
		Title: "Order " + o.ref() + " cancelled", Body: firstName(me.Name) + " cancelled their order.",
		Data: map[string]string{"type": "order", "order": o.ref(), "side": "shop"}}); err != nil {
		return err
	}
	o, err = a.loadOrder(ctx, tx, o.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.orderChanged(ctx, o)
	return ok(w, o.customerJSON())
}

// ---------- shop side (the Seller Hub) ----------

// shopOrders: GET /v1/me/shop/orders?view=new|preparing|ready|done|all — the queue plus today's numbers.
func (a *App) shopOrders(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	s, err := a.myShop(ctx, a.db, me.ID)
	if err != nil {
		return err
	}
	if s == nil {
		return conflict("no_shop", "Open your shop first.")
	}
	view := r.URL.Query().Get("view")
	where, order := "", "o.created_at ASC"
	switch view {
	case "", "new":
		view, where = "new", "o.status = 'placed'"
	case "preparing":
		where = "o.status = 'accepted'"
	case "ready":
		where = "o.status IN ('ready', 'out')"
	case "done":
		where, order = "o.closed_at IS NOT NULL", "o.closed_at DESC"
	case "all":
		where, order = "TRUE", "o.id DESC"
	default:
		return badRequest("Unknown filter.")
	}
	rows, err := a.db.QueryContext(ctx, `SELECT `+orderCols+` WHERE o.shop_id = $1 AND `+where+` ORDER BY `+order+` LIMIT 200`, s.ID)
	if err != nil {
		return err
	}
	var orders []*orderRow
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			rows.Close()
			return err
		}
		orders = append(orders, o)
	}
	rows.Close()
	if err := a.loadItems(ctx, a.db, orders); err != nil {
		return err
	}
	items := make([]map[string]any, 0, len(orders))
	for _, o := range orders {
		items = append(items, o.sellerJSON())
	}
	// counts for the tabs and today's summary (India day)
	// "done" counts orders finished today, so the chip stays a small, useful number instead of all-time history
	var cNew, cPrep, cReady, cPending, cDone, todayOrders, todaySales int
	if err := a.db.QueryRowContext(ctx, `SELECT
			count(*) FILTER (WHERE status = 'placed'),
			count(*) FILTER (WHERE status = 'accepted'),
			count(*) FILTER (WHERE status IN ('ready', 'out')),
			count(*) FILTER (WHERE closed_at IS NULL),
			count(*) FILTER (WHERE (closed_at AT TIME ZONE 'Asia/Kolkata')::date = (now() AT TIME ZONE 'Asia/Kolkata')::date),
			count(*) FILTER (WHERE (created_at AT TIME ZONE 'Asia/Kolkata')::date = (now() AT TIME ZONE 'Asia/Kolkata')::date),
			COALESCE(sum(total) FILTER (WHERE (created_at AT TIME ZONE 'Asia/Kolkata')::date = (now() AT TIME ZONE 'Asia/Kolkata')::date
			                              AND status NOT IN ('cancelled', 'rejected')), 0)
		FROM orders WHERE shop_id = $1`, s.ID).Scan(&cNew, &cPrep, &cReady, &cPending, &cDone, &todayOrders, &todaySales); err != nil {
		return err
	}
	return ok(w, map[string]any{"view": view, "items": items,
		"counts": map[string]int{"new": cNew, "preparing": cPrep, "ready": cReady, "pending": cPending, "done": cDone},
		"today":  map[string]int{"orders": todayOrders, "sales": todaySales, "pending": cPending}})
}

func (a *App) shopOrder(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	o, err := a.loadOrderByRef(ctx, a.db, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	var owner int64
	if err := a.db.QueryRowContext(ctx, `SELECT owner_id FROM shops WHERE id = $1`, o.ShopID).Scan(&owner); err != nil {
		return err
	}
	if owner != me.ID {
		return errNotFound
	}
	return ok(w, o.sellerJSON())
}

// shopOrderAction: POST /v1/me/shop/orders/{id} {action, reason, otp}
// accept → ready → out (delivery) → delivered; reject with a reason; paid when cash/UPI was received.
func (a *App) shopOrderAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
		OTP    string `json:"otp"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow(fmt.Sprintf("order-act:%d", me.ID), 30, 60) {
		return errRate
	}
	tx, err := a.begin(ctx, "seller")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := a.loadOrderByRef(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	var owner int64
	if err := tx.QueryRowContext(ctx, `SELECT owner_id FROM shops WHERE id = $1`, o.ShopID).Scan(&owner); err != nil {
		return err
	}
	if owner != me.ID {
		return errNotFound
	}
	// a finished order (delivered, cancelled or rejected) gets a plain answer, not "wrong step"
	if o.ClosedAt.Valid && in.Action != "paid" {
		return conflict("closed", "This order is already finished.")
	}
	allowed := false
	for _, act := range o.sellerActions() {
		if act == in.Action {
			allowed = true
		}
	}
	if !allowed {
		if in.Action == "accept" || in.Action == "ready" || in.Action == "out" || in.Action == "delivered" || in.Action == "reject" || in.Action == "paid" {
			return conflict("wrong_step", "That step doesn't fit this order right now. Refresh and try again.")
		}
		return badRequest("Unknown action.")
	}
	note := pushNote{Kind: "deal", Tag: "order-" + o.ref(), Data: map[string]string{"type": "order", "order": o.ref(), "side": "customer"}}
	switch in.Action {
	case "accept":
		_, err = tx.ExecContext(ctx, `UPDATE orders SET status = 'accepted', accepted_at = now(), updated_at = now() WHERE id = $1`, o.ID)
		note.Title, note.Body = "✅ "+o.ShopName+" accepted your order", o.ref()+" is being prepared."
	case "ready":
		_, err = tx.ExecContext(ctx, `UPDATE orders SET status = 'ready', ready_at = now(), updated_at = now() WHERE id = $1`, o.ID)
		if o.Fulfilment == "pickup" {
			note.Title, note.Body = "📦 Your order is ready for pickup", o.ref()+" is packed at "+o.ShopName+"."
		} else {
			note.Title, note.Body = "📦 Your order is packed", o.ref()+" will be on its way soon."
		}
	case "out":
		_, err = tx.ExecContext(ctx, `UPDATE orders SET status = 'out', out_at = now(), updated_at = now() WHERE id = $1`, o.ID)
		note.Title, note.Body = "🛵 Your order is on the way", "Keep your code "+o.OTP+" ready for "+o.ref()+"."
	case "delivered":
		if o.Fulfilment == "delivery" {
			// Every try counts, right or wrong, so a locked code can't be found by carrying on guessing.
			if !a.rl.allow("order-otp:"+o.ref(), orderOTPTries, orderOTPPerMin) {
				return errf(http.StatusTooManyRequests, "otp_locked", "Too many wrong codes. Wait 5 minutes, then ask the customer to read their code again.")
			}
			if strings.TrimSpace(in.OTP) != o.OTP {
				return conflict("otp_wrong", "Ask the customer for their 4-digit delivery code.")
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE orders SET status = 'delivered', delivered_at = now(), closed_at = now(), updated_at = now() WHERE id = $1`, o.ID)
		note.Title, note.Body = "🎉 Order delivered", "Thanks for shopping with "+o.ShopName+"!"
	case "reject":
		reason := clean(in.Reason, 200)
		if len([]rune(reason)) < 3 {
			return badRequest("Tell the customer why (for example: item out of stock).")
		}
		_, err = tx.ExecContext(ctx, `UPDATE orders SET status = 'rejected', cancelled_by = 'seller', cancel_reason = $2, closed_at = now(), updated_at = now() WHERE id = $1`, o.ID, reason)
		if err == nil {
			err = restoreStock(ctx, tx, o.ID)
		}
		note.Title, note.Body = "😔 "+o.ShopName+" couldn't take your order", reason
	case "paid":
		_, err = tx.ExecContext(ctx, `UPDATE orders SET payment_state = 'paid', paid_at = now(), updated_at = now() WHERE id = $1`, o.ID)
		note.Title, note.Body = "💰 Payment received", o.ShopName+" marked "+o.ref()+" as paid."
	}
	if err != nil {
		return err
	}
	if err := a.enqueuePushTx(ctx, tx, []int64{o.CustomerID}, note); err != nil {
		return err
	}
	o, err = a.loadOrder(ctx, tx, o.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.orderChanged(ctx, o)
	return ok(w, o.sellerJSON())
}
