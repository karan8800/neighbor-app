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

// Store orders (docs/designs/store-orders.md). A customer whose point an active NeighborDoor store serves buys
// catalogue products from "the store": the server splits the order into one bag per shop of the store, the shops
// pack their bags, a captain collects them (captain_jobs.go) and the customer pays NeighborDoor. The customer
// never sees which shops; a shop sees only its own bag.
//
//   order: placed ──► packing ──► ready ──► picked ──► delivered        (or cancelled)
//   bag:   placed ──► packed ──► picked                                 (or rejected / cancelled)

const (
	storeMaxLines   = 30
	storeMaxQty     = 50
	captainSharePct = 100 // the captain's part of the delivery fee while NeighborDoor takes no delivery cut
	storePageMax    = 60
)

// ---------- which store serves a point ----------

type storeRef struct {
	ID               int64
	Number           int64
	Name, Area       string
	Lat, Lng         float64
	ServeM, Distance float64
}

func (s *storeRef) code() string { return fmt.Sprintf("SP%d", s.Number) }

func (s *storeRef) customerJSON() map[string]any {
	return map[string]any{"code": s.code(), "name": s.Name, "area": s.Area, "serveKm": s.ServeM / 1000}
}

// storeFor: the nearest active store whose delivery range covers the point (nil when none does).
func (a *App) storeFor(ctx context.Context, q queryer, lat, lng float64) (*storeRef, error) {
	s := &storeRef{}
	err := q.QueryRowContext(ctx, `SELECT id, number, name, area, ST_Y(loc::geometry), ST_X(loc::geometry), serve_m,
			ST_Distance(loc, ST_SetSRID(ST_MakePoint($2, $1), 4326)::geography)
		FROM stores WHERE status = 'active' AND ST_DWithin(loc, ST_SetSRID(ST_MakePoint($2, $1), 4326)::geography, serve_m)
		ORDER BY 8, id LIMIT 1`, lat, lng).Scan(&s.ID, &s.Number, &s.Name, &s.Area, &s.Lat, &s.Lng, &s.ServeM, &s.Distance)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

// the copies a customer of store $1 can buy right now: the shop is in the store, live and open, its owner isn't
// paused, and the copy is active and in stock
const storeLiveCopies = `live AS (
	SELECT p.id, p.catalog_id, p.shop_id, p.stock
	FROM products p JOIN shops s ON s.id = p.shop_id JOIN users o ON o.id = s.owner_id
	WHERE s.store_id = $1 AND s.status = 'active' AND s.is_open AND NOT o.paused
	  AND p.catalog_id IS NOT NULL AND p.status = 'active' AND p.in_stock AND (p.stock IS NULL OR p.stock > 0))`

// ---------- the store home: GET /v1/store?q&cat&offset ----------

type storeItem struct {
	PublicID, Name, Brand, Unit, Category, Photo, Details string
	Price                                                 int
	MRP                                                   sql.NullInt64
	MaxQty                                                int
}

func (it *storeItem) json() map[string]any {
	m := map[string]any{"id": it.PublicID, "name": it.Name, "brand": it.Brand, "unit": it.Unit, "category": it.Category,
		"photo": it.Photo, "details": it.Details, "price": it.Price, "mrp": nil, "maxQty": it.MaxQty}
	if it.MRP.Valid {
		m["mrp"] = it.MRP.Int64
	}
	return m
}

func (a *App) storeHome(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if !a.rl.allow(fmt.Sprintf("store:%d", currentUser(r).ID), 60, 120) {
		return errRate
	}
	lat, lng, _, okc := bazaarCenter(r)
	if !okc {
		return conflict("no_location", "Set your area to see what we deliver to you.")
	}
	st, err := a.storeFor(ctx, a.db, lat, lng)
	if err != nil {
		return err
	}
	if st == nil {
		return ok(w, map[string]any{"store": nil, "items": []any{}, "categories": []any{}, "total": 0})
	}
	qv := r.URL.Query()
	q := strings.ToLower(clean(qv.Get("q"), 80))
	key := searchKey(q, "", "")
	cat := qv.Get("cat")
	if !shopCategories[cat] {
		cat = ""
	}
	offset, _ := strconv.Atoi(qv.Get("offset"))
	if offset < 0 || offset > 10000 {
		offset = 0
	}
	limit, _ := strconv.Atoi(qv.Get("limit"))
	if limit < 1 || limit > storePageMax {
		limit = 40
	}
	where := `c.status = 'active' AND ($2 = '' OR lower(c.name) LIKE '%' || $2 || '%' OR lower(c.brand) LIKE '%' || $2 || '%'
			OR ($3 <> '' AND ((SELECT bool_and((' ' || c.search_key) LIKE '% ' || w || '%') FROM unnest(string_to_array($3, ' ')) w)
				OR $3 <% c.search_key)))
		AND ($4 = '' OR c.category = $4)`
	args := []any{st.ID, likeEscaper.Replace(q), likeEscaper.Replace(key), cat}
	var total int
	if err := a.db.QueryRowContext(ctx, `WITH `+storeLiveCopies+`, avail AS (SELECT DISTINCT catalog_id FROM live)
		SELECT count(*) FROM catalog_items c JOIN avail ON avail.catalog_id = c.id WHERE `+where, args...).Scan(&total); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(ctx, `WITH `+storeLiveCopies+`,
		avail AS (SELECT catalog_id, CASE WHEN bool_or(stock IS NULL) THEN $7 ELSE LEAST(max(stock), $7) END AS max_qty FROM live GROUP BY catalog_id)
		SELECT c.public_id, c.name, c.brand, c.unit, c.category, COALESCE(c.photos[1], ''), c.details, c.price, c.mrp, avail.max_qty
		FROM catalog_items c JOIN avail ON avail.catalog_id = c.id WHERE `+where+`
		ORDER BY CASE WHEN $2 <> '' AND lower(c.name) LIKE $2 || '%' THEN 0 ELSE 1 END, c.category, c.name, c.id LIMIT $5 OFFSET $6`,
		append(args, limit, offset, storeMaxQty)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var it storeItem
		if err := rows.Scan(&it.PublicID, &it.Name, &it.Brand, &it.Unit, &it.Category, &it.Photo, &it.Details, &it.Price, &it.MRP, &it.MaxQty); err != nil {
			return err
		}
		items = append(items, it.json())
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cats := []map[string]any{}
	crows, err := a.db.QueryContext(ctx, `WITH `+storeLiveCopies+`
		SELECT c.category, count(DISTINCT c.id) FROM catalog_items c JOIN live ON live.catalog_id = c.id
		WHERE c.status = 'active' GROUP BY c.category ORDER BY 2 DESC, 1`, st.ID)
	if err != nil {
		return err
	}
	defer crows.Close()
	for crows.Next() {
		var c string
		var n int
		if err := crows.Scan(&c, &n); err != nil {
			return err
		}
		cats = append(cats, map[string]any{"id": c, "count": n})
	}
	if err := crows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"store": st.customerJSON(), "items": items, "categories": cats, "total": total,
		"offset": offset, "limit": limit, "deliveryFee": a.deliveryFee("delivery")})
}

