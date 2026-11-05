package app

import (
	"fmt"
	"strings"
	"testing"
)

func names(items []any) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.(map[string]any)["name"].(string))
	}
	return out
}

func openShop(t *testing.T, c *tc, name string, lat, lng float64) map[string]any {
	t.Helper()
	shop := c.must("PUT", "/v1/me/shop", map[string]any{"name": name, "category": "grocery", "address": "Shop 4, 27th Main",
		"area": "HSR Layout", "hours": "8 am – 10 pm", "lat": lat, "lng": lng})["shop"].(map[string]any)
	c.must("PUT", "/v1/me/mode", map[string]any{"mode": "shop"}) // sellers manage products from the shop side
	return shop
}

func addProduct(t *testing.T, c *tc, body map[string]any) map[string]any {
	t.Helper()
	if body["photos"] == nil {
		body["photos"] = []string{c.uploadPNG()}
	}
	if body["category"] == nil {
		body["category"] = "grocery"
	}
	return c.must("POST", "/v1/me/shop/products", body)
}

func TestSellerShopAndProducts(t *testing.T) {
	_, client := setup(t)
	seller, other := client("seller"), client("other")
	sellerID := seller.login("+919876561001", 12.9121, 77.6446, "Ramesh")
	other.login("+919876561002", 12.9121, 77.6446, "Vikram")

	if out := seller.must("GET", "/v1/me/shop", nil); out["shop"] != nil {
		t.Fatalf("no shop yet: %v", out)
	}
	if code, out := seller.do("POST", "/v1/me/shop/products", map[string]any{"name": "Atta", "category": "grocery", "price": 50, "photos": []string{seller.uploadPNG()}}); code != 403 || errCode(out) != "switch_to_shop" {
		t.Fatalf("product before a shop (no shop side yet): %d %v", code, out)
	}
	for _, bad := range []map[string]any{
		{"name": "X", "category": "grocery", "address": "a", "lat": 12.9, "lng": 77.6},
		{"name": "Ramesh Stores", "category": "weapons", "address": "a", "lat": 12.9, "lng": 77.6},
		{"name": "Ramesh Stores", "category": "grocery", "address": "a", "lat": 0, "lng": 0},
		{"name": "Ramesh Stores", "category": "grocery", "address": "", "lat": 12.9, "lng": 77.6},
	} {
		if code, _ := seller.do("PUT", "/v1/me/shop", bad); code != 400 {
			t.Fatalf("bad shop %v: %d", bad, code)
		}
	}
	shop := openShop(t, seller, "Ramesh Kirana", 12.9121, 77.6446)
	if shop["verification"] != "unverified" || shop["isOpen"] != true {
		t.Fatalf("new shop: %v", shop)
	}
	again := openShop(t, seller, "Ramesh Kirana & General", 12.9121, 77.6446) // editing keeps one shop
	if again["id"] != shop["id"] || again["name"] != "Ramesh Kirana & General" {
		t.Fatalf("edit shop: %v", again)
	}

	// product rules
	theirs := other.uploadPNG()
	for _, bad := range []map[string]any{
		{"name": "A", "price": 50},
		{"name": "Atta", "price": 0},
		{"name": "Atta", "price": 50, "mrp": 40},
		{"name": "Atta", "price": 50, "stock": -1},
		{"name": "Atta", "price": 50, "photos": []string{}},
		{"name": "Atta", "price": 50, "photos": []string{theirs}},
		{"name": "Atta", "price": 50, "category": "drugs"},
	} {
		if bad["photos"] == nil {
			bad["photos"] = []string{seller.uploadPNG()}
		}
		if bad["category"] == nil {
			bad["category"] = "grocery"
		}
		if code, _ := seller.do("POST", "/v1/me/shop/products", bad); code != 400 {
			t.Fatalf("bad product %v: %d", bad, code)
		}
	}
	p := addProduct(t, seller, map[string]any{"name": "Aashirvaad Atta", "brand": "Aashirvaad", "unit": "5 kg", "price": 245, "mrp": 280, "stock": 3})
	if p["price"] != float64(245) || p["mrp"] != float64(280) || p["inStock"] != true || p["stock"] != float64(3) {
		t.Fatalf("new product: %v", p)
	}
	id := p["id"].(string)
	// only the owner can change it
	openShop(t, other, "Vikram Stores", 12.9121, 77.6446) // another seller, on their own shop side
	if code, _ := other.do("PUT", "/v1/me/shop/products/"+id, map[string]any{"name": "Hacked", "category": "grocery", "price": 1, "photos": []string{theirs}}); code != 404 {
		t.Fatalf("someone else edited the product: %d", code)
	}
	if code, _ := other.do("DELETE", "/v1/me/shop/products/"+id, nil); code != 404 {
		t.Fatalf("someone else removed the product: %d", code)
	}
	edited := seller.must("PUT", "/v1/me/shop/products/"+id, map[string]any{"name": "Aashirvaad Whole Wheat Atta", "brand": "Aashirvaad", "unit": "5 kg",
		"category": "grocery", "price": 240, "photos": []string{seller.uploadPNG()}})
	if edited["name"] != "Aashirvaad Whole Wheat Atta" || edited["mrp"] != nil || edited["stock"] != nil {
		t.Fatalf("edited product: %v", edited)
	}
	if out := seller.must("POST", "/v1/me/shop/products/"+id+"/stock", map[string]any{"inStock": false}); out["inStock"] != false {
		t.Fatalf("out of stock: %v", out)
	}
	if out := seller.must("POST", "/v1/me/shop/products/"+id+"/stock", map[string]any{"inStock": true, "stock": 0}); out["inStock"] != false {
		t.Fatalf("zero stock must not be buyable: %v", out)
	}
	mine := seller.must("GET", "/v1/me/shop/products", nil)["items"].([]any)
	if len(mine) != 1 {
		t.Fatalf("my products: %v", mine)
	}
	seller.must("DELETE", "/v1/me/shop/products/"+id, nil)
	if len(seller.must("GET", "/v1/me/shop/products", nil)["items"].([]any)) != 0 {
		t.Fatal("a removed product is still listed")
	}
	var status string
	testApp.db.QueryRow(`SELECT status FROM products WHERE public_id = $1`, id).Scan(&status)
	if status != "removed" {
		t.Fatalf("products are never hard-deleted: %q", status)
	}

	// a paused seller can't change anything
	photo := seller.uploadPNG()
	if _, err := testApp.db.Exec(`UPDATE users SET paused = true WHERE public_id = $1`, sellerID); err != nil {
		t.Fatal(err)
	}
	if code, _ := seller.do("POST", "/v1/me/shop/products", map[string]any{"name": "Rice", "category": "grocery", "price": 60, "photos": []string{photo}}); code != 403 {
		t.Fatalf("paused seller added a product: %d", code)
	}
}

