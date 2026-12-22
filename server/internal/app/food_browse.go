package app

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
	"github.com/neighbor-app/server/internal/food/pricing"
)

// Customer side of Food (docs/designs/food-delivery-v1.md §7.1, §9.1): what is near me, what does it cost.
// Every number in a bill comes from here; the app only shows it.

// foodDistanceM turns a straight-line distance into an estimated road distance (roadFactor, rideplan.go)
// until the routing provider is wired in (plan 3). The restaurant list and the quote both use it, so they
// always agree.
func foodDistanceM(straightM float64) int { return int(math.Ceil(straightM * roadFactor)) }

// json is the customer's view of a restaurant: nothing about commission, tax ids or staff.
func (x *restaurantRow) json(distanceM int) map[string]any {
	return map[string]any{
		"id": x.PublicID, "name": x.Name, "kind": x.Kind, "address": x.Address, "isOpen": x.IsOpen, "prepMinutes": x.PrepMinutes + x.busyExtra(),
		"minOrderPaise": x.MinOrderPaise, "rating": x.rating(), "ratingCount": x.RatingCount, "distanceM": distanceM,
	}
}

const pointSQL = `ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography` // $1 = lng, $2 = lat

// servedArea returns the name of the enabled delivery area that contains the point, or "Nearby" when a live
// restaurant is within delivery distance (food_settings.max_distance_m by road). That way a restaurant that goes
// live automatically serves customers around it without a manual delivery zone.
func servedArea(ctx context.Context, q rowQueryer, lat, lng float64) (string, error) {
	var name string
	err := q.QueryRowContext(ctx, `SELECT name FROM service_areas WHERE enabled AND ST_Covers(area, `+pointSQL+`) ORDER BY id LIMIT 1`, lng, lat).Scan(&name)
	if err == nil {
		return name, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var near bool
	err = q.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM restaurants r JOIN food_settings s ON s.id = 1
		WHERE r.status = 'live' AND r.archived_at IS NULL
		  AND ST_DWithin(r.loc, `+pointSQL+`, s.max_distance_m::float8 / $3::float8)
		  AND ceil(ST_Distance(r.loc, `+pointSQL+`) * $3::float8) <= s.max_distance_m
	)`, lng, lat, roadFactor).Scan(&near)
	if err != nil {
		return "", err
	}
	if near {
		return "Nearby", nil
	}
	return "", nil
}

const homeRestaurantLimit = 100

// GET /v1/food/home?lat=&lng=
func (a *App) foodHome(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("fhome:"+me.PublicID, 60, 120) {
		return errRate
	}
	lat, lng, okPoint := latLngParams(r)
	if !okPoint {
		return badRequest("Choose your delivery location.")
	}
	ctx := r.Context()
	area, err := servedArea(ctx, a.db, lat, lng)
	if err != nil {
		return err
	}
	out := map[string]any{"served": area != "", "area": area, "restaurants": []map[string]any{}}
	if area == "" {
		return ok(w, out)
	}
	settings, err := loadFoodSettings(ctx, a.db, false)
	if err != nil {
		return err
	}
	rows, err := a.db.QueryContext(ctx, `SELECT `+restaurantCols+`, ST_Distance(r.loc, `+pointSQL+`) AS d
		FROM restaurants r
		WHERE r.status = 'live' AND r.archived_at IS NULL AND ST_DWithin(r.loc, `+pointSQL+`, $3)
		ORDER BY r.is_open DESC, d, r.id LIMIT $4`, lng, lat, float64(settings.MaxDistanceM)/roadFactor, homeRestaurantLimit)
	if err != nil {
		return err
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		var d float64
		x, err := scanRestaurant(rows, &d)
		if err != nil {
			return err
		}
		if dist := foodDistanceM(d); dist <= settings.MaxDistanceM {
			list = append(list, x.json(dist))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	out["restaurants"] = list
	out["ordersPaused"] = settings.OrdersPaused
	return ok(w, out)
}

// liveRestaurant loads a restaurant customers may see. Anything not live is "not found" to them.
func liveRestaurant(ctx context.Context, q rowQueryer, publicID string) (*restaurantRow, error) {
	x, err := scanRestaurant(q.QueryRowContext(ctx, `SELECT `+restaurantCols+` FROM restaurants r
		WHERE r.public_id = $1 AND r.status = 'live' AND r.archived_at IS NULL`, publicID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return x, err
}

// GET /v1/food/restaurants/{id}
func (a *App) foodRestaurant(w http.ResponseWriter, r *http.Request) error {
	if !a.rl.allow("fmenu:"+currentUser(r).PublicID, 60, 120) {
		return errRate
	}
	ctx := r.Context()
	x, err := liveRestaurant(ctx, a.db, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	cats, err := loadMenu(ctx, a.db, x.ID, false)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"restaurant": x.json(0), "categories": cats})
}

// GET /v1/food/items/{id}
func (a *App) foodItem(w http.ResponseWriter, r *http.Request) error {
	if !a.rl.allow("fmenu:"+currentUser(r).PublicID, 60, 120) {
		return errRate
	}
	ctx := r.Context()
	item, err := scanMenuItem(a.db.QueryRowContext(ctx, `SELECT `+menuItemCols+` FROM menu_items i
		JOIN restaurants r ON r.id = i.restaurant_id
		WHERE i.public_id = $1 AND i.archived_at IS NULL AND r.status = 'live' AND r.archived_at IS NULL`, chi.URLParam(r, "id")))
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	rest, err := scanRestaurant(a.db.QueryRowContext(ctx, `SELECT `+restaurantCols+` FROM restaurants r WHERE r.id = $1`, item.RestaurantID))
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"item": item.json(), "restaurant": rest.json(0)})
}

type quoteLineIn struct {
	ItemID string `json:"itemId"`
	Qty    int    `json:"qty"`
}

type quoteIn struct {
	RestaurantID string        `json:"restaurantId"`
	Lat          float64       `json:"lat"`
	Lng          float64       `json:"lng"`
	TipPaise     int64         `json:"tipPaise"`
	Lines        []quoteLineIn `json:"lines"`
}

// foodQuote is a priced cart: the bill, the lines it was computed from and the distance used.
type foodQuote struct {
	Restaurant *restaurantRow
	Items      []*menuItemRow // parallel to Lines
	Lines      []pricing.Line
	Qty        []int
	DistanceM  int
	Bill       pricing.Bill
	Settings   foodSettings
}

func pricingError(err error) error {
	switch {
	case errors.Is(err, pricing.ErrEmpty):
		return badRequest("Your cart is empty.")
	case errors.Is(err, pricing.ErrBadTip):
		return badRequest("The tip must be between ₹0 and ₹1,000.")
	case errors.Is(err, pricing.ErrTooFar):
		return conflict("too_far", "This restaurant is too far to deliver hot food to you.")
	case errors.Is(err, pricing.ErrBadLine):
		return badRequest("Something in your cart isn't right. Please check the quantities.")
	}
	return err
}

// priceCart checks a cart against the live menu and prices it. It is the single place a food bill is
// computed, shared by the quote endpoint now and by order placement in plan 2. A quote is an estimate, so
// it reads without locks; order placement must call this inside its transaction with the restaurant row
// locked, and refuse a cart below the minimum order (a quote only reports it).
func priceCart(ctx context.Context, q interface {
	rowQueryer
	queryer
}, in quoteIn) (*foodQuote, error) {
	if len(in.Lines) == 0 {
		return nil, pricingError(pricing.ErrEmpty)
	}
	if len(in.Lines) > pricing.MaxLines {
		return nil, badRequest("That's too many different dishes for one order.")
	}
	if !okLatLng(in.Lat, in.Lng) {
		return nil, badRequest("Choose your delivery location.")
	}
	settings, err := loadFoodSettings(ctx, q, false)
	if err != nil {
		return nil, err
	}
	if settings.OrdersPaused {
		return nil, errf(http.StatusServiceUnavailable, "orders_paused", "We're not taking orders right now. Please try again a little later.")
	}
	area, err := servedArea(ctx, q, in.Lat, in.Lng)
	if err != nil {
		return nil, err
	}
	if area == "" {
		return nil, conflict("not_served", "We don't deliver to this location yet.")
	}
	var straight float64
	rest, err := liveRestaurant(ctx, q, in.RestaurantID)
	if err != nil {
		return nil, err
	}
	if !rest.IsOpen {
		return nil, conflict("restaurant_closed", rest.Name+" is closed right now.")
	}
	if err := q.QueryRowContext(ctx, `SELECT ST_Distance(loc, `+pointSQL+`) FROM restaurants WHERE id = $3`, in.Lng, in.Lat, rest.ID).Scan(&straight); err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(in.Lines))
	seen := map[string]bool{}
	for _, l := range in.Lines {
		if seen[l.ItemID] {
			return nil, badRequest("The same dish is in your cart twice. Change its quantity instead.")
		}
		seen[l.ItemID] = true
		ids = append(ids, l.ItemID)
	}
	rows, err := q.QueryContext(ctx, `SELECT `+menuItemCols+` FROM menu_items i
		WHERE i.restaurant_id = $1 AND i.archived_at IS NULL AND i.public_id = ANY($2)`, rest.ID, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := map[string]*menuItemRow{}
	for rows.Next() {
		item, err := scanMenuItem(rows)
		if err != nil {
			return nil, err
		}
		byID[item.PublicID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	fq := &foodQuote{Restaurant: rest, DistanceM: foodDistanceM(straight), Settings: settings}
	for _, l := range in.Lines {
		item := byID[l.ItemID]
		if item == nil {
			return nil, badRequest("A dish in your cart is no longer on this restaurant's menu.")
		}
		if !item.Available {
			return nil, conflict("item_unavailable", item.Name+" isn't available right now.")
		}
		// The cap always wins, even over a rate that was set before the cap was lowered.
		rate := rest.CommissionBps
		if item.CommissionBps.Valid {
			rate = int(item.CommissionBps.Int64)
		}
		rate = min(rate, settings.CommissionCapBps)
		fq.Items = append(fq.Items, item)
		fq.Qty = append(fq.Qty, l.Qty)
		fq.Lines = append(fq.Lines, pricing.Line{UnitPaise: item.PricePaise, Qty: l.Qty, GSTBps: item.GSTBps, CommissionBps: rate})
	}
	if fq.Bill, err = pricing.Quote(fq.Lines, fq.DistanceM, in.TipPaise, settings.Settings); err != nil {
		return nil, pricingError(err)
	}
	return fq, nil
}

func billJSON(b pricing.Bill) map[string]any {
	return map[string]any{"itemTotal": b.ItemTotal, "deliveryFee": b.DeliveryFee, "foodTax": b.FoodTax,
		"platformFee": b.PlatformFee, "platformGst": b.PlatformGST, "tip": b.Tip, "toPay": b.ToPay}
}

// POST /v1/food/quote
func (a *App) foodQuoteHandler(w http.ResponseWriter, r *http.Request) error {
	if !a.rl.allow("fquote:"+currentUser(r).PublicID, 60, 120) {
		return errRate
	}
	var in quoteIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	fq, err := priceCart(r.Context(), a.db, in)
	if err != nil {
		return err
	}
	lines := make([]map[string]any, len(fq.Items))
	for i, item := range fq.Items {
		lines[i] = map[string]any{"itemId": item.PublicID, "name": item.Name, "portion": item.Portion, "isVeg": item.IsVeg,
			"unitPaise": item.PricePaise, "qty": fq.Qty[i], "totalPaise": item.PricePaise * int64(fq.Qty[i])}
	}
	return ok(w, map[string]any{
		"bill": billJSON(fq.Bill), "lines": lines, "distanceM": fq.DistanceM,
		"belowMinimumBy": max(int64(0), fq.Restaurant.MinOrderPaise-fq.Bill.ItemTotal),
	})
}
