package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// The neighbourhood bazaar: anyone can open a shop and list products; customers see shops within
// 3 km of their current point (5 km when nothing is that close) and search their products by name,
// brand or category, typo-tolerant, nearest and in-stock first. Buying comes in phase 2.

const (
	bazaarRadius     = 3000.0 // metres
	bazaarWideRadius = 5000.0
	shopMaxPhotos    = 6
	shopPageSize     = 40
)

// One list for shops and products; the clients show friendly labels.
var shopCategories = set("grocery", "fruits-veg", "dairy-bakery", "snacks-drinks", "meat-fish", "pharmacy",
	"personal-care", "home-kitchen", "electronics", "mobiles", "fashion", "stationery", "pet", "restaurant", "other")

var searchWord = regexp.MustCompile(`[\p{L}\p{N}]+`)

// ---------- seller: my shop ----------

type shopIn struct {
	Type     string  `json:"type"` // shop type code (shop_types.go); apps before shop codes send only Category
	Name     string  `json:"name"`
	About    string  `json:"about"`
	Category string  `json:"category"`
	Address  string  `json:"address"`
	Area     string  `json:"area"`
	Hours    string  `json:"hours"`
	Logo     string  `json:"logo"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	IsOpen   *bool   `json:"isOpen"`
}

const shopCols = `s.id, s.public_id, s.owner_id, s.name, s.about, s.category, s.area, s.address, ST_Y(s.loc::geometry), ST_X(s.loc::geometry),
	s.hours, s.logo, s.is_open, s.status, s.verification, s.created_at, s.shop_type, s.shop_no`

type shopRow struct {
	ID, OwnerID                                    int64
	PublicID, Name, About, Category, Area, Address string
	Lat, Lng                                       float64
	Hours, Logo, Status, Verification              string
	IsOpen                                         bool
	CreatedAt                                      time.Time
	Type                                           string // shop type code, e.g. "G"
	No                                             int64  // the shop's number: unique, never changes
}

func scanShop(sc rowScanner, extra ...any) (*shopRow, error) {
	s := &shopRow{}
	err := sc.Scan(append([]any{&s.ID, &s.PublicID, &s.OwnerID, &s.Name, &s.About, &s.Category, &s.Area, &s.Address, &s.Lat, &s.Lng,
		&s.Hours, &s.Logo, &s.IsOpen, &s.Status, &s.Verification, &s.CreatedAt, &s.Type, &s.No}, extra...)...)
	return s, err
}

func (s *shopRow) json() map[string]any {
	return map[string]any{"id": s.PublicID, "name": s.Name, "about": s.About, "category": s.Category, "area": s.Area,
		"address": s.Address, "hours": s.Hours, "logo": s.Logo, "isOpen": s.IsOpen, "status": s.Status,
		"verification": s.Verification, "createdAt": s.CreatedAt.UnixMilli(),
		"type": s.Type, "number": s.No, "code": shopCode(s.Type, s.No)}
}

func (a *App) myShop(ctx context.Context, q queryer, uid int64) (*shopRow, error) {
	s, err := scanShop(q.QueryRowContext(ctx, `SELECT `+shopCols+` FROM shops s WHERE s.owner_id = $1`, uid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

func (a *App) getMyShop(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	s, err := a.myShop(ctx, a.db, me.ID)
	if err != nil || s == nil {
		if err == nil {
			return ok(w, map[string]any{"shop": nil})
		}
		return err
	}
	var products, live int
	if err := a.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE status <> 'removed'), count(*) FILTER (WHERE status = 'active' AND in_stock)
		FROM products WHERE shop_id = $1`, s.ID).Scan(&products, &live); err != nil {
		return err
	}
	out := s.json()
	out["lat"], out["lng"], out["products"], out["live"] = s.Lat, s.Lng, products, live
	return ok(w, map[string]any{"shop": out})
}

