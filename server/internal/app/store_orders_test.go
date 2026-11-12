package app

import (
	"fmt"
	"net/url"
	"testing"
)

// storeWorld: store SP… with two shops next to each other in HSR, catalogue atta (both shops), salt (shop 2 only)
// and tea (shop 1 only, switched out of stock), and a customer 1 km away.
type storeFixture struct {
	admin, s1, s2, cust *tc
	shop1, shop2, store string
	atta, salt, tea     string
}

func storeWorld(t *testing.T, client func(string) *tc, phoneBase int) *storeFixture {
	t.Helper()
	f := &storeFixture{admin: adminForActionTest(client), s1: client("s1"), s2: client("s2"), cust: client("cust")}
	f.s1.login(fmt.Sprintf("+9198765%05d", phoneBase+1), 12.9121, 77.6446, "Ramesh")
	f.s2.login(fmt.Sprintf("+9198765%05d", phoneBase+2), 12.9125, 77.6450, "Suresh")
	f.cust.login(fmt.Sprintf("+9198765%05d", phoneBase+3), 12.9211, 77.6446, "Neha")
	f.shop1 = openShop(t, f.s1, "Ramesh Kirana", 12.9121, 77.6446)["code"].(string)
	f.shop2 = openShop(t, f.s2, "Suresh Stores", 12.9125, 77.6450)["code"].(string)
	f.store = f.admin.must("POST", "/v1/admin/stores", map[string]any{"name": "HSR 27th Main", "lat": 12.9123, "lng": 77.6448,
		"serveKm": 3, "reason": "First store"})["store"].(map[string]any)["code"].(string)
	for _, s := range []string{f.shop1, f.shop2} {
		f.admin.must("POST", "/v1/admin/stores/"+f.store, map[string]any{"action": "add-shop", "shop": s, "reason": "Market shop"})
	}
	item := func(name, unit string, price, share int) string {
		return f.admin.must("POST", "/v1/admin/catalog", map[string]any{"name": name, "unit": unit, "category": "grocery", "price": price,
			"shopPrice": share, "photos": []string{f.admin.uploadPNG()}, "reason": "Daily need"})["item"].(map[string]any)["id"].(string)
	}
	f.atta, f.salt, f.tea = item("Aashirvaad Atta", "5 kg", 245, 225), item("Tata Salt", "1 kg", 28, 25), item("Tata Tea", "250 g", 140, 120)
	give := func(shop string, ids ...string) {
		f.admin.must("POST", "/v1/admin/shops/"+shop+"/catalog", map[string]any{"action": "add", "items": ids, "reason": "Stocks it"})
	}
	give(f.shop1, f.atta, f.tea)
	give(f.shop2, f.atta, f.salt)
	// tea is out of stock at its only shop
	f.s1.must("PUT", "/v1/me/mode", map[string]any{"mode": "shop"})
	f.s2.must("PUT", "/v1/me/mode", map[string]any{"mode": "shop"})
	for _, p := range f.s1.must("GET", "/v1/me/shop/products", nil)["items"].([]any) {
		if m := p.(map[string]any); m["name"] == "Tata Tea" {
			f.s1.must("POST", "/v1/me/shop/products/"+m["id"].(string)+"/stock", map[string]any{"inStock": false})
		}
	}
	return f
}

func storeCart(items ...any) map[string]any {
	lines := []map[string]any{}
	for i := 0; i+1 < len(items); i += 2 {
		lines = append(lines, map[string]any{"item": items[i], "qty": items[i+1]})
	}
	return map[string]any{"items": lines, "payment": "cash", "address": "Flat 302, Sunrise Apartments", "landmark": "Near the park",
		"lat": 12.9211, "lng": 77.6446}
}

// undoStoreOrders rolls migration 0028 back, so tests of older migrations can drop the tables it points at.
const undoStoreOrders = `
	DROP TABLE store_order_events, store_ledger, delivery_jobs, store_order_items, store_bags, store_orders;
	DROP FUNCTION record_store_order_event();
	DELETE FROM schema_migrations WHERE version = '0028_store_orders';`

