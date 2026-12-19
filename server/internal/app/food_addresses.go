package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// Delivery addresses (docs/designs/food-delivery-v1.md §6, §8.5). An order copies its address when it is
// placed, so editing or removing an address never changes an order.

const maxAddresses = 10

type addressRow struct {
	ID       int64
	PublicID string
	Label    string
	Flat     string
	Landmark string
	Area     string
	Lat, Lng float64
}

const addressCols = `id, public_id, label, flat, landmark, area, ST_Y(loc::geometry), ST_X(loc::geometry)`

func scanAddress(s interface{ Scan(...any) error }) (*addressRow, error) {
	var x addressRow
	if err := s.Scan(&x.ID, &x.PublicID, &x.Label, &x.Flat, &x.Landmark, &x.Area, &x.Lat, &x.Lng); err != nil {
		return nil, err
	}
	return &x, nil
}

func (x *addressRow) json() map[string]any {
	return map[string]any{"id": x.PublicID, "label": x.Label, "flat": x.Flat, "landmark": x.Landmark, "area": x.Area, "lat": x.Lat, "lng": x.Lng}
}

// ownAddress loads one of the user's own addresses. Somebody else's id is "not found".
func ownAddress(ctx context.Context, q rowQueryer, userID int64, publicID string) (*addressRow, error) {
	x, err := scanAddress(q.QueryRowContext(ctx, `SELECT `+addressCols+` FROM addresses
		WHERE public_id = $1 AND user_id = $2 AND archived_at IS NULL`, publicID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errf(http.StatusNotFound, "address_gone", "Choose your delivery address again.")
	}
	return x, err
}

// GET /v1/food/addresses
func (a *App) foodAddresses(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.QueryContext(r.Context(), `SELECT `+addressCols+` FROM addresses
		WHERE user_id = $1 AND archived_at IS NULL ORDER BY id DESC LIMIT $2`, currentUser(r).ID, maxAddresses)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		x, err := scanAddress(rows)
		if err != nil {
			return err
		}
		items = append(items, x.json())
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

// POST /v1/food/addresses {label, flat, landmark, area, lat, lng}
func (a *App) foodAddAddress(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("faddr:"+me.PublicID, 10, 10) {
		return errRate
	}
	var in struct {
		Label    string  `json:"label"`
		Flat     string  `json:"flat"`
		Landmark string  `json:"landmark"`
		Area     string  `json:"area"`
		Lat      float64 `json:"lat"`
		Lng      float64 `json:"lng"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	x := &addressRow{PublicID: newPublicID('a'), Label: in.Label, Flat: clean(in.Flat, 80), Landmark: clean(in.Landmark, 120),
		Area: clean(in.Area, 200), Lat: in.Lat, Lng: in.Lng}
	if x.Label == "" {
		x.Label = "home"
	}
	switch {
	case x.Label != "home" && x.Label != "work" && x.Label != "other":
		return badRequest("Choose Home, Work or Other.")
	case x.Flat == "":
		return badRequest("Add your house or flat number.")
	case len([]rune(x.Area)) < 2:
		return badRequest("Add your street or sector.")
	case !okLatLng(x.Lat, x.Lng) || (x.Lat == 0 && x.Lng == 0):
		return badRequest("Pin your address on the map.")
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The user row is the lock that keeps two parallel requests from passing the limit together.
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM addresses WHERE user_id = u.id AND archived_at IS NULL)
		FROM users u WHERE u.id = $1 FOR UPDATE`, me.ID).Scan(&count); err != nil {
		return err
	}
	if count >= maxAddresses {
		return conflict("too_many", "You can save up to 10 addresses. Remove one first.")
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO addresses (public_id, user_id, label, flat, landmark, area, loc)
		VALUES ($1, $2, $3, $4, $5, $6, ST_SetSRID(ST_MakePoint($7, $8), 4326)::geography) RETURNING id`,
		x.PublicID, me.ID, x.Label, x.Flat, x.Landmark, x.Area, x.Lng, x.Lat).Scan(&x.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	served, err := servedArea(ctx, a.db, x.Lat, x.Lng)
	if err != nil {
		return err
	}
	out := x.json()
	out["served"] = served != ""
	return ok(w, out)
}

// DELETE /v1/food/addresses/{id}: hidden, never deleted (orders point at it).
func (a *App) foodRemoveAddress(w http.ResponseWriter, r *http.Request) error {
	res, err := a.db.ExecContext(r.Context(), `UPDATE addresses SET archived_at = now(), updated_at = now()
		WHERE public_id = $1 AND user_id = $2 AND archived_at IS NULL`, chi.URLParam(r, "id"), currentUser(r).ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return ok(w, nil)
}