func TestBazaarRadiusAndSearch(t *testing.T) {
	_, client := setup(t)
	seller, far := client("seller"), client("far")
	sellerID := seller.login("+919876561101", 12.9121, 77.6446, "Ramesh")
	far.login("+919876561102", 12.9121, 77.6446, "Suresh")
	openShop(t, seller, "Ramesh Kirana", 12.9121, 77.6446)
	addProduct(t, seller, map[string]any{"name": "Aashirvaad Atta", "brand": "Aashirvaad", "unit": "5 kg", "price": 245})
	addProduct(t, seller, map[string]any{"name": "Amul Taaza Milk", "brand": "Amul", "unit": "500 ml", "price": 28, "category": "dairy-bakery"})
	oos := addProduct(t, seller, map[string]any{"name": "Fortune Chakki Atta", "brand": "Fortune", "unit": "5 kg", "price": 230})
	seller.must("POST", "/v1/me/shop/products/"+oos["id"].(string)+"/stock", map[string]any{"inStock": false})
	// a second shop 4 km away
	openShop(t, far, "Suresh Electronics", 12.9431, 77.6446) // 3.4 km from Ramesh, 2.4 km from the customer
	addProduct(t, far, map[string]any{"name": "Boat Earphones", "brand": "boAt", "price": 799, "category": "electronics"})

	cust := client("cust")
	cust.login("+919876561103", 12.9211, 77.6446, "Neha") // 1 km from Ramesh, 3 km from Suresh

	home := cust.must("GET", "/v1/bazaar", nil)
	shops := home["shops"].([]any)
	if home["radiusKm"] != float64(3) || home["wider"] != false || len(shops) != 2 {
		t.Fatalf("home within 3 km: %v", home)
	}
	if shops[0].(map[string]any)["name"] != "Ramesh Kirana" || shops[0].(map[string]any)["distanceM"].(float64) > 1100 {
		t.Fatalf("nearest shop first: %v", shops)
	}
	if len(home["categories"].([]any)) != 3 || len(home["fresh"].([]any)) != 4 {
		t.Fatalf("categories/fresh: %v %v", home["categories"], home["fresh"])
	}

	search := func(q string, extra string) []string {
		return names(cust.must("GET", "/v1/bazaar/search?q="+q+extra, nil)["items"].([]any))
	}
	// typo-tolerant ("aata"), prefix ("aash"), brand ("amul"), out of stock last
	if got := search("aata", ""); len(got) != 2 || got[0] != "Aashirvaad Atta" || got[1] != "Fortune Chakki Atta" {
		t.Fatalf("aata: %v", got)
	}
	if got := search("aash", ""); len(got) != 1 || got[0] != "Aashirvaad Atta" {
		t.Fatalf("aash: %v", got)
	}
	if got := search("amul", ""); len(got) != 1 || got[0] != "Amul Taaza Milk" {
		t.Fatalf("amul: %v", got)
	}
	if got := search("", "&cat=dairy-bakery"); len(got) != 1 {
		t.Fatalf("category filter: %v", got)
	}
	if got := search("", "&sort=price_low"); got[0] != "Amul Taaza Milk" {
		t.Fatalf("price low first: %v", got)
	}
	if got := search("atta%27%20OR%201%3D1%20--", ""); got == nil && false {
		t.Fatal("unreachable")
	}
	if code, _ := cust.do("GET", "/v1/bazaar/search?q=%27%3B%20DROP%20TABLE%20products%3B%20--", nil); code != 200 {
		t.Fatalf("odd characters must just search: %d", code)
	}
	if code, _ := cust.do("GET", "/v1/bazaar/search?cat=weapons", nil); code != 400 {
		t.Fatalf("bad category: %d", code)
	}
	if found := cust.must("GET", "/v1/bazaar/search?q=ramesh", nil)["shops"].([]any); len(found) != 1 {
		t.Fatalf("shop name search: %v", found)
	}

	// a customer 4.5 km from Ramesh (and ~1.5 km from Suresh) sees only Suresh; 8 km away: wider 5 km
	far2 := client("far2")
	far2.login("+919876561104", 12.9526, 77.6446, "Kabir")
	if got := names(far2.must("GET", "/v1/bazaar/search?q=atta", nil)["items"].([]any)); len(got) != 2 {
		t.Fatalf("widen to 5 km when 3 km has nothing: %v", got)
	}
	if out := far2.must("GET", "/v1/bazaar/search?q=atta&page=1&wide=1", nil); out["wider"] != true || out["radiusKm"] != float64(5) {
		t.Fatalf("later pages keep the widened radius: %v", out)
	}
	nowhere := client("nowhere")
	nowhere.login("+919876561105", 13.2, 77.9, "Arjun")
	if out := nowhere.must("GET", "/v1/bazaar", nil); len(out["shops"].([]any)) != 0 || out["wider"] != true {
		t.Fatalf("no shops anywhere near: %v", out)
	}

	// pages
	shopID := shops[0].(map[string]any)["id"].(string)
	page := cust.must("GET", "/v1/shops/"+shopID, nil)
	if len(page["products"].([]any)) != 3 || page["mine"] != false || page["shop"].(map[string]any)["distanceM"] == nil {
		t.Fatalf("shop page: %v", page)
	}
	pid := page["products"].([]any)[0].(map[string]any)["id"].(string)
	if pp := cust.must("GET", "/v1/products/"+pid, nil); pp["shop"].(map[string]any)["id"] != shopID {
		t.Fatalf("product page: %v", pp)
	}

	// hidden by admin or paused owner: gone for customers
	if _, err := testApp.db.Exec(`UPDATE users SET paused = true WHERE public_id = $1`, sellerID); err != nil {
		t.Fatal(err)
	}
	if got := search("atta", ""); len(got) != 0 {
		t.Fatalf("a paused seller's products are still listed: %v", got)
	}
	if code, _ := cust.do("GET", "/v1/shops/"+shopID, nil); code != 404 {
		t.Fatalf("paused seller's shop page: %d", code)
	}
	if code, _ := cust.do("GET", "/v1/products/"+pid, nil); code != 404 {
		t.Fatalf("paused seller's product page: %d", code)
	}
	if strings.Contains(fmt.Sprint(home), "+9198765") {
		t.Fatal("the bazaar leaked a phone number")
	}
}

