package app

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"testing"

	"github.com/neighbor-app/server/internal/db"
)

func TestParseShopCode(t *testing.T) {
	for q, want := range map[string]string{"G-1001": "G-1001", "g 1001": "G-1001", "ap1003": "AP-1003", " C - 1042 ": "C-1042"} {
		if code, _, ok := parseShopCode(q); !ok || code != want {
			t.Errorf("parseShopCode(%q) = %q %v, want %q", q, code, ok, want)
		}
	}
	if code, no, ok := parseShopCode("1001"); !ok || code != "" || no != 1001 {
		t.Errorf("bare number: %q %d %v", code, no, ok)
	}
	for _, q := range []string{"XY-1001", "atta", "G-12", "milk 1001", "12"} {
		if _, _, ok := parseShopCode(q); ok {
			t.Errorf("parseShopCode(%q) should not be a code", q)
		}
	}
	for code, cat := range shopTypes {
		if !shopCategories[cat] || !regexp.MustCompile(`^[A-Z]{1,2}$`).MatchString(code) {
			t.Errorf("shop type %s: bad code or category %q", code, cat)
		}
	}
	for cat, code := range categoryShopType {
		if _, ok := shopTypes[code]; !ok || !shopCategories[cat] {
			t.Errorf("category %s maps to unknown type %s", cat, code)
		}
	}
}

// A seller picks the kind of shop; the shop gets a number nobody else has, which never changes, and the code
// (type-number) shows wherever the shop does and can be searched.
func TestShopCodes(t *testing.T) {
	_, client := setup(t)
	chemist, kirana, cust := client("chemist"), client("kirana"), client("cust")
	chemist.login("+919876565001", 12.9121, 77.6446, "Suresh")
	kirana.login("+919876565002", 12.9123, 77.6448, "Ramesh")
	cust.login("+919876565003", 12.9130, 77.6446, "Neha")
	shopBody := func(name string, extra map[string]any) map[string]any {
		b := map[string]any{"name": name, "address": "Shop 4, 27th Main", "area": "HSR Layout", "lat": 12.9121, "lng": 77.6446}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}

	if code, out := chemist.do("PUT", "/v1/me/shop", shopBody("Apollo Medical", map[string]any{"type": "XY"})); code != 400 {
		t.Fatalf("unknown shop type: %d %v", code, out)
	}
	if code, out := chemist.do("PUT", "/v1/me/shop", shopBody("Apollo Medical", nil)); code != 400 {
		t.Fatalf("no type and no category: %d %v", code, out)
	}
	s := chemist.must("PUT", "/v1/me/shop", shopBody("Apollo Medical", map[string]any{"type": "C"}))["shop"].(map[string]any)
	no := int64(s["number"].(float64))
	if s["type"] != "C" || s["code"] != fmt.Sprintf("C-%d", no) || s["category"] != "pharmacy" || no < 1001 {
		t.Fatalf("new chemist shop: %v", s)
	}
	// an app from before shop codes sends only the category: the matching type is chosen
	k := kirana.must("PUT", "/v1/me/shop", shopBody("Ramesh Kirana", map[string]any{"category": "grocery"}))["shop"].(map[string]any)
	kno := int64(k["number"].(float64))
	if k["type"] != "G" || kno == no || k["code"] != fmt.Sprintf("G-%d", kno) {
		t.Fatalf("kirana from an old app: %v", k)
	}

	// changing the type keeps the number; an old app editing the shop keeps the type
	s = chemist.must("PUT", "/v1/me/shop", shopBody("Apollo Medical & Hardware", map[string]any{"type": "H"}))["shop"].(map[string]any)
	if s["code"] != fmt.Sprintf("H-%d", no) || s["category"] != "home-kitchen" {
		t.Fatalf("type changed: %v", s)
	}
	s = chemist.must("PUT", "/v1/me/shop", shopBody("Apollo Medical & Hardware", map[string]any{"category": "home-kitchen"}))["shop"].(map[string]any)
	if s["code"] != fmt.Sprintf("H-%d", no) {
		t.Fatalf("old app edit lost the type: %v", s)
	}
	if got := chemist.must("GET", "/v1/me/shop", nil)["shop"].(map[string]any); got["code"] != s["code"] {
		t.Fatalf("my shop: %v", got)
	}
	// editing a shop doesn't use up numbers: the next new shop gets the next number
	late := client("late")
	late.login("+919876565004", 12.9125, 77.6450, "Mohan")
	l := late.must("PUT", "/v1/me/shop", shopBody("Mohan Fruits", map[string]any{"type": "F"}))["shop"].(map[string]any)
	if l["code"] != fmt.Sprintf("F-%d", kno+1) {
		t.Fatalf("edits used up shop numbers: kirana %d, next shop %v", kno, l["code"])
	}

	// customers see the code on shop cards, the shop page and the product page
	kirana.must("PUT", "/v1/me/mode", map[string]any{"mode": "shop"})
	prod := addProduct(t, kirana, map[string]any{"name": "Aashirvaad Atta", "unit": "5 kg", "price": 245})["id"].(string)
	kcode := k["code"].(string)
	home := cust.must("GET", "/v1/bazaar", nil)
	if shops := home["shops"].([]any); len(shops) != 1 || shops[0].(map[string]any)["code"] != kcode {
		t.Fatalf("bazaar shop cards: %v", home["shops"])
	}
	if f := home["fresh"].([]any); len(f) != 1 || f[0].(map[string]any)["shop"].(map[string]any)["code"] != kcode {
		t.Fatalf("product's shop card: %v", home["fresh"])
	}
	if sp := cust.must("GET", "/v1/shops/"+k["id"].(string), nil)["shop"].(map[string]any); sp["code"] != kcode {
		t.Fatalf("shop page: %v", sp)
	}
	if pp := cust.must("GET", "/v1/products/"+prod, nil)["shop"].(map[string]any); pp["code"] != kcode {
		t.Fatalf("product page: %v", pp)
	}

	// the code (in any spelling) or just the number finds the shop
	for _, q := range []string{kcode, fmt.Sprintf("g%d", kno), fmt.Sprintf("G %d", kno), fmt.Sprint(kno)} {
		res := cust.must("GET", "/v1/bazaar/search?q="+url.QueryEscape(q), nil)
		shops := res["shops"].([]any)
		if len(shops) == 0 || shops[0].(map[string]any)["code"] != kcode {
			t.Fatalf("search %q: %v", q, shops)
		}
		// a nearby shop's code isn't a product search: no widened "nothing within 3 km" results
		if q == fmt.Sprint(kno) {
			continue // a bare number is also searched as a product (a 5000 mAh power bank)
		}
		if res["wider"] != false || len(res["items"].([]any)) != 0 {
			t.Fatalf("search %q widened or matched products: wider %v, items %v", q, res["wider"], res["items"])
		}
	}
	// a shop 4 km away is found by its code too, marked as a wider result
	far := client("far")
	far.login("+919876565005", 12.9481, 77.6446, "Gopal")
	fs := far.must("PUT", "/v1/me/shop", map[string]any{"name": "Gopal Sabzi", "type": "V", "address": "Stall 2, Koramangala",
		"area": "Koramangala", "lat": 12.9481, "lng": 77.6446})["shop"].(map[string]any)
	far.must("PUT", "/v1/me/mode", map[string]any{"mode": "shop"})
	addProduct(t, far, map[string]any{"name": "Tamatar", "unit": "1 kg", "price": 40})
	res := cust.must("GET", "/v1/bazaar/search?q="+url.QueryEscape(fs["code"].(string)), nil)
	if shops := res["shops"].([]any); len(shops) != 1 || shops[0].(map[string]any)["code"] != fs["code"] || res["wider"] != true {
		t.Fatalf("far shop by code: wider %v, shops %v", res["wider"], shops)
	}
	// a code with the wrong type letter doesn't find it
	if shops := cust.must("GET", "/v1/bazaar/search?q="+url.QueryEscape(fmt.Sprintf("C-%d", kno)), nil)["shops"].([]any); len(shops) != 0 {
		t.Fatalf("wrong type letter: %v", shops)
	}

	// the customer's order shows the shop's code
	o := cust.must("POST", "/v1/orders", cart(k["id"].(string), prod, 1))
	if o["shop"].(map[string]any)["code"] != kcode {
		t.Fatalf("order shop: %v", o["shop"])
	}
}

