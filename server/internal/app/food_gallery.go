package app

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/lib/pq"
)

// The Food Gallery (docs/designs/food-delivery-v1.md §9.1): dishes, not restaurants, from every live
// restaurant that can deliver to the customer's point. A card always shows price and portion.
//
//   - Dishes that can be ordered right now come first (restaurant open and dish available); the rest stay
//     visible, greyed by the app.
//   - Pages are keyset pages on (orderable, dish id), so a page costs the same however far the customer scrolls
//     and a dish added meanwhile never shifts the next page.
//   - Search is a plain substring of the dish or restaurant name. A launch area has a few thousand dishes at
//     most; a trigram index is the next step when that stops being true.

const (
	galleryPage    = 30
	galleryPageMax = 60
	gallerySearch  = 60 // longest search text
)

// likePattern makes user text a literal substring pattern for ILIKE ... ESCAPE '\'.
func likePattern(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

// galleryCursor reads "<orderable 0|1>.<dish id>", the last card of the page before.
func galleryCursor(s string) (flag int, id int64, ok bool) {
	a, b, found := strings.Cut(s, ".")
	if !found || (a != "0" && a != "1") {
		return 0, 0, false
	}
	id, err := strconv.ParseInt(b, 10, 64)
	return int(a[0] - '0'), id, err == nil && id > 0
}

// GET /v1/food/gallery?lat=&lng=&q=&veg=1&tag=&after=&limit=
func (a *App) foodGallery(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("fgallery:"+me.PublicID, 60, 120) {
		return errRate
	}
	lat, lng, okPoint := latLngParams(r)
	if !okPoint {
		return badRequest("Choose your delivery location.")
	}
	query := r.URL.Query()
	search := strings.TrimSpace(query.Get("q"))
	tag := strings.ToLower(strings.TrimSpace(query.Get("tag")))
	if len([]rune(search)) > gallerySearch || len([]rune(tag)) > 30 {
		return badRequest("That search is too long.")
	}
	limit := galleryPage
	if s := query.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > galleryPageMax {
			return badRequest("That page size is not allowed.")
		}
		limit = n
	}
	afterFlag, afterID := -1, int64(0)
	if s := query.Get("after"); s != "" {
		var okCursor bool
		if afterFlag, afterID, okCursor = galleryCursor(s); !okCursor {
			return badRequest("That page link is not valid.")
		}
	}
	ctx := r.Context()
	area, err := servedArea(ctx, a.db, lat, lng)
	if err != nil {
		return err
	}
	out := map[string]any{"served": area != "", "area": area, "items": []map[string]any{}, "next": ""}
	if area == "" {
		return ok(w, out)
	}
	settings, err := loadFoodSettings(ctx, a.db, false)
	if err != nil {
		return err
	}
	rows, err := a.db.QueryContext(ctx, `
		SELECT i.id, i.public_id, i.name, i.price_paise, i.is_veg, i.portion, i.photos, i.available,
		       r.public_id, r.name, r.is_open, (r.is_open AND i.available) AS orderable
		FROM menu_items i
		JOIN restaurants r ON r.id = i.restaurant_id
		JOIN menu_categories c ON c.id = i.category_id
		WHERE i.archived_at IS NULL AND c.archived_at IS NULL AND r.status = 'live' AND r.archived_at IS NULL
		  AND ST_DWithin(r.loc, `+pointSQL+`, $3)
		  AND ($4::text = '' OR i.name ILIKE $5::text ESCAPE '\' OR r.name ILIKE $5::text ESCAPE '\')
		  AND (NOT $6::bool OR i.is_veg)
		  AND ($7::text = '' OR $7::text = ANY (i.tags))
		  AND ($8::int < 0 OR ((r.is_open AND i.available)::int, i.id) < ($8::int, $9::bigint))
		ORDER BY (r.is_open AND i.available) DESC, i.id DESC
		LIMIT $10`,
		lng, lat, float64(settings.MaxDistanceM)/roadFactor, search, likePattern(search), query.Get("veg") == "1", tag,
		afterFlag, afterID, limit+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	next, more := "", false
	for rows.Next() {
		var id, price int64
		var pid, name, portion, restPID, restName string
		var veg, available, open, orderable bool
		var photos pq.StringArray
		if err := rows.Scan(&id, &pid, &name, &price, &veg, &portion, &photos, &available, &restPID, &restName, &open, &orderable); err != nil {
			return err
		}
		if len(items) == limit { // one row more than the page: there is a next page, starting after the last card
			more = true
			break
		}
		photo := ""
		if len(photos) > 0 {
			photo = photos[0]
		}
		items = append(items, map[string]any{"id": pid, "name": name, "pricePaise": price, "isVeg": veg, "portion": portion, "photo": photo,
			"available": available, "orderable": orderable, "restaurant": map[string]any{"id": restPID, "name": restName, "isOpen": open}})
		flag := 0
		if orderable {
			flag = 1
		}
		next = fmt.Sprintf("%d.%d", flag, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !more {
		next = "" // the last page
	}
	out["items"], out["next"] = items, next
	return ok(w, out)
}