// putMyShop opens the account's shop (becoming a seller) or edits it.
func (a *App) putMyShop(w http.ResponseWriter, r *http.Request) error {
	var in shopIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if me.Paused {
		return errPaused
	}
	name, about, address, hours, area := clean(in.Name, 60), clean(in.About, 300), clean(in.Address, 200), clean(in.Hours, 60), clean(in.Area, 80)
	// The type decides the shop's code and its products' default category. An app from before shop codes
	// sends only the category: a new shop then gets the matching type, an existing one keeps its type.
	typ, setType := strings.ToUpper(strings.TrimSpace(in.Type)), in.Type != ""
	category := in.Category
	if setType {
		if _, known := shopTypes[typ]; !known {
			return badRequest("Pick what kind of shop this is.")
		}
		category = shopTypes[typ]
	} else {
		typ = categoryShopType[category]
	}
	switch {
	case utf8.RuneCountInString(name) < 2:
		return badRequest("Give your shop a name.")
	case !shopCategories[category]:
		return badRequest("Pick what kind of shop this is.")
	case !okLatLng(in.Lat, in.Lng):
		return badRequest("Set your shop's location on the map.")
	case address == "":
		return badRequest("Add your shop's address, so riders and customers can find it.")
	}
	if !a.rl.allow(fmt.Sprintf("shop:%d", me.ID), 10, 10) {
		return errRate
	}
	if in.Logo != "" {
		if err := a.ownPhotos(ctx, me.ID, []string{in.Logo}); err != nil {
			return err
		}
	}
	isOpen := in.IsOpen == nil || *in.IsOpen
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A shop in a NeighborDoor store keeps its code (written on the rider's bags) and stays within 1 km of the
	// store's centre. The shop row is locked first; the store is only read, so this never waits on a store change
	// in the other lock order (store, then shops).
	var oldType string
	var storeID sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT shop_type, store_id FROM shops WHERE owner_id = $1 FOR NO KEY UPDATE`, me.ID).Scan(&oldType, &storeID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if storeID.Valid && setType && typ != oldType {
		return conflict("store_type", "Your shop is part of a NeighborDoor store, and riders know it by its code. Ask NeighborDoor support to change your shop type.")
	}
	// shop_no comes from its sequence on the first save and is never written again. An edit is a plain
	// UPDATE: an upsert would draw (and waste) a sequence number on every save, leaving gaps between shops.
	update := func() (int64, error) {
		res, err := tx.ExecContext(ctx, `UPDATE shops SET name = $2, about = $3, category = $4, area = $5, address = $6,
			  loc = ST_SetSRID(ST_MakePoint($8, $7), 4326)::geography, hours = $9, logo = $10, is_open = $11,
			  shop_type = CASE WHEN $13 THEN $12 ELSE shop_type END, updated_at = now()
			WHERE owner_id = $1`,
			me.ID, name, about, category, area, address, in.Lat, in.Lng, hours, in.Logo, isOpen, typ, setType)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	n, err := update()
	if err != nil {
		return err
	}
	if n == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO shops (public_id, owner_id, name, about, category, area, address, loc, hours, logo, is_open, shop_type)
			VALUES ($1, $2, $3, $4, $5, $6, $7, ST_SetSRID(ST_MakePoint($9, $8), 4326)::geography, $10, $11, $12, $13)
			ON CONFLICT (owner_id) DO NOTHING`,
			newPublicID('s'), me.ID, name, about, category, area, address, in.Lat, in.Lng, hours, in.Logo, isOpen, typ)
		if err != nil {
			return err
		}
		// a parallel first save won the insert: apply this save to that shop instead
		if n, err = res.RowsAffected(); err == nil && n == 0 {
			_, err = update()
		}
		if err != nil {
			return err
		}
	}
	if storeID.Valid {
		var storeNo int64
		var dist float64
		if err := tx.QueryRowContext(ctx, `SELECT st.number, ST_Distance(s.loc, st.loc) FROM shops s JOIN stores st ON st.id = s.store_id
			WHERE s.owner_id = $1`, me.ID).Scan(&storeNo, &dist); err != nil {
			return err
		}
		if dist > storeShopMaxM {
			return conflict("store_far", fmt.Sprintf("Your shop is part of NeighborDoor store %s, and that spot is %s from it. Ask NeighborDoor support before you move your shop.", storeCode(storeNo), kmText(dist)))
		}
	}
	if in.Logo != "" {
		if err := markUsed(ctx, tx, me.ID, []string{in.Logo}, true); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return a.getMyShop(w, r)
}