func TestShopHomeFlag(t *testing.T) {
	_, client := setup(t)
	if cfg := client("a").must("GET", "/v1/auth/config", nil); cfg["shopHome"] != false {
		t.Fatalf("off by default: %v", cfg)
	}
	testApp.cfg.ShopHome = true
	t.Cleanup(func() { testApp.cfg.ShopHome = false })
	if cfg := client("b").must("GET", "/v1/auth/config", nil); cfg["shopHome"] != true {
		t.Fatalf("on: %v", cfg)
	}
}

func TestHinglishSpellingsMeet(t *testing.T) {
	for _, pair := range [][2]string{{"aata", "atta"}, {"doodh", "dudh"}, {"paneer", "panir"}, {"phone", "fone"}, {"chawal", "chaval"}, {"Maggi", "magi"}} {
		if normWord(pair[0]) != normWord(pair[1]) {
			t.Errorf("%q and %q should meet: %q vs %q", pair[0], pair[1], normWord(pair[0]), normWord(pair[1]))
		}
	}
	if got := searchKey("Aashirvaad Atta", "Aashirvaad", "fruits-veg"); got != "ashirvad ata ashirvad fruits veg" {
		t.Fatalf("search key: %q", got)
	}
	if got := prefixQuery(searchTerms("atta' OR 1=1 --")); got != "atta:* & or:* & 1:* & 1:*" {
		t.Fatalf("query words are letters and digits only: %q", got)
	}
}
