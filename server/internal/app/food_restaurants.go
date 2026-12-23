package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Restaurants (docs/designs/food-delivery-v1.md §6, §9.5). NeighborDoor staff add a restaurant, visit its
// kitchen and only then let it go live. Every write is one transaction with the row locked and an audit row.

type restaurantRow struct {
	ID            int64
	PublicID      string
	Name          string
	Kind          string
	Status        string
	Address       string
	Lat, Lng      float64
	FSSAI         string
	GSTIN         string
	Phone         string // the kitchen's own number, shown to the rider of an active order
	CommissionBps int
	MinOrderPaise int64
	PrepMinutes   int
	IsOpen        bool
	RatingSum     int64
	RatingCount   int
	BusyUntil     sql.NullTime // busy mode: orders accepted before this time get BusyExtraMin more minutes
	BusyExtraMin  int
	LogoFile      string // optional public upload id set from the partner panel
	BestFor       string // optional staff-curated tagline shown on Home restaurant cards
}

const restaurantCols = `r.id, r.public_id, r.name, r.kind, r.status, r.address, ST_Y(r.loc::geometry), ST_X(r.loc::geometry),
	r.fssai_no, r.gstin, r.commission_bps, r.min_order_paise, r.prep_minutes, r.is_open, r.rating_sum, r.rating_count, r.phone, r.busy_until, r.busy_extra_min, r.logo_file, r.best_for`

// scanRestaurant reads restaurantCols, then any extra columns the query selected after them.
func scanRestaurant(s interface{ Scan(...any) error }, extra ...any) (*restaurantRow, error) {
	var x restaurantRow
	err := s.Scan(append([]any{&x.ID, &x.PublicID, &x.Name, &x.Kind, &x.Status, &x.Address, &x.Lat, &x.Lng, &x.FSSAI, &x.GSTIN,
		&x.CommissionBps, &x.MinOrderPaise, &x.PrepMinutes, &x.IsOpen, &x.RatingSum, &x.RatingCount, &x.Phone, &x.BusyUntil, &x.BusyExtraMin, &x.LogoFile, &x.BestFor}, extra...)...)
	if err != nil {
		return nil, err
	}
	return &x, nil
}

// busyExtra is the extra cooking time right now: busy mode ends by itself.
func (x *restaurantRow) busyExtra() int {
	if x.BusyUntil.Valid && x.BusyUntil.Time.After(time.Now()) {
		return x.BusyExtraMin
	}
	return 0
}

func (x *restaurantRow) rating() any {
	if x.RatingCount == 0 {
		return nil
	}
	return float64(x.RatingSum*10/int64(x.RatingCount)) / 10
}

// adminJSON is the full record for staff and for the restaurant's own team. Never send it to customers.
func (x *restaurantRow) adminJSON() map[string]any {
	return map[string]any{
		"id": x.PublicID, "name": x.Name, "kind": x.Kind, "status": x.Status, "address": x.Address, "lat": x.Lat, "lng": x.Lng,
		"fssaiNo": x.FSSAI, "gstin": x.GSTIN, "commissionBps": x.CommissionBps, "minOrderPaise": x.MinOrderPaise,
		"prepMinutes": x.PrepMinutes, "isOpen": x.IsOpen, "rating": x.rating(), "ratingCount": x.RatingCount, "phone": x.Phone,
		"busyExtraMin": x.busyExtra(), "bestFor": x.BestFor,
	}
}

// restaurantStatusMoves lists the status changes staff may make. draft → inspected happens only through a
// passed inspection, so a kitchen nobody visited can never reach live.
var restaurantStatusMoves = map[string][]string{
	"draft":     {"closed"},
	"inspected": {"live", "closed"},
	"live":      {"paused", "suspended", "closed"},
	"paused":    {"live", "suspended", "closed"},
	"suspended": {"live", "closed"},
}