// ---------- seller: my products ----------

type productIn struct {
	Name     string   `json:"name"`
	Brand    string   `json:"brand"`
	Details  string   `json:"details"`
	Category string   `json:"category"`
	Unit     string   `json:"unit"`
	Price    int      `json:"price"`
	MRP      int      `json:"mrp"`
	Stock    *int     `json:"stock"`
	InStock  *bool    `json:"inStock"`
	Photos   []string `json:"photos"`
}

type productRow struct {
	ID, ShopID                                     int64
	PublicID, Name, Brand, Details, Category, Unit string
	Price                                          int
	MRP, Stock                                     sql.NullInt64
	InStock                                        bool
	Photos                                         []string
	Status                                         string
	UpdatedAt                                      time.Time
	Catalog                                        bool          // a copy of a NeighborDoor catalogue item
	ShopPrice                                      sql.NullInt64 // the shop's share (catalogue items)
}

const productCols = `p.id, p.shop_id, p.public_id, p.name, p.brand, p.details, p.category, p.unit, p.price, p.mrp, p.stock, p.in_stock, p.photos, p.status, p.updated_at,
	p.catalog_id IS NOT NULL, p.shop_price`

func scanProduct(sc rowScanner, extra ...any) (*productRow, error) {
	p := &productRow{}
	err := sc.Scan(append([]any{&p.ID, &p.ShopID, &p.PublicID, &p.Name, &p.Brand, &p.Details, &p.Category, &p.Unit, &p.Price, &p.MRP,
		&p.Stock, &p.InStock, pq.Array(&p.Photos), &p.Status, &p.UpdatedAt, &p.Catalog, &p.ShopPrice}, extra...)...)
	return p, err
}

// available: shown as buyable (seller switch on, and stock left when it is tracked).
func (p *productRow) available() bool { return p.InStock && (!p.Stock.Valid || p.Stock.Int64 > 0) }

func (p *productRow) json() map[string]any {
	m := map[string]any{"id": p.PublicID, "name": p.Name, "brand": p.Brand, "category": p.Category, "unit": p.Unit,
		"price": p.Price, "mrp": nil, "inStock": p.available(), "photo": "", "photos": p.Photos, "updatedAt": p.UpdatedAt.UnixMilli()}
	if p.MRP.Valid && int(p.MRP.Int64) > p.Price {
		m["mrp"] = p.MRP.Int64
	}
	if len(p.Photos) > 0 {
		m["photo"] = p.Photos[0]
	}
	return m
}

// sellerJSON adds what only the seller sees: details, stock count, the on/off switch and status.
func (p *productRow) sellerJSON() map[string]any {
	m := p.json()
	m["details"], m["switch"], m["status"], m["stock"], m["catalog"], m["shopPrice"] = p.Details, p.InStock, p.Status, nil, p.Catalog, nil
	if p.ShopPrice.Valid {
		m["shopPrice"] = p.ShopPrice.Int64
	}
	if p.Stock.Valid {
		m["stock"] = p.Stock.Int64
	}
	return m
}

func (a *App) cleanProduct(ctx context.Context, uid int64, in productIn) (productIn, error) {
	in.Name, in.Brand, in.Details, in.Unit = clean(in.Name, 80), clean(in.Brand, 40), clean(in.Details, 600), clean(in.Unit, 24)
	switch {
	case utf8.RuneCountInString(in.Name) < 2:
		return in, badRequest("Write the product's name.")
	case !shopCategories[in.Category]:
		return in, badRequest("Pick a category.")
	case in.Price < 1 || in.Price > 500000:
		return in, badRequest("Set a price between ₹1 and ₹5,00,000.")
	case in.MRP != 0 && (in.MRP < in.Price || in.MRP > 500000):
		return in, badRequest("The MRP can't be less than your price.")
	case in.Stock != nil && (*in.Stock < 0 || *in.Stock > 100000):
		return in, badRequest("Stock must be between 0 and 1,00,000.")
	case len(in.Photos) < 1 || len(in.Photos) > shopMaxPhotos:
		return in, badRequest(fmt.Sprintf("Add 1 to %d photos.", shopMaxPhotos))
	}
	if err := a.ownPhotos(ctx, uid, in.Photos); err != nil {
		return in, err
	}
	return in, nil
}

