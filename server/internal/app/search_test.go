package app

import (
	"fmt"
	"strings"
	"testing"
)

func TestSynonymsAndQueryExpansion(t *testing.T) {
	// Hindi ↔ English words meet, in their normalised spellings
	for _, pair := range [][2]string{{"doodh", "milk"}, {"dudh", "milk"}, {"charjer", "charger"}, {"pyaj", "onion"}, {"aata", "flour"}, {"fone", "mobile"}} {
		a, b := synonymIndex[normPhrase(pair[0])], synonymIndex[normPhrase(pair[1])]
		if _, ok := synonymIndex[normPhrase(pair[0])]; !ok || a != b {
			t.Errorf("%q and %q should share a group (%d vs %d)", pair[0], pair[1], a, b)
		}
	}
	// a two-word concept is read as one ("cold drink"), unknown words pass through
	groups := expandTerms(normWords(searchTerms("Amul cold drink 2L")))
	if len(groups) != 3 || groups[0][0] != "amul" || len(groups[1]) < 3 || groups[2][0] != "2l" {
		t.Fatalf("expansion: %v", groups)
	}
	q := tsQueryFor(expandTerms(normWords(searchTerms("amul doodh"))))
	if !strings.HasPrefix(q, "amul:* & (") || !strings.Contains(q, "dudh:*") || !strings.Contains(q, "milk:*") {
		t.Fatalf("tsquery: %q", q)
	}
	// nothing from the query can break the tsquery syntax
	for _, bad := range []string{"a' OR 1=1 --", "&&|!(", "🙂🙂", "   "} {
		sq, okq := parseSearch(bad)
		if okq && (strings.Contains(sq.ts, "'") || strings.Contains(sq.ts, "--")) {
			t.Fatalf("unsafe tsquery from %q: %q", bad, sq.ts)
		}
	}
	if s := trigramSimilarity("charjer", "charger"); s < 0.3 {
		t.Fatalf("typo similarity too low: %v", s)
	}
	if k := postSearchKey("Rajma Chawal", "ghar ka khana", map[string]any{"items": []map[string]any{{"name": "Rajma Chawal"}, {"name": "Roti"}}}); !strings.Contains(k, "rajma") || !strings.Contains(k, "roti") {
		t.Fatalf("post key: %q", k)
	}
}