func canMoveRestaurant(from, to string) bool {
	for _, allowed := range restaurantStatusMoves[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

type restaurantIn struct {
	Name          *string  `json:"name"`
	Address       *string  `json:"address"`
	Lat           *float64 `json:"lat"`
	Lng           *float64 `json:"lng"`
	FSSAI         *string  `json:"fssaiNo"`
	GSTIN         *string  `json:"gstin"`
	CommissionBps *int     `json:"commissionBps"`
	MinOrderPaise *int64   `json:"minOrderPaise"`
	PrepMinutes   *int     `json:"prepMinutes"`
	Phone         *string  `json:"phone"`
	BestFor       *string  `json:"bestFor"`
	OwnerPhone    string   `json:"ownerPhone"`
	OwnerEmail    string   `json:"ownerEmail"` // for an owner who signed up with Google and has no phone on the account
	Reason        string   `json:"reason"`
}

// apply copies the fields that were sent onto x and validates the result. Commission is checked against the
// cap only when it is sent: after the cap is lowered, a restaurant above it can still be edited (its bills are
// clamped to the cap in priceCart) and its rate can only move to within the cap.
func (in *restaurantIn) apply(x *restaurantRow, capBps int) error {
	if in.Name != nil {
		x.Name = clean(*in.Name, 80)
	}
	if in.Address != nil {
		x.Address = clean(*in.Address, 200)
	}
	if in.Lat != nil {
		x.Lat = *in.Lat
	}
	if in.Lng != nil {
		x.Lng = *in.Lng
	}
	if in.FSSAI != nil {
		x.FSSAI = clean(strings.ToUpper(*in.FSSAI), 20)
	}
	if in.GSTIN != nil {
		x.GSTIN = clean(strings.ToUpper(*in.GSTIN), 20)
	}
	if in.CommissionBps != nil {
		x.CommissionBps = *in.CommissionBps
	}
	if in.MinOrderPaise != nil {
		x.MinOrderPaise = *in.MinOrderPaise
	}
	if in.PrepMinutes != nil {
		x.PrepMinutes = *in.PrepMinutes
	}
	if in.BestFor != nil {
		raw := strings.TrimSpace(*in.BestFor)
		if len([]rune(raw)) > 50 {
			return badRequest("Best for must be 50 characters or fewer.")
		}
		x.BestFor = clean(raw, 50)
	}
	if in.Phone != nil {
		phone, okPhone := normPhone(*in.Phone)
		if !okPhone {
			return badRequest("That phone number doesn't look right.")
		}
		x.Phone = phone
	}
	switch {
	case len([]rune(x.Name)) < 2:
		return badRequest("Add the restaurant's name.")
	case len([]rune(x.Address)) < 5:
		return badRequest("Add the restaurant's full address.")
	case !okLatLng(x.Lat, x.Lng) || (x.Lat == 0 && x.Lng == 0):
		return badRequest("Pick the restaurant's location on the map.")
	case in.CommissionBps != nil && (x.CommissionBps < 0 || x.CommissionBps > capBps):
		return badRequest("Commission can't be more than " + bpsText(capBps) + ".")
	case x.MinOrderPaise < 0 || x.MinOrderPaise > 500000:
		return badRequest("The minimum order must be between ₹0 and ₹5,000.")
	case x.PrepMinutes < 5 || x.PrepMinutes > 120:
		return badRequest("Cooking time must be between 5 and 120 minutes.")
	}
	return nil
}

// bpsText renders basis points as a percentage: 1700 → "17%", 1250 → "12.5%".
func bpsText(bps int) string {
	b, _ := json.Marshal(float64(bps) / 100)
	return string(b) + "%"
}

func loadRestaurant(ctx context.Context, q rowQueryer, publicID string, lock bool) (*restaurantRow, error) {
	query := `SELECT ` + restaurantCols + ` FROM restaurants r WHERE r.public_id = $1 AND r.archived_at IS NULL`
	if lock {
		query += ` FOR UPDATE`
	}
	x, err := scanRestaurant(q.QueryRowContext(ctx, query, publicID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return x, err
}

// restaurantForStaff returns the restaurant only when the user belongs to its team. Anyone else gets the
// same "not found" as for an id that does not exist, so ids cannot be probed.
func restaurantForStaff(ctx context.Context, q rowQueryer, userID int64, publicID string, lock bool) (*restaurantRow, error) {
	query := `SELECT ` + restaurantCols + ` FROM restaurants r
		WHERE r.public_id = $1 AND r.archived_at IS NULL
		  AND EXISTS (SELECT 1 FROM restaurant_staff s WHERE s.restaurant_id = r.id AND s.user_id = $2)`
	if lock {
		query += ` FOR UPDATE OF r`
	}
	x, err := scanRestaurant(q.QueryRowContext(ctx, query, publicID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return x, err
}

// adminFoodTx opens an audited admin transaction after checking the permission twice: once on the
// request's snapshot (cheap refusal) and once on the freshly locked staff row.
func (a *App) adminFoodTx(r *http.Request, permission string) (*sql.Tx, error) {
	if err := a.requireAdminPermission(r, permission); err != nil {
		return nil, err
	}
	tx, err := a.begin(r.Context(), "admin")
	if err != nil {
		return nil, err
	}
	if err := a.requireAdminPermissionTx(r, tx, permission); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// POST /v1/admin/food/restaurants
func (a *App) adminCreateRestaurant(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	var in restaurantIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	phone, okPhone := normPhone(in.OwnerPhone)
	email := strings.ToLower(strings.TrimSpace(in.OwnerEmail))
	switch {
	case strings.TrimSpace(in.OwnerPhone) != "" && !okPhone:
		return badRequest("The owner's phone number doesn't look right.")
	case !okPhone && email == "":
		return badRequest("Add the phone number or the Google email of the restaurant's owner.")
	case !okPhone:
		phone = ""
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_restaurants")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	settings, err := loadFoodSettings(ctx, tx, false)
	if err != nil {
		return err
	}
	x := &restaurantRow{PublicID: newPublicID('k'), Kind: "restaurant", Status: "draft", PrepMinutes: 20, Phone: phone}
	if err := in.apply(x, settings.CommissionCapBps); err != nil {
		return err
	}
	if in.CommissionBps == nil {
		return badRequest("Set the commission for this restaurant.")
	}
	if x.Phone == "" {
		return badRequest("Add the kitchen's phone number. The rider calls it when needed.")
	}
	// the phone number names the owner when both are given; the email is for accounts that have no phone
	var ownerID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE ($1 <> '' AND phone = $1) OR ($2 <> '' AND lower(email) = $2)
		ORDER BY (phone IS NOT DISTINCT FROM NULLIF($1, '')) DESC, id LIMIT 1`, phone, email).Scan(&ownerID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return badRequest("The owner must first sign up in the app with this phone number or Google account.")
		}
		return err
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO restaurants (public_id, name, address, loc, fssai_no, gstin, commission_bps, min_order_paise, prep_minutes, phone, search_key, best_for)
		VALUES ($1, $2, $3, ST_SetSRID(ST_MakePoint($4, $5), 4326)::geography, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING id`,
		x.PublicID, x.Name, x.Address, x.Lng, x.Lat, x.FSSAI, x.GSTIN, x.CommissionBps, x.MinOrderPaise, x.PrepMinutes, x.Phone, restaurantSearchKey(x.Name), x.BestFor).Scan(&x.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO restaurant_staff (restaurant_id, user_id, role) VALUES ($1, $2, 'owner')`, x.ID, ownerID); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.restaurant.create", x.PublicID, map[string]any{"name": x.Name, "commissionBps": x.CommissionBps}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, x.adminJSON())
}

// PATCH /v1/admin/food/restaurants/{id}
func (a *App) adminUpdateRestaurant(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	var in restaurantIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_restaurants")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	x, err := loadRestaurant(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	settings, err := loadFoodSettings(ctx, tx, false)
	if err != nil {
		return err
	}
	before := x.adminJSON()
	if err := in.apply(x, settings.CommissionCapBps); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE restaurants SET name = $2, address = $3, loc = ST_SetSRID(ST_MakePoint($4, $5), 4326)::geography,
		fssai_no = $6, gstin = $7, commission_bps = $8, min_order_paise = $9, prep_minutes = $10, phone = $11, search_key = $12, best_for = $13, updated_at = now() WHERE id = $1`,
		x.ID, x.Name, x.Address, x.Lng, x.Lat, x.FSSAI, x.GSTIN, x.CommissionBps, x.MinOrderPaise, x.PrepMinutes, x.Phone, restaurantSearchKey(x.Name), x.BestFor); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.restaurant.update", x.PublicID, map[string]any{"before": before, "after": x.adminJSON(), "reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, x.adminJSON())
}

// POST /v1/admin/food/restaurants/{id}/inspection {passed, checklist, note}
func (a *App) adminInspectRestaurant(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	var in struct {
		Passed    *bool          `json:"passed"`
		Checklist map[string]any `json:"checklist"`
		Note      string         `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Passed == nil {
		return badRequest("Say whether the kitchen passed the inspection.")
	}
	if len(in.Checklist) > 40 {
		return badRequest("The checklist is too long.")
	}
	checklist, err := json.Marshal(in.Checklist)
	if err != nil || len(checklist) > 4000 {
		return badRequest("The checklist is too long.")
	}
	if in.Checklist == nil {
		checklist = []byte(`{}`)
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_restaurants")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	x, err := loadRestaurant(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if x.Status == "closed" {
		return conflict("wrong_step", "This restaurant is closed.")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO restaurant_inspections (restaurant_id, inspector_id, passed, checklist, note) VALUES ($1, $2, $3, $4, $5)`,
		x.ID, currentUser(r).ID, *in.Passed, string(checklist), clean(in.Note, 500)); err != nil {
		return err
	}
	if *in.Passed && x.Status == "draft" {
		x.Status = "inspected"
		if _, err := tx.ExecContext(ctx, `UPDATE restaurants SET status = 'inspected', updated_at = now() WHERE id = $1`, x.ID); err != nil {
			return err
		}
	}
	if err := a.auditTx(r, tx, "food.restaurant.inspect", x.PublicID, map[string]any{"passed": *in.Passed, "status": x.Status}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, x.adminJSON())
}

// POST /v1/admin/food/restaurants/{id}/status {to, reason}
func (a *App) adminRestaurantStatus(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	var in struct {
		To     string `json:"to"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_restaurants")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	x, err := loadRestaurant(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if x.Status == "draft" && in.To == "live" {
		return conflict("not_inspected", "Inspect the kitchen before it goes live.")
	}
	if !canMoveRestaurant(x.Status, in.To) {
		return conflict("wrong_step", "A restaurant that is "+x.Status+" can't be changed to that.")
	}
	if in.To == "live" {
		// The latest visit decides: a kitchen that failed its last inspection stays off the app.
		var passed bool
		err := tx.QueryRowContext(ctx, `SELECT passed FROM restaurant_inspections WHERE restaurant_id = $1 ORDER BY id DESC LIMIT 1`, x.ID).Scan(&passed)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !passed {
			return conflict("not_inspected", "Inspect the kitchen before it goes live.")
		}
	}
	from := x.Status
	x.Status = in.To
	if in.To != "live" {
		x.IsOpen = false // only a live restaurant can take orders
	}
	if _, err := tx.ExecContext(ctx, `UPDATE restaurants SET status = $2, is_open = $3, updated_at = now() WHERE id = $1`, x.ID, x.Status, x.IsOpen); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.restaurant.status", x.PublicID, map[string]any{"from": from, "to": in.To, "reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, x.adminJSON())
}

const adminRestaurantPage = 50

// GET /v1/admin/food/restaurants?status=&after=<id of the last row>
func (a *App) adminRestaurants(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	status, after := r.URL.Query().Get("status"), r.URL.Query().Get("after")
	if status != "" {
		if _, known := restaurantStatusMoves[status]; !known && status != "closed" {
			return badRequest("Unknown status.")
		}
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT `+restaurantCols+` FROM restaurants r
		WHERE r.archived_at IS NULL AND ($1 = '' OR r.status = $1)
		  AND ($2 = '' OR r.id < (SELECT id FROM restaurants WHERE public_id = $2))
		ORDER BY r.id DESC LIMIT $3`, status, after, adminRestaurantPage+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	next := ""
	for rows.Next() {
		x, err := scanRestaurant(rows)
		if err != nil {
			return err
		}
		if len(items) == adminRestaurantPage {
			next = items[len(items)-1]["id"].(string)
			break
		}
		items = append(items, x.adminJSON())
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items, "next": next})
}

// POST /v1/admin/food/areas {name, lat, lng, radiusM}: a circular delivery area around a point.
func (a *App) adminCreateArea(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	var in struct {
		Name    string  `json:"name"`
		Lat     float64 `json:"lat"`
		Lng     float64 `json:"lng"`
		RadiusM int     `json:"radiusM"`
		Reason  string  `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	name := clean(in.Name, 60)
	switch {
	case len([]rune(name)) < 2:
		return badRequest("Give the area a name.")
	case !okLatLng(in.Lat, in.Lng):
		return badRequest("Pick the centre of the area on the map.")
	case in.RadiusM < 200 || in.RadiusM > 20000:
		return badRequest("The radius must be between 200 m and 20 km.")
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	tx, err := a.adminFoodTx(r, "manage_settings")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := newPublicID('z')
	if _, err := tx.ExecContext(r.Context(), `INSERT INTO service_areas (public_id, name, area)
		VALUES ($1, $2, ST_Buffer(ST_SetSRID(ST_MakePoint($3, $4), 4326)::geography, $5))`, id, name, in.Lng, in.Lat, in.RadiusM); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.area.create", id, map[string]any{"name": name, "radiusM": in.RadiusM, "reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"id": id, "name": name, "enabled": true})
}