func nullPositive(n int) any {
	if n <= 0 {
		return nil
	}
	return n
}

func nullStock(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func (a *App) addProduct(w http.ResponseWriter, r *http.Request) error {
	var in productIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if me.Paused {
		return errPaused
	}
	if !a.rl.allow(fmt.Sprintf("product:%d", me.ID), 30, 30) {
		return errRate
	}
	in, err := a.cleanProduct(ctx, me.ID, in)
	if err != nil {
		return err
	}
	tx, err := a.db.BeginTx(ctx, nil)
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
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM products WHERE shop_id = $1 AND status <> 'removed'`, s.ID).Scan(&count); err != nil {
		return err
	}
	if count >= 2000 {
		return conflict("too_many", "A shop can list up to 2,000 products. Remove some first.")
	}
	inStock := in.InStock == nil || *in.InStock
	p, err := scanProduct(tx.QueryRowContext(ctx, `INSERT INTO products AS p (public_id, shop_id, name, brand, details, category, unit, price, mrp, stock, in_stock, photos, search_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING `+productCols,
		newPublicID('g'), s.ID, in.Name, in.Brand, in.Details, in.Category, in.Unit, in.Price, nullPositive(in.MRP), nullStock(in.Stock), inStock, pq.Array(in.Photos),
		searchKey(in.Name, in.Brand, in.Category)))
	if err != nil {
		return err
	}
	if err := markUsed(ctx, tx, me.ID, in.Photos, true); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, p.sellerJSON())
}

// loadMyProduct locks one of the seller's own products; anyone else's is "not found".
func (a *App) loadMyProduct(ctx context.Context, tx *sql.Tx, uid int64, pub string) (*productRow, error) {
	p, err := scanProduct(tx.QueryRowContext(ctx, `SELECT `+productCols+` FROM products p JOIN shops s ON s.id = p.shop_id
		WHERE p.public_id = $1 AND s.owner_id = $2 AND p.status <> 'removed' FOR UPDATE OF p`, pub, uid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return p, err
}

func (a *App) editProduct(w http.ResponseWriter, r *http.Request) error {
	var in productIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if me.Paused {
		return errPaused
	}
	if !a.rl.allow(fmt.Sprintf("product:%d", me.ID), 30, 30) {
		return errRate
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := a.loadMyProduct(ctx, tx, me.ID, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	if old.Catalog { // before the field checks, so the seller hears why
		return errCatalogItem
	}
	in, err = a.cleanProduct(ctx, me.ID, in)
	if err != nil {
		return err
	}
	inStock := in.InStock == nil || *in.InStock
	p, err := scanProduct(tx.QueryRowContext(ctx, `UPDATE products AS p SET name = $2, brand = $3, details = $4, category = $5, unit = $6, price = $7,
		mrp = $8, stock = $9, in_stock = $10, photos = $11, search_key = $12, updated_at = now() WHERE p.id = $1 RETURNING `+productCols,
		old.ID, in.Name, in.Brand, in.Details, in.Category, in.Unit, in.Price, nullPositive(in.MRP), nullStock(in.Stock), inStock, pq.Array(in.Photos),
		searchKey(in.Name, in.Brand, in.Category)))
	if err != nil {
		return err
	}
	if err := markUsed(ctx, tx, me.ID, in.Photos, true); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, p.sellerJSON())
}

// setProductStock is the quick "in stock / out of stock" switch (and stock count) from the seller's list.
func (a *App) setProductStock(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		InStock bool `json:"inStock"`
		Stock   *int `json:"stock"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if in.Stock != nil && (*in.Stock < 0 || *in.Stock > 100000) {
		return badRequest("Stock must be between 0 and 1,00,000.")
	}
	if !a.rl.allow(fmt.Sprintf("product:%d", me.ID), 30, 30) {
		return errRate
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := a.loadMyProduct(ctx, tx, me.ID, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	stock := any(nil)
	if in.Stock != nil {
		stock = *in.Stock
	} else if old.Stock.Valid {
		stock = old.Stock.Int64
	}
	p, err := scanProduct(tx.QueryRowContext(ctx, `UPDATE products AS p SET in_stock = $2, stock = $3, updated_at = now() WHERE p.id = $1 RETURNING `+productCols,
		old.ID, in.InStock, stock))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, p.sellerJSON())
}

// removeProduct hides a product for good (kept for order history; never hard-deleted).
func (a *App) removeProduct(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := a.loadMyProduct(ctx, tx, me.ID, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	if p.Catalog {
		return errCatalogItem
	}
	if _, err := tx.ExecContext(ctx, `UPDATE products SET status = 'removed', updated_at = now() WHERE id = $1`, p.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, nil)
}

func (a *App) myProducts(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	rows, err := a.db.QueryContext(ctx, `SELECT `+productCols+` FROM products p JOIN shops s ON s.id = p.shop_id
		WHERE s.owner_id = $1 AND p.status <> 'removed' ORDER BY p.id DESC LIMIT 2000`, me.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return err
		}
		items = append(items, p.sellerJSON())
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

// ---------- customers: the bazaar ----------

// bazaarCenter is the customer's point: ?lat&lng when sent and valid, else their current nearby area.
func bazaarCenter(r *http.Request) (float64, float64, string, bool) {
	if lat, lng, okp := latLngParams(r); okp {
		return lat, lng, "", true
	}
	p := effectiveNearby(currentUser(r))
	if !p.Lat.Valid || !p.Lng.Valid {
		return 0, 0, "", false
	}
	return p.Lat.Float64, p.Lng.Float64, p.Area, true
}

// the shops a customer can buy from: open for business, owner not paused, within the radius.
const liveShopsCTE = `near AS (
	SELECT s.id, s.public_id, s.name, s.category, s.area, s.logo, s.is_open, s.verification, s.shop_type || '-' || s.shop_no AS code, s.shop_no,
	       ST_Distance(s.loc, ST_SetSRID(ST_MakePoint($2, $1), 4326)::geography) AS dist
	FROM shops s JOIN users o ON o.id = s.owner_id
	WHERE s.status = 'active' AND NOT o.paused
	  AND ST_DWithin(s.loc, ST_SetSRID(ST_MakePoint($2, $1), 4326)::geography, $3, false))`

func shopCard(pub, name, category, area, logo string, open bool, verification string, dist float64, code string) map[string]any {
	return map[string]any{"id": pub, "name": name, "category": category, "area": area, "logo": logo, "isOpen": open,
		"verified": verification == "verified", "distanceM": int(math.Round(dist)), "code": code}
}

// bazaarHome: GET /v1/bazaar — categories, nearby shops and fresh products around the customer.
func (a *App) bazaarHome(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	lat, lng, area, okc := bazaarCenter(r)
	if !okc {
		return conflict("no_location", "Set your area to see shops near you.")
	}
	radius := bazaarRadius
	shops, err := a.nearShops(ctx, lat, lng, radius)
	if err == nil && len(shops) == 0 {
		radius = bazaarWideRadius
		shops, err = a.nearShops(ctx, lat, lng, radius)
	}
	if err != nil {
		return err
	}
	cats := []map[string]any{}
	rows, err := a.db.QueryContext(ctx, `WITH `+liveShopsCTE+`
		SELECT p.category, count(*) FROM products p JOIN near n ON n.id = p.shop_id
		WHERE p.status = 'active' GROUP BY p.category ORDER BY count(*) DESC`, lat, lng, radius)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			rows.Close()
			return err
		}
		cats = append(cats, map[string]any{"id": c, "count": n})
	}
	rows.Close()
	fresh, err := a.bazaarProducts(ctx, lat, lng, radius, "", "", "new", 0, 20)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"radiusKm": radius / 1000, "wider": radius > bazaarRadius, "area": area,
		"categories": cats, "shops": shops, "fresh": fresh})
}

func (a *App) nearShops(ctx context.Context, lat, lng, radius float64) ([]map[string]any, error) {
	rows, err := a.db.QueryContext(ctx, `WITH `+liveShopsCTE+`
		SELECT n.public_id, n.name, n.category, n.area, n.logo, n.is_open, n.verification, n.dist, n.code,
		       (SELECT count(*) FROM products p WHERE p.shop_id = n.id AND p.status = 'active' AND p.in_stock)
		FROM near n ORDER BY n.is_open DESC, n.dist ASC LIMIT 50`, lat, lng, radius)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var pub, name, cat, area, logo, ver, code string
		var open bool
		var dist float64
		var count int
		if err := rows.Scan(&pub, &name, &cat, &area, &logo, &open, &ver, &dist, &code, &count); err != nil {
			return nil, err
		}
		if count == 0 {
			continue // an empty shop isn't worth a customer's tap yet
		}
		s := shopCard(pub, name, cat, area, logo, open, ver, dist, code)
		s["products"] = count
		out = append(out, s)
	}
	return out, rows.Err()
}

