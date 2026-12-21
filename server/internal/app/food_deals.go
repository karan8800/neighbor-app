package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
	"github.com/neighbor-app/server/internal/food/deals"
	"github.com/neighbor-app/server/internal/food/pricing"
)

// Deals: food at a lower price (docs/designs/food-deals.md).
//
// A `cancelled` deal is the packed food of an order its customer cancelled after the restaurant accepted.
// It is sold once, as one bag, through a normal food order that points at the deal.
//
// Three rules shape this file:
//   - The price falls with time and only the server knows the clock. An app gets the menu price and the price
//     now; never a time, a discount step or why the food is a deal.
//   - A deal stays away from the person who cancelled and from that place, and is offered by chance: in some
//     small areas and to some of the customers there. Who may see a deal is one query plus dealOffered, used by
//     the list, the quote and the purchase, so they can never disagree.
//   - "This deal has gone" is the only answer for a deal a customer may not have, whatever the reason.

type dealSettings struct {
	Enabled     bool
	AwayM       int // never shown this close to the cancelled order's address
	AreaPct     int // share of small areas a deal is offered in
	ShowPct     int // share of the customers there who are offered it
	HandoverMin int // the restaurant's answer and the rider's way to the restaurant
	SpareMin    int // the food must still be good this long after it arrives
	PayMinutes  int // a buyer's time to pay; their price is fixed meanwhile
	WeeklyLimit int // cancelled-food deals one customer may buy in 7 days
}

func loadDealSettings(ctx context.Context, q rowQueryer) (dealSettings, error) {
	var s dealSettings
	err := q.QueryRowContext(ctx, `SELECT enabled, away_m, area_pct, show_pct, handover_min, spare_min, pay_minutes, weekly_limit
		FROM deal_settings WHERE id = 1`).Scan(&s.Enabled, &s.AwayM, &s.AreaPct, &s.ShowPct, &s.HandoverMin, &s.SpareMin, &s.PayMinutes, &s.WeeklyLimit)
	return s, err
}

var errDealGone = conflict("deal_gone", "This deal has just gone. Deals come and go quickly.")

// ---------- making a deal ----------

// newDealSeed is the deal's secret: it decides who is picked to see the deal, so it must not be guessable.
func newDealSeed() (int64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(b[:])), nil
}

// offerCancelledFoodTx turns the food of an order its customer just cancelled into a deal. Call it with the
// order row locked, for an order that was `accepted` or `ready` (the kitchen has the food). It reports false,
// and makes nothing, when deals are off, the order was itself a deal, or a dish in the bag does not keep.
func (a *App) offerCancelledFoodTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow) (bool, error) {
	s, err := loadDealSettings(ctx, tx)
	if err != nil || !s.Enabled {
		return false, err
	}
	var wasDeal bool
	var readyAt time.Time
	// The food is ready when the kitchen said so, or when it promised to be.
	if err := tx.QueryRowContext(ctx, `SELECT deal_id IS NOT NULL, GREATEST(COALESCE(ready_at, ready_by, now()), accepted_at)
		FROM food_orders WHERE id = $1`, o.ID).Scan(&wasDeal, &readyAt); err != nil {
		return false, err
	}
	if wasDeal {
		return false, nil // a bag is offered once
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.keeps_minutes, x.name, c.name, x.unit_paise, x.qty
		FROM food_order_items x JOIN menu_items i ON i.id = x.item_id JOIN menu_categories c ON c.id = i.category_id
		WHERE x.order_id = $1 AND NOT EXISTS (SELECT 1 FROM food_order_item_removals rm WHERE rm.order_item_id = x.id)`, o.ID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var keeps []int
	var menuTotal int64
	for rows.Next() {
		var set sql.NullInt64
		var dish, category string
		var unit int64
		var qty int
		if err := rows.Scan(&set, &dish, &category, &unit, &qty); err != nil {
			return false, err
		}
		keep := deals.KeepMinutes(dish, category)
		if set.Valid { // staff or the restaurant said how long this dish keeps
			keep = int(set.Int64)
		}
		keeps = append(keeps, keep)
		menuTotal += unit * int64(qty)
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	keep := deals.BagKeepMinutes(keeps)
	if keep == deals.NoDeal || menuTotal <= 0 {
		return false, nil
	}
	seed, err := newDealSeed()
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO deals (public_id, kind, restaurant_id, source_order_id, origin_user_id, origin_loc, seed,
			menu_total_paise, ready_at, fresh_until, away_m, area_pct, show_pct)
		SELECT $1, 'cancelled', o.restaurant_id, o.id, o.customer_id, o.drop_loc, $2, $3, $4, $4::timestamptz + make_interval(mins => $5), $6, $7, $8
		FROM food_orders o WHERE o.id = $9 ON CONFLICT (source_order_id) DO NOTHING`,
		newPublicID('d'), seed, menuTotal, readyAt, keep, s.AwayM, s.AreaPct, s.ShowPct, o.ID)
	return err == nil, err
}