// Step 3: the customer near a store sees one store, no shops, only what a shop of it has in stock.
func TestStoreHome(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70100)

	home := f.cust.must("GET", "/v1/store", nil)
	st, _ := home["store"].(map[string]any)
	if st == nil || st["code"] != f.store {
		t.Fatalf("customer's store: %v", home)
	}
	got := names(home["items"].([]any))
	if fmt.Sprint(got) != "[Aashirvaad Atta Tata Salt]" {
		t.Fatalf("store items: %v", got)
	}
	for _, x := range home["items"].([]any) {
		m := x.(map[string]any)
		if m["shopPrice"] != nil || m["shop"] != nil || m["shops"] != nil || m["id"].(string)[:2] != "c_" {
			t.Fatalf("store item shows shop details: %v", m)
		}
	}
	if cats := home["categories"].([]any); len(cats) != 1 || cats[0].(map[string]any)["id"] != "grocery" || cats[0].(map[string]any)["count"] != 2.0 {
		t.Fatalf("categories: %v", cats)
	}
	// Hinglish search, category filter
	if got := names(f.cust.must("GET", "/v1/store?q="+url.QueryEscape("aata"), nil)["items"].([]any)); fmt.Sprint(got) != "[Aashirvaad Atta]" {
		t.Fatalf("search aata: %v", got)
	}
	if got := f.cust.must("GET", "/v1/store?cat=pharmacy", nil)["items"].([]any); len(got) != 0 {
		t.Fatalf("pharmacy: %v", got)
	}
	// a shop closing takes away what only it had; atta stays (the other shop has it)
	f.s2.must("PUT", "/v1/me/shop", map[string]any{"name": "Suresh Stores", "type": "G", "address": "Shop 5, 27th Main", "lat": 12.9125,
		"lng": 77.6450, "isOpen": false})
	if got := names(f.cust.must("GET", "/v1/store", nil)["items"].([]any)); fmt.Sprint(got) != "[Aashirvaad Atta]" {
		t.Fatalf("after shop 2 closed: %v", got)
	}
	// far from any store, or the store paused: no store (the app shows the shops near you instead)
	far := client("far")
	far.login("+919876570199", 12.9900, 77.6446, "Far")
	if st := far.must("GET", "/v1/store", nil)["store"]; st != nil {
		t.Fatalf("far customer got a store: %v", st)
	}
	f.admin.must("POST", "/v1/admin/stores/"+f.store, map[string]any{"action": "pause", "reason": "Closed today"})
	if st := f.cust.must("GET", "/v1/store", nil)["store"]; st != nil {
		t.Fatalf("paused store still serves: %v", st)
	}
}

// Step 4: one order, split into bags per shop, packed by the shops; nothing about other shops or the customer leaks.
func TestStoreOrderBags(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70200)

	q := f.cust.must("POST", "/v1/store/quote", storeCart(f.atta, 2, f.salt, 1))
	if q["subtotal"] != 518.0 || q["ok"] != true || q["total"].(float64) <= 518 {
		t.Fatalf("quote: %v", q)
	}
	// tea can't be bought (out of stock everywhere); unknown items are refused
	if q := f.cust.must("POST", "/v1/store/quote", storeCart(f.tea, 1)); q["ok"] != false {
		t.Fatalf("out of stock quote: %v", q)
	}
	if code, out := f.cust.do("POST", "/v1/store/orders", storeCart(f.tea, 1)); code != 409 || errCode(out) != "cart_changed" {
		t.Fatalf("order of out-of-stock: %d %v", code, out)
	}
	stale := storeCart(f.atta, 2, f.salt, 1)
	stale["expectSubtotal"] = 500
	if code, out := f.cust.do("POST", "/v1/store/orders", stale); code != 409 || errCode(out) != "cart_changed" {
		t.Fatalf("stale price: %d %v", code, out)
	}
	farDrop := storeCart(f.atta, 1)
	farDrop["lat"] = 12.9900
	if code, out := f.cust.do("POST", "/v1/store/orders", farDrop); code != 409 || errCode(out) != "too_far" {
		t.Fatalf("drop outside the store's range: %d %v", code, out)
	}

	o := f.cust.must("POST", "/v1/store/orders", storeCart(f.atta, 2, f.salt, 1))
	ref := o["id"].(string)
	if o["status"] != "placed" || o["subtotal"] != 518.0 || o["otp"] == nil || o["shops"] != nil || len(o["items"].([]any)) != 2 {
		t.Fatalf("placed order: %v", o)
	}
	// shop 2 has both, so one bag there; shop 1 has nothing to pack
	bags2 := f.s2.must("GET", "/v1/me/shop/bags", nil)["items"].([]any)
	if len(bags2) != 1 {
		t.Fatalf("shop 2 bags: %v", bags2)
	}
	b := bags2[0].(map[string]any)
	if b["order"] != ref || b["code"] != ref+" · "+f.shop2 || b["share"] != 475.0 || len(b["items"].([]any)) != 2 || b["pickupCode"] == nil {
		t.Fatalf("shop 2 bag: %v", b)
	}
	if b["address"] != nil || b["customer"] != nil || b["total"] != nil || b["otp"] != nil {
		t.Fatalf("bag shows the customer or the order's money: %v", b)
	}
	if bags1 := f.s1.must("GET", "/v1/me/shop/bags", nil)["items"].([]any); len(bags1) != 0 {
		t.Fatalf("shop 1 bags: %v", bags1)
	}
	// shop 1 can't act on shop 2's bag; nobody acts on a bag from the customer side
	if code, _ := f.s1.do("POST", "/v1/me/shop/bags/"+ref, map[string]any{"action": "packed"}); code != 404 {
		t.Fatalf("other shop packed the bag: %d", code)
	}

	// shop 2 can't supply: atta moves to shop 1, salt has no other shop and is dropped (not charged)
	if code, out := f.s2.do("POST", "/v1/me/shop/bags/"+ref, map[string]any{"action": "cant_supply"}); code != 400 {
		t.Fatalf("can't supply without a reason: %d %v", code, out)
	}
	f.s2.must("POST", "/v1/me/shop/bags/"+ref, map[string]any{"action": "cant_supply", "reason": "Atta and salt finished"})
	bags1 := f.s1.must("GET", "/v1/me/shop/bags", nil)["items"].([]any)
	if len(bags1) != 1 || len(bags1[0].(map[string]any)["items"].([]any)) != 1 {
		t.Fatalf("moved bag at shop 1: %v", bags1)
	}
	mine := f.cust.must("GET", "/v1/store/orders/"+ref, nil)
	if mine["subtotal"] != 490.0 || mine["status"] != "placed" {
		t.Fatalf("order after a line dropped: %v", mine)
	}
	dropped := 0
	for _, it := range mine["items"].([]any) {
		if m := it.(map[string]any); m["unavailable"] == true {
			dropped++
			if m["name"] != "Tata Salt" {
				t.Fatalf("dropped line: %v", m)
			}
		}
	}
	if dropped != 1 {
		t.Fatalf("dropped lines: %v", mine["items"])
	}
	// shop 1 packs: every live bag packed, so the order is ready for a rider; the customer can't cancel now
	f.s1.must("POST", "/v1/me/shop/bags/"+ref, map[string]any{"action": "packed"})
	if code, _ := f.s1.do("POST", "/v1/me/shop/bags/"+ref, map[string]any{"action": "packed"}); code != 409 {
		t.Fatalf("packed twice: %d", code)
	}
	if mine := f.cust.must("GET", "/v1/store/orders/"+ref, nil); mine["status"] != "ready" {
		t.Fatalf("order after packing: %v", mine)
	}
	if code, out := f.cust.do("POST", "/v1/store/orders/"+ref+"/cancel", map[string]any{"reason": "Changed my mind"}); code != 409 {
		t.Fatalf("cancel after packing: %d %v", code, out)
	}
	// another customer can't see it
	other := client("other")
	other.login("+919876570299", 12.9211, 77.6446, "Other")
	if code, _ := other.do("GET", "/v1/store/orders/"+ref, nil); code != 404 {
		t.Fatalf("someone else's order: %d", code)
	}

	// a second order, cancelled while placed: bags close and stock comes back
	o2 := f.cust.must("POST", "/v1/store/orders", storeCart(f.atta, 1))["id"].(string)
	f.cust.must("POST", "/v1/store/orders/"+o2+"/cancel", map[string]any{"reason": "Ordered by mistake"})
	for _, s := range []*tc{f.s1, f.s2} {
		for _, x := range s.must("GET", "/v1/me/shop/bags", nil)["items"].([]any) {
			if m := x.(map[string]any); m["order"] == o2 && m["status"] != "cancelled" {
				t.Fatalf("bag of a cancelled order: %v", m)
			}
		}
	}
	if list := f.cust.must("GET", "/v1/store/orders", nil)["items"].([]any); len(list) != 2 {
		t.Fatalf("my store orders: %v", list)
	}
}