// normWord makes Hinglish spellings meet: "aata"/"atta" -> "ata", "doodh"/"dudh" -> "dudh",
// "paneer"/"panir" -> "panir", "phone"/"fone" -> "fone". Long vowels are shortened first, then any
// letter written twice in a row counts once.
func normWord(w string) string {
	w = strings.ToLower(w)
	for _, r := range [][2]string{{"oo", "u"}, {"ee", "i"}, {"ph", "f"}, {"w", "v"}, {"q", "k"}, {"z", "j"}} {
		w = strings.ReplaceAll(w, r[0], r[1])
	}
	var b strings.Builder
	var last rune
	for _, r := range w {
		if r != last {
			b.WriteRune(r)
		}
		last = r
	}
	return b.String()
}

func normWords(words []string) []string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		if n := normWord(w); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// searchKey is what a product is found by in its spelling-forgiving form.
func searchKey(name, brand, category string) string {
	return strings.Join(normWords(allTerms(name+" "+brand+" "+strings.ReplaceAll(category, "-", " "))), " ")
}

// searchTerms turns "Aashirvaad atta 5kg!" into ["aashirvaad", "atta", "5kg"] (max 6 words, for queries).
func searchTerms(q string) []string {
	words := allTerms(q)
	if len(words) > 6 {
		words = words[:6]
	}
	return words
}