// ---------- who may see a deal ----------

type dealRow struct {
	ID             int64
	PublicID       string
	Kind           string
	SourceOrderID  int64
	Seed           int64
	MenuTotal      int64
	ReadyAt        time.Time
	FreshUntil     time.Time
	AreaPct        int
	ShowPct        int
	RestaurantID   int64
	RestaurantPID  string
	RestaurantName string
	DistanceM      int       // from the restaurant to the customer's point, by road
	Now            time.Time // the database's clock, so the price never depends on a server's own clock
}

// A deal the customer `$3` at the point ($1 lng, $2 lat) is allowed to have, before chance is applied:
// still good, not taken, a restaurant that is open and delivers there, and nowhere near the first order.
// "Near" covers the point itself, every address the customer ever saved and every place they ordered to.
// A customer who once bought a bag of the same canceller never gets that person's bags again.
const dealAllowedSQL = `
	FROM deals d JOIN restaurants r ON r.id = d.restaurant_id
	WHERE d.kind = 'cancelled' AND d.ended_at IS NULL AND d.fresh_until > now()
		AND r.status = 'live' AND r.is_open AND r.archived_at IS NULL
		AND ST_DWithin(r.loc, ` + pointSQL + `, $4)
		AND d.origin_user_id <> $3
		AND NOT ST_DWithin(d.origin_loc, ` + pointSQL + `, d.away_m)
		AND (SELECT count(*) FROM food_orders b WHERE b.deal_id = d.id AND (b.status = 'pending_payment' OR b.placed_at IS NOT NULL)) < d.qty_total
		AND NOT EXISTS (SELECT 1 FROM addresses ad WHERE ad.user_id = $3 AND ST_DWithin(ad.loc, d.origin_loc, d.away_m))
		AND NOT EXISTS (SELECT 1 FROM food_orders po WHERE po.customer_id = $3 AND ST_DWithin(po.drop_loc, d.origin_loc, d.away_m))
		AND NOT EXISTS (SELECT 1 FROM food_orders po JOIN deals pd ON pd.id = po.deal_id
			WHERE po.customer_id = $3 AND po.placed_at IS NOT NULL AND pd.origin_user_id = d.origin_user_id)`

const dealCols = `d.id, d.public_id, d.kind, d.source_order_id, d.seed, d.menu_total_paise, d.ready_at, d.fresh_until, d.area_pct, d.show_pct,
	r.id, r.public_id, r.name, ST_Distance(r.loc, ` + pointSQL + `), now()`

func scanDeal(s interface{ Scan(...any) error }) (*dealRow, error) {
	var d dealRow
	var straight float64
	if err := s.Scan(&d.ID, &d.PublicID, &d.Kind, &d.SourceOrderID, &d.Seed, &d.MenuTotal, &d.ReadyAt, &d.FreshUntil, &d.AreaPct, &d.ShowPct,
		&d.RestaurantID, &d.RestaurantPID, &d.RestaurantName, &straight, &d.Now); err != nil {
		return nil, err
	}
	d.DistanceM = foodDistanceM(straight)
	return &d, nil
}

