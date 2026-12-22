package app

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestFoodSearchHelpersAndSynonyms(t *testing.T) {
	for _, pair := range [][2]string{
		{"paneer", "panner"},
		{"cheese", "chiz"},
		{"biryani", "biriyani"},
		{"biryani", "bryani"},
		{"chicken", "chikn"},
		{"pizza", "piza"},
		{"burger", "buurger"},
		{"roll", "wrap"},
		{"momos", "momo"},
		{"paratha", "parotha"},
		{"chai", "tea"},
	} {
		a, okA := synonymIndex[normPhrase(pair[0])]
		b, okB := synonymIndex[normPhrase(pair[1])]
		if !okA || !okB || a != b {
			t.Errorf("%q and %q should share a food synonym group (%v/%d vs %v/%d)", pair[0], pair[1], okA, a, okB, b)
		}
	}
	if k := foodItemSearchKey("Creamy Panner Roll", "Spicy chef special", []string{"wrap", "snacks"}); !strings.Contains(k, "creamy") || !strings.Contains(k, "paner") || !strings.Contains(k, "wrap") {
		t.Fatalf("unexpected item search key: %q", k)
	}
	if k := restaurantSearchKey("Hello Pizza Cafe"); k != "helo pija cafe" {
		t.Fatalf("unexpected restaurant search key: %q", k)
	}
	if d := foodEditDistance("piza", "pizza"); d != 1 {
		t.Fatalf("expected edit distance 1, got %d", d)
	}
	if d := foodEditDistance("kitten", "sitting"); d != 3 {
		t.Fatalf("expected edit distance 3, got %d", d)
	}
	if n, ok := galleryOffsetCursor("o.30"); !ok || n != 30 {
		t.Fatalf("expected offset 30, got %d %v", n, ok)
	}
	for _, bad := range []string{"o.", "o.-1", "o.abc", "o.9999", "30"} {
		if _, ok := galleryOffsetCursor(bad); ok {
			t.Fatalf("expected bad offset cursor %q to fail", bad)
		}
	}
	if got := foodInr(19900); got != "₹199" {
		t.Fatalf("foodInr(19900) = %q", got)
	}
	if got := foodInr(24150); got != "₹241.50" {
		t.Fatalf("foodInr(24150) = %q", got)
	}
}