// allTerms is the uncapped split used when indexing names and titles.
func allTerms(s string) []string { return searchWord.FindAllString(strings.ToLower(s), -1) }

// prefixQuery matches every word as a prefix: "aash att" finds "Aashirvaad Atta".
func prefixQuery(words []string) string {
	parts := make([]string, len(words))
	for i, w := range words {
		parts[i] = w + ":*"
	}
	return strings.Join(parts, " & ")
}

// bazaarProducts lists products in live shops within radius. q matches name/brand/category/details by
// word prefixes, or the name by typo-tolerant trigram similarity ("aata" finds "Atta").
func (a *App) bazaarProducts(ctx context.Context, lat, lng, radius float64, q, cat, sort string, offset, limit int) ([]map[string]any, error) {
	words := searchTerms(q)
	phrase := strings.Join(words, " ")
	order := "rank DESC, n.dist ASC, p.id DESC"
	switch sort {
	case "price_low":
		order = "p.price ASC, n.dist ASC"
	case "price_high":
		order = "p.price DESC, n.dist ASC"
	case "nearest":
		order = "n.dist ASC, rank DESC"
	case "new":
		order = "p.id DESC"
	}
	rows, err := a.db.QueryContext(ctx, `WITH `+liveShopsCTE+`
		SELECT `+productCols+`, n.public_id, n.name, n.category, n.area, n.logo, n.is_open, n.verification, n.dist, n.code,
		       CASE WHEN $4 = '' THEN 0 ELSE ts_rank_cd(p.search, to_tsquery('simple', $4)) * 2 + ts_rank_cd(p.skey, to_tsquery('simple', $9))
			+ similarity(lower(p.name), $5) + similarity(p.search_key, $10) END AS rank
		FROM products p JOIN near n ON n.id = p.shop_id
		WHERE p.status = 'active' AND ($6 = '' OR p.category = $6)
		  AND ($4 = '' OR p.search @@ to_tsquery('simple', $4) OR p.skey @@ to_tsquery('simple', $9)
		       OR lower(p.name) % $5 OR $5 <% lower(p.name) OR $10 <% p.search_key)
		ORDER BY (p.in_stock AND (p.stock IS NULL OR p.stock > 0)) DESC, n.is_open DESC, `+order+`
		OFFSET $7 LIMIT $8`, lat, lng, radius, prefixQuery(words), phrase, cat, offset, limit, tsQueryFor(expandTerms(normWords(words))), strings.Join(normWords(words), " "))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var spub, sname, scat, sarea, slogo, sver, scode string
		var sopen bool
		var dist, rank float64
		p, err := scanProduct(rows, &spub, &sname, &scat, &sarea, &slogo, &sopen, &sver, &dist, &scode, &rank)
		if err != nil {
			return nil, err
		}
		m := p.json()
		m["shop"] = shopCard(spub, sname, scat, sarea, slogo, sopen, sver, dist, scode)
		out = append(out, m)
	}
	return out, rows.Err()
}

