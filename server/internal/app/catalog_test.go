package app

import (
	"context"
	"fmt"
	"net/url"
	"testing"

	"github.com/neighbor-app/server/internal/db"
)

// The NeighborDoor catalogue: staff list each product once (photo, name, unit, one fixed price for customers
// and the shop's share), then give it to shops. A shop's copy is a normal product, so the bazaar, cart and
// orders work as before, but only its stock switch belongs to the seller.
func TestCatalog(t *testing.T) {
	_, client := setup(t)
	admin := adminForActionTest(client)
	seller, cust := client("seller"), client("cust")
	seller.login("+919876568001", 12.9121, 77.6446, "Ramesh")
	cust.login("+919876568002", 12.9161, 77.6446, "Neha")
	shop := openShop(t, seller, "Ramesh Kirana", 12.9121, 77.6446)
	scode := shop["code"].(string)
	photo := admin.uploadPNG()
	item := func(extra map[string]any) map[string]any {
		b := map[string]any{"name": "Aashirvaad Atta", "brand": "Aashirvaad", "unit": "5 kg", "category": "grocery", "details": "Whole wheat",
			"price": 245, "shopPrice": 225, "mrp": 280, "photos": []string{photo}, "reason": "Top seller"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}

	// only operations and the owner list products; customers can't even look
	if code, _ := cust.do("GET", "/v1/admin/catalog", nil); code != 403 {
		t.Fatalf("customer read the catalogue: %d", code)
	}
	if code, _ := cust.do("POST", "/v1/admin/catalog", item(nil)); code != 403 {
		t.Fatalf("customer added to the catalogue: %d", code)
	}
	for _, bad := range []map[string]any{{"photos": []string{}}, {"shopPrice": 250}, {"shopPrice": 0}, {"mrp": 200}, {"category": "toys"},
		{"name": "A"}, {"price": 0}, {"reason": ""}, {"photos": []string{"not-an-upload"}}} {
		if code, out := admin.do("POST", "/v1/admin/catalog", item(bad)); code != 400 {
			t.Fatalf("bad item %v: %d %v", bad, code, out)
		}
	}
	it := admin.must("POST", "/v1/admin/catalog", item(nil))["item"].(map[string]any)
	id := it["id"].(string)
	if it["price"] != 245.0 || it["shopPrice"] != 225.0 || it["mrp"] != 280.0 || it["status"] != "active" || it["shops"] != 0.0 || it["unit"] != "5 kg" {
		t.Fatalf("new item: %v", it)
	}
	admin.must("POST", "/v1/admin/catalog", item(map[string]any{"name": "Amul Taaza Milk", "brand": "Amul", "unit": "500 ml", "category": "dairy-bakery",
		"price": 28, "shopPrice": 26, "mrp": nil}))
	// Hinglish spelling finds it; category filter
	list := admin.must("GET", "/v1/admin/catalog?q="+url.QueryEscape("aata"), nil)
	if items := list["items"].([]any); len(items) != 1 || items[0].(map[string]any)["id"] != id {
		t.Fatalf("search aata: %v", list)
	}
	if items := admin.must("GET", "/v1/admin/catalog?cat=dairy-bakery", nil)["items"].([]any); len(items) != 1 {
		t.Fatalf("dairy filter: %v", items)
	}

	// give it to a shop (twice is harmless); unknown shops and items are refused
	give := func(action string, ids ...string) (int, map[string]any) {
		return admin.do("POST", "/v1/admin/shops/"+scode+"/catalog", map[string]any{"action": action, "items": ids, "reason": "Kirana stocks atta"})
	}
	if code, out := give("add", id); code != 200 || out["changed"] != 1.0 {
		t.Fatalf("give: %d %v", code, out)
	}
	if code, out := give("add", id); code != 200 || out["changed"] != 0.0 {
		t.Fatalf("give twice: %d %v", code, out)
	}
	if code, out := admin.do("POST", "/v1/admin/shops/G-999999/catalog", map[string]any{"action": "add", "items": []string{id}, "reason": "No shop"}); code != 404 {
		t.Fatalf("unknown shop: %d %v", code, out)
	}
	if code, out := give("add", "c_nothere"); code != 404 {
		t.Fatalf("unknown item: %d %v", code, out)
	}
	many := make([]string, 101)
	for i := range many {
		many[i] = id
	}
	if code, _ := give("add", many...); code != 400 {
		t.Fatalf("101 items at once: %d", code)
	}
	shopItems := admin.must("GET", "/v1/admin/shops/"+scode+"/catalog", nil)["items"].([]any)
	if len(shopItems) != 1 || shopItems[0].(map[string]any)["id"] != id || shopItems[0].(map[string]any)["inStock"] != true {
		t.Fatalf("shop's catalogue items: %v", shopItems)
	}

	// the seller sees it as theirs, marked as catalogue, and may only switch its stock
	mine := seller.must("GET", "/v1/me/shop/products", nil)["items"].([]any)
	if len(mine) != 1 {
		t.Fatalf("seller products: %v", mine)
	}
	p := mine[0].(map[string]any)
	pid := p["id"].(string)
	if p["catalog"] != true || p["price"] != 245.0 || p["name"] != "Aashirvaad Atta" || p["shopPrice"] != 225.0 {
		t.Fatalf("seller's catalogue product: %v", p)
	}
	edit := map[string]any{"name": "Cheap Atta", "category": "grocery", "price": 10, "photos": []string{seller.uploadPNG()}}
	if code, out := seller.do("PUT", "/v1/me/shop/products/"+pid, edit); code != 409 || errCode(out) != "catalog_item" {
		t.Fatalf("seller edited a catalogue product: %d %v", code, out)
	}
	if code, out := seller.do("DELETE", "/v1/me/shop/products/"+pid, nil); code != 409 || errCode(out) != "catalog_item" {
		t.Fatalf("seller removed a catalogue product: %d %v", code, out)
	}
	seller.must("POST", "/v1/me/shop/products/"+pid+"/stock", map[string]any{"inStock": false})
	seller.must("POST", "/v1/me/shop/products/"+pid+"/stock", map[string]any{"inStock": true})

	// customers see a normal product (never the shop's share) and can order it
	pp := cust.must("GET", "/v1/products/"+pid, nil)
	if pp["price"] != 245.0 || pp["shopPrice"] != nil || pp["catalog"] != nil {
		t.Fatalf("customer product page: %v", pp)
	}
	o := cust.must("POST", "/v1/orders", cart(shop["id"].(string), pid, 2))
	if o["total"].(float64) < 490 {
		t.Fatalf("order of catalogue product: %v", o)
	}
	// the order keeps the shop's share of each line and NeighborDoor's margin, as they were at order time
	var linePrice, lineShare, margin int
	if err := testApp.db.QueryRow(`SELECT i.price, i.shop_price, o.catalog_margin FROM orders o JOIN order_items i ON i.order_id = o.id
		WHERE 'ND-' || o.number = $1`, o["id"]).Scan(&linePrice, &lineShare, &margin); err != nil || linePrice != 245 || lineShare != 225 || margin != 40 {
		t.Fatalf("order breakdown: price %d share %d margin %d, %v", linePrice, lineShare, margin, err)
	}
	if o["catalogMargin"] != nil || o["shopPrice"] != nil {
		t.Fatalf("customer order shows the shop's share: %v", o)
	}

	// a catalogue edit reaches every shop's copy
	ed := admin.must("POST", "/v1/admin/catalog/"+id, item(map[string]any{"action": "edit", "price": 250, "shopPrice": 228, "name": "Aashirvaad Shudh Atta"}))["item"].(map[string]any)
	if ed["price"] != 250.0 || ed["shops"] != 1.0 {
		t.Fatalf("edited item: %v", ed)
	}
	if pp := cust.must("GET", "/v1/products/"+pid, nil); pp["price"] != 250.0 || pp["name"] != "Aashirvaad Shudh Atta" {
		t.Fatalf("shop copy after edit: %v", pp)
	}
	// a customer whose cart still shows the old price is asked to check it, not charged the new one silently
	stale := cart(shop["id"].(string), pid, 1)
	stale["expectSubtotal"] = 245
	if code, out := cust.do("POST", "/v1/orders", stale); code != 409 || errCode(out) != "cart_changed" {
		t.Fatalf("order at a changed price: %d %v", code, out)
	}
	stale["expectSubtotal"] = 250
	cust.must("POST", "/v1/orders", stale)
	// hide takes it off every shop, unhide brings it back
	admin.must("POST", "/v1/admin/catalog/"+id, map[string]any{"action": "hide", "reason": "Recall"})
	if code, _ := cust.do("GET", "/v1/products/"+pid, nil); code != 404 {
		t.Fatalf("hidden item still sold: %d", code)
	}
	if code, out := admin.do("POST", "/v1/admin/catalog/"+id, map[string]any{"action": "hide", "reason": "Again"}); code != 409 {
		t.Fatalf("hide twice: %d %v", code, out)
	}
	admin.must("POST", "/v1/admin/catalog/"+id, map[string]any{"action": "unhide", "reason": "Recall over"})
	cust.must("GET", "/v1/products/"+pid, nil)

	// taking it off the shop removes the seller's copy; giving it again brings back the same product
	if code, out := give("remove", id); code != 200 || out["changed"] != 1.0 {
		t.Fatalf("take off: %d %v", code, out)
	}
	if mine := seller.must("GET", "/v1/me/shop/products", nil)["items"].([]any); len(mine) != 0 {
		t.Fatalf("seller still has it: %v", mine)
	}
	give("add", id)
	if mine := seller.must("GET", "/v1/me/shop/products", nil)["items"].([]any); len(mine) != 1 || mine[0].(map[string]any)["id"] != pid {
		t.Fatalf("given again: %v", mine)
	}
	if d := admin.must("GET", "/v1/admin/catalog/"+id, nil); len(d["shops"].([]any)) != 1 || d["shops"].([]any)[0].(map[string]any)["code"] != scode {
		t.Fatalf("item's shops: %v", d)
	}

	var n int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action LIKE 'catalog.%'`).Scan(&n); err != nil || n != 9 {
		t.Fatalf("audit rows: %d %v", n, err)
	}
}

// Support staff may look at the catalogue but not change it; finance can't see it.
func TestCatalogStaffPermissions(t *testing.T) {
	_, client := setup(t)
	for i, c := range []struct {
		scope     string
		view, add int
	}{{"support", 200, 403}, {"finance", 403, 403}} {
		staff := client(c.scope)
		id := staff.login(fmt.Sprintf("+91987656810%d", i+5), 12.9121, 77.6446, "Staff")
		if _, err := testApp.db.Exec(`UPDATE users SET role='admin', admin_scope=$2 WHERE public_id=$1`, id, c.scope); err != nil {
			t.Fatal(err)
		}
		staff.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
		if code, _ := staff.do("GET", "/v1/admin/catalog", nil); code != c.view {
			t.Fatalf("%s view: %d", c.scope, code)
		}
		if code, _ := staff.do("POST", "/v1/admin/catalog", map[string]any{"name": "Atta", "category": "grocery", "price": 10, "shopPrice": 9,
			"photos": []string{staff.uploadPNG()}, "reason": "Trying"}); code != c.add {
			t.Fatalf("%s add: %d", c.scope, code)
		}
	}
}

// Another staff member can edit a catalogue product and keep its photos; new photos must still be their own.
func TestCatalogEditByOtherStaff(t *testing.T) {
	_, client := setup(t)
	admin := adminForActionTest(client)
	seller := client("seller")
	seller.login("+919876568011", 12.9121, 77.6446, "Ramesh")
	out := admin.must("POST", "/v1/admin/catalog", map[string]any{"name": "Tata Salt", "unit": "1 kg", "category": "grocery",
		"price": 28, "shopPrice": 25, "photos": []string{admin.uploadPNG()}, "reason": "Daily need"})
	it := out["item"].(map[string]any)
	id, kept := it["id"].(string), it["photos"].([]any)[0].(string)

	ops := client("ops")
	uid := ops.login("+919876568107", 12.9121, 77.6446, "Ops")
	if _, err := testApp.db.Exec(`UPDATE users SET role='admin', admin_scope='operations' WHERE public_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	ops.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	edit := func(photos ...string) (int, map[string]any) {
		return ops.do("POST", "/v1/admin/catalog/"+id, map[string]any{"action": "edit", "name": "Tata Salt Lite", "unit": "1 kg",
			"category": "grocery", "price": 30, "shopPrice": 26, "photos": photos, "reason": "New price list"})
	}
	if code, out := edit(seller.uploadPNG()); code != 400 {
		t.Fatalf("someone else's photo was accepted: %d %v", code, out)
	}
	if code, out := edit(kept, ops.uploadPNG()); code != 200 {
		t.Fatalf("staff couldn't keep the product's photos: %d %v", code, out)
	} else if got := out["item"].(map[string]any); got["name"] != "Tata Salt Lite" || len(got["photos"].([]any)) != 2 {
		t.Fatalf("edit not saved: %v", got)
	}
	// a photo of another catalogue product is not "kept"
	other := admin.must("POST", "/v1/admin/catalog", map[string]any{"name": "Tata Tea", "unit": "250 g", "category": "grocery",
		"price": 140, "shopPrice": 120, "photos": []string{admin.uploadPNG()}, "reason": "Daily need"})
	if code, _ := edit(other["item"].(map[string]any)["photos"].([]any)[0].(string)); code != 400 {
		t.Fatalf("another product's photo was accepted: %d", code)
	}
}

// Migration 0026 on a database that already has shops and products: their products stay the seller's own.
func TestCatalogMigrationKeepsExistingProducts(t *testing.T) {
	_, client := setup(t)
	admin := adminForActionTest(client)
	seller := client("seller")
	seller.login("+919876568021", 12.9121, 77.6446, "Asha")
	shop := openShop(t, seller, "Asha Kirana", 12.9121, 77.6446)
	own := addProduct(t, seller, map[string]any{"name": "Homemade Pickle", "price": 120}) // the seller item itself
	if _, err := testApp.db.Exec(undoStoreOrders + `
		ALTER TABLE order_items DROP CONSTRAINT order_items_shop_price_check, DROP COLUMN shop_price;
		ALTER TABLE orders DROP CONSTRAINT orders_catalog_margin_check, DROP COLUMN catalog_margin;
		DROP INDEX products_catalog_idx; DROP INDEX products_shop_catalog_key;
		ALTER TABLE products DROP CONSTRAINT products_shop_price_check, DROP COLUMN shop_price, DROP COLUMN catalog_id;
		DROP TABLE catalog_items;
		DELETE FROM schema_migrations WHERE version = '0026_catalog'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(context.Background(), testApp.db); err != nil {
		t.Fatal(err)
	}
	for _, p := range seller.must("GET", "/v1/me/shop/products", nil)["items"].([]any) {
		if m := p.(map[string]any); m["id"] == own["id"] && (m["catalog"] != false || m["shopPrice"] != nil) {
			t.Fatalf("existing product became a catalogue product: %v", m)
		}
	}
	seller.must("PUT", "/v1/me/shop/products/"+own["id"].(string), map[string]any{"name": "Homemade Mango Pickle", "price": 130,
		"category": "grocery", "photos": own["photos"]})
	it := admin.must("POST", "/v1/admin/catalog", map[string]any{"name": "Tata Salt", "unit": "1 kg", "category": "grocery", "price": 28,
		"shopPrice": 25, "photos": []string{admin.uploadPNG()}, "reason": "After migration"})["item"].(map[string]any)
	if out := admin.must("POST", "/v1/admin/shops/"+shop["code"].(string)+"/catalog", map[string]any{"action": "add",
		"items": []string{it["id"].(string)}, "reason": "After migration"}); out["changed"] != float64(1) {
		t.Fatalf("give after migration: %v", out)
	}
}

// Found by the break-it review: odd ids, revived copies, the product limit, id prefixes, two staff editing at once.
func TestCatalogBreakIt(t *testing.T) {
	_, client := setup(t)
	admin := adminForActionTest(client)
	seller := client("seller")
	seller.login("+919876568031", 12.9121, 77.6446, "Ramesh")
	shop := openShop(t, seller, "Ramesh Kirana", 12.9121, 77.6446)
	scode := shop["code"].(string)
	it := admin.must("POST", "/v1/admin/catalog", map[string]any{"name": "Tata Salt", "unit": "1 kg", "category": "grocery", "price": 28,
		"shopPrice": 25, "photos": []string{admin.uploadPNG()}, "reason": "Daily need"})["item"].(map[string]any)
	id := it["id"].(string)
	give := func(action string, ids ...string) (int, map[string]any) {
		return admin.do("POST", "/v1/admin/shops/"+scode+"/catalog", map[string]any{"action": action, "items": ids, "reason": "Testing"})
	}

	// ids that can't be catalogue ids are "not found", never a server error (NUL bytes included)
	for _, bad := range []string{"c_%00", "c_" + url.PathEscape("\x00"), "p_abcdefghijklmnop", "c_TOOSHORT"} {
		if code, _ := admin.do("GET", "/v1/admin/catalog/"+bad, nil); code != 404 {
			t.Fatalf("GET catalogue id %q: %d", bad, code)
		}
		if code, _ := admin.do("POST", "/v1/admin/catalog/"+bad, map[string]any{"action": "hide", "reason": "Testing"}); code != 404 {
			t.Fatalf("POST catalogue id %q: %d", bad, code)
		}
	}
	if code, out := give("add", "c_\x00"); code != 404 || errCode(out) != "no_item" {
		t.Fatalf("NUL item id: %d %v", code, out)
	}

	// a copy has an id like any seller product (g_), not like a post (p_)
	give("add", id)
	seller.must("PUT", "/v1/me/mode", map[string]any{"mode": "shop"})
	copyOf := func() map[string]any {
		for _, p := range seller.must("GET", "/v1/me/shop/products", nil)["items"].([]any) {
			if m := p.(map[string]any); m["catalog"] == true {
				return m
			}
		}
		return nil
	}
	cp := copyOf()
	if pid := cp["id"].(string); pid[:2] != "g_" {
		t.Fatalf("catalogue copy id %q", pid)
	}
	// the seller counted stock down to 0; taken off and given again, it comes back sellable
	seller.must("POST", "/v1/me/shop/products/"+cp["id"].(string)+"/stock", map[string]any{"inStock": true, "stock": 0})
	sc := admin.must("GET", "/v1/admin/shops/"+scode+"/catalog", nil)["items"].([]any)[0].(map[string]any)
	if sc["inStock"] != false {
		t.Fatalf("admin view says in stock at a count of 0: %v", sc)
	}
	give("remove", id)
	give("add", id)
	if cp = copyOf(); cp["stock"] != nil || cp["inStock"] != true {
		t.Fatalf("revived copy: %v", cp)
	}

	// the 2,000-product limit counts only products the shop doesn't list yet
	if _, err := testApp.db.Exec(`INSERT INTO products (public_id, shop_id, name, category, price, photos)
		SELECT 'g_fill' || g, s.id, 'Filler ' || g, 'grocery', 10, '{}' FROM shops s, generate_series(1, 1999) g WHERE s.shop_type || '-' || s.shop_no = $1`, scode); err != nil {
		t.Fatal(err)
	}
	if code, out := give("add", id); code != 200 || out["changed"] != 0.0 {
		t.Fatalf("giving a product the full shop already lists: %d %v", code, out)
	}
	other := admin.must("POST", "/v1/admin/catalog", map[string]any{"name": "Tata Tea", "unit": "250 g", "category": "grocery", "price": 140,
		"shopPrice": 120, "photos": []string{admin.uploadPNG()}, "reason": "Daily need"})["item"].(map[string]any)
	if code, out := give("add", other["id"].(string)); code != 409 || errCode(out) != "too_many" {
		t.Fatalf("a new product past 2,000: %d %v", code, out)
	}

	// two staff editing at once: the second, from an older screen, is told instead of overwriting
	body := map[string]any{"action": "edit", "name": "Tata Salt", "unit": "1 kg", "category": "grocery", "price": 30, "shopPrice": 26,
		"photos": it["photos"], "reason": "New prices", "updatedAt": it["updatedAt"]}
	admin.must("POST", "/v1/admin/catalog/"+id, body)
	body["price"] = 35
	if code, out := admin.do("POST", "/v1/admin/catalog/"+id, body); code != 409 || errCode(out) != "stale" {
		t.Fatalf("edit from an old screen: %d %v", code, out)
	}

	// a seller sending the catalogue's own photos still gets the catalogue answer
	if code, out := seller.do("PUT", "/v1/me/shop/products/"+cp["id"].(string), map[string]any{"name": "Salt", "category": "grocery",
		"price": 5, "photos": it["photos"]}); code != 409 || errCode(out) != "catalog_item" {
		t.Fatalf("seller edit with catalogue photos: %d %v", code, out)
	}
}