// ---------- the cart: quote and place ----------

type storeCartIn struct {
	Items []struct {
		Item string `json:"item"`
		Qty  int    `json:"qty"`
	} `json:"items"`
	Payment        string  `json:"payment"` // cash (to the rider) | upi (to NeighborDoor)
	Address        string  `json:"address"`
	Landmark       string  `json:"landmark"`
	Lat            float64 `json:"lat"`
	Lng            float64 `json:"lng"`
	Note           string  `json:"note"`
	ExpectSubtotal int     `json:"expectSubtotal"`
}

type storeLine struct {
	CatalogID         int64
	Pub, Name, Unit   string
	Photo             string
	Price, ShopPrice  int
	Qty               int
	Status            string // the catalogue item's status
	Problem           string // "", removed, out_of_stock, only_n_left
	MaxQty            int
	ShopID, ProductID int64 // where it is packed (placing only)
}

func (l *storeLine) json() map[string]any {
	m := map[string]any{"item": l.Pub, "name": l.Name, "unit": l.Unit, "photo": l.Photo, "price": l.Price, "qty": l.Qty,
		"lineTotal": l.Price * l.Qty, "available": l.Problem == ""}
	if l.Problem != "" {
		m["problem"] = l.Problem
	}
	return m
}

func (in *storeCartIn) check() error {
	if len(in.Items) == 0 {
		return badRequest("Your cart is empty.")
	}
	if len(in.Items) > storeMaxLines {
		return badRequest(fmt.Sprintf("Up to %d different products per order.", storeMaxLines))
	}
	seen := map[string]bool{}
	for _, it := range in.Items {
		if !catalogIDRe.MatchString(it.Item) || seen[it.Item] {
			return badRequest("Something in your cart isn't right. Please refresh it.")
		}
		if it.Qty < 1 || it.Qty > storeMaxQty {
			return badRequest(fmt.Sprintf("Order 1 to %d of each product.", storeMaxQty))
		}
		seen[it.Item] = true
	}
	return nil
}