// bazaarSearch: GET /v1/bazaar/search?q=&cat=&sort=relevance|price_low|price_high|nearest|new&page=
func (a *App) bazaarSearch(w http.ResponseWriter, r *http.Request) error {
	me, ctx, qv := currentUser(r), r.Context(), r.URL.Query()
	q, cat, sort := strings.TrimSpace(qv.Get("q")), qv.Get("cat"), qv.Get("sort")
	if utf8.RuneCountInString(q) > 80 {
		return badRequest("Search with fewer words.")
	}
	if cat != "" && !shopCategories[cat] {
		return badRequest("Unknown category.")
	}
	switch sort {
	case "", "relevance", "price_low", "price_high", "nearest", "new":
	default:
		return badRequest("Unknown sort.")
	}
	page, _ := strconv.Atoi(qv.Get("page"))
	if page < 0 || page > 50 {
		page = 0
	}
	if !a.rl.allow(fmt.Sprintf("bazaar:%d", me.ID), 30, 120) {
		return errRate
	}
	lat, lng, area, okc := bazaarCenter(r)
	if !okc {
		return conflict("no_location", "Set your area to see shops near you.")
	}
	// wide=1: the client got a widened first page, so every later page uses 5 km too
	radius := bazaarRadius
	if qv.Get("wide") == "1" {
		radius = bazaarWideRadius
	}
	// shops whose name matches, for "Did you mean the shop?"; a shop code ("G-1001") or number ("1001")
	// written on a shop's board puts that shop first
	code, no, _ := parseShopCode(q)
	isCode := code != "" // a bare number ("5000") may still be a product, like a 5000 mAh power bank
	words := searchTerms(q)
	findShops := func(radius float64) ([]map[string]any, error) {
		shops := []map[string]any{}
		if len(words) == 0 || page != 0 {
			return shops, nil
		}
		rows, err := a.db.QueryContext(ctx, `WITH `+liveShopsCTE+`
			SELECT n.public_id, n.name, n.category, n.area, n.logo, n.is_open, n.verification, n.dist, n.code
			FROM near n WHERE ($5 <> '' AND n.code = $5) OR ($5 = '' AND $6 > 0 AND n.shop_no = $6)
			   OR lower(n.name) % $4 OR $4 <% lower(n.name) OR lower(n.name) LIKE '%' || $4 || '%'
			ORDER BY (($5 <> '' AND n.code = $5) OR ($5 = '' AND $6 > 0 AND n.shop_no = $6)) DESC,
			         similarity(lower(n.name), $4) DESC, n.dist LIMIT 5`, lat, lng, radius, strings.Join(words, " "), code, no)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var pub, name, scat, area, logo, ver, scode string
			var open bool
			var dist float64
			if err := rows.Scan(&pub, &name, &scat, &area, &logo, &open, &ver, &dist, &scode); err != nil {
				return nil, err
			}
			shops = append(shops, shopCard(pub, name, scat, area, logo, open, ver, dist, scode))
		}
		return shops, rows.Err()
	}
	var items, shops []map[string]any
	var err error
	if isCode {
		// a code from a shop's board names a shop, not a product: look 5 km out only when no shop has it nearby
		items = []map[string]any{}
		shops, err = findShops(radius)
		if err == nil && len(shops) == 0 && page == 0 && radius == bazaarRadius {
			radius = bazaarWideRadius
			shops, err = findShops(radius)
		}
	} else {
		items, err = a.bazaarProducts(ctx, lat, lng, radius, q, cat, sort, page*shopPageSize, shopPageSize+1)
		if err == nil && len(items) == 0 && page == 0 && radius == bazaarRadius {
			radius = bazaarWideRadius
			items, err = a.bazaarProducts(ctx, lat, lng, radius, q, cat, sort, 0, shopPageSize+1)
		}
		if err == nil {
			shops, err = findShops(radius)
		}
	}
	if err != nil {
		return err
	}
	more := len(items) > shopPageSize
	if more {
		items = items[:shopPageSize]
	}
	out := map[string]any{"items": items, "shops": shops, "more": more, "page": page,
		"radiusKm": radius / 1000, "wider": radius > bazaarRadius}
	// remember the search (suggestions + the owner's zero-result report) and offer a fix when nothing matched
	if sq, okq := parseSearch(q); okq && page == 0 {
		if len(items) == 0 && len(shops) == 0 {
			out["didYouMean"] = a.didYouMean(ctx, "bazaar", sq)
		}
		a.logSearch(ctx, me, "bazaar", sq, len(items), area)
	}
	return ok(w, out)
}