// dealOffered applies the rest of the rules to a deal the query allowed: the restaurant delivers that far,
// the food is still good when it arrives, and chance picked this area and this customer.
func dealOffered(d *dealRow, userPID string, lat, lng float64, fs foodSettings, s dealSettings) bool {
	if d.DistanceM > fs.MaxDistanceM {
		return false
	}
	toDoor := deals.MinutesToDoor(d.DistanceM, fs.RideSpeedKmph, s.HandoverMin)
	if !deals.ArrivesFresh(d.FreshUntil, d.Now, toDoor, s.SpareMin) {
		return false
	}
	return deals.Picked(d.Seed, "area", deals.Cell(lat, lng), d.AreaPct) && deals.Picked(d.Seed, "user", userPID, d.ShowPct)
}

// price is what the bag costs right now: each dish at the hidden discount, rounded per dish.
func (d *dealRow) price(items []foodOrderItem) (int64, bool) {
	bps, ok := deals.DiscountBps(d.ReadyAt, d.FreshUntil, d.Now)
	if !ok {
		return 0, false
	}
	var total int64
	for _, x := range items {
		if !x.Removed {
			total += deals.UnitPrice(x.UnitPaise, bps) * int64(x.Qty)
		}
	}
	return total, total > 0
}

// dealBuysThisWeek counts the cancelled-food deals a customer bought in the last 7 days.
func dealBuysThisWeek(ctx context.Context, q rowQueryer, userID int64) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM food_orders o JOIN deals d ON d.id = o.deal_id
		WHERE o.customer_id = $1 AND d.kind = 'cancelled' AND o.placed_at > now() - interval '7 days'`, userID).Scan(&n)
	return n, err
}

// dealFor loads one deal for a customer at a point if every rule allows it, else errDealGone. With lock (inside
// a transaction) it holds the deal row until commit, so two customers can never both get the bag.
func dealFor(ctx context.Context, q interface {
	rowQueryer
	queryer
}, me *user, publicID string, lat, lng float64, lock bool) (*dealRow, []foodOrderItem, foodSettings, dealSettings, error) {
	var fs foodSettings
	s, err := loadDealSettings(ctx, q)
	if err != nil {
		return nil, nil, fs, s, err
	}
	if fs, err = loadFoodSettings(ctx, q, false); err != nil {
		return nil, nil, fs, s, err
	}
	if !s.Enabled {
		return nil, nil, fs, s, errDealGone
	}
	if n, err := dealBuysThisWeek(ctx, q, me.ID); err != nil || n >= s.WeeklyLimit {
		return nil, nil, fs, s, errors.Join(err, errDealGone)
	}
	if lock {
		// Lock first, in a statement of its own. "Is it still free?" below must be a new statement so that it
		// sees the order of a buyer who held this lock a moment ago; a check inside the locking query would
		// still read the picture from before the wait and sell the bag twice.
		var id int64
		if err := q.QueryRowContext(ctx, `SELECT id FROM deals WHERE public_id = $1 FOR UPDATE`, publicID).Scan(&id); errors.Is(err, sql.ErrNoRows) {
			return nil, nil, fs, s, errDealGone
		} else if err != nil {
			return nil, nil, fs, s, err
		}
	}
	d, err := scanDeal(q.QueryRowContext(ctx, `SELECT `+dealCols+dealAllowedSQL+` AND d.public_id = $5`,
		lng, lat, me.ID, float64(fs.MaxDistanceM)/roadFactor, publicID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, fs, s, errDealGone
	}
	if err != nil {
		return nil, nil, fs, s, err
	}
	if !dealOffered(d, me.PublicID, lat, lng, fs, s) {
		return nil, nil, fs, s, errDealGone
	}
	items, err := loadFoodOrderItems(ctx, q, d.SourceOrderID)
	return d, items, fs, s, err
}

// ---------- what an app sees ----------

// json is the customer's view of a deal: the food, the restaurant, the real menu price and the price now.
// Nothing about time, the discount, the first order or why this food is cheaper.
func (d *dealRow) json(items []foodOrderItem, price int64, photo string) map[string]any {
	list := []map[string]any{}
	for _, x := range items {
		if !x.Removed {
			list = append(list, map[string]any{"name": x.Name, "portion": x.Portion, "isVeg": x.IsVeg, "qty": x.Qty})
		}
	}
	return map[string]any{"id": d.PublicID, "restaurant": map[string]any{"id": d.RestaurantPID, "name": d.RestaurantName},
		"items": list, "menuPaise": d.MenuTotal, "pricePaise": price, "photo": photo, "distanceM": d.DistanceM}
}

const dealListLimit = 20

// GET /v1/food/deals?lat=&lng=
func (a *App) foodDeals(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("fdeals:"+me.PublicID, 30, 30) {
		return errRate
	}
	lat, lng, okPoint := latLngParams(r)
	if !okPoint {
		return badRequest("Choose your delivery location.")
	}
	ctx := r.Context()
	out := map[string]any{"deals": []map[string]any{}}
	s, err := loadDealSettings(ctx, a.db)
	if err != nil {
		return err
	}
	fs, err := loadFoodSettings(ctx, a.db, false)
	if err != nil {
		return err
	}
	area, err := servedArea(ctx, a.db, lat, lng)
	if err != nil {
		return err
	}
	if !s.Enabled || fs.OrdersPaused || area == "" {
		return ok(w, out)
	}
	if n, err := dealBuysThisWeek(ctx, a.db, me.ID); err != nil {
		return err
	} else if n >= s.WeeklyLimit {
		return ok(w, out)
	}
	rows, err := a.db.QueryContext(ctx, `SELECT `+dealCols+dealAllowedSQL+` ORDER BY d.id DESC LIMIT 200`,
		lng, lat, me.ID, float64(fs.MaxDistanceM)/roadFactor)
	if err != nil {
		return err
	}
	defer rows.Close()
	var offered []*dealRow
	var orderIDs []int64
	for rows.Next() {
		d, err := scanDeal(rows)
		if err != nil {
			return err
		}
		if len(offered) < dealListLimit && dealOffered(d, me.PublicID, lat, lng, fs, s) {
			offered = append(offered, d)
			orderIDs = append(orderIDs, d.SourceOrderID)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(offered) == 0 {
		return ok(w, out)
	}
	items, photos, err := dealBags(ctx, a.db, orderIDs)
	if err != nil {
		return err
	}
	list := []map[string]any{}
	for _, d := range offered {
		if price, sellable := d.price(items[d.SourceOrderID]); sellable {
			list = append(list, d.json(items[d.SourceOrderID], price, photos[d.SourceOrderID]))
		}
	}
	out["deals"] = list
	return ok(w, out)
}

// dealBags loads the dishes of several bags in one query, and one photo per bag (its first dish that has one).
func dealBags(ctx context.Context, q queryer, orderIDs []int64) (map[int64][]foodOrderItem, map[int64]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT x.order_id, x.id, x.item_id, i.public_id, x.name, x.portion, x.is_veg, x.unit_paise, x.qty, x.gst_bps,
			COALESCE(i.photos[1], '')
		FROM food_order_items x JOIN menu_items i ON i.id = x.item_id
		WHERE x.order_id = ANY($1) AND NOT EXISTS (SELECT 1 FROM food_order_item_removals rm WHERE rm.order_item_id = x.id)
		ORDER BY x.id`, pq.Array(orderIDs))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items, photos := map[int64][]foodOrderItem{}, map[int64]string{}
	for rows.Next() {
		var orderID int64
		var x foodOrderItem
		var photo string
		if err := rows.Scan(&orderID, &x.ID, &x.ItemID, &x.ItemPID, &x.Name, &x.Portion, &x.IsVeg, &x.UnitPaise, &x.Qty, &x.GSTBps, &photo); err != nil {
			return nil, nil, err
		}
		items[orderID] = append(items[orderID], x)
		if photos[orderID] == "" {
			photos[orderID] = photo
		}
	}
	return items, photos, rows.Err()
}

