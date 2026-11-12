package app

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// A seller with an open shop and a few products, already switched to the shop side.
func sellerWithProducts(t *testing.T, client func(string) *tc, phone string) (seller *tc, shopID string, atta, milk string) {
	t.Helper()
	seller = client("seller-" + phone[len(phone)-4:])
	seller.login(phone, 12.9121, 77.6446, "Ramesh")
	shopID = openShop(t, seller, "Ramesh Kirana", 12.9121, 77.6446)["id"].(string)
	atta = addProduct(t, seller, map[string]any{"name": "Aashirvaad Atta", "unit": "5 kg", "price": 245, "mrp": 280, "stock": 3})["id"].(string)
	milk = addProduct(t, seller, map[string]any{"name": "Amul Taaza Milk", "unit": "500 ml", "price": 28, "category": "dairy-bakery"})["id"].(string)
	return
}

func cart(shop string, items ...any) map[string]any {
	lines := []map[string]any{}
	for i := 0; i+1 < len(items); i += 2 {
		lines = append(lines, map[string]any{"product": items[i], "qty": items[i+1]})
	}
	return map[string]any{"shop": shop, "items": lines, "fulfilment": "delivery", "payment": "cash",
		"address": "Flat 302, Sunrise Apartments", "landmark": "Near the park", "lat": 12.9161, "lng": 77.6446}
}

// wrongCode is a 4-digit code that is certainly not otp.
func wrongCode(otp string) string {
	b := []byte(otp)
	b[0] = '0' + (b[0]-'0'+1)%10
	return string(b)
}

// The 4-digit delivery code can't be guessed: after a few wrong tries the seller has to wait, and even the
// right code is refused until then (otherwise trying all 10,000 codes would take a couple of hours).
func TestDeliveryCodeTriesAreLimited(t *testing.T) {
	_, client := setup(t)
	seller, shop, atta, _ := sellerWithProducts(t, client, "+919876563101")
	cust := client("cust")
	cust.login("+919876563102", 12.9161, 77.6446, "Neha")
	o := cust.must("POST", "/v1/orders", cart(shop, atta, 1))
	ref, otp := o["id"].(string), o["otp"].(string)
	for _, act := range []string{"accept", "ready", "out"} {
		seller.must("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": act})
	}
	for i := 0; i < orderOTPTries; i++ {
		if code, out := seller.do("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "delivered", "otp": wrongCode(otp)}); code != 409 || errCode(out) != "otp_wrong" {
			t.Fatalf("wrong code %d: %d %v", i+1, code, out)
		}
	}
	if code, out := seller.do("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "delivered", "otp": otp}); code != 429 || errCode(out) != "otp_locked" {
		t.Fatalf("right code after too many wrong ones: %d %v", code, out)
	}
	if got := cust.must("GET", "/v1/orders/"+ref, nil)["status"]; got != "out" {
		t.Fatalf("order status after lockout: %v", got)
	}
	// the wait is per order: the seller's other orders are not blocked
	o2 := cust.must("POST", "/v1/orders", cart(shop, atta, 1))
	for _, act := range []string{"accept", "ready", "out"} {
		seller.must("POST", "/v1/me/shop/orders/"+o2["id"].(string), map[string]any{"action": act})
	}
	if d := seller.must("POST", "/v1/me/shop/orders/"+o2["id"].(string), map[string]any{"action": "delivered", "otp": o2["otp"]}); d["status"] != "delivered" {
		t.Fatalf("another order: %v", d)
	}
}