// storeQuote prices the cart for store st. With tx it locks the catalogue items (FOR SHARE) and the live copies
// (FOR UPDATE, in id order) and gives every line a shop; without, it only reports what can be bought.
func (a *App) storeQuote(ctx context.Context, q queryer, tx bool, st *storeRef, in storeCartIn) ([]*storeLine, int, int, error) {
	pubs := make([]string, len(in.Items))
	qty := map[string]int{}
	for i, it := range in.Items {
		pubs[i], qty[it.Item] = it.Item, it.Qty
	}
	lock := ""
	if tx {
		lock = " ORDER BY c.id FOR SHARE"
	}
	rows, err := q.QueryContext(ctx, `SELECT c.id, c.public_id, c.name, c.unit, COALESCE(c.photos[1], ''), c.price, c.shop_price, c.status
		FROM catalog_items c WHERE c.public_id = ANY($1)`+lock, pq.Array(pubs))
	if err != nil {
		return nil, 0, 0, err
	}
	byPub := map[string]*storeLine{}
	var ids []int64
	for rows.Next() {
		l := &storeLine{}
		if err := rows.Scan(&l.CatalogID, &l.Pub, &l.Name, &l.Unit, &l.Photo, &l.Price, &l.ShopPrice, &l.Status); err != nil {
			rows.Close()
			return nil, 0, 0, err
		}
		l.Qty = qty[l.Pub]
		byPub[l.Pub] = l
		ids = append(ids, l.CatalogID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}
	// the live copies in the store's shops (locked when placing)
	type copyRow struct {
		id, catalogID, shopID int64
		stock                 sql.NullInt64
		dist                  float64
	}
	lockCopies := ""
	if tx {
		lockCopies = " FOR UPDATE OF p"
	}
	crows, err := q.QueryContext(ctx, `SELECT p.id, p.catalog_id, p.shop_id, p.stock, ST_Distance(s.loc, ST_SetSRID(ST_MakePoint($3, $2), 4326)::geography)
		FROM products p JOIN shops s ON s.id = p.shop_id JOIN users o ON o.id = s.owner_id
		WHERE s.store_id = $1 AND s.status = 'active' AND s.is_open AND NOT o.paused AND p.catalog_id = ANY($4)
		  AND p.status = 'active' AND p.in_stock AND (p.stock IS NULL OR p.stock > 0)
		ORDER BY p.id`+lockCopies, st.ID, st.Lat, st.Lng, pq.Array(ids))
	if err != nil {
		return nil, 0, 0, err
	}
	copies := map[int64][]copyRow{} // by catalogue item
	shopDist := map[int64]float64{}
	for crows.Next() {
		var c copyRow
		if err := crows.Scan(&c.id, &c.catalogID, &c.shopID, &c.stock, &c.dist); err != nil {
			crows.Close()
			return nil, 0, 0, err
		}
		copies[c.catalogID] = append(copies[c.catalogID], c)
		shopDist[c.shopID] = c.dist
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return nil, 0, 0, err
	}
	lines := make([]*storeLine, 0, len(in.Items))
	can := map[int64]map[int64]int64{} // shop -> catalogue item -> product copy that can supply the full qty
	for _, it := range in.Items {
		l := byPub[it.Item]
		if l == nil {
			lines = append(lines, &storeLine{Pub: it.Item, Name: "No longer available", Qty: it.Qty, Problem: "removed"})
			continue
		}
		lines = append(lines, l)
		if l.Status != "active" {
			l.Problem = "removed"
			continue
		}
		best := 0
		for _, c := range copies[l.CatalogID] {
			n := storeMaxQty
			if c.stock.Valid && int(c.stock.Int64) < n {
				n = int(c.stock.Int64)
			}
			if n > best {
				best = n
			}
			if n >= l.Qty {
				if can[c.shopID] == nil {
					can[c.shopID] = map[int64]int64{}
				}
				can[c.shopID][l.CatalogID] = c.id
			}
		}
		l.MaxQty = best
		switch {
		case best == 0:
			l.Problem = "out_of_stock"
		case best < l.Qty:
			l.Problem = fmt.Sprintf("only_%d_left", best)
		}
	}
	subtotal, share := 0, 0
	for _, l := range lines {
		if l.Problem == "" {
			subtotal += l.Price * l.Qty
			share += l.ShopPrice * l.Qty
		}
	}
	if tx {
		assignShops(lines, can, shopDist)
	}
	return lines, subtotal, share, nil
}

// assignShops gives each buyable line a shop: the shop that can pack the most remaining lines first, then the one
// nearest the store's centre, so an order touches as few shops as possible.
func assignShops(lines []*storeLine, can map[int64]map[int64]int64, dist map[int64]float64) {
	left := map[int64]*storeLine{}
	for _, l := range lines {
		if l.Problem == "" {
			left[l.CatalogID] = l
		}
	}
	for len(left) > 0 {
		var best int64
		bestN := 0
		for shop, items := range can {
			n := 0
			for cid := range items {
				if left[cid] != nil {
					n++
				}
			}
			if n > bestN || (n == bestN && n > 0 && (dist[shop] < dist[best] || (dist[shop] == dist[best] && shop < best))) {
				best, bestN = shop, n
			}
		}
		if bestN == 0 {
			return // the rest has no shop (quote said so already)
		}
		for cid, pid := range can[best] {
			if l := left[cid]; l != nil {
				l.ShopID, l.ProductID = best, pid
				delete(left, cid)
			}
		}
		delete(can, best)
	}
}

func (a *App) storeQuoteHandler(w http.ResponseWriter, r *http.Request) error {
	var in storeCartIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !a.rl.allow(fmt.Sprintf("store-quote:%d", currentUser(r).ID), 30, 60) {
		return errRate
	}
	if err := in.check(); err != nil {
		return err
	}
	ctx := r.Context()
	lat, lng := in.Lat, in.Lng
	if !okLatLng(lat, lng) {
		var okc bool
		if lat, lng, _, okc = bazaarCenter(r); !okc {
			return conflict("no_location", "Set your area to see what we deliver to you.")
		}
	}
	st, err := a.storeFor(ctx, a.db, lat, lng)
	if err != nil {
		return err
	}
	if st == nil {
		return conflict("too_far", "NeighborDoor doesn't deliver to this spot yet.")
	}
	lines, subtotal, _, err := a.storeQuote(ctx, a.db, false, st, in)
	if err != nil {
		return err
	}
	all := true
	out := make([]map[string]any, 0, len(lines))
	for _, l := range lines {
		all = all && l.Problem == ""
		out = append(out, l.json())
	}
	fee := a.deliveryFee("delivery")
	return ok(w, map[string]any{"store": st.customerJSON(), "items": out, "subtotal": subtotal, "deliveryFee": fee,
		"total": subtotal + fee, "ok": all && subtotal > 0})
}

func (a *App) placeStoreOrder(w http.ResponseWriter, r *http.Request) error {
	var in storeCartIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if me.Paused {
		return errPaused
	}
	if err := in.check(); err != nil {
		return err
	}
	if !orderPayments[in.Payment] {
		return badRequest("Choose how you'll pay: cash or UPI.")
	}
	address, landmark, note := clean(in.Address, 200), clean(in.Landmark, 80), clean(in.Note, 200)
	if len([]rune(address)) < 5 {
		return badRequest("Add your delivery address.")
	}
	if !okLatLng(in.Lat, in.Lng) {
		return badRequest("Set your delivery location on the map.")
	}
	if !a.rl.allow(fmt.Sprintf("order:%d", me.ID), 10, 10) {
		return errRate
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := a.storeFor(ctx, tx, in.Lat, in.Lng)
	if err != nil {
		return err
	}
	if st == nil {
		return conflict("too_far", "NeighborDoor doesn't deliver to this spot yet.")
	}
	lines, subtotal, share, err := a.storeQuote(ctx, tx, true, st, in)
	if err != nil {
		return err
	}
	for _, l := range lines {
		if l.Problem != "" || l.ShopID == 0 {
			return conflict("cart_changed", "Some items in your cart aren't available any more. Please check your cart.")
		}
	}
	if in.ExpectSubtotal > 0 && in.ExpectSubtotal != subtotal {
		return conflict("cart_changed", "Prices changed since you opened your cart. Check the new total and place the order again.")
	}
	fee := a.deliveryFee("delivery")
	var id, number int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO store_orders (store_id, customer_id, subtotal, delivery_fee, total, shops_share, margin, rider_fee,
			payment_method, address, landmark, drop_loc, note, delivery_otp)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, ST_SetSRID(ST_MakePoint($13, $12), 4326)::geography, $14, $15) RETURNING id, number`,
		st.ID, me.ID, subtotal, fee, subtotal+fee, share, subtotal-share, fee*captainSharePct/100, in.Payment, address, landmark,
		in.Lat, in.Lng, note, randomDigits(4)).Scan(&id, &number); err != nil {
		return err
	}
	bags := map[int64]int64{}
	var owners []int64
	for _, l := range lines {
		if bags[l.ShopID] == 0 {
			var bag, owner int64
			if err := tx.QueryRowContext(ctx, `INSERT INTO store_bags (order_id, shop_id, pickup_code) VALUES ($1, $2, $3)
				RETURNING id, (SELECT owner_id FROM shops WHERE id = $2)`, id, l.ShopID, randomDigits(4)).Scan(&bag, &owner); err != nil {
				return err
			}
			bags[l.ShopID] = bag
			owners = append(owners, owner)
		}
		if err := addBagLine(ctx, tx, id, bags[l.ShopID], l); err != nil {
			return err
		}
	}
	if err := refreshBagShares(ctx, tx, id); err != nil {
		return err
	}
	ref := fmt.Sprintf("ND-%d", number)
	if err := a.enqueuePushTx(ctx, tx, owners, pushNote{Kind: "deal", Tag: "bag-" + ref,
		Title: "🛍️ New NeighborDoor order to pack", Body: "Open your shop to see the bag for " + ref + ".",
		Data: map[string]string{"type": "bag", "order": ref, "side": "shop"}}); err != nil {
		return err
	}
	o, err := a.loadStoreOrder(ctx, tx, id, false)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.storeOrderChanged(ctx, o)
	return ok(w, a.storeOrderCustomerJSON(ctx, o))
}

// addBagLine records a line in a bag and reserves the copy's tracked stock (the copy row is locked).
func addBagLine(ctx context.Context, tx *sql.Tx, orderID, bagID int64, l *storeLine) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO store_order_items (order_id, bag_id, catalog_id, product_id, name, unit, photo, price, shop_price, qty)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, orderID, bagID, l.CatalogID, l.ProductID, l.Name, l.Unit, l.Photo, l.Price, l.ShopPrice, l.Qty); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE products SET stock = stock - $2, updated_at = now() WHERE id = $1 AND stock IS NOT NULL`, l.ProductID, l.Qty)
	return err
}