// dealBill prices a deal for delivery to a point: the dishes at the price now, then the same fees as any order.
func dealBill(d *dealRow, items []foodOrderItem, tipPaise int64, fs foodSettings) ([]foodOrderItem, pricing.Bill, error) {
	bps, sellable := deals.DiscountBps(d.ReadyAt, d.FreshUntil, d.Now)
	if !sellable {
		return nil, pricing.Bill{}, errDealGone
	}
	var bag []foodOrderItem
	var lines []pricing.Line
	for _, x := range items {
		if x.Removed {
			continue
		}
		// No commission: the restaurant was paid for this food by the first order (pricing.Closing.Resale).
		x.UnitPaise, x.CommissionBps = deals.UnitPrice(x.UnitPaise, bps), 0
		bag = append(bag, x)
		lines = append(lines, x.line())
	}
	bill, err := pricing.Quote(lines, d.DistanceM, tipPaise, fs.Settings)
	if err != nil {
		return nil, pricing.Bill{}, pricingError(err)
	}
	return bag, bill, nil
}

type dealBuyIn struct {
	AddressID      string `json:"addressId"`
	TipPaise       int64  `json:"tipPaise"`
	Note           string `json:"note"`
	IdempotencyKey string `json:"idempotencyKey"`
}

// POST /v1/food/deals/{id}/quote {addressId, tipPaise}
//
// The bill for this deal delivered to one of the customer's addresses, at the price right now.
func (a *App) foodDealQuote(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("fquote:"+me.PublicID, 60, 120) {
		return errRate
	}
	var in dealBuyIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	addr, err := ownAddress(ctx, a.db, me.ID, in.AddressID)
	if err != nil {
		return err
	}
	d, items, fs, _, err := dealFor(ctx, a.db, me, chi.URLParam(r, "id"), addr.Lat, addr.Lng, false)
	if err != nil {
		return err
	}
	bag, bill, err := dealBill(d, items, in.TipPaise, fs)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"deal": d.json(items, bill.ItemTotal, ""), "bill": billJSON(bill), "lines": itemsJSON(bag), "distanceM": d.DistanceM})
}

