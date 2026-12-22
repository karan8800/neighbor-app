package app

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
)

// The Food Gallery (docs/designs/food-delivery-v1.md §9.1): dishes, not restaurants, from every live
// restaurant that can deliver to the customer's point. A card always shows price and portion.
//
//   - Dishes that can be ordered right now come first (restaurant open and dish available); the rest stay
//     visible, greyed by the app.
//   - Browse mode (no q) uses keyset pages on (orderable, dish id), so paging stays O(log N) and stable.
//   - Search mode (q set) reuses our Hinglish normalizer, food synonyms and pg_trgm GIN indexes
//     (0040_food_search.sql) for spelling-forgiving ranked results, plus didYouMean on zero hits.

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

// GET /v1/food/gallery?lat=&lng=&q=&veg=1&open=1&maxPrice=&tag=&after=&limit=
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
	if utf8.RuneCountInString(search) > gallerySearch || utf8.RuneCountInString(tag) > 30 {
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
	vegOnly := query.Get("veg") == "1"
	openOnly := query.Get("open") == "1"
	maxPrice := int64(0)
	if s := query.Get("maxPrice"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 100 || n > 5000000 {
			return badRequest("That price filter is not valid.")
		}
		maxPrice = n
	}

	sq, okq := parseSearch(search)
	smartSearch := search != "" && okq

	afterFlag, afterID, offset := -1, int64(0), 0
	if s := query.Get("after"); s != "" {
		if smartSearch {
			var okOff bool
			if offset, okOff = galleryOffsetCursor(s); !okOff {
				return badRequest("That page link is not valid.")
			}
		} else {
			var okCursor bool
			if afterFlag, afterID, okCursor = galleryCursor(s); !okCursor {
				return badRequest("That page link is not valid.")
			}
		}
	}

	ctx := r.Context()
	area, err := servedArea(ctx, a.db, lat, lng)
	if err != nil {
		return err
	}
	out := map[string]any{"served": area != "", "area": area, "items": []map[string]any{}, "next": "", "didYouMean": ""}
	if area == "" {
		return ok(w, out)
	}
	settings, err := loadFoodSettings(ctx, a.db, false)
	if err != nil {
		return err
	}
	maxDist := float64(settings.MaxDistanceM) / roadFactor

	var rows interface {
		Next() bool
		Scan(...any) error
		Err() error
		Close() error
	}
	if smartSearch {
		useSoft := utf8.RuneCountInString(sq.norm) >= 4
		qRows, qErr := a.db.QueryContext(ctx, `
			SELECT i.id, i.public_id, i.name, i.price_paise, i.is_veg, i.portion, i.photos, i.available,
			       r.public_id, r.name, r.is_open, (r.is_open AND i.available) AS orderable
			FROM menu_items i
			JOIN restaurants r ON r.id = i.restaurant_id
			JOIN menu_categories c ON c.id = i.category_id
			WHERE i.archived_at IS NULL AND c.archived_at IS NULL AND r.status = 'live' AND r.archived_at IS NULL
			  AND ST_DWithin(r.loc, `+pointSQL+`, $3::float8)
			  AND (NOT $4::bool OR i.is_veg)
			  AND (NOT $5::bool OR (r.is_open AND i.available))
			  AND ($6::bigint = 0 OR i.price_paise <= $6::bigint)
			  AND ($7::text = '' OR $7::text = ANY (i.tags))
			  AND (
				i.name ILIKE $8::text ESCAPE '\'
				OR r.name ILIKE $8::text ESCAPE '\'
				OR i.description ILIKE $8::text ESCAPE '\'
				OR i.search @@ to_tsquery('simple', $9::text)
				OR i.skey @@ to_tsquery('simple', $10::text)
				OR r.skey @@ to_tsquery('simple', $10::text)
				OR lower(i.name) % $11::text OR $11::text <% lower(i.name)
				OR i.search_key % $12::text OR $12::text <% i.search_key
				OR lower(r.name) % $11::text OR $11::text <% lower(r.name)
				OR ($13::bool AND word_similarity($12::text, i.search_key) >= 0.42)
			  )
			ORDER BY (r.is_open AND i.available) DESC,
			  (
				CASE WHEN lower(i.name) = lower($14::text) THEN 20
				     WHEN lower(i.name) LIKE lower($15::text) ESCAPE '\' THEN 12
				     WHEN i.name ILIKE $8::text ESCAPE '\' THEN 8
				     WHEN r.name ILIKE $8::text ESCAPE '\' THEN 4
				     ELSE 0 END
				+ ts_rank_cd(i.search, to_tsquery('simple', $9::text)) * 4
				+ ts_rank_cd(i.skey, to_tsquery('simple', $10::text)) * 3
				+ ts_rank_cd(r.skey, to_tsquery('simple', $10::text)) * 2
				+ GREATEST(word_similarity($11::text, lower(i.name)), word_similarity($12::text, i.search_key)) * 3
				+ similarity(lower(i.name), $11::text) * 2
				+ similarity(i.search_key, $12::text) * 1.5
				+ similarity(lower(r.name), $11::text)
			  ) DESC, i.id DESC
			OFFSET $16::int LIMIT $17::int`,
			lng, lat, maxDist, vegOnly, openOnly, maxPrice, tag,
			likePattern(search), sq.ts, sq.tsNorm, sq.phrase, sq.norm, useSoft,
			search, prefixPattern(search), offset, limit+1)
		if qErr != nil {
			return qErr
		}
		rows = qRows
	} else {
		qRows, qErr := a.db.QueryContext(ctx, `
			SELECT i.id, i.public_id, i.name, i.price_paise, i.is_veg, i.portion, i.photos, i.available,
			       r.public_id, r.name, r.is_open, (r.is_open AND i.available) AS orderable
			FROM menu_items i
			JOIN restaurants r ON r.id = i.restaurant_id
			JOIN menu_categories c ON c.id = i.category_id
			WHERE i.archived_at IS NULL AND c.archived_at IS NULL AND r.status = 'live' AND r.archived_at IS NULL
			  AND ST_DWithin(r.loc, `+pointSQL+`, $3::float8)
			  AND ($4::text = '' OR i.name ILIKE $5::text ESCAPE '\' OR r.name ILIKE $5::text ESCAPE '\')
			  AND (NOT $6::bool OR i.is_veg)
			  AND (NOT $7::bool OR (r.is_open AND i.available))
			  AND ($8::bigint = 0 OR i.price_paise <= $8::bigint)
			  AND ($9::text = '' OR $9::text = ANY (i.tags))
			  AND ($10::int < 0 OR ((r.is_open AND i.available)::int, i.id) < ($10::int, $11::bigint))
			ORDER BY (r.is_open AND i.available) DESC, i.id DESC
			LIMIT $12::int`,
			lng, lat, maxDist, search, likePattern(search), vegOnly, openOnly, maxPrice, tag,
			afterFlag, afterID, limit+1)
		if qErr != nil {
			return qErr
		}
		rows = qRows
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
		if len(items) == limit { // one row more than the page: there is a next page
			more = true
			break
		}
		photo := ""
		if len(photos) > 0 {
			photo = photos[0]
		}
		items = append(items, map[string]any{"id": pid, "name": name, "pricePaise": price, "isVeg": veg, "portion": portion, "photo": photo,
			"available": available, "orderable": orderable, "restaurant": map[string]any{"id": restPID, "name": restName, "isOpen": open}})
		if !smartSearch {
			flag := 0
			if orderable {
				flag = 1
			}
			next = fmt.Sprintf("%d.%d", flag, id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if smartSearch {
		if more && offset+limit <= foodMaxSearchOffset {
			next = fmt.Sprintf("o.%d", offset+limit)
		} else {
			next = ""
		}
		if offset == 0 {
			if len(items) == 0 {
				if guess := a.foodDidYouMean(ctx, lat, lng, maxDist, sq); guess != "" && !strings.EqualFold(guess, search) {
					out["didYouMean"] = guess
				}
			}
			a.logSearch(ctx, me, "food", sq, len(items))
		}
	} else if !more {
		next = "" // the last page
	}
	out["items"], out["next"] = items, next
	return ok(w, out)
}
