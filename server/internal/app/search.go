package app

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
)

// One search engine for the customer side of the app.
//
//   scope=bazaar  → products in live shops (see shop.go, bazaarProducts)
//   scope=food    → open food requests and ready home-food dishes nearby
//   scope=rent    → open rent requests nearby
//   scope=market  → open marketplace items and services nearby
//
// How a query is matched (all scopes):
//   1. words are cleaned and normalised to a spelling-forgiving Hinglish form (normWord);
//   2. each word is expanded with its synonyms (synonyms.go: doodh ↔ milk, charjer ↔ charger);
//   3. every word must match as a prefix of the title/name/details (full text), OR the title must be
//      close in spelling (trigram similarity), OR the normalised key must match;
//   4. results come nearest-first within 3 km, widened to 5 km when 3 km has nothing;
//   5. with no results, "didYouMean" offers the closest known word (from what sellers listed and the
//      vocabulary), and every search is logged for suggestions and the owner's zero-result report.

const (
	searchPageSize = 30
	searchMaxQuery = 80
)

var searchScopes = set("bazaar", "food", "rent", "market")

// searchQuery holds the three forms one query is matched in.
type searchQuery struct {
	raw, phrase, norm string // "Amul doodh" / "amul doodh" / "amul dudh"
	ts, tsNorm        string // prefix tsqueries with synonyms: "amul:* & (dudh:* | milk:*)"
	words             []string
}

func parseSearch(q string) (searchQuery, bool) {
	q = strings.TrimSpace(q)
	words := searchTerms(q)
	if len(words) == 0 {
		return searchQuery{}, false
	}
	norm := normWords(words)
	groups := expandTerms(norm)
	// the raw-word query keeps exact spellings ("amul:*"); the normalised one carries the synonyms
	rawGroups := make([][]string, len(words))
	for i, w := range words {
		rawGroups[i] = []string{w}
	}
	return searchQuery{raw: q, phrase: strings.Join(words, " "), norm: strings.Join(norm, " "),
		ts: tsQueryFor(rawGroups), tsNorm: tsQueryFor(groups), words: words}, true
}

// postKinds: which post kinds each scope searches.
func postKinds(scope string) []string {
	switch scope {
	case "food":
		return []string{"food", "dish"}
	case "rent":
		return []string{"rent"}
	case "market":
		return []string{"sell"}
	}
	return nil
}