func TestOrderPlaceDeliverAndPay(t *testing.T) {
	_, client := setup(t)
	seller, shop, atta, milk := sellerWithProducts(t, client, "+919876563001")
	cust := client("cust")
	cust.login("+919876563002", 12.9161, 77.6446, "Neha")

	// the quote prices the cart from the server and flags problems
	q := cust.must("POST", "/v1/orders/quote", cart(shop, atta, 2, milk, 1))
	if q["subtotal"] != float64(518) || q["deliveryFee"] != float64(20) || q["total"] != float64(538) || q["ok"] != true {
		t.Fatalf("quote: %v", q)
	}
	if q2 := cust.must("POST", "/v1/orders/quote", cart(shop, atta, 5)); q2["ok"] != false || !strings.Contains(fmt.Sprint(q2["items"]), "only_3_left") {
		t.Fatalf("quote over stock: %v", q2)
	}
	for _, bad := range []map[string]any{
		{"shop": shop, "items": []map[string]any{}, "fulfilment": "delivery", "payment": "cash", "address": "Flat 302", "lat": 12.9, "lng": 77.6},
		{"shop": shop, "items": []map[string]any{{"product": atta, "qty": 0}}, "fulfilment": "delivery", "payment": "cash", "address": "Flat 302", "lat": 12.9, "lng": 77.6},
		{"shop": shop, "items": []map[string]any{{"product": atta, "qty": 1}}, "fulfilment": "delivery", "payment": "card", "address": "Flat 302", "lat": 12.9, "lng": 77.6},
		{"shop": shop, "items": []map[string]any{{"product": atta, "qty": 1}}, "fulfilment": "delivery", "payment": "cash", "address": "", "lat": 12.9, "lng": 77.6},
		{"shop": shop, "items": []map[string]any{{"product": atta, "qty": 1}}, "fulfilment": "teleport", "payment": "cash"},
	} {
		if code, _ := cust.do("POST", "/v1/orders", bad); code != 400 {
			t.Fatalf("bad order %v: %d", bad, code)
		}
	}
	// too far for delivery, fine for pickup
	far := cart(shop, atta, 1)
	far["lat"], far["lng"] = 13.05, 77.6446
	if code, out := cust.do("POST", "/v1/orders", far); code != 409 || errCode(out) != "too_far" {
		t.Fatalf("far delivery: %d %v", code, out)
	}
	// the seller can't buy from their own shop; a client-side price is ignored
	if code, out := seller.do("POST", "/v1/orders", cart(shop, atta, 1)); code != 403 { // seller is on the shop side
		t.Fatalf("seller ordering from the shop side: %d %v", code, out)
	}

	body := cart(shop, atta, 2, milk, 1)
	body["items"].([]map[string]any)[0]["price"] = 1 // unknown field → rejected by strict JSON
	if code, _ := cust.do("POST", "/v1/orders", body); code != 400 {
		t.Fatalf("client price field: %d", code)
	}
	o := cust.must("POST", "/v1/orders", cart(shop, atta, 2, milk, 1))
	ref := o["id"].(string)
	if !strings.HasPrefix(ref, "ND-") || o["status"] != "placed" || o["total"] != float64(538) || len(o["otp"].(string)) != 4 || o["canCancel"] != true {
		t.Fatalf("placed order: %v", o)
	}
	// stock reserved; prices snapshotted
	var stock int
	testApp.db.QueryRow(`SELECT stock FROM products WHERE public_id = $1`, atta).Scan(&stock)
	if stock != 1 {
		t.Fatalf("stock after order: %d", stock)
	}
	seller.must("PUT", "/v1/me/shop/products/"+atta, map[string]any{"name": "Aashirvaad Atta", "unit": "5 kg", "category": "grocery", "price": 999, "stock": 1, "photos": []string{seller.uploadPNG()}})
	if again := cust.must("GET", "/v1/orders/"+ref, nil); again["subtotal"] != float64(518) {
		t.Fatalf("a price change must not alter an old order: %v", again)
	}
	// a 4th packet can't be ordered now
	if code, out := cust.do("POST", "/v1/orders", cart(shop, atta, 2)); code != 409 || errCode(out) != "cart_changed" {
		t.Fatalf("over stock: %d %v", code, out)
	}

	// the seller's queue
	list := seller.must("GET", "/v1/me/shop/orders", nil)
	if len(list["items"].([]any)) != 1 || list["counts"].(map[string]any)["new"] != float64(1) || list["today"].(map[string]any)["sales"] != float64(538) {
		t.Fatalf("seller queue: %v", list)
	}
	so := list["items"].([]any)[0].(map[string]any)
	if so["customer"].(map[string]any)["name"] != "Neha" || so["otp"] != nil || strings.Contains(fmt.Sprint(so), "+91987656") {
		t.Fatalf("seller view leaks: %v", so)
	}
	if fmt.Sprint(so["actions"]) != "[accept reject]" {
		t.Fatalf("actions on a placed order: %v", so["actions"])
	}
	// wrong steps are refused; the happy path pushes the customer along
	if code, out := seller.do("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "delivered"}); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("skipping steps: %d %v", code, out)
	}
	seller.must("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "accept"})
	seller.must("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "ready"})
	out := seller.must("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "out"})
	if out["status"] != "out" {
		t.Fatalf("out for delivery: %v", out)
	}
	if co := cust.must("GET", "/v1/orders/"+ref, nil); co["canCancel"] != false {
		t.Fatalf("customer can still cancel after packing: %v", co)
	}
	if code, out := cust.do("POST", "/v1/orders/"+ref+"/cancel", map[string]any{"reason": "changed my mind"}); code != 409 || errCode(out) != "too_late" {
		t.Fatalf("late cancel: %d %v", code, out)
	}
	// delivery needs the customer's code
	otp := cust.must("GET", "/v1/orders/"+ref, nil)["otp"].(string)
	if code, out := seller.do("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "delivered", "otp": wrongCode(otp)}); code != 409 || errCode(out) != "otp_wrong" {
		t.Fatalf("wrong otp: %d %v", code, out)
	}
	done := seller.must("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "delivered", "otp": otp})
	if done["status"] != "delivered" || done["open"] != false || fmt.Sprint(done["actions"]) != "[paid]" {
		t.Fatalf("delivered: %v", done)
	}
	paid := seller.must("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "paid"})
	if paid["payment"].(map[string]any)["state"] != "paid" {
		t.Fatalf("paid: %v", paid)
	}
	// a finished order says so plainly instead of "wrong step", and the Done tab counts it
	if code, out := seller.do("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "accept"}); code != 409 || errCode(out) != "closed" {
		t.Fatalf("acting on a finished order: %d %v", code, out)
	}
	if counts := seller.must("GET", "/v1/me/shop/orders?view=done", nil)["counts"].(map[string]any); counts["done"] != float64(1) || counts["pending"] != float64(0) {
		t.Fatalf("done count: %v", counts)
	}
	// history is append-only and complete
	var events int
	testApp.db.QueryRow(`SELECT count(*) FROM order_events WHERE order_number = $1`, strings.TrimPrefix(ref, "ND-")).Scan(&events)
	if events != 6 { // placed, accepted, ready, out, delivered, paid
		t.Fatalf("order history rows: %d", events)
	}
	if _, err := testApp.db.Exec(`DELETE FROM order_events`); err == nil {
		t.Fatal("order history must be append-only")
	}
	if _, err := testApp.db.Exec(`UPDATE order_items SET price = 1`); err == nil {
		t.Fatal("order items must be append-only")
	}
	// customer history
	if mine := cust.must("GET", "/v1/orders", nil)["items"].([]any); len(mine) != 1 || mine[0].(map[string]any)["otp"] != nil {
		t.Fatalf("my orders (otp hidden once closed): %v", mine)
	}
	// nobody else sees it
	other := client("other")
	other.login("+919876563003", 12.9161, 77.6446, "Vikram")
	if code, _ := other.do("GET", "/v1/orders/"+ref, nil); code != 404 {
		t.Fatalf("someone else's order: %d", code)
	}
	if code, _ := other.do("POST", "/v1/orders/"+ref+"/cancel", map[string]any{}); code != 404 {
		t.Fatalf("someone else cancelling: %d", code)
	}
}

func TestOrderCancelRejectAndPickup(t *testing.T) {
	_, client := setup(t)
	seller, shop, atta, _ := sellerWithProducts(t, client, "+919876563101")
	cust := client("cust")
	cust.login("+919876563102", 12.9161, 77.6446, "Neha")

	// customer cancels a fresh order: stock comes back
	ref := cust.must("POST", "/v1/orders", cart(shop, atta, 2))["id"].(string)
	c := cust.must("POST", "/v1/orders/"+ref+"/cancel", map[string]any{"reason": "ordered by mistake"})
	if c["status"] != "cancelled" || c["cancelledBy"] != "customer" {
		t.Fatalf("cancel: %v", c)
	}
	var stock int
	testApp.db.QueryRow(`SELECT stock FROM products WHERE public_id = $1`, atta).Scan(&stock)
	if stock != 3 {
		t.Fatalf("stock after cancel: %d", stock)
	}
	if code, _ := cust.do("POST", "/v1/orders/"+ref+"/cancel", map[string]any{}); code != 409 {
		t.Fatalf("cancel twice: %d", code)
	}

	// seller rejects with a reason: stock comes back, customer sees why
	ref2 := cust.must("POST", "/v1/orders", cart(shop, atta, 3))["id"].(string)
	if code, _ := seller.do("POST", "/v1/me/shop/orders/"+ref2, map[string]any{"action": "reject"}); code != 400 {
		t.Fatalf("reject without a reason: %d", code)
	}
	seller.must("POST", "/v1/me/shop/orders/"+ref2, map[string]any{"action": "reject", "reason": "Atta just ran out, sorry"})
	if co := cust.must("GET", "/v1/orders/"+ref2, nil); co["status"] != "rejected" || co["cancelReason"] != "Atta just ran out, sorry" {
		t.Fatalf("rejected order: %v", co)
	}
	testApp.db.QueryRow(`SELECT stock FROM products WHERE public_id = $1`, atta).Scan(&stock)
	if stock != 3 {
		t.Fatalf("stock after reject: %d", stock)
	}

	// pickup: no address or OTP, no delivery fee, and the shop's address is shown
	p := map[string]any{"shop": shop, "items": []map[string]any{{"product": atta, "qty": 1}}, "fulfilment": "pickup", "payment": "upi"}
	po := cust.must("POST", "/v1/orders", p)
	if po["deliveryFee"] != float64(0) || po["total"] != float64(245) || po["otp"] != nil || po["payTo"] != "ramesh@okaxis" || po["shop"].(map[string]any)["address"] == "" {
		t.Fatalf("pickup order: %v", po)
	}
	pref := po["id"].(string)
	seller.must("POST", "/v1/me/shop/orders/"+pref, map[string]any{"action": "accept"})
	r := seller.must("POST", "/v1/me/shop/orders/"+pref, map[string]any{"action": "ready"})
	if fmt.Sprint(r["actions"]) != "[delivered reject paid]" {
		t.Fatalf("pickup ready actions: %v", r["actions"])
	}
	if d := seller.must("POST", "/v1/me/shop/orders/"+pref, map[string]any{"action": "delivered"}); d["status"] != "delivered" {
		t.Fatalf("pickup handed over without otp: %v", d)
	}

	// a closed shop or a paused seller can't take orders
	seller.must("PUT", "/v1/me/shop", map[string]any{"name": "Ramesh Kirana", "category": "grocery", "address": "Shop 4", "lat": 12.9121, "lng": 77.6446, "isOpen": false})
	if code, out := cust.do("POST", "/v1/orders", cart(shop, atta, 1)); code != 409 || errCode(out) != "shop_closed" {
		t.Fatalf("closed shop: %d %v", code, out)
	}
}

func TestOrderLastPacketRace(t *testing.T) {
	_, client := setup(t)
	_, shop, atta, _ := sellerWithProducts(t, client, "+919876563201")
	buyers := make([]*tc, 4)
	for i := range buyers {
		buyers[i] = client(fmt.Sprintf("b%d", i))
		buyers[i].login(fmt.Sprintf("+91987656330%d", i), 12.9161, 77.6446, "Buyer")
	}
	// 3 packets, 4 buyers each wanting 2: at most one can succeed
	var wg sync.WaitGroup
	codes := make([]int, len(buyers))
	for i, b := range buyers {
		wg.Add(1)
		go func(i int, b *tc) {
			defer wg.Done()
			codes[i], _ = b.do("POST", "/v1/orders", cart(shop, atta, 2))
		}(i, b)
	}
	wg.Wait()
	okCount := 0
	for _, c := range codes {
		if c == 200 {
			okCount++
		}
	}
	var stock int
	testApp.db.QueryRow(`SELECT stock FROM products WHERE public_id = $1`, atta).Scan(&stock)
	if okCount != 1 || stock != 1 {
		t.Fatalf("race: %d orders succeeded (codes %v), stock %d", okCount, codes, stock)
	}
}

func TestOrdersRespectSides(t *testing.T) {
	_, client := setup(t)
	seller, shop, atta, _ := sellerWithProducts(t, client, "+919876563401")
	cust := client("cust")
	cust.login("+919876563402", 12.9161, 77.6446, "Neha")
	ref := cust.must("POST", "/v1/orders", cart(shop, atta, 1))["id"].(string)
	// the customer can't use seller tools, even for their own order
	if code, _ := cust.do("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "accept"}); code != 403 {
		t.Fatalf("customer accepting: %d", code)
	}
	// the seller, back on the customer side, can't manage orders; on the shop side can't shop
	seller.must("PUT", "/v1/me/mode", map[string]any{"mode": "customer"})
	if code, out := seller.do("GET", "/v1/me/shop/orders", nil); code != 403 || errCode(out) != "switch_to_shop" {
		t.Fatalf("seller tools from the customer side: %d %v", code, out)
	}
	seller.must("PUT", "/v1/me/mode", map[string]any{"mode": "shop"})
	if code, out := seller.do("GET", "/v1/orders", nil); code != 403 || errCode(out) != "switch_to_customer" {
		t.Fatalf("customer orders from the shop side: %d %v", code, out)
	}
	// another seller never sees this shop's orders
	other, _, _, _ := sellerWithProducts(t, client, "+919876563403")
	if code, _ := other.do("GET", "/v1/me/shop/orders/"+ref, nil); code != 404 {
		t.Fatalf("another seller's order: %d", code)
	}
	if code, _ := other.do("POST", "/v1/me/shop/orders/"+ref, map[string]any{"action": "accept"}); code != 404 {
		t.Fatalf("another seller acting: %d", code)
	}
}
