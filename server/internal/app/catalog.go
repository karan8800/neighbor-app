package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// The NeighborDoor catalogue: staff list each product once (photos, name, unit, one fixed price for customers
// and the shop's share), then give it to shops. A shop's copy is an ordinary products row with catalog_id set,
// so the bazaar, cart and orders work unchanged; every catalogue change is copied to the shops' rows in the same
// transaction. Sellers only switch their copy in and out of stock.

var errCatalogItem = conflict("catalog_item", "This product comes from the NeighborDoor catalogue. You can switch it in or out of stock; ask NeighborDoor to change anything else.")

const (
	catalogMaxPerCall = 100
	shopMaxProducts   = 2000 // as for products a seller adds
)

type catalogRow struct {
	ID                                       int64
	PublicID, Name, Brand, Details, Category string
	Unit, Status                             string
	Price, ShopPrice                         int
	MRP                                      sql.NullInt64
	Photos                                   []string
	Shops                                    int
	CreatedAt, UpdatedAt                     time.Time
}

const catalogCols = `c.id, c.public_id, c.name, c.brand, c.details, c.category, c.unit, c.status, c.price, c.shop_price, c.mrp, c.photos,
	c.created_at, c.updated_at, (SELECT count(*) FROM products p WHERE p.catalog_id = c.id AND p.status <> 'removed')`

func scanCatalog(row interface{ Scan(...any) error }) (*catalogRow, error) {
	var c catalogRow
	err := row.Scan(&c.ID, &c.PublicID, &c.Name, &c.Brand, &c.Details, &c.Category, &c.Unit, &c.Status, &c.Price, &c.ShopPrice, &c.MRP,
		pq.Array(&c.Photos), &c.CreatedAt, &c.UpdatedAt, &c.Shops)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return &c, err
}

func (c *catalogRow) json() map[string]any {
	m := map[string]any{"id": c.PublicID, "name": c.Name, "brand": c.Brand, "details": c.Details, "category": c.Category, "unit": c.Unit,
		"status": c.Status, "price": c.Price, "shopPrice": c.ShopPrice, "mrp": nil, "photos": c.Photos, "photo": "", "shops": c.Shops,
		"createdAt": c.CreatedAt.UnixMilli(), "updatedAt": c.UpdatedAt.UnixMilli()}
	if c.MRP.Valid {
		m["mrp"] = c.MRP.Int64
	}
	if len(c.Photos) > 0 {
		m["photo"] = c.Photos[0]
	}
	return m
}

type catalogIn struct {
	Action    string   `json:"action"`
	Name      string   `json:"name"`
	Brand     string   `json:"brand"`
	Details   string   `json:"details"`
	Category  string   `json:"category"`
	Unit      string   `json:"unit"`
	Price     int      `json:"price"`
	ShopPrice int      `json:"shopPrice"`
	MRP       int      `json:"mrp"`
	Photos    []string `json:"photos"`
	Items     []string `json:"items"`
	UpdatedAt int64    `json:"updatedAt"` // edit: when the editor's screen loaded the item (0 = don't check)
	Reason    string   `json:"reason"`
}

func (a *App) cleanCatalog(r *http.Request, in catalogIn) (catalogIn, error) {
	in.Name, in.Brand, in.Details, in.Unit = clean(in.Name, 80), clean(in.Brand, 40), clean(in.Details, 600), clean(in.Unit, 24)
	switch {
	case utf8.RuneCountInString(in.Name) < 2:
		return in, badRequest("Write the product's name.")
	case !shopCategories[in.Category]:
		return in, badRequest("Pick a category.")
	case in.Price < 1 || in.Price > 500000:
		return in, badRequest("Set a price between ₹1 and ₹5,00,000.")
	case in.ShopPrice < 1 || in.ShopPrice > in.Price:
		return in, badRequest("The shop's share must be between ₹1 and the price.")
	case in.MRP != 0 && (in.MRP < in.Price || in.MRP > 500000):
		return in, badRequest("The MRP can't be less than the price.")
	case len(in.Photos) < 1 || len(in.Photos) > shopMaxPhotos:
		return in, badRequest(fmt.Sprintf("Add 1 to %d photos.", shopMaxPhotos))
	}
	return in, nil
}