// refreshBagShares writes each live bag's share and the order's money from its live lines.
func refreshBagShares(ctx context.Context, tx *sql.Tx, orderID int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE store_bags b SET share = COALESCE((SELECT sum(i.shop_price * i.qty) FROM store_order_items i WHERE i.bag_id = b.id), 0),
		updated_at = now() WHERE b.order_id = $1 AND b.status IN ('placed', 'packed', 'picked')`, orderID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE store_orders o SET subtotal = m.sub, shops_share = m.share, margin = m.sub - m.share,
			total = m.sub + o.delivery_fee, updated_at = now()
		FROM (SELECT COALESCE(sum(i.price * i.qty), 0) AS sub, COALESCE(sum(i.shop_price * i.qty), 0) AS share
			FROM store_order_items i JOIN store_bags b ON b.id = i.bag_id
			WHERE i.order_id = $1 AND b.status IN ('placed', 'packed', 'picked')) m
		WHERE o.id = $1`, orderID)
	return err
}

// ---------- loading and showing an order ----------

type storeOrderLine struct {
	CatalogPub, Name, Unit, Photo string
	Price, ShopPrice, Qty         int
	BagStatus                     string
	ShopID                        int64
}

type storeOrderRow struct {
	ID, Number, StoreID, CustomerID        int64
	StoreNumber                            int64
	StoreName, StoreArea                   string
	Status, PayMethod, PayState            string
	Subtotal, DeliveryFee, Total           int
	ShopsShare, Margin, RiderFee           int
	Address, Landmark, Note, OTP           string
	DropLat, DropLng, StoreLat, StoreLng   float64
	RiderID                                sql.NullInt64
	RiderNumber                            sql.NullInt64
	RiderName                              sql.NullString
	CancelReason, CancelledBy              string
	PaidAt, ReadyAt, PickedAt, DeliveredAt sql.NullTime
	ClosedAt                               sql.NullTime
	CreatedAt                              time.Time
	CustomerName                           string
	Lines                                  []storeOrderLine
}

