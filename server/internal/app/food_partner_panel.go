package app

import (
	"context"
	"database/sql"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// The restaurant's own website (/partner, web/partner.html): which restaurants a person runs, the logo,
// finished orders by date and the money each day brought. Everything here is read through
// restaurantForStaff, so anyone who is not on the team gets the same 404 as for an id that does not exist.
// The kitchen never sees a customer's phone, address or bill: only first name, dishes and its own money.

const (
	partnerMaxDays     = 92 // the longest range one report covers
	partnerHistoryPage = 30
)

// partnerRead loads the caller's restaurant for a read and applies the per-user limit for panel pages.
func (a *App) partnerRead(r *http.Request) (*restaurantRow, error) {
	if !a.rl.allow("partner:"+currentUser(r).PublicID, 60, 120) {
		return nil, errRate
	}
	return restaurantForStaff(r.Context(), a.db, currentUser(r).ID, chi.URLParam(r, "id"), false)
}

// partnerJSON is the restaurant as its own team sees it.
func (x *restaurantRow) partnerJSON(logo, role string) map[string]any {
	j := x.adminJSON()
	j["logo"], j["role"], j["busyUntil"] = logo, role, futureTime(x.BusyUntil)
	return j
}

// GET /v1/food/partner/restaurants: the restaurants the caller is on the team of.
func (a *App) partnerRestaurants(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("partner:"+me.PublicID, 60, 120) {
		return errRate
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT `+restaurantCols+`, r.logo_file, s.role FROM restaurants r
		JOIN restaurant_staff s ON s.restaurant_id = r.id WHERE s.user_id = $1 AND r.archived_at IS NULL ORDER BY r.id LIMIT 20`, me.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var logo, role string
		x, err := scanRestaurant(rows, &logo, &role)
		if err != nil {
			return err
		}
		items = append(items, x.partnerJSON(logo, role))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

// partnerLogoRole returns the caller's role in the restaurant and the restaurant's logo.
func partnerLogoRole(ctx context.Context, q rowQueryer, restaurantID, userID int64) (logo, role string, err error) {
	err = q.QueryRowContext(ctx, `SELECT r.logo_file, s.role FROM restaurants r JOIN restaurant_staff s ON s.restaurant_id = r.id
		WHERE r.id = $1 AND s.user_id = $2`, restaurantID, userID).Scan(&logo, &role)
	return
}

// GET /v1/food/partner/restaurants/{id}
func (a *App) partnerRestaurantDetail(w http.ResponseWriter, r *http.Request) error {
	x, err := a.partnerRead(r)
	if err != nil {
		return err
	}
	logo, role, err := partnerLogoRole(r.Context(), a.db, x.ID, currentUser(r).ID)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"restaurant": x.partnerJSON(logo, role)})
}

// PUT /v1/food/partner/restaurants/{id}/logo {photoId}: the caller's own upload; "" takes the logo away.
func (a *App) partnerSetLogo(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		PhotoID *string `json:"photoId"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.PhotoID == nil {
		return badRequest("Pick a picture for the logo.")
	}
	me, ctx := currentUser(r), r.Context()
	if me.Paused {
		return errPaused
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	x, err := a.partnerRestaurant(r, tx, true, true)
	if err != nil {
		return err
	}
	var before string
	if err := tx.QueryRowContext(ctx, `SELECT logo_file FROM restaurants WHERE id = $1`, x.ID).Scan(&before); err != nil {
		return err
	}
	if *in.PhotoID != "" && *in.PhotoID != before {
		if err := a.menuPhotos(ctx, tx, me.ID, nil, []string{*in.PhotoID}); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE restaurants SET logo_file = $2, updated_at = now() WHERE id = $1`, x.ID, *in.PhotoID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"logo": *in.PhotoID})
}

// PUT /v1/food/partner/restaurants/{id}/location {lat, lng, accuracyM?}: updates the restaurant's pin so
// customers around the real kitchen automatically see it. Every change is audited.
func (a *App) partnerSetLocation(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Lat       *float64 `json:"lat"`
		Lng       *float64 `json:"lng"`
		AccuracyM *float64 `json:"accuracyM"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Lat == nil || in.Lng == nil || !okLatLng(*in.Lat, *in.Lng) {
		return badRequest("Pick a valid location for the restaurant.")
	}
	if in.AccuracyM != nil && (math.IsNaN(*in.AccuracyM) || math.IsInf(*in.AccuracyM, 0) || *in.AccuracyM < 0) {
		return badRequest("That GPS reading doesn't look right. Try again.")
	}
	me, ctx := currentUser(r), r.Context()
	if me.Paused {
		return errPaused
	}
	if !a.rl.allow("ploc:"+me.PublicID, 10, 6) {
		return errRate
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	x, err := a.partnerRestaurant(r, tx, true, true)
	if err != nil {
		return err
	}
	if x.Lat != *in.Lat || x.Lng != *in.Lng {
		if _, err := tx.ExecContext(ctx, `UPDATE restaurants SET loc = ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography, updated_at = now() WHERE id = $1`,
			x.ID, *in.Lng, *in.Lat); err != nil {
			return err
		}
		detail := map[string]any{"before": map[string]any{"lat": x.Lat, "lng": x.Lng}, "after": map[string]any{"lat": *in.Lat, "lng": *in.Lng}}
		if in.AccuracyM != nil {
			detail["accuracyM"] = math.Round(*in.AccuracyM)
		}
		if err := a.auditTx(r, tx, "food.restaurant.location", x.PublicID, detail); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"lat": *in.Lat, "lng": *in.Lng})
}

// partnerRange reads ?from=YYYY-MM-DD&to=YYYY-MM-DD as whole days in India; both default to today.
// It returns the first instant of `from` and the first instant after `to`.
func partnerRange(r *http.Request, now time.Time) (from, until time.Time, err error) {
	today := now.In(ist).Format("2006-01-02")
	day := func(key string) (time.Time, error) {
		v := r.URL.Query().Get(key)
		if v == "" {
			v = today
		}
		t, err := time.ParseInLocation("2006-01-02", v, ist)
		if err != nil {
			return t, badRequest("Pick the dates again.")
		}
		return t, nil
	}
	if from, err = day("from"); err != nil {
		return
	}
	to, err := day("to")
	if err != nil {
		return
	}
	if to.Before(from) {
		return from, until, badRequest("The first date is after the last date.")
	}
	until = to.AddDate(0, 0, 1)
	if until.Sub(from) > partnerMaxDays*24*time.Hour {
		return from, until, badRequest("Pick at most three months at a time.")
	}
	return from, until, nil
}

// GET /v1/food/partner/restaurants/{id}/earnings?from=&to=
// What the restaurant earned, by the day the money was decided (the order ended). It is read from the
// ledger, so it is exactly what will be paid: food value less NeighborDoor's commission and the GST on it.
func (a *App) partnerEarnings(w http.ResponseWriter, r *http.Request) error {
	x, err := a.partnerRead(r)
	if err != nil {
		return err
	}
	from, until, err := partnerRange(r, time.Now())
	if err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `
		SELECT day, count(*) FILTER (WHERE net > 0), COALESCE(sum(food) FILTER (WHERE net > 0), 0), sum(net) FROM (
			SELECT (min(l.created_at) AT TIME ZONE 'Asia/Kolkata')::date AS day, sum(l.amount_paise) AS net, o.item_total_paise AS food
			FROM food_ledger l JOIN food_orders o ON o.id = l.order_id
			WHERE l.party = 'restaurant' AND l.party_ref = $1 AND l.created_at >= $2 AND l.created_at < $3
			GROUP BY l.order_id, o.item_total_paise) x
		GROUP BY day ORDER BY day DESC`, x.ID, from, until)
	if err != nil {
		return err
	}
	defer rows.Close()
	days := []map[string]any{}
	var orders, food, net int64
	for rows.Next() {
		var day time.Time
		var n, f, v int64
		if err := rows.Scan(&day, &n, &f, &v); err != nil {
			return err
		}
		days = append(days, map[string]any{"date": day.Format("2006-01-02"), "orders": n, "foodPaise": f, "netPaise": v})
		orders, food, net = orders+n, food+f, net+v
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"from": from.Format("2006-01-02"), "to": until.AddDate(0, 0, -1).Format("2006-01-02"),
		"totals": map[string]any{"orders": orders, "foodPaise": food, "netPaise": net, "deductedPaise": food - net}, "days": days})
}

// GET /v1/food/partner/restaurants/{id}/history?from=&to=&after=
// Finished orders placed on those days, newest first, 30 a page, each with what the restaurant got for it.
func (a *App) partnerHistory(w http.ResponseWriter, r *http.Request) error {
	x, err := a.partnerRead(r)
	if err != nil {
		return err
	}
	from, until, err := partnerRange(r, time.Now())
	if err != nil {
		return err
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	ctx := r.Context()
	rows, err := a.db.QueryContext(ctx, `SELECT `+foodOrderCols+`, u.name,
			COALESCE((SELECT sum(l.amount_paise) FROM food_ledger l WHERE l.order_id = o.id AND l.party = 'restaurant'), 0)`+foodOrderFrom+`
		JOIN users u ON u.id = o.customer_id
		WHERE o.restaurant_id = $1 AND `+partnerOrderTabs["done"]+` AND o.placed_at >= $2 AND o.placed_at < $3 AND ($4 <= 0 OR o.number < $4)
		ORDER BY o.number DESC LIMIT $5`, x.ID, from, until, after, partnerHistoryPage+1)
	if err != nil {
		return err
	}
	type listed struct {
		o    *foodOrderRow
		name string
		net  int64
	}
	var found []listed
	for rows.Next() {
		var f listed
		if f.o, err = scanFoodOrder(rows, &f.name, &f.net); err != nil {
			rows.Close()
			return err
		}
		found = append(found, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	next := ""
	if len(found) > partnerHistoryPage {
		found = found[:partnerHistoryPage]
		next = strconv.FormatInt(found[len(found)-1].o.Number, 10)
	}
	items := make([]map[string]any, 0, len(found))
	for _, f := range found {
		lines, err := loadFoodOrderItems(ctx, a.db, f.o.ID)
		if err != nil {
			return err
		}
		j := f.o.partnerJSON(lines, f.name, "", "")
		j["youGetPaise"], j["closedAt"] = f.net, nullTime(f.o.ClosedAt)
		items = append(items, j)
	}
	return ok(w, map[string]any{"items": items, "next": next})
}

// GET /v1/food/partner/restaurants/{id}/reels: the live videos that show this restaurant's dishes.
func (a *App) partnerReels(w http.ResponseWriter, r *http.Request) error {
	x, err := a.partnerRead(r)
	if err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT v.public_id, v.caption, i.name, v.published_at FROM reels v JOIN menu_items i ON i.id = v.item_id
		WHERE v.restaurant_id = $1 AND v.status = 'live' ORDER BY v.id DESC LIMIT 50`, x.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, caption, dish string
		var at sql.NullTime
		if err := rows.Scan(&id, &caption, &dish, &at); err != nil {
			return err
		}
		items = append(items, map[string]any{"id": id, "caption": caption, "dish": dish, "publishedAt": nullTime(at)})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}