// catalogPhotos: photos the product already has may stay (another staff member may have added them); every new
// photo must be one the editor uploaded.
func (a *App) catalogPhotos(r *http.Request, photos, keep []string) error {
	if len(uniq(photos)) != len(photos) {
		return badRequest("Use photos you uploaded yourself.")
	}
	had := map[string]bool{}
	for _, id := range keep {
		had[id] = true
	}
	var fresh []string
	for _, id := range photos {
		if !had[id] {
			fresh = append(fresh, id)
		}
	}
	return a.ownPhotos(r.Context(), currentUser(r).ID, fresh)
}

func (a *App) catalogWriteGate(r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_orders"); err != nil {
		return err
	}
	if !a.rl.allow(fmt.Sprintf("admin-catalog:%d", currentUser(r).ID), 60, 120) {
		return errRate
	}
	return nil
}

// catalogue ids are c_ + 16 base32 letters (newPublicID); anything else is not one, so it is never sent to the database
var catalogIDRe = regexp.MustCompile(`^c_[a-z2-7]{16}$`)

func catalogID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "id")
	if !catalogIDRe.MatchString(id) {
		return "", errNotFound
	}
	return id, nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// adminCatalog: GET /v1/admin/catalog?q&cat&status&limit&offset — newest first; q forgives Hinglish spellings.