func TestSearchAcrossSections(t *testing.T) {
	_, client := setup(t)
	// a cook with a dish, a neighbour renting a charger, a seller with a service and an item
	cook, renter, plumber := client("cook"), client("renter"), client("plumber")
	cook.login("+919876564001", 12.9121, 77.6446, "Meera")
	renter.login("+919876564002", 12.9131, 77.6446, "Vikram")
	plumber.login("+919876564003", 12.9141, 77.6446, "Suresh")
	cook.must("POST", "/v1/posts", map[string]any{"kind": "dish", "title": "Rajma chawal", "items": []map[string]any{{"name": "Rajma chawal", "price": 90, "qty": 4}},
		"photos": []string{cook.uploadPNG()}, "cookedAgo": 30, "avail": "2 hours", "veg": "veg", "pickup": true, "delivery": false})
	renter.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Mobile charger (Type-C)", "details": "33 W fast charger", "price": 20, "dur": "3 hours"})
	plumber.must("POST", "/v1/posts", map[string]any{"kind": "sell", "title": "Plumber for taps and pipes", "details": "15 years experience, same day", "price": 300,
		"cat": "other", "cond": "Good", "age": "1-2 years", "photos": []string{plumber.uploadPNG()}})

	cust := client("cust")
	cust.login("+919876564010", 12.9125, 77.6446, "Neha")
	titles := func(out map[string]any) []string {
		var ts []string
		for _, p := range out["posts"].([]any) {
			ts = append(ts, p.(map[string]any)["title"].(string))
		}
		return ts
	}
	// typo, Hinglish and synonyms, each in its own section
	if got := titles(cust.must("GET", "/v1/search?scope=food&q=rajmaa", nil)); len(got) != 1 || got[0] != "Rajma chawal" {
		t.Fatalf("food typo: %v", got)
	}
	if got := titles(cust.must("GET", "/v1/search?scope=rent&q=charjer", nil)); len(got) != 1 {
		t.Fatalf("rent typo: %v", got)
	}
	if got := titles(cust.must("GET", "/v1/search?scope=rent&q=adapter", nil)); len(got) != 1 {
		t.Fatalf("rent synonym: %v", got)
	}
	if got := titles(cust.must("GET", "/v1/search?scope=market&q=nal%20wala", nil)); len(got) != 1 {
		t.Fatalf("market Hindi synonym: %v", got)
	}
	// sections don't leak into each other
	if got := titles(cust.must("GET", "/v1/search?scope=food&q=charger", nil)); len(got) != 0 {
		t.Fatalf("food scope returned rent: %v", got)
	}
	if code, _ := cust.do("GET", "/v1/search?scope=bike&q=x", nil); code != 400 {
		t.Fatalf("bike has no search: %d", code)
	}
	// a close misspelling still finds the post; a miss offers the nearest known word and is logged for the owner
	if got := titles(cust.must("GET", "/v1/search?scope=market&q=plumbr", nil)); len(got) != 1 {
		t.Fatalf("market typo: %v", got)
	}
	miss := cust.must("GET", "/v1/search?scope=market&q=electricien", nil)
	if len(miss["posts"].([]any)) != 0 || miss["didYouMean"] != "electrician" {
		t.Fatalf("did you mean: %v", miss["didYouMean"])
	}
	// suggestions: as you type, plus recent and popular when the box is empty
	sug := cust.must("GET", "/v1/search/suggest?scope=rent&q=cha", nil)["items"].([]any)
	if len(sug) == 0 || sug[0].(map[string]any)["text"] != "Mobile charger (Type-C)" {
		t.Fatalf("suggest as you type: %v", sug)
	}
	empty := cust.must("GET", "/v1/search/suggest?scope=rent&q=", nil)["items"].([]any)
	if len(empty) == 0 || empty[0].(map[string]any)["kind"] != "recent" {
		t.Fatalf("recent searches: %v", empty)
	}
	// own posts are not in one's own results
	if got := titles(renter.must("GET", "/v1/search?scope=rent&q=charger", nil)); len(got) != 0 {
		t.Fatalf("own post in own search: %v", got)
	}
	if strings.Contains(fmt.Sprint(miss, sug), "+9198765") {
		t.Fatal("search leaked a phone number")
	}
	// a newer post that only mentions the word in its details ranks below the one named after it,
	// and "order" repeats that ranking with the public ids the client knows
	renter2 := client("renter2")
	renter2.login("+919876564004", 12.9129, 77.6446, "Asha")
	renter2.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Laptop stand", "details": "charger cable included", "price": 30, "dur": "3 hours"})
	ranked := cust.must("GET", "/v1/search?scope=rent&q=charger", nil)
	if got := titles(ranked); len(got) != 2 || got[0] != "Mobile charger (Type-C)" {
		t.Fatalf("ranking lost: %v", got)
	}
	order := ranked["order"].([]any)
	posts := ranked["posts"].([]any)
	for i := range posts {
		if id := posts[i].(map[string]any)["id"]; order[i] != id || !strings.HasPrefix(id.(string), "p") {
			t.Fatalf("order %v does not list public ids in post order", order)
		}
	}
}

