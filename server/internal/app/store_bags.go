package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// The shop side of store orders: a shop sees only its own bags (the order ref, the bag label, the lines to pack,
// what it earns and the pickup code it reads to the captain). Never the customer, the drop address or other shops.

type bagRow struct {
	ID, OrderID, ShopID, OrderNumber int64
	ShopCode, Status, PickupCode     string
	Share                            int
	RejectReason, OrderStatus        string
	PackedAt, PickedAt, ClosedAt     sql.NullTime
	CreatedAt                        time.Time
	RiderNumber                      sql.NullInt64
	Lines                            []storeOrderLine
}

func (b *bagRow) ref() string { return fmt.Sprintf("ND-%d", b.OrderNumber) }

const bagCols = `b.id, b.order_id, b.shop_id, o.number, s.shop_type || '-' || s.shop_no, b.status, b.pickup_code, b.share, b.reject_reason, o.status,
	b.packed_at, b.picked_at, b.closed_at, b.created_at, cp.number
	FROM store_bags b JOIN store_orders o ON o.id = b.order_id JOIN shops s ON s.id = b.shop_id LEFT JOIN captains cp ON cp.user_id = o.rider_id`

func scanBag(sc rowScanner) (*bagRow, error) {
	b := &bagRow{}
	err := sc.Scan(&b.ID, &b.OrderID, &b.ShopID, &b.OrderNumber, &b.ShopCode, &b.Status, &b.PickupCode, &b.Share, &b.RejectReason, &b.OrderStatus,
		&b.PackedAt, &b.PickedAt, &b.ClosedAt, &b.CreatedAt, &b.RiderNumber)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return b, err
}