// Shops that existed before migration 0024 get the type that matches their category and numbers in the order
// they opened; the next new shop continues after them.
func TestShopCodesMigrationNumbersExistingShops(t *testing.T) {
	_, client := setup(t)
	a, b, c := client("a"), client("b"), client("c")
	a.login("+919876565101", 12.9121, 77.6446, "Asha")
	b.login("+919876565102", 12.9121, 77.6446, "Bala")
	c.login("+919876565103", 12.9121, 77.6446, "Chetan")
	body := func(name, cat string) map[string]any {
		return map[string]any{"name": name, "category": cat, "address": "Main road", "area": "HSR Layout", "lat": 12.9121, "lng": 77.6446}
	}
	first := a.must("PUT", "/v1/me/shop", body("Asha Medical", "pharmacy"))["shop"].(map[string]any)["id"]
	second := b.must("PUT", "/v1/me/shop", body("Bala Fashions", "fashion"))["shop"].(map[string]any)["id"]

	if _, err := testApp.db.Exec(`
		ALTER TABLE shops DROP COLUMN shop_no, DROP COLUMN shop_type;
		DROP SEQUENCE IF EXISTS shop_no_seq;
		DELETE FROM schema_migrations WHERE version = '0024_shop_codes'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(context.Background(), testApp.db); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[any]string{first: "C-1001", second: "AP-1002"} {
		var code string
		if err := testApp.db.QueryRow(`SELECT shop_type || '-' || shop_no FROM shops WHERE public_id = $1`, id).Scan(&code); err != nil || code != want {
			t.Fatalf("existing shop %v: %q (%v), want %s", id, code, err, want)
		}
	}
	if got := c.must("PUT", "/v1/me/shop", map[string]any{"name": "Chetan Hardware", "type": "H", "address": "Main road", "area": "HSR Layout",
		"lat": 12.9121, "lng": 77.6446})["shop"].(map[string]any)["code"]; got != "H-1003" {
		t.Fatalf("next new shop: %v", got)
	}
}
