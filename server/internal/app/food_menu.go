package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// Menu (docs/designs/food-delivery-v1.md §6, §9.2). A restaurant's own team manages categories and dishes.
// Three things are not theirs to decide: the commission (staff only, capped), the tax rate on a dish (it
// starts at the default food GST; NeighborDoor deposits that tax) and whether the restaurant may trade at
// all (its status).

type menuItemRow struct {
	ID            int64
	PublicID      string
	RestaurantID  int64
	CategoryID    int64
	Name          string
	Description   string
	PricePaise    int64
	IsVeg         bool
	Portion       string
	Photos        []string
	Available     bool
	CommissionBps sql.NullInt64
	GSTBps        int
	Tags          []string
}

const menuItemCols = `i.id, i.public_id, i.restaurant_id, i.category_id, i.name, i.description, i.price_paise, i.is_veg,
	i.portion, i.photos, i.available, i.commission_bps, i.gst_bps, i.tags`

func scanMenuItem(s interface{ Scan(...any) error }) (*menuItemRow, error) {
	var x menuItemRow
	err := s.Scan(&x.ID, &x.PublicID, &x.RestaurantID, &x.CategoryID, &x.Name, &x.Description, &x.PricePaise, &x.IsVeg,
		&x.Portion, pq.Array(&x.Photos), &x.Available, &x.CommissionBps, &x.GSTBps, pq.Array(&x.Tags))
	if err != nil {
		return nil, err
	}
	return &x, nil
}

// json is what customers see. It never carries commission or tax rates.
func (x *menuItemRow) json() map[string]any {
	return map[string]any{
		"id": x.PublicID, "name": x.Name, "description": x.Description, "pricePaise": x.PricePaise, "isVeg": x.IsVeg,
		"portion": x.Portion, "photos": strs(x.Photos), "available": x.Available, "tags": strs(x.Tags),
	}
}

// partnerJSON adds what the restaurant's own team may see.
func (x *menuItemRow) partnerJSON() map[string]any {
	j := x.json()
	j["gstBps"] = x.GSTBps
	if x.CommissionBps.Valid {
		j["commissionBps"] = x.CommissionBps.Int64
	} else {
		j["commissionBps"] = nil
	}
	return j
}