func TestFoodSmartSearchAndSuggest(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	chef, cust := client("chef"), client("cust")
	chef.login("+919876522001", foodLat, foodLng, "Chef")
	cust.login("+919876522002", foodLat, foodLng, "Karan")

	rest, cat, _ := liveRestaurantWithDish(t, owner, chef, "Hello Pizza Cafe", "+919876522001")
	p := "/v1/food/partner/restaurants/" + rest
	roll := chef.must("POST", p+"/items", map[string]any{
		"categoryId": cat, "name": "creamy panner roll", "pricePaise": 19900, "isVeg": true,
		"portion": "150 g", "description": "Soft kathi roll with creamy filling", "tags": []string{"spicy"},
	})["id"].(string)
	burger := chef.must("POST", p+"/items", map[string]any{
		"categoryId": cat, "name": "chiz burger", "pricePaise": 14900, "isVeg": true,
		"portion": "150 g", "description": "Grilled cheesy patty",
	})["id"].(string)
	biryani := chef.must("POST", p+"/items", map[string]any{
		"categoryId": cat, "name": "Chicken Biryani", "pricePaise": 24900, "isVeg": false,
		"portion": "500 g", "description": "Hyderabadi dum cooked masala",
	})["id"].(string)

	lat, lng := northOf(500)
	at := fmt.Sprintf("lat=%f&lng=%f", lat, lng)

	// Guard: food switch off returns 503.
	if code, _ := cust.do("GET", "/v1/food/suggest?"+at, nil); code != 503 {
		t.Fatalf("suggest while food is off: %d", code)
	}
	foodOn(t, owner)

	ids := func(out map[string]any) []string {
		var got []string
		for _, it := range out["items"].([]any) {
			got = append(got, it.(map[string]any)["id"].(string))
		}
		return got
	}
	has := func(list []string, target string) bool {
		for _, x := range list {
			if x == target {
				return true
			}
		}
		return false
	}

	// Real spelling-forgiving searches matching Karan's exact live menu!
	cases := []struct {
		q    string
		want string
	}{
		{"paneer roll", roll},
		{"panner", roll},
		{"wrap", roll},
		{"cheese burger", burger},
		{"buurger", burger},
		{"biriyani", biryani},
		{"bryani", biryani},
		{"chikn", biryani},
		{"hyderabadi", biryani},
		{"piza cafe", roll},
	}
	for _, tc := range cases {
		out := cust.must("GET", "/v1/food/gallery?q="+url.QueryEscape(tc.q)+"&"+at, nil)
		got := ids(out)
		if !has(got, tc.want) {
			t.Fatalf("query %q expected %s in %v", tc.q, tc.want, got)
		}
	}

	// Quick filters: maxPrice and openNow.
	cheap := ids(cust.must("GET", "/v1/food/gallery?maxPrice=15000&"+at, nil))
	if !has(cheap, burger) || has(cheap, roll) || has(cheap, biryani) {
		t.Fatalf("maxPrice=15000 unexpected: %v", cheap)
	}
	chef.must("PUT", p+"/open", map[string]any{"open": false})
	openOnly := ids(cust.must("GET", "/v1/food/gallery?open=1&"+at, nil))
	if len(openOnly) != 0 {
		t.Fatalf("expected 0 dishes when restaurant is closed and open=1, got %v", openOnly)
	}
	chef.must("PUT", p+"/open", map[string]any{"open": true})

	// Zero results with close misspelling returns didYouMean.
	miss := cust.must("GET", "/v1/food/gallery?q=sandwtch&"+at, nil)
	if len(ids(miss)) != 0 || miss["didYouMean"] == "" {
		t.Fatalf("expected didYouMean for sandwtch, got %v", miss)
	}

	// Suggest (empty box): returns recent searches and curated chips.
	emptySug := cust.must("GET", "/v1/food/suggest?"+at, nil)
	if len(emptySug["recent"].([]any)) == 0 {
		t.Fatalf("expected recent searches after querying, got %v", emptySug)
	}
	if len(emptySug["chips"].([]any)) == 0 {
		t.Fatalf("expected quick chips, got %v", emptySug)
	}

	// Suggest (typing): returns matching dish with rupee price.
	typed := cust.must("GET", "/v1/food/suggest?q=paner&"+at, nil)["items"].([]any)
	foundRoll := false
	for _, x := range typed {
		m := x.(map[string]any)
		if m["kind"] == "dish" && m["id"] == roll && strings.Contains(m["sub"].(string), "₹199") {
			foundRoll = true
		}
	}
	if !foundRoll {
		t.Fatalf("expected suggest for paner to include creamy panner roll with ₹199: %v", typed)
	}

	// Validation & security guards.
	if code, _ := cust.do("GET", "/v1/food/gallery?maxPrice=50&"+at, nil); code != 400 {
		t.Fatalf("bad maxPrice should 400, got %d", code)
	}
	if code, _ := cust.do("GET", "/v1/food/gallery?q=biryani&after=o.abc&"+at, nil); code != 400 {
		t.Fatalf("bad search offset cursor should 400, got %d", code)
	}
	if code, _ := cust.do("GET", "/v1/food/suggest?q="+strings.Repeat("a", 61)+"&"+at, nil); code != 400 {
		t.Fatalf("overlong suggest query should 400, got %d", code)
	}
	if code, _ := client("anon").do("GET", "/v1/food/suggest?"+at, nil); code != 401 {
		t.Fatalf("unauthenticated suggest should 401, got %d", code)
	}
}