func (o *storeOrderRow) ref() string { return fmt.Sprintf("ND-%d", o.Number) }
func (o *storeOrderRow) open() bool  { return !o.ClosedAt.Valid }

const storeOrderCols = `o.id, o.number, o.store_id, o.customer_id, st.number, st.name, st.area, o.status, o.payment_method, o.payment_state,
	o.subtotal, o.delivery_fee, o.total, o.shops_share, o.margin, o.rider_fee, o.address, o.landmark, o.note, o.delivery_otp,
	ST_Y(o.drop_loc::geometry), ST_X(o.drop_loc::geometry), ST_Y(st.loc::geometry), ST_X(st.loc::geometry),
	o.rider_id, cp.number, ru.name, o.cancel_reason, o.cancelled_by, o.paid_at, o.ready_at, o.picked_at, o.delivered_at, o.closed_at,
	o.created_at, cu.name
	FROM store_orders o JOIN stores st ON st.id = o.store_id JOIN users cu ON cu.id = o.customer_id
	LEFT JOIN captains cp ON cp.user_id = o.rider_id LEFT JOIN users ru ON ru.id = o.rider_id`

func scanStoreOrder(sc rowScanner) (*storeOrderRow, error) {
	o := &storeOrderRow{}
	err := sc.Scan(&o.ID, &o.Number, &o.StoreID, &o.CustomerID, &o.StoreNumber, &o.StoreName, &o.StoreArea, &o.Status, &o.PayMethod, &o.PayState,
		&o.Subtotal, &o.DeliveryFee, &o.Total, &o.ShopsShare, &o.Margin, &o.RiderFee, &o.Address, &o.Landmark, &o.Note, &o.OTP,
		&o.DropLat, &o.DropLng, &o.StoreLat, &o.StoreLng, &o.RiderID, &o.RiderNumber, &o.RiderName, &o.CancelReason, &o.CancelledBy,
		&o.PaidAt, &o.ReadyAt, &o.PickedAt, &o.DeliveredAt, &o.ClosedAt, &o.CreatedAt, &o.CustomerName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return o, err
}

func (a *App) loadStoreOrder(ctx context.Context, q queryer, id int64, lock bool) (*storeOrderRow, error) {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE OF o"
	}
	o, err := scanStoreOrder(q.QueryRowContext(ctx, `SELECT `+storeOrderCols+` WHERE o.id = $1`+suffix, id))
	if err != nil {
		return nil, err
	}
	return o, a.loadStoreLines(ctx, q, o)
}