// When every line drops, the order cancels itself; tracked stock is reserved and given back.
func TestStoreOrderNothingLeftAndStock(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70300)
	// salt: shop 2 keeps a count of 3
	var saltCopy string
	for _, p := range f.s2.must("GET", "/v1/me/shop/products", nil)["items"].([]any) {
		if m := p.(map[string]any); m["name"] == "Tata Salt" {
			saltCopy = m["id"].(string)
		}
	}
	f.s2.must("POST", "/v1/me/shop/products/"+saltCopy+"/stock", map[string]any{"inStock": true, "stock": 3})
	if code, out := f.cust.do("POST", "/v1/store/orders", storeCart(f.salt, 4)); code != 409 || errCode(out) != "cart_changed" {
		t.Fatalf("more than the stock: %d %v", code, out)
	}
	ref := f.cust.must("POST", "/v1/store/orders", storeCart(f.salt, 3))["id"].(string)
	stock := func() float64 {
		for _, p := range f.s2.must("GET", "/v1/me/shop/products", nil)["items"].([]any) {
			if m := p.(map[string]any); m["id"] == saltCopy {
				return m["stock"].(float64)
			}
		}
		return -1
	}
	if s := stock(); s != 0 {
		t.Fatalf("stock after the order: %v", s)
	}
	f.s2.must("POST", "/v1/me/shop/bags/"+ref, map[string]any{"action": "cant_supply", "reason": "Packets torn"})
	o := f.cust.must("GET", "/v1/store/orders/"+ref, nil)
	if o["status"] != "cancelled" || o["cancelledBy"] != "system" {
		t.Fatalf("order with nothing left: %v", o)
	}
	if s := stock(); s != 3 {
		t.Fatalf("stock after the bag was given back: %v", s)
	}
}