// searchPosts finds open, live posts of the scope's kinds within radius, best match and nearest first.
func (a *App) searchPosts(ctx context.Context, viewer *user, scope string, sq searchQuery, lat, lng, radius float64, offset, limit int) ([]int64, error) {
	rows, err := a.db.QueryContext(ctx, `
		SELECT p.id FROM posts p JOIN users o ON o.id = p.user_id
		WHERE p.kind = ANY($1) AND p.status = 'open' AND NOT p.hidden AND p.expires_at > now()
		  AND p.user_id <> $2 AND NOT o.paused AND NOT (p.extra ? 'seg') AND p.from_dish IS NULL
		  AND ST_DWithin(p.loc, ST_SetSRID(ST_MakePoint($4::float8, $3::float8), 4326)::geography, $5, false)
		  AND (p.search @@ to_tsquery('simple', $6) OR p.skey @@ to_tsquery('simple', $7)
		       OR lower(p.title) % $8 OR $8 <% lower(p.title) OR $9 <% p.search_key)
		ORDER BY (ts_rank_cd(p.search, to_tsquery('simple', $6)) * 2 + ts_rank_cd(p.skey, to_tsquery('simple', $7))
		          + similarity(lower(p.title), $8) + similarity(p.search_key, $9)) DESC,
		         ST_Distance(p.loc, ST_SetSRID(ST_MakePoint($4::float8, $3::float8), 4326)::geography) ASC, p.created_at DESC
		OFFSET $10 LIMIT $11`,
		pq.Array(postKinds(scope)), viewer.ID, lat, lng, radius, sq.ts, sq.tsNorm, sq.phrase, sq.norm, offset, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// didYouMean: the closest word sellers actually used (product names, post titles) or a vocabulary
// word, for a query that found nothing. Empty when nothing is close enough.
func (a *App) didYouMean(ctx context.Context, scope string, sq searchQuery) string {
	if len(sq.words) != 1 || utf8.RuneCountInString(sq.phrase) < 3 {
		return ""
	}
	var best string
	var score float64
	var q string
	if scope == "bazaar" {
		q = `SELECT w, similarity(w, $1) s FROM (SELECT DISTINCT lower(name) w FROM products WHERE status = 'active') t WHERE w % $1 ORDER BY s DESC LIMIT 1`
	} else {
		q = `SELECT w, similarity(w, $1) s FROM (SELECT DISTINCT lower(title) w FROM posts WHERE status = 'open' AND NOT hidden AND kind = ANY($2)) t WHERE w % $1 ORDER BY s DESC LIMIT 1`
	}
	var err error
	if scope == "bazaar" {
		err = a.db.QueryRowContext(ctx, q, sq.phrase).Scan(&best, &score)
	} else {
		err = a.db.QueryRowContext(ctx, q, sq.phrase, pq.Array(postKinds(scope))).Scan(&best, &score)
	}
	if err != nil || score < 0.3 {
		best, score = "", 0
	}
	// the vocabulary, in case the typo is of a common word ("chargr" → "charger"); between close scores,
	// prefer the word whose length matches the query ("electricien" → "electrician", not "electric")
	for _, w := range synonymWords {
		s := trigramSimilarity(sq.norm, w) - 0.01*absFloat(float64(len(w)-len(sq.norm)))
		if s > score && s >= 0.5 {
			best, score = w, s
		}
	}
	return best
}

// trigramSimilarity mirrors pg_trgm's measure closely enough for a short vocabulary scan.
func trigramSimilarity(a, b string) float64 {
	ta, tb := trigrams(a), trigrams(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	common := 0
	for t := range ta {
		if tb[t] {
			common++
		}
	}
	return float64(common) / float64(len(ta)+len(tb)-common)
}

func trigrams(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		r := []rune("  " + w + " ")
		for i := 0; i+3 <= len(r); i++ {
			out[string(r[i:i+3])] = true
		}
	}
	return out
}

// popularMinPeople is how many different people in an area must have searched something before it is
// offered to others as "Popular": a single person's searches (however often repeated) stay their own.
const popularMinPeople = 3

// searchArea is the coarse area a search is filed under: always the searcher's own current/saved area name,
// never a point the client sends, so the log holds no coordinates and nobody can aim at another area's list.
func searchArea(u *user) string { return clean(effectiveNearby(u).Area, 60) }

// logSearch keeps what was searched and how many results it got (owner report + suggestions).
// Searching as you type sends "cha", "char", "charg"…; the earlier prefixes typed by the same person
// in the last few seconds are replaced, so the log keeps only what they meant.
func (a *App) logSearch(ctx context.Context, viewer *user, scope string, sq searchQuery, results int) {
	_, _ = a.db.ExecContext(ctx, `DELETE FROM search_log WHERE user_id = $1 AND scope = $2 AND created_at > now() - interval '15 seconds' AND $3 LIKE lower(query) || '%'`,
		viewer.ID, scope, strings.ToLower(sq.raw))
	_, _ = a.db.ExecContext(ctx, `INSERT INTO search_log (scope, query, normalised, results, area, user_id) VALUES ($1, $2, $3, $4, $5, $6)`,
		scope, clean(sq.raw, searchMaxQuery), sq.norm, results, searchArea(viewer), viewer.ID)
}

// search: GET /v1/search?scope=food|rent|market&q=&page=
// (scope=bazaar is served by /bazaar/search, which shares the same matching and logging.)
func (a *App) search(w http.ResponseWriter, r *http.Request) error {
	me, ctx, qv := currentUser(r), r.Context(), r.URL.Query()
	scope := qv.Get("scope")
	if postKinds(scope) == nil {
		return badRequest("Unknown search scope.")
	}
	if utf8.RuneCountInString(qv.Get("q")) > searchMaxQuery {
		return badRequest("Search with fewer words.")
	}
	sq, okq := parseSearch(qv.Get("q"))
	if !okq {
		return ok(w, map[string]any{"posts": []any{}, "people": map[string]any{}, "more": false, "page": 0})
	}
	page, _ := strconv.Atoi(qv.Get("page"))
	if page < 0 || page > 50 {
		page = 0
	}
	if !a.rl.allow(fmt.Sprintf("search:%d", me.ID), 30, 120) {
		return errRate
	}
	lat, lng, _, okc := bazaarCenter(r)
	if !okc {
		return conflict("no_location", "Set your area to search near you.")
	}
	radius := bazaarRadius
	if qv.Get("wide") == "1" {
		radius = bazaarWideRadius
	}
	ids, err := a.searchPosts(ctx, me, scope, sq, lat, lng, radius, page*searchPageSize, searchPageSize+1)
	if err == nil && len(ids) == 0 && page == 0 && radius == bazaarRadius {
		radius = bazaarWideRadius
		ids, err = a.searchPosts(ctx, me, scope, sq, lat, lng, radius, 0, searchPageSize+1)
	}
	if err != nil {
		return err
	}
	more := len(ids) > searchPageSize
	if more {
		ids = ids[:searchPageSize]
	}
	out, err := a.buildPosts(ctx, me, ids, false)
	if err != nil {
		return err
	}
	// buildPosts orders by date; put the search ranking back. Clients only ever see public ids,
	// so "order" lists those (in rank order) and "posts" is already sorted the same way.
	rank := map[int64]int{}
	for i, id := range ids {
		rank[id] = i
	}
	posts, _ := out["posts"].([]postJSON)
	sort.SliceStable(posts, func(i, j int) bool { return rank[posts[i].internalID] < rank[posts[j].internalID] })
	order := make([]string, 0, len(posts))
	for _, p := range posts {
		order = append(order, p.ID)
	}
	out["posts"], out["order"] = posts, order
	out["more"], out["page"], out["radiusKm"], out["wider"] = more, page, radius/1000, radius > bazaarRadius
	if page == 0 {
		if len(ids) == 0 {
			out["didYouMean"] = a.didYouMean(ctx, scope, sq)
		}
		a.logSearch(ctx, me, scope, sq, len(ids))
	}
	return ok(w, out)
}

// suggest: GET /v1/search/suggest?scope=&q= — type-ahead: what sellers listed that starts with the
// words typed, plus the person's recent and the area's popular searches when the box is empty.
func (a *App) suggest(w http.ResponseWriter, r *http.Request) error {
	me, ctx, qv := currentUser(r), r.Context(), r.URL.Query()
	scope := qv.Get("scope")
	if !searchScopes[scope] {
		return badRequest("Unknown search scope.")
	}
	if !a.rl.allow(fmt.Sprintf("suggest:%d", me.ID), 60, 240) {
		return errRate
	}
	area := searchArea(me)
	items := []map[string]any{}
	seen := map[string]bool{}
	add := func(text, kind string) {
		k := strings.ToLower(text)
		if text == "" || seen[k] || len(items) >= 10 {
			return
		}
		seen[k] = true
		items = append(items, map[string]any{"text": text, "kind": kind})
	}
	sq, okq := parseSearch(qv.Get("q"))
	if !okq {
		// recent (mine) then popular (this area, last 30 days)
		rows, err := a.db.QueryContext(ctx, `SELECT query FROM search_log WHERE user_id = $1 AND scope = $2 ORDER BY id DESC LIMIT 20`, me.ID, scope)
		if err != nil {
			return err
		}
		for rows.Next() {
			var q string
			if rows.Scan(&q) == nil && len(items) < 5 {
				add(q, "recent")
			}
		}
		rows.Close()
		if area == "" {
			return ok(w, map[string]any{"items": items})
		}
		rows, err = a.db.QueryContext(ctx, `SELECT min(query) FROM search_log WHERE scope = $1 AND area = $2 AND results > 0 AND created_at > now() - interval '30 days'
			GROUP BY normalised HAVING count(DISTINCT user_id) >= $3
			ORDER BY count(DISTINCT user_id) DESC, count(*) DESC LIMIT 8`, scope, area, popularMinPeople)
		if err != nil {
			return err
		}
		for rows.Next() {
			var q string
			if rows.Scan(&q) == nil {
				add(q, "popular")
			}
		}
		rows.Close()
		return ok(w, map[string]any{"items": items})
	}
	lat, lng, _, okc := bazaarCenter(r)
	if !okc {
		return ok(w, map[string]any{"items": items})
	}
	if scope == "bazaar" {
		rows, err := a.db.QueryContext(ctx, `WITH `+liveShopsCTE+`
			SELECT DISTINCT ON (lower(p.name)) p.name FROM products p JOIN near n ON n.id = p.shop_id
			WHERE p.status = 'active' AND (p.search @@ to_tsquery('simple', $4) OR p.skey @@ to_tsquery('simple', $5) OR lower(p.name) LIKE $6 || '%')
			ORDER BY lower(p.name), p.id LIMIT 8`, lat, lng, bazaarWideRadius, sq.ts, sq.tsNorm, sq.phrase)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if rows.Scan(&name) == nil {
				add(name, "product")
			}
		}
		rows.Close()
		rows, err = a.db.QueryContext(ctx, `WITH `+liveShopsCTE+` SELECT n.name FROM near n WHERE lower(n.name) LIKE '%' || $4 || '%' ORDER BY n.dist LIMIT 3`,
			lat, lng, bazaarWideRadius, sq.phrase)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if rows.Scan(&name) == nil {
				add(name, "shop")
			}
		}
		rows.Close()
	} else {
		rows, err := a.db.QueryContext(ctx, `SELECT DISTINCT ON (lower(p.title)) p.title FROM posts p JOIN users o ON o.id = p.user_id
			WHERE p.kind = ANY($1) AND p.status = 'open' AND NOT p.hidden AND p.expires_at > now() AND NOT o.paused AND p.from_dish IS NULL
			  AND ST_DWithin(p.loc, ST_SetSRID(ST_MakePoint($3::float8, $2::float8), 4326)::geography, $4, false)
			  AND (p.search @@ to_tsquery('simple', $5) OR p.skey @@ to_tsquery('simple', $6) OR lower(p.title) LIKE $7 || '%')
			ORDER BY lower(p.title), p.id LIMIT 8`, pq.Array(postKinds(scope)), lat, lng, bazaarWideRadius, sq.ts, sq.tsNorm, sq.phrase)
		if err != nil {
			return err
		}
		for rows.Next() {
			var title string
			if rows.Scan(&title) == nil {
				add(title, "post")
			}
		}
		rows.Close()
	}
	// a synonym the person may not have typed ("doodh" → also "Milk")
	for _, g := range expandTerms(normWords(sq.words)) {
		for _, alt := range g[1:] {
			if len(items) < 10 {
				add(alt, "word")
			}
		}
	}
	return ok(w, map[string]any{"items": items})
}

