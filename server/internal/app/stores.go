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
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

// NeighborDoor stores ("SP1"): the owner groups shops that stand next to each other into a dark store made of
// real shops. A customer is served by the nearest active store, and one rider collects an order from that
// store's shops, using bags labelled with each shop's code. A shop is in one store at most.

const (
	storeShopMaxM  = 1000 // a store's shops stand within 1 km of its centre, so a rider collects quickly
	storeMinServeM = 1000 // customers a store delivers to: 1–5 km from its centre
	storeMaxServeM = 5000
)

var storeCodeRe = regexp.MustCompile(`(?i)^SP\s*-?\s*(\d{1,6})$`)

func storeCode(no int64) string { return fmt.Sprintf("SP%d", no) }

// parseStoreCode reads "SP1", "sp 1" or "SP-1".
func parseStoreCode(s string) (int64, bool) {
	m := storeCodeRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	return n, err == nil && n > 0
}

func kmText(m float64) string {
	if m < 1100 { // "1001 m", never a "1 km" that reads as if it were within 1 km
		return fmt.Sprintf("%d m", int(math.Round(m)))
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", m/1000), ".0") + " km"
}

type storeRow struct {
	ID, No     int64
	Name, Area string
	Lat, Lng   float64
	ServeM     int
	Status     string
	Shops      int
	Live       int
	CreatedAt  time.Time
}

const storeCols = `st.id, st.number, st.name, st.area, ST_Y(st.loc::geometry), ST_X(st.loc::geometry), st.serve_m, st.status, st.created_at,
	(SELECT count(*) FROM shops s WHERE s.store_id = st.id),
	(SELECT count(*) FROM shops s JOIN users o ON o.id = s.owner_id WHERE s.store_id = st.id AND s.status = 'active' AND s.is_open AND NOT o.paused)`

func scanStore(row interface{ Scan(...any) error }) (*storeRow, error) {
	var s storeRow
	err := row.Scan(&s.ID, &s.No, &s.Name, &s.Area, &s.Lat, &s.Lng, &s.ServeM, &s.Status, &s.CreatedAt, &s.Shops, &s.Live)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return &s, err
}

func (s *storeRow) json() map[string]any {
	return map[string]any{"code": storeCode(s.No), "name": s.Name, "area": s.Area, "lat": s.Lat, "lng": s.Lng,
		"serveKm": float64(s.ServeM) / 1000, "status": s.Status, "shops": s.Shops, "openShops": s.Live, "createdAt": s.CreatedAt}
}

type storeIn struct {
	Action  string  `json:"action"`
	Name    string  `json:"name"`
	Area    string  `json:"area"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
	ServeKm float64 `json:"serveKm"`
	Shop    string  `json:"shop"`
	Reason  string  `json:"reason"`
}

// checkPlace validates the fields of a new or edited store and returns the clean name, area and radius.
func (in *storeIn) checkPlace() (name, area string, serveM int, err error) {
	name, area = clean(in.Name, 60), clean(in.Area, 80)
	switch {
	case utf8.RuneCountInString(name) < 2 || !strings.ContainsFunc(name, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }):
		return "", "", 0, badRequest("Give the store a name, like the market or street.")
	case !okLatLng(in.Lat, in.Lng):
		return "", "", 0, badRequest("Set the store's centre on the map.")
	case math.IsNaN(in.ServeKm) || in.ServeKm*1000 < storeMinServeM || in.ServeKm*1000 > storeMaxServeM:
		return "", "", 0, badRequest("Delivery distance must be between 1 and 5 km.")
	}
	return name, area, int(math.Round(in.ServeKm*2)) * 500, nil // whole half-kilometres
}

// adminStores: GET /v1/admin/stores — every store, newest first.
func (a *App) adminStores(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT `+storeCols+` FROM stores st ORDER BY st.number DESC LIMIT 500`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		s, err := scanStore(rows)
		if err != nil {
			return err
		}
		items = append(items, s.json())
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items, "shopMaxKm": float64(storeShopMaxM) / 1000})
}