func strs(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

var tagRe = regexp.MustCompile(`^[a-z0-9][a-z0-9\-]{1,23}$`)

type menuItemIn struct {
	CategoryID  *string   `json:"categoryId"`
	Name        *string   `json:"name"`
	Description *string   `json:"description"`
	PricePaise  *int64    `json:"pricePaise"`
	IsVeg       *bool     `json:"isVeg"`
	Portion     *string   `json:"portion"`
	Photos      *[]string `json:"photos"`
	Tags        *[]string `json:"tags"`
}

// apply copies the sent fields onto x and validates the whole dish. The category is resolved by the caller.
func (in *menuItemIn) apply(x *menuItemRow) error {
	if in.Name != nil {
		x.Name = clean(*in.Name, 80)
	}
	if in.Description != nil {
		x.Description = clean(*in.Description, 300)
	}
	if in.PricePaise != nil {
		x.PricePaise = *in.PricePaise
	}
	if in.IsVeg != nil {
		x.IsVeg = *in.IsVeg
	}
	if in.Portion != nil {
		x.Portion = clean(*in.Portion, 60)
	}
	if in.Photos != nil {
		x.Photos = *in.Photos
	}
	if in.Tags != nil {
		x.Tags = nil
		for _, t := range *in.Tags {
			x.Tags = append(x.Tags, strings.ToLower(strings.TrimSpace(t)))
		}
	}
	switch {
	case len([]rune(x.Name)) < 2:
		return badRequest("Add the dish's name.")
	case len([]rune(x.Portion)) < 2:
		return badRequest("Tell customers how much they get, for example '250 g · serves 1'.")
	case x.PricePaise < 100 || x.PricePaise > 5_000_000:
		return badRequest("The price must be between ₹1 and ₹50,000.")
	case x.GSTBps < 0 || x.GSTBps > maxGSTBps:
		return badRequest("GST must be between 0% and 28%.")
	case len(x.Photos) > 6:
		return badRequest("A dish can have up to 6 photos.")
	case len(x.Tags) > 12:
		return badRequest("A dish can have up to 12 tags.")
	}
	for _, p := range x.Photos {
		if !uploadIDRe.MatchString(p) {
			return badRequest("One of the photos could not be used. Upload it again.")
		}
	}
	for _, t := range x.Tags {
		if !tagRe.MatchString(t) {
			return badRequest("Tags are short words like 'spicy' or 'biryani'.")
		}
	}
	return nil
}

// partnerRestaurant loads the caller's restaurant (404 for anyone who is not on its team) and applies the
// per-user rate limit for menu changes.
func (a *App) partnerRestaurant(r *http.Request, q rowQueryer, lock, write bool) (*restaurantRow, error) {
	me := currentUser(r)
	if write && !a.rl.allow("menu:"+me.PublicID, 30, 60) {
		return nil, errRate
	}
	return restaurantForStaff(r.Context(), q, me.ID, chi.URLParam(r, "id"), lock)
}

// menuPhotos accepts the photos that are new on a dish: the caller must have uploaded each one. They then
// become public, because every customer sees a menu. Photos already on the dish stay as they are.
func (a *App) menuPhotos(ctx context.Context, tx *sql.Tx, uid int64, before, after []string) error {
	old := map[string]bool{}
	for _, p := range before {
		old[p] = true
	}
	var added []string
	for _, p := range after {
		if !old[p] {
			added = append(added, p)
		}
	}
	if len(uniq(after)) != len(after) {
		return badRequest("The same photo is on this dish twice.")
	}
	if len(added) == 0 {
		return nil
	}
	if err := a.ownPhotos(ctx, uid, added); err != nil {
		return err
	}
	return markUsed(ctx, tx, uid, added, true)
}

func loadMenuItem(ctx context.Context, q rowQueryer, restaurantID int64, publicID string, lock bool) (*menuItemRow, error) {
	query := `SELECT ` + menuItemCols + ` FROM menu_items i WHERE i.public_id = $1 AND i.restaurant_id = $2 AND i.archived_at IS NULL`
	if lock {
		query += ` FOR UPDATE`
	}
	x, err := scanMenuItem(q.QueryRowContext(ctx, query, publicID, restaurantID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return x, err
}

// loadMenu returns a restaurant's categories with their dishes, in menu order. Empty categories are kept
// for the restaurant's team and dropped for customers.
func loadMenu(ctx context.Context, q queryer, restaurantID int64, partner bool) ([]map[string]any, error) {
	catRows, err := q.QueryContext(ctx, `SELECT id, public_id, name FROM menu_categories
		WHERE restaurant_id = $1 AND archived_at IS NULL ORDER BY sort, id`, restaurantID)
	if err != nil {
		return nil, err
	}
	defer catRows.Close()
	cats := []map[string]any{}
	byID := map[int64]int{}
	for catRows.Next() {
		var id int64
		var pid, name string
		if err := catRows.Scan(&id, &pid, &name); err != nil {
			return nil, err
		}
		byID[id] = len(cats)
		cats = append(cats, map[string]any{"id": pid, "name": name, "items": []map[string]any{}})
	}
	if err := catRows.Err(); err != nil {
		return nil, err
	}
	itemRows, err := q.QueryContext(ctx, `SELECT `+menuItemCols+` FROM menu_items i
		WHERE i.restaurant_id = $1 AND i.archived_at IS NULL ORDER BY i.id`, restaurantID)
	if err != nil {
		return nil, err
	}
	defer itemRows.Close()
	for itemRows.Next() {
		x, err := scanMenuItem(itemRows)
		if err != nil {
			return nil, err
		}
		at, known := byID[x.CategoryID]
		if !known {
			continue // its category was archived
		}
		j := x.json()
		if partner {
			j = x.partnerJSON()
		}
		cats[at]["items"] = append(cats[at]["items"].([]map[string]any), j)
	}
	if err := itemRows.Err(); err != nil {
		return nil, err
	}
	if partner {
		return cats, nil
	}
	shown := cats[:0]
	for _, c := range cats {
		if len(c["items"].([]map[string]any)) > 0 {
			shown = append(shown, c)
		}
	}
	return shown, nil
}

// GET /v1/food/partner/restaurants/{id}/menu
func (a *App) partnerMenu(w http.ResponseWriter, r *http.Request) error {
	x, err := a.partnerRestaurant(r, a.db, false, false)
	if err != nil {
		return err
	}
	cats, err := loadMenu(r.Context(), a.db, x.ID, true)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"restaurant": x.adminJSON(), "categories": cats})
}

// POST /v1/food/partner/restaurants/{id}/categories {name}
func (a *App) partnerCreateCategory(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	name := clean(in.Name, 40)
	if len([]rune(name)) < 2 {
		return badRequest("Give the category a name, like 'Snacks'.")
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	x, err := a.partnerRestaurant(r, tx, true, true)
	if err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM menu_categories WHERE restaurant_id = $1 AND archived_at IS NULL`, x.ID).Scan(&count); err != nil {
		return err
	}
	if count >= 40 {
		return conflict("too_many", "A menu can have up to 40 categories.")
	}
	id := newPublicID('m')
	if _, err := tx.ExecContext(ctx, `INSERT INTO menu_categories (public_id, restaurant_id, name, sort) VALUES ($1, $2, $3, $4)`, id, x.ID, name, count); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"id": id, "name": name, "items": []any{}})
}

const maxMenuItems = 500

// POST /v1/food/partner/restaurants/{id}/items
func (a *App) partnerCreateItem(w http.ResponseWriter, r *http.Request) error {
	var in menuItemIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.CategoryID == nil || in.IsVeg == nil {
		return badRequest("Choose a category and say whether the dish is veg.")
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rest, err := a.partnerRestaurant(r, tx, true, true)
	if err != nil {
		return err
	}
	settings, err := loadFoodSettings(ctx, tx, false)
	if err != nil {
		return err
	}
	x := &menuItemRow{PublicID: newPublicID('i'), RestaurantID: rest.ID, Available: true, GSTBps: settings.DefaultFoodGSTBps}
	if err := in.apply(x); err != nil {
		return err
	}
	if err := a.menuPhotos(ctx, tx, currentUser(r).ID, nil, x.Photos); err != nil {
		return err
	}
	if x.CategoryID, err = categoryID(ctx, tx, rest.ID, *in.CategoryID); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM menu_items WHERE restaurant_id = $1 AND archived_at IS NULL`, rest.ID).Scan(&count); err != nil {
		return err
	}
	if count >= maxMenuItems {
		return conflict("too_many", "A menu can have up to 500 dishes.")
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO menu_items (public_id, restaurant_id, category_id, name, description, price_paise, is_veg, portion, photos, gst_bps, tags, search_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
		x.PublicID, x.RestaurantID, x.CategoryID, x.Name, x.Description, x.PricePaise, x.IsVeg, x.Portion,
		pq.Array(strs(x.Photos)), x.GSTBps, pq.Array(strs(x.Tags)), foodItemSearchKey(x.Name, x.Description, x.Tags)).Scan(&x.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, x.partnerJSON())
}

func categoryID(ctx context.Context, q rowQueryer, restaurantID int64, publicID string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM menu_categories WHERE public_id = $1 AND restaurant_id = $2 AND archived_at IS NULL`,
		publicID, restaurantID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, badRequest("Choose one of your menu's categories.")
	}
	return id, err
}

// PATCH /v1/food/partner/restaurants/{id}/items/{itemId}
func (a *App) partnerUpdateItem(w http.ResponseWriter, r *http.Request) error {
	var in menuItemIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rest, err := a.partnerRestaurant(r, tx, false, true)
	if err != nil {
		return err
	}
	x, err := loadMenuItem(ctx, tx, rest.ID, chi.URLParam(r, "itemId"), true)
	if err != nil {
		return err
	}
	photosBefore := x.Photos
	if err := in.apply(x); err != nil {
		return err
	}
	if err := a.menuPhotos(ctx, tx, currentUser(r).ID, photosBefore, x.Photos); err != nil {
		return err
	}
	if in.CategoryID != nil {
		if x.CategoryID, err = categoryID(ctx, tx, rest.ID, *in.CategoryID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE menu_items SET category_id = $2, name = $3, description = $4, price_paise = $5, is_veg = $6,
		portion = $7, photos = $8, gst_bps = $9, tags = $10, search_key = $11, updated_at = now() WHERE id = $1`,
		x.ID, x.CategoryID, x.Name, x.Description, x.PricePaise, x.IsVeg, x.Portion, pq.Array(strs(x.Photos)), x.GSTBps, pq.Array(strs(x.Tags)),
		foodItemSearchKey(x.Name, x.Description, x.Tags)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, x.partnerJSON())
}

// PUT /v1/food/partner/restaurants/{id}/items/{itemId}/available {available}
func (a *App) partnerItemAvailable(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Available *bool `json:"available"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Available == nil {
		return badRequest("Say whether the dish is available.")
	}
	ctx := r.Context()
	rest, err := a.partnerRestaurant(r, a.db, false, true)
	if err != nil {
		return err
	}
	res, err := a.db.ExecContext(ctx, `UPDATE menu_items SET available = $3, updated_at = now()
		WHERE public_id = $1 AND restaurant_id = $2 AND archived_at IS NULL`, chi.URLParam(r, "itemId"), rest.ID, *in.Available)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return ok(w, map[string]any{"id": chi.URLParam(r, "itemId"), "available": *in.Available})
}

// DELETE /v1/food/partner/restaurants/{id}/items/{itemId}: the dish is archived, never deleted, so old
// orders keep pointing at it.
func (a *App) partnerArchiveItem(w http.ResponseWriter, r *http.Request) error {
	rest, err := a.partnerRestaurant(r, a.db, false, true)
	if err != nil {
		return err
	}
	res, err := a.db.ExecContext(r.Context(), `UPDATE menu_items SET archived_at = now(), available = false, updated_at = now()
		WHERE public_id = $1 AND restaurant_id = $2 AND archived_at IS NULL`, chi.URLParam(r, "itemId"), rest.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return ok(w, map[string]any{"ok": true})
}

// PUT /v1/food/partner/restaurants/{id}/open {open}: the kitchen's own on/off switch.
func (a *App) partnerSetOpen(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Open *bool `json:"open"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Open == nil {
		return badRequest("Say whether the kitchen is open.")
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	x, err := a.partnerRestaurant(r, tx, true, true)
	if err != nil {
		return err
	}
	if *in.Open && x.Status != "live" {
		return conflict("not_live", "Your restaurant isn't live on NeighborDoor yet.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE restaurants SET is_open = $2, updated_at = now() WHERE id = $1`, x.ID, *in.Open); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"isOpen": *in.Open})
}

// PATCH /v1/admin/food/restaurants/{id}/items/{itemId}/commission {commissionBps|null, reason}
func (a *App) adminItemCommission(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	var in struct {
		CommissionBps *int   `json:"commissionBps"`
		Reason        string `json:"reason"`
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
	rest, err := loadRestaurant(ctx, tx, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	settings, err := loadFoodSettings(ctx, tx, false)
	if err != nil {
		return err
	}
	x, err := loadMenuItem(ctx, tx, rest.ID, chi.URLParam(r, "itemId"), true)
	if err != nil {
		return err
	}
	before := x.partnerJSON()["commissionBps"]
	x.CommissionBps = sql.NullInt64{}
	if in.CommissionBps != nil {
		if *in.CommissionBps < 0 || *in.CommissionBps > settings.CommissionCapBps {
			return badRequest("Commission can't be more than " + bpsText(settings.CommissionCapBps) + ".")
		}
		x.CommissionBps = sql.NullInt64{Int64: int64(*in.CommissionBps), Valid: true}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE menu_items SET commission_bps = $2, updated_at = now() WHERE id = $1`, x.ID, x.CommissionBps); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.item.commission", x.PublicID, map[string]any{"restaurant": rest.PublicID,
		"before": before, "after": x.partnerJSON()["commissionBps"], "reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, x.partnerJSON())
}
