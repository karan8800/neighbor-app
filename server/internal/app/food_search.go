package app

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Smart search helpers for Food Gallery & autocomplete.
//
// Builds on the repo's existing Hinglish folding (normWord), synonym groups (synonyms.go),
// PostgreSQL pg_trgm indexes (0040_food_search.sql), and privacy-safe search_log (0023_search.sql).
// Zero external search services, zero trackers, strictly parameterized SQL.

var foodPopularChips = []string{"Pizza", "Burger", "Biryani", "Paneer", "Roll", "Momos", "Chai", "Dosa"}

const (
	foodSuggestLimit    = 8
	foodMaxSearchOffset = 500
)

func foodInr(paise int64) string {
	neg := ""
	if paise < 0 {
		neg = "−"
		paise = -paise
	}
	whole, frac := paise/100, paise%100
	if frac == 0 {
		return neg + "₹" + strconv.FormatInt(whole, 10)
	}
	return neg + "₹" + strconv.FormatInt(whole, 10) + "." + strconv.FormatInt(frac+100, 10)[1:]
}

func restaurantSearchKey(name string) string {
	return strings.Join(normWords(allTerms(name)), " ")
}

func foodItemSearchKey(name, description string, tags []string) string {
	parts := make([]string, 0, len(tags)+2)
	parts = append(parts, name)
	parts = append(parts, tags...)
	parts = append(parts, description)
	return strings.Join(normWords(allTerms(strings.Join(parts, " "))), " ")
}

// prefixPattern makes user text a literal prefix pattern for LIKE ... ESCAPE '\'.
func prefixPattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

// galleryOffsetCursor reads "o.<offset>" used for ranked search pagination.
func galleryOffsetCursor(s string) (int, bool) {
	nStr, found := strings.CutPrefix(s, "o.")
	if !found || nStr == "" {
		return 0, false
	}
	n, err := strconv.Atoi(nStr)
	return n, err == nil && n >= 0 && n <= foodMaxSearchOffset
}