func (a *App) adminCatalog(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	qv := r.URL.Query()
	q := strings.ToLower(clean(qv.Get("q"), 80))
	key := searchKey(q, "", "")
	cat, status := qv.Get("cat"), qv.Get("status")
	if !shopCategories[cat] {
		cat = ""
	}
	if status != "active" && status != "hidden" {
		status = ""
	}
	limit, _ := strconv.Atoi(qv.Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 25
	}
	offset, _ := strconv.Atoi(qv.Get("offset"))
	if offset < 0 || offset > 100000 {
		offset = 0
	}
	where := `($1 = '' OR lower(c.name) LIKE '%' || $1 || '%' OR lower(c.brand) LIKE '%' || $1 || '%'
			OR ($2 <> '' AND (c.search_key LIKE '%' || $2 || '%' OR c.search_key % $2)))
		AND ($3 = '' OR c.category = $3) AND ($4 = '' OR c.status = $4)`
	ctx := r.Context()
	var total int
	if err := a.db.QueryRowContext(ctx, `SELECT count(*) FROM catalog_items c WHERE `+where, likeEscaper.Replace(q), likeEscaper.Replace(key), cat, status).Scan(&total); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(ctx, `SELECT `+catalogCols+` FROM catalog_items c WHERE `+where+` ORDER BY c.id DESC LIMIT $5 OFFSET $6`,
		likeEscaper.Replace(q), likeEscaper.Replace(key), cat, status, limit, offset)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		c, err := scanCatalog(rows)
		if err != nil {
			return err
		}
		items = append(items, c.json())
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

// adminCreateCatalog: POST /v1/admin/catalog — one new catalogue product.
func (a *App) adminCreateCatalog(w http.ResponseWriter, r *http.Request) error {
	if err := a.catalogWriteGate(r); err != nil {
		return err
	}
	var in catalogIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	if in, err = a.cleanCatalog(r, in); err != nil {
		return err
	}
	if err := a.catalogPhotos(r, in.Photos, nil); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_orders"); err != nil {
		return err
	}
	var id int64
	pub := newPublicID('c')
	if err := tx.QueryRowContext(ctx, `INSERT INTO catalog_items (public_id, name, brand, details, category, unit, price, shop_price, mrp, photos, search_key, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
		pub, in.Name, in.Brand, in.Details, in.Category, in.Unit, in.Price, in.ShopPrice, nullPositive(in.MRP), pq.Array(in.Photos),
		searchKey(in.Name, in.Brand, in.Category), currentUser(r).ID).Scan(&id); err != nil {
		return err
	}
	if err := markUsed(ctx, tx, currentUser(r).ID, in.Photos, true); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "catalog.create", pub, map[string]any{"reason": reason, "after": catalogAudit(in)}); err != nil {
		return err
	}
	c, err := scanCatalog(tx.QueryRowContext(ctx, `SELECT `+catalogCols+` FROM catalog_items c WHERE c.id = $1`, id))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"item": c.json()})
}

func catalogAudit(in catalogIn) map[string]any {
	return map[string]any{"name": in.Name, "brand": in.Brand, "unit": in.Unit, "category": in.Category, "price": in.Price,
		"shopPrice": in.ShopPrice, "mrp": in.MRP, "photos": in.Photos}
}

// adminCatalogItem: GET /v1/admin/catalog/{id} — the item and the shops that carry it.
func (a *App) adminCatalogItem(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	pub, err := catalogID(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	c, err := scanCatalog(a.db.QueryRowContext(ctx, `SELECT `+catalogCols+` FROM catalog_items c WHERE c.public_id = $1`, pub))
	if err != nil {
		return err
	}
	rows, err := a.db.QueryContext(ctx, `SELECT s.shop_type || '-' || s.shop_no, s.name, s.area, COALESCE('SP' || st.number, ''), p.in_stock AND (p.stock IS NULL OR p.stock > 0), p.status
		FROM products p JOIN shops s ON s.id = p.shop_id LEFT JOIN stores st ON st.id = s.store_id
		WHERE p.catalog_id = $1 AND p.status <> 'removed' ORDER BY s.shop_no LIMIT 500`, c.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	shops := []map[string]any{}
	for rows.Next() {
		var code, name, area, store, status string
		var inStock bool
		if err := rows.Scan(&code, &name, &area, &store, &inStock, &status); err != nil {
			return err
		}
		shops = append(shops, map[string]any{"code": code, "name": name, "area": area, "store": store, "inStock": inStock, "status": status})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"item": c.json(), "shops": shops})
}

// adminCatalogAction: POST /v1/admin/catalog/{id} — edit, hide or unhide; every shop's copy follows.
func (a *App) adminCatalogAction(w http.ResponseWriter, r *http.Request) error {
	if err := a.catalogWriteGate(r); err != nil {
		return err
	}
	var in catalogIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	pub, err := catalogID(r)
	if err != nil {
		return err
	}
	switch in.Action {
	case "edit":
		if in, err = a.cleanCatalog(r, in); err != nil {
			return err
		}
	case "hide", "unhide":
	default:
		return badRequest("Unknown catalogue action.")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_orders"); err != nil {
		return err
	}
	c, err := scanCatalog(tx.QueryRowContext(ctx, `SELECT `+catalogCols+` FROM catalog_items c WHERE c.public_id = $1 FOR UPDATE OF c`, pub))
	if err != nil {
		return err
	}
	detail := map[string]any{"reason": reason}
	switch in.Action {
	case "edit":
		if in.UpdatedAt != 0 && in.UpdatedAt != c.UpdatedAt.UnixMilli() {
			return conflict("stale", "Someone changed this product meanwhile. Open it again to see the latest, then make your change.")
		}
		if err := a.catalogPhotos(r, in.Photos, c.Photos); err != nil {
			return err
		}
		key := searchKey(in.Name, in.Brand, in.Category)
		if _, err := tx.ExecContext(ctx, `UPDATE catalog_items SET name = $2, brand = $3, details = $4, category = $5, unit = $6, price = $7,
			shop_price = $8, mrp = $9, photos = $10, search_key = $11, updated_at = now() WHERE id = $1`,
			c.ID, in.Name, in.Brand, in.Details, in.Category, in.Unit, in.Price, in.ShopPrice, nullPositive(in.MRP), pq.Array(in.Photos), key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE products SET name = $2, brand = $3, details = $4, category = $5, unit = $6, price = $7,
			shop_price = $8, mrp = $9, photos = $10, search_key = $11, updated_at = now() WHERE catalog_id = $1`,
			c.ID, in.Name, in.Brand, in.Details, in.Category, in.Unit, in.Price, in.ShopPrice, nullPositive(in.MRP), pq.Array(in.Photos), key); err != nil {
			return err
		}
		if err := markUsed(ctx, tx, currentUser(r).ID, in.Photos, true); err != nil {
			return err
		}
		detail["before"] = map[string]any{"name": c.Name, "brand": c.Brand, "unit": c.Unit, "category": c.Category, "price": c.Price,
			"shopPrice": c.ShopPrice, "mrp": c.MRP.Int64, "photos": c.Photos}
		detail["after"] = catalogAudit(in)
	case "hide", "unhide":
		from, to := "active", "hidden"
		if in.Action == "unhide" {
			from, to = to, from
		}
		if c.Status != from {
			return conflict("same_status", fmt.Sprintf("This product is already %s.", c.Status))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE catalog_items SET status = $2, updated_at = now() WHERE id = $1`, c.ID, to); err != nil {
			return err
		}
		// shops' copies go with it; copies taken off a shop (removed) stay removed
		res, err := tx.ExecContext(ctx, `UPDATE products SET status = $3, updated_at = now() WHERE catalog_id = $1 AND status = $2`, c.ID, from, to)
		if err != nil {
			return err
		}
		if detail["copies"], err = res.RowsAffected(); err != nil {
			return err
		}
	}
	if err := a.auditTx(r, tx, "catalog."+in.Action, c.PublicID, detail); err != nil {
		return err
	}
	if c, err = scanCatalog(tx.QueryRowContext(ctx, `SELECT `+catalogCols+` FROM catalog_items c WHERE c.id = $1`, c.ID)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"item": c.json()})
}

// lockShopByCode finds a shop by its NeighborDoor code ("G-1001", any spelling) and locks its row.
func lockShopByCode(r *http.Request, tx *sql.Tx, raw string) (id int64, code, status string, err error) {
	code, no, _ := parseShopCode(raw)
	if code == "" {
		return 0, "", "", errNotFound
	}
	err = tx.QueryRowContext(r.Context(), `SELECT id, status FROM shops WHERE shop_no = $1 AND shop_type || '-' || shop_no = $2 FOR NO KEY UPDATE`, no, code).Scan(&id, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", "", errf(http.StatusNotFound, "no_shop", fmt.Sprintf("No shop has the code %s.", code))
	}
	return id, code, status, err
}

// adminShopCatalog: GET /v1/admin/shops/{code}/catalog — the catalogue products a shop carries.
func (a *App) adminShopCatalog(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	code, no, _ := parseShopCode(chi.URLParam(r, "code"))
	if code == "" {
		return errNotFound
	}
	ctx := r.Context()
	var shopID int64
	err := a.db.QueryRowContext(ctx, `SELECT id FROM shops WHERE shop_no = $1 AND shop_type || '-' || shop_no = $2`, no, code).Scan(&shopID)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	rows, err := a.db.QueryContext(ctx, `SELECT c.public_id, p.name, p.unit, p.price, p.in_stock AND (p.stock IS NULL OR p.stock > 0), p.status, COALESCE(p.photos[1], '')
		FROM products p JOIN catalog_items c ON c.id = p.catalog_id
		WHERE p.shop_id = $1 AND p.status <> 'removed' ORDER BY p.name LIMIT 2000`, shopID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, name, unit, status, photo string
		var price int
		var inStock bool
		if err := rows.Scan(&id, &name, &unit, &price, &inStock, &status, &photo); err != nil {
			return err
		}
		items = append(items, map[string]any{"id": id, "name": name, "unit": unit, "price": price, "inStock": inStock && status == "active", "status": status, "photo": photo})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"shop": code, "items": items})
}

// adminShopCatalogAction: POST /v1/admin/shops/{code}/catalog {action: add|remove, items, reason} — gives catalogue
// products to a shop (a copy in its product list, in stock) or takes them off it. Giving one twice changes nothing;
// giving it again after taking it off brings back the same product.
func (a *App) adminShopCatalogAction(w http.ResponseWriter, r *http.Request) error {
	if err := a.catalogWriteGate(r); err != nil {
		return err
	}
	var in catalogIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	if in.Action != "add" && in.Action != "remove" {
		return badRequest("Unknown catalogue action.")
	}
	seen, ids := map[string]bool{}, []string{}
	for _, id := range in.Items {
		if !catalogIDRe.MatchString(id) {
			return errf(http.StatusNotFound, "no_item", "One of these products is not in the catalogue any more. Refresh and try again.")
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(in.Items) == 0 || len(in.Items) > catalogMaxPerCall {
		return badRequest(fmt.Sprintf("Pick 1 to %d products at a time.", catalogMaxPerCall))
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_orders"); err != nil {
		return err
	}
	shopID, code, status, err := lockShopByCode(r, tx, chi.URLParam(r, "code"))
	if err != nil {
		return err
	}
	// the items, locked against a catalogue edit or hide meanwhile
	var itemIDs []int64
	var hidden []string
	rows, err := tx.QueryContext(ctx, `SELECT id, public_id, status FROM catalog_items WHERE public_id = ANY($1) ORDER BY id FOR SHARE`, pq.Array(ids))
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var pub, st string
		if err := rows.Scan(&id, &pub, &st); err != nil {
			rows.Close()
			return err
		}
		itemIDs = append(itemIDs, id)
		if st != "active" {
			hidden = append(hidden, pub)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(itemIDs) != len(ids) {
		return errf(http.StatusNotFound, "no_item", "One of these products is not in the catalogue any more. Refresh and try again.")
	}
	var res sql.Result
	if in.Action == "add" {
		switch {
		case status != "active":
			return conflict("shop_closed", fmt.Sprintf("%s is closed or hidden, so it can't get products.", code))
		case len(hidden) > 0:
			return conflict("item_hidden", "One of these products is hidden in the catalogue. Unhide it first.")
		}
		var have, fresh int // products the shop lists, and how many of these items it doesn't list yet
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM products WHERE shop_id = $1 AND status <> 'removed'),
				(SELECT count(*) FROM unnest($2::bigint[]) AS n(id) WHERE NOT EXISTS
					(SELECT 1 FROM products p WHERE p.shop_id = $1 AND p.catalog_id = n.id AND p.status <> 'removed'))`,
			shopID, pq.Array(itemIDs)).Scan(&have, &fresh); err != nil {
			return err
		}
		if have+fresh > shopMaxProducts {
			return conflict("too_many", "A shop can list up to 2,000 products. Take some off first.")
		}
		pubs := make([]string, len(itemIDs)) // product ids like a seller's own products (used only for new copies)
		for i := range pubs {
			pubs[i] = newPublicID('g')
		}
		// one statement: new copies are inserted, removed copies come back (refreshed), live copies stay as they are
		res, err = tx.ExecContext(ctx, `INSERT INTO products AS p (public_id, shop_id, name, brand, details, category, unit, price, shop_price, mrp,
				in_stock, photos, search_key, catalog_id)
			SELECT n.pub, $1, c.name, c.brand, c.details, c.category, c.unit, c.price, c.shop_price, c.mrp, TRUE, c.photos, c.search_key, c.id
			FROM unnest($2::bigint[], $3::text[]) AS n(id, pub) JOIN catalog_items c ON c.id = n.id
			ON CONFLICT (shop_id, catalog_id) WHERE catalog_id IS NOT NULL DO UPDATE SET status = 'active', in_stock = TRUE, stock = NULL,
				name = EXCLUDED.name, brand = EXCLUDED.brand, details = EXCLUDED.details, category = EXCLUDED.category, unit = EXCLUDED.unit,
				price = EXCLUDED.price, shop_price = EXCLUDED.shop_price, mrp = EXCLUDED.mrp, photos = EXCLUDED.photos,
				search_key = EXCLUDED.search_key, updated_at = now()
			WHERE p.status = 'removed'`, shopID, pq.Array(itemIDs), pq.Array(pubs))
	} else {
		res, err = tx.ExecContext(ctx, `UPDATE products SET status = 'removed', updated_at = now()
			WHERE shop_id = $1 AND catalog_id = ANY($2) AND status <> 'removed'`, shopID, pq.Array(itemIDs))
	}
	if err != nil {
		return err
	}
	changed, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "catalog.shop-"+in.Action, code, map[string]any{"reason": reason, "items": ids, "changed": changed}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"shop": code, "changed": changed})
}