func (a *App) loadBagLines(ctx context.Context, q queryer, b *bagRow) error {
	rows, err := q.QueryContext(ctx, `SELECT c.public_id, i.name, i.unit, i.photo, i.price, i.shop_price, i.qty FROM store_order_items i
		JOIN catalog_items c ON c.id = i.catalog_id WHERE i.bag_id = $1 ORDER BY i.id`, b.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	b.Lines = nil
	for rows.Next() {
		var l storeOrderLine
		if err := rows.Scan(&l.CatalogPub, &l.Name, &l.Unit, &l.Photo, &l.Price, &l.ShopPrice, &l.Qty); err != nil {
			return err
		}
		b.Lines = append(b.Lines, l)
	}
	return rows.Err()
}

// loadBagsLines fills the lines of many bags with one query (a shop's list shows up to 60 bags).
func (a *App) loadBagsLines(ctx context.Context, q queryer, bags []*bagRow) error {
	if len(bags) == 0 {
		return nil
	}
	ids, byID := make([]int64, 0, len(bags)), make(map[int64]*bagRow, len(bags))
	for _, b := range bags {
		b.Lines = nil
		ids = append(ids, b.ID)
		byID[b.ID] = b
	}
	rows, err := q.QueryContext(ctx, `SELECT i.bag_id, c.public_id, i.name, i.unit, i.photo, i.price, i.shop_price, i.qty FROM store_order_items i
		JOIN catalog_items c ON c.id = i.catalog_id WHERE i.bag_id = ANY($1) ORDER BY i.id`, pq.Array(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var bagID int64
		var l storeOrderLine
		if err := rows.Scan(&bagID, &l.CatalogPub, &l.Name, &l.Unit, &l.Photo, &l.Price, &l.ShopPrice, &l.Qty); err != nil {
			return err
		}
		if b := byID[bagID]; b != nil {
			b.Lines = append(b.Lines, l)
		}
	}
	return rows.Err()
}

func (b *bagRow) actions() []string {
	if b.Status == "placed" && b.OrderStatus != "cancelled" {
		return []string{"packed", "cant_supply"}
	}
	return []string{}
}

// sellerJSON: the bag as its shop sees it. The pickup code shows until the captain has it.
func (b *bagRow) sellerJSON() map[string]any {
	items := make([]map[string]any, 0, len(b.Lines))
	for _, l := range b.Lines {
		items = append(items, map[string]any{"name": l.Name, "unit": l.Unit, "photo": l.Photo, "qty": l.Qty, "share": l.ShopPrice * l.Qty})
	}
	m := map[string]any{"order": b.ref(), "code": b.ref() + " · " + b.ShopCode, "status": b.Status, "items": items, "share": b.Share,
		"rejectReason": b.RejectReason, "createdAt": b.CreatedAt.UnixMilli(), "packedAt": nullMs(b.PackedAt), "pickedAt": nullMs(b.PickedAt),
		"closedAt": nullMs(b.ClosedAt), "actions": b.actions(), "rider": nil}
	if b.Status == "placed" || b.Status == "packed" {
		m["pickupCode"] = b.PickupCode
	}
	if b.RiderNumber.Valid {
		m["rider"] = fmt.Sprintf("CPT-%d", b.RiderNumber.Int64)
	}
	return m
}

// shopBags: GET /v1/me/shop/bags — bags to pack (oldest first), then packed bags waiting for a captain, then history.
func (a *App) shopBags(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	s, err := a.myShop(ctx, a.db, me.ID)
	if err != nil {
		return err
	}
	if s == nil {
		return conflict("no_shop", "Open your shop first.")
	}
	// Bags to pack first (oldest first), then packed bags waiting for a captain, then history. A busy shop can have
	// more packed bags than the list shows; a new bag to pack must never fall off it.
	rows, err := a.db.QueryContext(ctx, `SELECT `+bagCols+` WHERE b.shop_id = $1
		ORDER BY CASE WHEN b.closed_at IS NOT NULL THEN 2 WHEN b.status = 'placed' THEN 0 WHEN b.status = 'packed' THEN 1 ELSE 2 END,
			CASE WHEN b.closed_at IS NULL AND b.status IN ('placed', 'packed') THEN b.id END ASC, b.id DESC LIMIT 60`, s.ID)
	if err != nil {
		return err
	}
	var bags []*bagRow
	for rows.Next() {
		b, err := scanBag(rows)
		if err != nil {
			rows.Close()
			return err
		}
		bags = append(bags, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := a.loadBagsLines(ctx, a.db, bags); err != nil {
		return err
	}
	items := []map[string]any{}
	for _, b := range bags {
		items = append(items, b.sellerJSON())
	}
	var open int
	if err := a.db.QueryRowContext(ctx, `SELECT count(*) FROM store_bags WHERE shop_id = $1 AND closed_at IS NULL AND status = 'placed'`, s.ID).Scan(&open); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items, "toPack": open})
}

// shopBagAction: POST /v1/me/shop/bags/{ref} {action: packed | cant_supply, reason}.
func (a *App) shopBagAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	reason := clean(in.Reason, 200)
	switch in.Action {
	case "packed":
	case "cant_supply":
		if len([]rune(reason)) < 3 {
			return badRequest("Say why you can't supply it, so NeighborDoor can fix it.")
		}
	default:
		return badRequest("Unknown action.")
	}
	if !a.rl.allow(fmt.Sprintf("bag:%d", me.ID), 30, 60) {
		return errRate
	}
	tx, err := a.begin(ctx, "seller")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := a.myShop(ctx, tx, me.ID)
	if err != nil {
		return err
	}
	if s == nil {
		return conflict("no_shop", "Open your shop first.")
	}
	// the order first (the lock every store-order change takes), then the bag
	n, okn := orderRefNumber(chi.URLParam(r, "ref"))
	if !okn {
		return errNotFound
	}
	var orderID int64
	if err := tx.QueryRowContext(ctx, `SELECT o.id FROM store_orders o JOIN store_bags b ON b.order_id = o.id AND b.shop_id = $2
		WHERE o.number = $1 FOR UPDATE OF o`, n, s.ID).Scan(&orderID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	b, err := scanBag(tx.QueryRowContext(ctx, `SELECT `+bagCols+` WHERE b.order_id = $1 AND b.shop_id = $2 FOR UPDATE OF b`, orderID, s.ID))
	if err != nil {
		return err
	}
	if b.Status != "placed" || b.OrderStatus == "cancelled" {
		return conflict("wrong_step", "This bag is already done.")
	}
	if in.Action == "packed" {
		if _, err := tx.ExecContext(ctx, `UPDATE store_bags SET status = 'packed', packed_at = now(), updated_at = now() WHERE id = $1`, b.ID); err != nil {
			return err
		}
	} else if err := a.rejectBag(ctx, tx, b, reason, true); err != nil {
		return err
	}
	o, err := a.loadStoreOrder(ctx, tx, orderID, false)
	if err != nil {
		return err
	}
	if o, err = a.advanceStoreOrder(ctx, tx, o); err != nil {
		return err
	}
	if b, err = scanBag(tx.QueryRowContext(ctx, `SELECT `+bagCols+` WHERE b.id = $1`, b.ID)); err != nil {
		return err
	}
	if err := a.loadBagLines(ctx, tx, b); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.storeOrderChanged(ctx, o)
	return ok(w, b.sellerJSON())
}

// rejectBag: the shop can't supply its bag. Its stock comes back (and, when the shop said so, those copies are
// switched out of stock); each line moves to another shop of the store that has it (its bag, or a new one), or is
// dropped.
func (a *App) rejectBag(ctx context.Context, tx *sql.Tx, b *bagRow, reason string, markOut bool) error {
	if err := a.loadBagLines(ctx, tx, b); err != nil {
		return err
	}
	var storeID int64
	var lat, lng float64
	if err := tx.QueryRowContext(ctx, `SELECT st.id, ST_Y(st.loc::geometry), ST_X(st.loc::geometry) FROM store_orders o JOIN stores st ON st.id = o.store_id
		WHERE o.id = $1`, b.OrderID).Scan(&storeID, &lat, &lng); err != nil {
		return err
	}
	// 1. choose where each line goes, without locks: another live copy in the store, at a shop that hasn't turned
	// this order down, with enough stock
	type move struct {
		l                      storeOrderLine
		pid, shopID, catalogID int64
	}
	var moves []move
	pids := []int64{}
	for _, l := range b.Lines {
		m := move{l: l}
		err := tx.QueryRowContext(ctx, `SELECT p.id, p.shop_id, p.catalog_id FROM products p JOIN shops s ON s.id = p.shop_id JOIN users u ON u.id = s.owner_id
			JOIN catalog_items c ON c.id = p.catalog_id
			WHERE c.public_id = $2 AND c.status = 'active' AND s.store_id = $1 AND s.id <> $7 AND s.status = 'active' AND s.is_open AND NOT u.paused
			  AND p.status = 'active' AND p.in_stock AND (p.stock IS NULL OR p.stock >= $3)
			  AND NOT EXISTS (SELECT 1 FROM store_bags x WHERE x.order_id = $4 AND x.shop_id = s.id AND x.status IN ('rejected', 'picked'))
			ORDER BY EXISTS (SELECT 1 FROM store_bags x WHERE x.order_id = $4 AND x.shop_id = s.id) DESC,
				ST_Distance(s.loc, ST_SetSRID(ST_MakePoint($6, $5), 4326)::geography), p.id
			LIMIT 1`, storeID, l.CatalogPub, l.Qty, b.OrderID, lat, lng, b.ShopID).Scan(&m.pid, &m.shopID, &m.catalogID)
		if errors.Is(err, sql.ErrNoRows) {
			continue // dropped: the customer isn't charged for it
		}
		if err != nil {
			return err
		}
		moves = append(moves, m)
		pids = append(pids, m.pid)
	}
	// 2. lock this bag's copies and the chosen ones together in id order (placing locks in the same order)
	if _, err := tx.ExecContext(ctx, `SELECT id FROM products WHERE id = ANY($1) OR id IN (SELECT product_id FROM store_order_items WHERE bag_id = $2)
		ORDER BY id FOR UPDATE`, pq.Array(pids), b.ID); err != nil {
		return err
	}
	if err := restoreBagStock(ctx, tx, b.OrderID, b.ID); err != nil {
		return err
	}
	if markOut {
		if _, err := tx.ExecContext(ctx, `UPDATE products SET in_stock = false, updated_at = now()
			WHERE id IN (SELECT product_id FROM store_order_items WHERE bag_id = $1)`, b.ID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE store_bags SET status = 'rejected', reject_reason = $2, closed_at = now(), updated_at = now() WHERE id = $1`,
		b.ID, reason); err != nil {
		return err
	}
	// 3. move each line whose copy still qualifies now that it is locked
	for _, m := range moves {
		var still bool
		if err := tx.QueryRowContext(ctx, `SELECT p.status = 'active' AND p.in_stock AND (p.stock IS NULL OR p.stock >= $2) FROM products p WHERE p.id = $1`,
			m.pid, m.l.Qty).Scan(&still); err != nil {
			return err
		}
		if !still {
			continue
		}
		var bagID, owner int64
		var fresh bool
		if err := tx.QueryRowContext(ctx, `WITH ins AS (INSERT INTO store_bags (order_id, shop_id, pickup_code) VALUES ($1, $2, $3)
				ON CONFLICT (order_id, shop_id) DO UPDATE SET status = 'placed', packed_at = NULL, updated_at = now() RETURNING id, (xmax = 0) AS fresh)
			SELECT ins.id, ins.fresh, s.owner_id FROM ins, shops s WHERE s.id = $2`, b.OrderID, m.shopID, randomDigits(4)).Scan(&bagID, &fresh, &owner); err != nil {
			return err
		}
		l := m.l
		line := &storeLine{CatalogID: m.catalogID, ProductID: m.pid, Name: l.Name, Unit: l.Unit, Photo: l.Photo, Price: l.Price, ShopPrice: l.ShopPrice, Qty: l.Qty}
		if err := addBagLine(ctx, tx, b.OrderID, bagID, line); err != nil {
			return err
		}
		title := "🛍️ New NeighborDoor order to pack"
		if !fresh {
			title = "🛍️ One more item to pack"
		}
		if err := a.enqueuePushTx(ctx, tx, []int64{owner}, pushNote{Kind: "deal", Tag: "bag-" + b.ref(), Title: title,
			Body: "Open your shop to see the bag for " + b.ref() + ".", Data: map[string]string{"type": "bag", "order": b.ref(), "side": "shop"}}); err != nil {
			return err
		}
	}
	return refreshBagShares(ctx, tx, b.OrderID)
}

// bagPackTimeout: a bag nobody packed this long after its last item arrived counts as "can't supply".
const bagPackTimeout = 20 * time.Minute

const bagStale = `b.status = 'placed' AND b.closed_at IS NULL
	AND GREATEST(b.created_at, (SELECT max(i.created_at) FROM store_order_items i WHERE i.bag_id = b.id)) < now() - $1::interval`

// expireStoreBags (sweep): the items of a bag nobody packed in time go to another shop of the store, or drop, so an
// order never waits for ever on one shop. The slow shop keeps its stock switches and gets a push.
func (a *App) expireStoreBags(ctx context.Context) error {
	interval := fmt.Sprintf("%d seconds", int(bagPackTimeout.Seconds()))
	rows, err := a.db.QueryContext(ctx, `SELECT b.id, b.order_id FROM store_bags b WHERE `+bagStale+` ORDER BY b.id LIMIT 50`, interval)
	if err != nil {
		return err
	}
	type stale struct{ bag, order int64 }
	var list []stale
	for rows.Next() {
		var x stale
		if err := rows.Scan(&x.bag, &x.order); err != nil {
			rows.Close()
			return err
		}
		list = append(list, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, x := range list {
		if err := a.expireStoreBag(ctx, x.bag, x.order, interval); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) expireStoreBag(ctx context.Context, bagID, orderID int64, interval string) error {
	tx, err := a.begin(ctx, "sweep")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := a.loadStoreOrder(ctx, tx, orderID, true) // the order first, like every store-order change
	if err != nil {
		return err
	}
	b, err := scanBag(tx.QueryRowContext(ctx, `SELECT `+bagCols+` WHERE b.id = $2 AND `+bagStale+` FOR UPDATE OF b`, interval, bagID))
	if errors.Is(err, errNotFound) || (err == nil && (!o.open() || b.OrderStatus == "cancelled")) {
		return nil // packed, re-filled or cancelled meanwhile
	}
	if err != nil {
		return err
	}
	if err := a.rejectBag(ctx, tx, b, "Not packed in time", false); err != nil {
		return err
	}
	var owner int64
	if err := tx.QueryRowContext(ctx, `SELECT owner_id FROM shops WHERE id = $1`, b.ShopID).Scan(&owner); err != nil {
		return err
	}
	if err := a.enqueuePushTx(ctx, tx, []int64{owner}, pushNote{Kind: "deal", Tag: "bag-" + b.ref(), Title: "Bag " + b.ref() + " went to another shop",
		Body: "It wasn't packed within 20 minutes. Keep your shop open only when you can pack.", Data: map[string]string{"type": "bag", "order": b.ref(), "side": "shop"}}); err != nil {
		return err
	}
	if o, err = a.loadStoreOrder(ctx, tx, orderID, false); err != nil {
		return err
	}
	if o, err = a.advanceStoreOrder(ctx, tx, o); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.storeOrderChanged(ctx, o)
	return nil
}

// advanceStoreOrder moves a locked order on after a bag changed: nothing left → cancelled; some bags packed →
// packing; every live bag packed → ready, and a delivery job is offered.
func (a *App) advanceStoreOrder(ctx context.Context, tx *sql.Tx, o *storeOrderRow) (*storeOrderRow, error) {
	if !o.open() || (o.Status != "placed" && o.Status != "packing" && o.Status != "ready") {
		return o, nil
	}
	var live, packed int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE status IN ('placed', 'packed')), count(*) FILTER (WHERE status = 'packed')
		FROM store_bags WHERE order_id = $1`, o.ID).Scan(&live, &packed); err != nil {
		return nil, err
	}
	switch {
	case live == 0:
		if err := a.closeStoreOrder(ctx, tx, o, "system", "None of the items could be supplied right now. You won't be charged."); err != nil {
			return nil, err
		}
	case packed == live:
		if o.Status != "ready" {
			if _, err := tx.ExecContext(ctx, `UPDATE store_orders SET status = 'ready', ready_at = now(), updated_at = now() WHERE id = $1`, o.ID); err != nil {
				return nil, err
			}
			if err := a.offerJob(ctx, tx, o); err != nil {
				return nil, err
			}
		}
	case packed > 0:
		if _, err := tx.ExecContext(ctx, `UPDATE store_orders SET status = 'packing', updated_at = now() WHERE id = $1 AND status <> 'packing'`, o.ID); err != nil {
			return nil, err
		}
	default:
		// a moved line can send a packing order back to placed only if no bag is packed any more
		if _, err := tx.ExecContext(ctx, `UPDATE store_orders SET status = 'placed', updated_at = now() WHERE id = $1 AND status <> 'placed'`, o.ID); err != nil {
			return nil, err
		}
	}
	return a.loadStoreOrder(ctx, tx, o.ID, false)
}