// searchReport: GET /v1/admin/search-report?days=7 — what people looked for and didn't find.
func (a *App) searchReport(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days < 1 || days > 90 {
		days = 7
	}
	type row struct {
		Query, Scope, Area string
		Count              int
	}
	read := func(q string, args ...any) ([]map[string]any, error) {
		rows, err := a.db.QueryContext(r.Context(), q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var x row
			if err := rows.Scan(&x.Query, &x.Scope, &x.Area, &x.Count); err != nil {
				return nil, err
			}
			out = append(out, map[string]any{"query": x.Query, "scope": x.Scope, "area": x.Area, "count": x.Count})
		}
		return out, rows.Err()
	}
	missing, err := read(`SELECT min(query), scope, area, count(*) FROM search_log WHERE results = 0 AND created_at > now() - ($1 || ' days')::interval
		GROUP BY scope, area, normalised ORDER BY count(*) DESC LIMIT 50`, strconv.Itoa(days))
	if err != nil {
		return err
	}
	top, err := read(`SELECT min(query), scope, area, count(*) FROM search_log WHERE created_at > now() - ($1 || ' days')::interval
		GROUP BY scope, area, normalised ORDER BY count(*) DESC LIMIT 50`, strconv.Itoa(days))
	if err != nil {
		return err
	}
	var total, zero int
	if err := a.db.QueryRowContext(r.Context(), `SELECT count(*), count(*) FILTER (WHERE results = 0) FROM search_log WHERE created_at > now() - ($1 || ' days')::interval`,
		strconv.Itoa(days)).Scan(&total, &zero); err != nil {
		return err
	}
	return ok(w, map[string]any{"days": days, "total": total, "zeroResults": zero, "missing": missing, "top": top})
}

// postSearchKey is the spelling-forgiving key for a food request, dish, rent or marketplace post:
// its title, details, item names (home-food dishes) and category, normalised like product keys.
func postSearchKey(title, details string, extra map[string]any) string {
	parts := []string{title, details}
	if extra != nil {
		switch items := extra["items"].(type) {
		case []dishItem: // a home-food listing
			for _, it := range items {
				parts = append(parts, it.Name)
			}
		case []map[string]any:
			for _, it := range items {
				if n, ok := it["name"].(string); ok {
					parts = append(parts, n)
				}
			}
		}
		for _, k := range []string{"cat", "category", "service"} {
			if v, ok := extra[k].(string); ok {
				parts = append(parts, strings.ReplaceAll(v, "-", " "))
			}
		}
	}
	key := strings.Join(normWords(allTerms(strings.Join(parts, " "))), " ")
	if len(key) > 600 {
		key = key[:600]
	}
	return key
}

func absFloat(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