func TestBazaarSearchSynonymsAndReport(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	t.Cleanup(func() { testApp.cfg.OwnerPhones = nil })
	seller, shop, _, _ := sellerWithProducts(t, client, "+919876564101")
	_ = seller
	cust := client("cust")
	cust.login("+919876564102", 12.9161, 77.6446, "Neha")
	// "doodh" finds "Amul Taaza Milk" through the synonym group
	got := names(cust.must("GET", "/v1/bazaar/search?q=doodh", nil)["items"].([]any))
	if len(got) != 1 || got[0] != "Amul Taaza Milk" {
		t.Fatalf("doodh → milk: %v", got)
	}
	// a miss offers the nearest product name and is counted for the owner
	// a brand typo still matches by spelling closeness
	if got := names(cust.must("GET", "/v1/bazaar/search?q=aashirwad", nil)["items"].([]any)); len(got) != 1 || got[0] != "Aashirvaad Atta" {
		t.Fatalf("typo in brand: %v", got)
	}
	cust.must("GET", "/v1/bazaar/search?q=paneer", nil) // nobody sells paneer yet
	// typing letter by letter leaves one log row, not one per keystroke
	for _, q := range []string{"pa", "pan", "pane", "paneer"} {
		cust.must("GET", "/v1/bazaar/search?q="+q, nil)
	}
	var paneerRows int
	testApp.db.QueryRow(`SELECT count(*) FROM search_log WHERE scope = 'bazaar' AND query LIKE 'pa%'`).Scan(&paneerRows)
	if paneerRows != 1 {
		t.Fatalf("prefix searches logged %d times", paneerRows)
	}
	owner := client("owner")
	owner.login("+919999900001", 12.91, 77.64, "Karan")
	owner.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	rep := owner.must("GET", "/v1/admin/search-report?days=7", nil)
	if rep["total"].(float64) < 2 || rep["zeroResults"].(float64) < 1 || !strings.Contains(fmt.Sprint(rep["missing"]), "paneer") {
		t.Fatalf("search report: %v", rep)
	}
	if code, _ := cust.do("GET", "/v1/admin/search-report", nil); code != 403 {
		t.Fatalf("customer read the report: %d", code)
	}
	_ = shop
}

// "Popular" suggestions show what several people in the searcher's own area looked for. The area always
// comes from the searcher's account (web sends a point with every search, which must not empty it), and one
// person's searches, however often repeated, never reach other people's suggestion lists.
func TestSearchPopularNeedsSeveralPeopleInTheArea(t *testing.T) {
	_, client := setup(t)
	renter := client("renter")
	renter.login("+919876564201", 12.9121, 77.6446, "Arjun")
	renter.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Aluminium ladder", "details": "6 feet", "price": 40, "dur": "3 hours"})
	renter2 := client("renter2")
	renter2.login("+919876564202", 12.9121, 77.6446, "Kavya")
	renter2.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Pregnancy pillow", "details": "clean", "price": 20, "dur": "3 hours"})

	people := make([]*tc, 5)
	for i := range people {
		people[i] = client(fmt.Sprintf("p%d", i))
		people[i].login(fmt.Sprintf("+91987656421%d", i), 12.9129, 77.6446, fmt.Sprintf("Person%d", i))
	}
	popular := func(c *tc) []string {
		var out []string
		for _, it := range c.must("GET", "/v1/search/suggest?scope=rent&q=", nil)["items"].([]any) {
			if m := it.(map[string]any); m["kind"] == "popular" {
				out = append(out, m["text"].(string))
			}
		}
		return out
	}
	search := func(c *tc, q string) {
		// the website always sends its map point along with the query
		c.must("GET", "/v1/search?scope=rent&lat=12.9129&lng=77.6446&q="+q, nil)
	}

	// one person searching something private again and again stays private
	for i := 0; i < 6; i++ {
		search(people[0], "pregnancy%20pillow")
	}
	search(people[0], "ladder")
	var area string
	if err := testApp.db.QueryRow(`SELECT area FROM search_log ORDER BY id DESC LIMIT 1`).Scan(&area); err != nil || area != "HSR Layout" {
		t.Fatalf("search filed under area %q (%v), want the account's area", area, err)
	}
	if got := popular(people[4]); len(got) != 0 {
		t.Fatalf("one person's searches shown to others: %v", got)
	}
	// three different people make it popular in their area
	search(people[1], "ladder")
	search(people[2], "Ladder")
	if got := popular(people[4]); len(got) != 1 || !strings.EqualFold(got[0], "ladder") {
		t.Fatalf("popular in the area: %v", got)
	}
	// someone in another area doesn't see it
	people[3].must("PATCH", "/v1/me", map[string]any{"nick": "Person3", "area": "Indiranagar", "lat": 12.9129, "lng": 77.6446})
	if got := popular(people[3]); len(got) != 0 {
		t.Fatalf("popular leaked to another area: %v", got)
	}
}