// POST /v1/food/deals/{id}/order {addressId, tipPaise, note, idempotencyKey}
//
// Buys the deal: a normal food order for the bag at the price right now, waiting for payment. The price is
// fixed in the order from here on. The deal row is locked while the order is made, so only one customer gets it.
func (a *App) foodDealOrder(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.foodPayOn() {
		return errPayOff
	}
	if !a.rl.allow("forder:"+me.PublicID, a.foodOrderBurst, 2) {
		return errRate
	}
	var in dealBuyIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !idemKeyRe.MatchString(in.IdempotencyKey) {
		return badRequest("Something went wrong placing the order. Please try again.")
	}
	ctx := r.Context()
	o, err := a.createDealOrder(ctx, me, chi.URLParam(r, "id"), in)
	if err != nil {
		return err
	}
	out, err := a.foodOrderWithCheckout(ctx, o)
	if err != nil {
		return err
	}
	return ok(w, out)
}

func (a *App) createDealOrder(ctx context.Context, me *user, dealID string, in dealBuyIn) (*foodOrderRow, error) {
	tx, err := a.begin(ctx, "")
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	existing, err := loadFoodOrder(ctx, tx, false, `o.customer_id = $1 AND o.idempotency_key = $2`, me.ID, in.IdempotencyKey)
	if err == nil {
		if foodOrderFinal[existing.Status] {
			return nil, conflict("order_closed", "That order has ended. Please start a new one.")
		}
		return existing, nil
	}
	if !errors.Is(err, errNotFound) {
		return nil, err
	}
	addr, err := ownAddress(ctx, tx, me.ID, in.AddressID)
	if err != nil {
		return nil, err
	}
	d, items, fs, s, err := dealFor(ctx, tx, me, dealID, addr.Lat, addr.Lng, true)
	if err != nil {
		return nil, err
	}
	if fs.OrdersPaused {
		return nil, errf(http.StatusServiceUnavailable, "orders_paused", "We're not taking orders right now. Please try again a little later.")
	}
	if area, err := servedArea(ctx, tx, addr.Lat, addr.Lng); err != nil {
		return nil, err
	} else if area == "" {
		return nil, conflict("not_served", "We don't deliver to this location yet.")
	}
	bag, b, err := dealBill(d, items, in.TipPaise, fs)
	if err != nil {
		return nil, err
	}
	settings, err := json.Marshal(fs.Settings)
	if err != nil {
		return nil, err
	}
	var orderID int64
	err = tx.QueryRowContext(ctx, `INSERT INTO food_orders (public_id, customer_id, restaurant_id, idempotency_key, address_id,
			drop_flat, drop_landmark, drop_area, drop_loc, distance_m, note, item_total_paise, delivery_fee_paise, food_tax_paise,
			platform_fee_paise, platform_gst_paise, tip_paise, to_pay_paise, settings, pay_by, deal_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, ST_SetSRID(ST_MakePoint($9, $10), 4326)::geography, $11, $12, $13, $14, $15, $16, $17, $18, $19,
			$20::jsonb, now() + make_interval(mins => $21), $22)
		ON CONFLICT (customer_id, idempotency_key) DO NOTHING RETURNING id`,
		newPublicID('o'), me.ID, d.RestaurantID, in.IdempotencyKey, addr.ID, addr.Flat, addr.Landmark, addr.Area, addr.Lng, addr.Lat, d.DistanceM,
		clean(in.Note, 200), b.ItemTotal, b.DeliveryFee, b.FoodTax, b.PlatformFee, b.PlatformGST, b.Tip, b.ToPay, string(settings), s.PayMinutes, d.ID).Scan(&orderID)
	if errors.Is(err, sql.ErrNoRows) {
		// A parallel request with the same key won the insert; hand back its order.
		_ = tx.Rollback()
		return loadFoodOrder(ctx, a.db, false, `o.customer_id = $1 AND o.idempotency_key = $2`, me.ID, in.IdempotencyKey)
	}
	if err != nil {
		return nil, err
	}
	for _, x := range bag {
		if _, err := tx.ExecContext(ctx, `INSERT INTO food_order_items (order_id, item_id, name, portion, is_veg, unit_paise, qty, gst_bps, commission_bps)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 0)`, orderID, x.ItemID, x.Name, x.Portion, x.IsVeg, x.UnitPaise, x.Qty, x.GSTBps); err != nil {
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

// ---------- a deal's order on its way ----------

// orderDeal says whether an order bought a deal and, for a cancelled bag, the reference of the first order
// ("ND-100001"), so the kitchen knows which packed bag to hand over.
func orderDeal(ctx context.Context, q rowQueryer, orderID int64) (kind, bagRef string, err error) {
	var number sql.NullInt64
	err = q.QueryRowContext(ctx, `SELECT d.kind, s.number FROM food_orders o JOIN deals d ON d.id = o.deal_id
		LEFT JOIN food_orders s ON s.id = d.source_order_id WHERE o.id = $1`, orderID).Scan(&kind, &number)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if number.Valid {
		bagRef = "ND-" + strconv.FormatInt(number.Int64, 10)
	}
	return kind, bagRef, err
}