// adminCreateStore: POST /v1/admin/stores — a new store; shops are added to it afterwards by their codes.
func (a *App) adminCreateStore(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_orders"); err != nil {
		return err
	}
	if !a.rl.allow(fmt.Sprintf("admin-store:%d", currentUser(r).ID), 30, 60) {
		return errRate
	}
	var in storeIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	name, area, serveM, err := in.checkPlace()
	if err != nil {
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
	var id, no int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO stores (name, area, loc, serve_m, created_by)
		VALUES ($1, $2, ST_SetSRID(ST_MakePoint($4, $3), 4326)::geography, $5, $6) RETURNING id, number`,
		name, area, in.Lat, in.Lng, serveM, currentUser(r).ID).Scan(&id, &no); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "store.create", storeCode(no), map[string]any{"reason": reason,
		"after": map[string]any{"name": name, "area": area, "lat": in.Lat, "lng": in.Lng, "serveM": serveM}}); err != nil {
		return err
	}
	s, err := scanStore(tx.QueryRowContext(ctx, `SELECT `+storeCols+` FROM stores st WHERE st.id = $1`, id))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"store": s.json()})
}

// storeShops: the store's shops, or (free) the shops in no store within 1 km of the store's centre.
func (a *App) storeShops(ctx context.Context, s *storeRow, free bool) ([]map[string]any, error) {
	where := `s.store_id = $3`
	if free {
		where = `s.store_id IS NULL AND $3 > 0 AND s.status = 'active' AND ST_DWithin(s.loc, ST_SetSRID(ST_MakePoint($2, $1), 4326)::geography, ` + strconv.Itoa(storeShopMaxM) + `)` // spheroid, like add-shop and edit
	}
	rows, err := a.db.QueryContext(ctx, `SELECT s.public_id, s.shop_type || '-' || s.shop_no, s.name, s.shop_type, s.area, s.status, s.is_open, o.paused,
			ST_Distance(s.loc, ST_SetSRID(ST_MakePoint($2, $1), 4326)::geography) AS dist,
			(SELECT count(*) FROM products p WHERE p.shop_id = s.id AND p.status = 'active' AND p.in_stock)
		FROM shops s JOIN users o ON o.id = s.owner_id
		WHERE `+where+` ORDER BY dist, s.shop_no LIMIT 100`, s.Lat, s.Lng, s.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, code, name, typ, area, status string
		var open, paused bool
		var dist float64
		var products int
		if err := rows.Scan(&id, &code, &name, &typ, &area, &status, &open, &paused, &dist, &products); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "code": code, "name": name, "type": typ, "area": area, "status": status,
			"isOpen": open && status == "active" && !paused, "ownerPaused": paused, "distanceM": int(math.Round(dist)), "products": products})
	}
	return out, rows.Err()
}

// adminStore: GET /v1/admin/stores/{code} — the store, its shops and free shops close enough to join.
func (a *App) adminStore(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	no, okc := parseStoreCode(chi.URLParam(r, "code"))
	if !okc {
		return errNotFound
	}
	ctx := r.Context()
	s, err := scanStore(a.db.QueryRowContext(ctx, `SELECT `+storeCols+` FROM stores st WHERE st.number = $1`, no))
	if err != nil {
		return err
	}
	shops, err := a.storeShops(ctx, s, false)
	if err != nil {
		return err
	}
	nearby, err := a.storeShops(ctx, s, true)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"store": s.json(), "shops": shops, "nearby": nearby, "shopMaxKm": float64(storeShopMaxM) / 1000})
}

// adminStoreAction: POST /v1/admin/stores/{code} — edit, pause, activate, add-shop or remove-shop. Each change is
// made with the store row locked (and the shop row for shop changes) and leaves an audit receipt.
func (a *App) adminStoreAction(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_orders"); err != nil {
		return err
	}
	if !a.rl.allow(fmt.Sprintf("admin-store:%d", currentUser(r).ID), 30, 60) {
		return errRate
	}
	no, okc := parseStoreCode(chi.URLParam(r, "code"))
	if !okc {
		return errNotFound
	}
	var in storeIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	switch in.Action {
	case "edit", "pause", "activate", "add-shop", "remove-shop":
	default:
		return badRequest("Unknown store action.")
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
	s, err := scanStore(tx.QueryRowContext(ctx, `SELECT `+storeCols+` FROM stores st WHERE st.number = $1 FOR UPDATE OF st`, no))
	if err != nil {
		return err
	}
	code := storeCode(s.No)
	detail := map[string]any{"reason": reason}

	switch in.Action {
	case "edit":
		name, area, serveM, err := in.checkPlace()
		if err != nil {
			return err
		}
		// the centre may move, but never so far that a shop of the store is more than 1 km away. The shops are held
		// (store, then shops: the same order as add-shop) so no seller moves one meanwhile.
		if _, err := tx.ExecContext(ctx, `SELECT 1 FROM shops WHERE store_id = $1 FOR SHARE`, s.ID); err != nil {
			return err
		}
		var far string
		var dist float64
		err = tx.QueryRowContext(ctx, `SELECT shop_type || '-' || shop_no, ST_Distance(loc, ST_SetSRID(ST_MakePoint($3, $2), 4326)::geography) AS dist
			FROM shops WHERE store_id = $1 ORDER BY dist DESC LIMIT 1`, s.ID, in.Lat, in.Lng).Scan(&far, &dist)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && dist > storeShopMaxM {
			return conflict("too_far", fmt.Sprintf("That centre is %s from %s. A store's shops must be within 1 km of its centre.", kmText(dist), far))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE stores SET name = $2, area = $3, loc = ST_SetSRID(ST_MakePoint($5, $4), 4326)::geography,
			serve_m = $6, updated_at = now() WHERE id = $1`, s.ID, name, area, in.Lat, in.Lng, serveM); err != nil {
			return err
		}
		detail["before"] = map[string]any{"name": s.Name, "area": s.Area, "lat": s.Lat, "lng": s.Lng, "serveM": s.ServeM}
		detail["after"] = map[string]any{"name": name, "area": area, "lat": in.Lat, "lng": in.Lng, "serveM": serveM}

	case "pause", "activate":
		want := map[string]string{"pause": "paused", "activate": "active"}[in.Action]
		if s.Status == want {
			return conflict("same_status", fmt.Sprintf("%s is already %s.", code, want))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE stores SET status = $2, updated_at = now() WHERE id = $1`, s.ID, want); err != nil {
			return err
		}
		detail["before"], detail["after"] = s.Status, want

	case "add-shop", "remove-shop":
		shopCode, shopNo, _ := parseShopCode(in.Shop)
		if shopCode == "" {
			return badRequest("Enter the shop's NeighborDoor code, like G-1001.")
		}
		var shopID int64
		var inStore sql.NullInt64
		var status string
		var dist float64
		// NO KEY UPDATE: only store_id changes, so checkouts that point at this shop aren't held up
		err := tx.QueryRowContext(ctx, `SELECT id, store_id, status, ST_Distance(loc, ST_SetSRID(ST_MakePoint($3, $2), 4326)::geography)
			FROM shops WHERE shop_no = $1 AND shop_type || '-' || shop_no = $4 FOR NO KEY UPDATE`, shopNo, s.Lat, s.Lng, shopCode).Scan(&shopID, &inStore, &status, &dist)
		if errors.Is(err, sql.ErrNoRows) {
			return errf(http.StatusNotFound, "no_shop", fmt.Sprintf("No shop has the code %s. Check the board outside the shop.", shopCode))
		}
		if err != nil {
			return err
		}
		if in.Action == "remove-shop" {
			if !inStore.Valid || inStore.Int64 != s.ID {
				return conflict("not_in_store", fmt.Sprintf("%s is not in %s.", shopCode, code))
			}
			if _, err := tx.ExecContext(ctx, `UPDATE shops SET store_id = NULL, updated_at = now() WHERE id = $1`, shopID); err != nil {
				return err
			}
		} else {
			switch {
			case inStore.Valid && inStore.Int64 == s.ID:
				return conflict("in_store", fmt.Sprintf("%s is already in %s.", shopCode, code))
			case inStore.Valid:
				var other int64
				if err := tx.QueryRowContext(ctx, `SELECT number FROM stores WHERE id = $1`, inStore.Int64).Scan(&other); err != nil {
					return err
				}
				return conflict("in_other_store", fmt.Sprintf("%s is already in %s. Remove it there first.", shopCode, storeCode(other)))
			case status != "active":
				return conflict("shop_closed", fmt.Sprintf("%s is closed or hidden, so it can't join a store.", shopCode))
			case dist > storeShopMaxM:
				return conflict("too_far", fmt.Sprintf("%s is %s from the centre of %s. A store's shops must be within 1 km.", shopCode, kmText(dist), code))
			}
			if _, err := tx.ExecContext(ctx, `UPDATE shops SET store_id = $2, updated_at = now() WHERE id = $1`, shopID, s.ID); err != nil {
				return err
			}
			detail["distanceM"] = int(math.Round(dist))
		}
		detail["shop"] = shopCode
	}

	if err := a.auditTx(r, tx, "store."+in.Action, code, detail); err != nil {
		return err
	}
	s, err = scanStore(tx.QueryRowContext(ctx, `SELECT `+storeCols+` FROM stores st WHERE st.id = $1`, s.ID))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"store": s.json()})
}