// shopPage: GET /v1/shops/{id} — a live shop and its products (in stock first).
func (a *App) shopPage(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var paused bool
	s, err := scanShop(a.db.QueryRowContext(ctx, `SELECT `+shopCols+`, o.paused FROM shops s JOIN users o ON o.id = s.owner_id WHERE s.public_id = $1`,
		chi.URLParam(r, "id")), &paused)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	me := currentUser(r)
	if (s.Status != "active" || paused) && s.OwnerID != me.ID {
		return errNotFound
	}
	out := s.json()
	if lat, lng, _, okc := bazaarCenter(r); okc {
		out["distanceM"] = int(math.Round(haversineKm(lat, lng, s.Lat, s.Lng) * 1000))
	}
	rows, err := a.db.QueryContext(ctx, `SELECT `+productCols+` FROM products p WHERE p.shop_id = $1 AND p.status = 'active'
		ORDER BY (p.in_stock AND (p.stock IS NULL OR p.stock > 0)) DESC, p.category, p.name LIMIT 2000`, s.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return err
		}
		items = append(items, p.json())
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"shop": out, "products": items, "mine": s.OwnerID == me.ID})
}

// productPage: GET /v1/products/{id} — one product with its shop.
func (a *App) productPage(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var spub, sname, scat, sarea, slogo, sver, sstatus, scode string
	var sopen, paused bool
	var owner int64
	var slat, slng float64
	p, err := scanProduct(a.db.QueryRowContext(ctx, `SELECT `+productCols+`, s.public_id, s.name, s.category, s.area, s.logo, s.is_open, s.verification,
			s.status, o.paused, s.owner_id, ST_Y(s.loc::geometry), ST_X(s.loc::geometry), s.shop_type || '-' || s.shop_no
		FROM products p JOIN shops s ON s.id = p.shop_id JOIN users o ON o.id = s.owner_id WHERE p.public_id = $1`, chi.URLParam(r, "id")),
		&spub, &sname, &scat, &sarea, &slogo, &sopen, &sver, &sstatus, &paused, &owner, &slat, &slng, &scode)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	mine := owner == currentUser(r).ID
	if !mine && (p.Status != "active" || sstatus != "active" || paused) {
		return errNotFound
	}
	m := p.json()
	m["details"] = p.Details
	card := shopCard(spub, sname, scat, sarea, slogo, sopen, sver, 0, scode)
	delete(card, "distanceM") // unknown without the customer's point
	if lat, lng, _, okc := bazaarCenter(r); okc {
		card["distanceM"] = int(math.Round(haversineKm(lat, lng, slat, slng) * 1000))
	}
	m["shop"] = card
	m["mine"] = mine
	return ok(w, m)
}