// foodEditDistance computes Levenshtein distance using O(min(len(a), len(b))) memory.
func foodEditDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) < len(rb) {
		ra, rb = rb, ra
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, ca := range ra {
		cur[0] = i + 1
		for j, cb := range rb {
			cost := 0
			if ca != cb {
				cost = 1
			}
			del := prev[j+1] + 1
			ins := cur[j] + 1
			sub := prev[j] + cost
			best := del
			if ins < best {
				best = ins
			}
			if sub < best {
				best = sub
			}
			cur[j+1] = best
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// foodDidYouMean suggests the closest live dish word or food vocabulary word when a search returns nothing.
func (a *App) foodDidYouMean(ctx context.Context, lat, lng, maxDist float64, sq searchQuery) string {
	qLen := utf8.RuneCountInString(sq.phrase)
	if qLen < 3 {
		return ""
	}
	var best string
	var score float64
	err := a.db.QueryRowContext(ctx, `
		SELECT w, GREATEST(similarity(w, $4::text), word_similarity($4::text, w)) AS s
		FROM (
			SELECT DISTINCT lower(i.name) AS w
			FROM menu_items i
			JOIN restaurants r ON r.id = i.restaurant_id
			JOIN menu_categories c ON c.id = i.category_id
			WHERE i.archived_at IS NULL AND c.archived_at IS NULL AND r.status = 'live' AND r.archived_at IS NULL
			  AND ST_DWithin(r.loc, `+pointSQL+`, $3::float8)
		) t
		WHERE w % $4::text OR similarity(w, $4::text) >= 0.25
		ORDER BY s DESC
		LIMIT 1`, lng, lat, maxDist, sq.phrase).Scan(&best, &score)
	if err != nil || score < 0.25 {
		best, score = "", 0
	}
	// Check single-word vocabulary with both trigram similarity and edit distance ("piza" -> "pizza", "bryni" -> "biryani").
	if len(sq.words) == 1 {
		normLen := utf8.RuneCountInString(sq.norm)
		maxEdits := 1
		if normLen >= 5 {
			maxEdits = 2
		}
		for _, w := range synonymWords {
			if strings.Contains(w, " ") {
				continue
			}
			s := trigramSimilarity(sq.norm, w) - 0.01*absFloat(float64(len(w)-len(sq.norm)))
			if s > score && s >= 0.42 {
				best, score = w, s
			}
			if normLen >= 4 {
				d := foodEditDistance(sq.norm, w)
				if d > 0 && d <= maxEdits {
					edScore := 1.0 - float64(d)/float64(max(normLen, utf8.RuneCountInString(w))+1)
					if edScore > score {
						best, score = w, edScore
					}
				}
			}
		}
	}
	return best
}

// GET /v1/food/suggest?lat=&lng=&q=: instant autocomplete, recent searches, popular searches and food chips.
func (a *App) foodSuggest(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("fsug:"+me.PublicID, 90, 180) {
		return errRate
	}
	lat, lng, okPoint := latLngParams(r)
	if !okPoint {
		return badRequest("Choose your delivery location.")
	}
	raw := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(raw) > gallerySearch {
		return badRequest("That search is too long.")
	}
	ctx := r.Context()
	area, err := servedArea(ctx, a.db, lat, lng)
	if err != nil {
		return err
	}
	recent := []string{}
	popular := []string{}
	items := []map[string]any{}
	chips := []string{}
	if area == "" {
		return ok(w, map[string]any{"recent": recent, "popular": popular, "chips": chips, "items": items})
	}
	if raw == "" {
		// Recent searches for this customer only (privacy-isolated per account).
		rows, err := a.db.QueryContext(ctx, `
			SELECT query FROM (
				SELECT DISTINCT ON (lower(query)) query, created_at
				FROM search_log
				WHERE scope = 'food' AND user_id = $1
				ORDER BY lower(query), created_at DESC
			) t
			ORDER BY created_at DESC
			LIMIT 5`, me.ID)
		if err == nil {
			for rows.Next() {
				var q string
				if rows.Scan(&q) == nil && q != "" {
					recent = append(recent, q)
				}
			}
			rows.Close()
		}
		// Popular searches in this coarse area (>= popularMinPeople distinct users).
		pArea := searchArea(me)
		if pArea != "" {
			prows, err := a.db.QueryContext(ctx, `
				SELECT min(query) AS q
				FROM search_log
				WHERE scope = 'food' AND area = $1 AND results > 0 AND created_at > now() - interval '30 days'
				GROUP BY normalised
				HAVING count(DISTINCT user_id) >= $2::int
				ORDER BY count(DISTINCT user_id) DESC, count(*) DESC
				LIMIT 6`, pArea, popularMinPeople)
			if err == nil {
				for prows.Next() {
					var q string
					if prows.Scan(&q) == nil && q != "" {
						popular = append(popular, q)
					}
				}
				prows.Close()
			}
		}
		chips = foodPopularChips
		return ok(w, map[string]any{"recent": recent, "popular": popular, "chips": chips, "items": items})
	}

	settings, err := loadFoodSettings(ctx, a.db, false)
	if err != nil {
		return err
	}
	maxDist := float64(settings.MaxDistanceM) / roadFactor
	sq, okq := parseSearch(raw)
	seen := map[string]bool{}
	addItem := func(kind, text, sub, id string) {
		key := kind + ":" + strings.ToLower(text)
		if text == "" || seen[key] || len(items) >= foodSuggestLimit {
			return
		}
		seen[key] = true
		items = append(items, map[string]any{"kind": kind, "text": text, "sub": sub, "id": id})
	}

	if okq {
		useSoft := utf8.RuneCountInString(sq.norm) >= 4
		drows, err := a.db.QueryContext(ctx, `
			SELECT i.public_id, i.name, r.name, i.price_paise, (r.is_open AND i.available) AS orderable
			FROM menu_items i
			JOIN restaurants r ON r.id = i.restaurant_id
			JOIN menu_categories c ON c.id = i.category_id
			WHERE i.archived_at IS NULL AND c.archived_at IS NULL AND r.status = 'live' AND r.archived_at IS NULL
			  AND ST_DWithin(r.loc, `+pointSQL+`, $3::float8)
			  AND (
				i.name ILIKE $4::text ESCAPE '\'
				OR i.search @@ to_tsquery('simple', $5::text)
				OR i.skey @@ to_tsquery('simple', $6::text)
				OR lower(i.name) % $7::text OR $7::text <% lower(i.name)
				OR i.search_key % $8::text OR $8::text <% i.search_key
				OR ($9::bool AND word_similarity($8::text, i.search_key) >= 0.42)
			  )
			ORDER BY (r.is_open AND i.available) DESC,
			  (CASE WHEN lower(i.name) LIKE lower($10::text) ESCAPE '\' THEN 10
			        WHEN i.name ILIKE $4::text ESCAPE '\' THEN 6 ELSE 0 END
			   + ts_rank_cd(i.search, to_tsquery('simple', $5::text)) * 3
			   + ts_rank_cd(i.skey, to_tsquery('simple', $6::text)) * 2
			   + GREATEST(word_similarity($7::text, lower(i.name)), word_similarity($8::text, i.search_key)) * 2) DESC,
			  i.id DESC
			LIMIT 6`,
			lng, lat, maxDist, likePattern(raw), sq.ts, sq.tsNorm, sq.phrase, sq.norm, useSoft, prefixPattern(raw))
		if err != nil {
			return err
		}
		for drows.Next() {
			var id, name, rname string
			var price int64
			var orderable bool
			if err := drows.Scan(&id, &name, &rname, &price, &orderable); err != nil {
				drows.Close()
				return err
			}
			sub := rname + " · " + foodInr(price)
			if !orderable {
				sub += " · Closed"
			}
			addItem("dish", name, sub, id)
		}
		drows.Close()
		if err := drows.Err(); err != nil {
			return err
		}

		rrows, err := a.db.QueryContext(ctx, `
			SELECT r.public_id, r.name, r.is_open
			FROM restaurants r
			WHERE r.status = 'live' AND r.archived_at IS NULL
			  AND ST_DWithin(r.loc, `+pointSQL+`, $3::float8)
			  AND (
				r.name ILIKE $4::text ESCAPE '\'
				OR r.skey @@ to_tsquery('simple', $5::text)
				OR lower(r.name) % $6::text OR $6::text <% lower(r.name)
			  )
			ORDER BY r.is_open DESC,
			  (CASE WHEN lower(r.name) LIKE lower($7::text) ESCAPE '\' THEN 6 ELSE 0 END
			   + similarity(lower(r.name), $6::text) * 3) DESC,
			  r.id DESC
			LIMIT 3`,
			lng, lat, maxDist, likePattern(raw), sq.tsNorm, sq.phrase, prefixPattern(raw))
		if err != nil {
			return err
		}
		for rrows.Next() {
			var id, name string
			var open bool
			if err := rrows.Scan(&id, &name, &open); err != nil {
				rrows.Close()
				return err
			}
			sub := "Restaurant"
			if !open {
				sub = "Restaurant · Closed now"
			}
			addItem("restaurant", name, sub, id)
		}
		rrows.Close()
		if err := rrows.Err(); err != nil {
			return err
		}

		if len(items) == 0 {
			if guess := a.foodDidYouMean(ctx, lat, lng, maxDist, sq); guess != "" && !strings.EqualFold(guess, raw) {
				addItem("did_you_mean", guess, "Did you mean this?", "")
			}
		}
	}
	return ok(w, map[string]any{"recent": recent, "popular": popular, "chips": chips, "items": items})
}