// storeOrderByRef finds an order by its ref ("ND-100234"); 404 for anything else.
func (a *App) storeOrderByRef(ctx context.Context, q queryer, ref string, lock bool) (*storeOrderRow, error) {
	n, okn := orderRefNumber(ref)
	if !okn {
		return nil, errNotFound
	}
	var id int64
	if err := q.QueryRowContext(ctx, `SELECT id FROM store_orders WHERE number = $1`, n).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errNotFound
		}
		return nil, err
	}
	return a.loadStoreOrder(ctx, q, id, lock)
}

func (a *App) loadStoreLines(ctx context.Context, q queryer, o *storeOrderRow) error {
	rows, err := q.QueryContext(ctx, `SELECT c.public_id, i.name, i.unit, i.photo, i.price, i.shop_price, i.qty, b.status, b.shop_id
		FROM store_order_items i JOIN store_bags b ON b.id = i.bag_id JOIN catalog_items c ON c.id = i.catalog_id
		WHERE i.order_id = $1 ORDER BY i.id`, o.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	o.Lines = nil
	for rows.Next() {
		var l storeOrderLine
		if err := rows.Scan(&l.CatalogPub, &l.Name, &l.Unit, &l.Photo, &l.Price, &l.ShopPrice, &l.Qty, &l.BagStatus, &l.ShopID); err != nil {
			return err
		}
		o.Lines = append(o.Lines, l)
	}
	return rows.Err()
}

// customerLines: one line per product. A line moved to another shop shows once; a line no shop could supply shows
// as unavailable (and isn't charged).
func (o *storeOrderRow) customerLines() []map[string]any {
	type pick struct {
		l    storeOrderLine
		live bool
	}
	order := []string{}
	best := map[string]*pick{}
	for _, l := range o.Lines {
		live := l.BagStatus != "rejected"
		p := best[l.CatalogPub]
		if p == nil {
			order = append(order, l.CatalogPub)
			best[l.CatalogPub] = &pick{l, live}
		} else if live {
			p.l, p.live = l, true
		}
	}
	out := make([]map[string]any, 0, len(order))
	for _, id := range order {
		p := best[id]
		m := map[string]any{"item": id, "name": p.l.Name, "unit": p.l.Unit, "photo": p.l.Photo, "price": p.l.Price, "qty": p.l.Qty,
			"lineTotal": p.l.Price * p.l.Qty}
		if !p.live {
			m["unavailable"], m["lineTotal"] = true, 0
		}
		out = append(out, m)
	}
	return out
}

func (o *storeOrderRow) packedAny() bool {
	for _, l := range o.Lines {
		if l.BagStatus == "packed" || l.BagStatus == "picked" {
			return true
		}
	}
	return false
}

func (o *storeOrderRow) customerCanCancel() bool { return o.Status == "placed" && !o.packedAny() }

func (o *storeOrderRow) riderJSON() any {
	if !o.RiderID.Valid || !o.RiderNumber.Valid {
		return nil
	}
	return map[string]any{"number": fmt.Sprintf("CPT-%d", o.RiderNumber.Int64), "name": firstName(o.RiderName.String)}
}

func (a *App) storeOrderCustomerJSON(ctx context.Context, o *storeOrderRow) map[string]any {
	m := map[string]any{
		"id": o.ref(), "kind": "store", "status": o.Status, "open": o.open(),
		"store": map[string]any{"code": fmt.Sprintf("SP%d", o.StoreNumber), "name": o.StoreName},
		"items": o.customerLines(), "subtotal": o.Subtotal, "deliveryFee": o.DeliveryFee, "total": o.Total,
		"payment": map[string]any{"method": o.PayMethod, "state": o.PayState, "paidAt": nullMs(o.PaidAt)},
		"address": o.Address, "landmark": o.Landmark, "note": o.Note, "rider": o.riderJSON(),
		"canCancel": o.customerCanCancel(), "cancelReason": o.CancelReason, "cancelledBy": o.CancelledBy,
		"createdAt": o.CreatedAt.UnixMilli(), "readyAt": nullMs(o.ReadyAt), "pickedAt": nullMs(o.PickedAt),
		"deliveredAt": nullMs(o.DeliveredAt), "closedAt": nullMs(o.ClosedAt),
	}
	if o.open() {
		m["otp"] = o.OTP
	}
	if o.PayMethod == "upi" && o.PayState == "unpaid" && o.open() {
		var upi string
		if err := a.db.QueryRowContext(ctx, `SELECT admin_upi FROM app_config WHERE id = 1`).Scan(&upi); err == nil && upi != "" {
			m["payTo"] = upi // NeighborDoor's UPI id, never a shop's
		}
	}
	return m
}

// storeOrderChanged tells the customer, the shops with a bag and the rider that something changed.
func (a *App) storeOrderChanged(ctx context.Context, o *storeOrderRow) {
	users := []int64{o.CustomerID}
	if o.RiderID.Valid {
		users = append(users, o.RiderID.Int64)
	}
	rows, err := a.db.QueryContext(ctx, `SELECT DISTINCT s.owner_id FROM store_bags b JOIN shops s ON s.id = b.shop_id WHERE b.order_id = $1`, o.ID)
	if err == nil {
		for rows.Next() {
			var u int64
			if rows.Scan(&u) == nil {
				users = append(users, u)
			}
		}
		rows.Close()
	}
	a.publish(ctx, event{Type: "order", Post: o.ref(), Users: users})
}

// ---------- customer: my store orders, one order, cancel ----------

func (a *App) myStoreOrders(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	rows, err := a.db.QueryContext(ctx, `SELECT id FROM store_orders WHERE customer_id = $1 ORDER BY id DESC LIMIT 50`, me.ID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	items := []map[string]any{}
	for _, id := range ids {
		o, err := a.loadStoreOrder(ctx, a.db, id, false)
		if err != nil {
			return err
		}
		items = append(items, a.storeOrderCustomerJSON(ctx, o))
	}
	return ok(w, map[string]any{"items": items})
}

func (a *App) myStoreOrder(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	o, err := a.storeOrderByRef(ctx, a.db, chi.URLParam(r, "ref"), false)
	if err != nil {
		return err
	}
	if o.CustomerID != me.ID {
		return errNotFound
	}
	return ok(w, a.storeOrderCustomerJSON(ctx, o))
}

func (a *App) cancelStoreOrder(w http.ResponseWriter, r *http.Request) error {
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
	o, err := a.storeOrderByRef(ctx, tx, chi.URLParam(r, "ref"), true)
	if err != nil {
		return err
	}
	if o.CustomerID != me.ID {
		return errNotFound
	}
	if !o.customerCanCancel() {
		return conflict("too_late", "The shops have started packing, so this order can't be cancelled now. Message Support in Chats if something is wrong.")
	}
	if err := a.closeStoreOrder(ctx, tx, o, "customer", clean(in.Reason, 200)); err != nil {
		return err
	}
	if o, err = a.loadStoreOrder(ctx, tx, o.ID, false); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.storeOrderChanged(ctx, o)
	return ok(w, a.storeOrderCustomerJSON(ctx, o))
}

// closeStoreOrder cancels an order whose row is locked: live bags close and give their stock back, the job ends,
// the shops (and the rider) are told.
func (a *App) closeStoreOrder(ctx context.Context, tx *sql.Tx, o *storeOrderRow, by, reason string) error {
	if err := restoreBagStock(ctx, tx, o.ID, 0); err != nil {
		return err
	}
	var owners []int64
	rows, err := tx.QueryContext(ctx, `UPDATE store_bags b SET status = 'cancelled', closed_at = now(), updated_at = now()
		FROM shops s WHERE s.id = b.shop_id AND b.order_id = $1 AND b.status IN ('placed', 'packed') RETURNING s.owner_id`, o.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var u int64
		if err := rows.Scan(&u); err != nil {
			rows.Close()
			return err
		}
		owners = append(owners, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_jobs SET status = 'cancelled', closed_at = now(), updated_at = now()
		WHERE order_id = $1 AND status IN ('offered', 'assigned')`, o.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE store_orders SET status = 'cancelled', cancelled_by = $2, cancel_reason = $3, closed_at = now(), updated_at = now()
		WHERE id = $1`, o.ID, by, reason); err != nil {
		return err
	}
	notify := owners
	if o.RiderID.Valid {
		notify = append(notify, o.RiderID.Int64)
	}
	if len(notify) > 0 {
		if err := a.enqueuePushTx(ctx, tx, notify, pushNote{Kind: "deal", Tag: "bag-" + o.ref(), Title: "Order " + o.ref() + " was cancelled",
			Body: "No need to pack or deliver it.", Data: map[string]string{"type": "bag", "order": o.ref()}}); err != nil {
			return err
		}
	}
	if by != "customer" {
		if err := a.enqueuePushTx(ctx, tx, []int64{o.CustomerID}, pushNote{Kind: "deal", Tag: "order-" + o.ref(), Title: "Order " + o.ref() + " was cancelled",
			Body: firstOf(reason, "We're sorry. You won't be charged."), Data: map[string]string{"type": "order", "order": o.ref()}}); err != nil {
			return err
		}
	}
	return nil
}

// restoreBagStock gives back the stock of an order's live bags (bag 0) or of one bag. The copies are locked in id
// order first, the order placing uses, so a cancel and a place never deadlock; stock never passes the 100000 cap.
func restoreBagStock(ctx context.Context, tx *sql.Tx, orderID, bagID int64) error {
	const lines = `SELECT i.product_id, sum(i.qty) AS qty FROM store_order_items i JOIN store_bags b ON b.id = i.bag_id
		WHERE i.order_id = $1 AND ($2 = 0 OR b.id = $2) AND b.status IN ('placed', 'packed') GROUP BY 1`
	if _, err := tx.ExecContext(ctx, `SELECT p.id FROM products p WHERE p.id IN (SELECT l.product_id FROM (`+lines+`) l) ORDER BY p.id FOR UPDATE`,
		orderID, bagID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE products p SET stock = LEAST(p.stock + l.qty, 100000), updated_at = now()
		FROM (`+lines+`) l WHERE p.id = l.product_id AND p.stock IS NOT NULL`, orderID, bagID)
	return err
}
