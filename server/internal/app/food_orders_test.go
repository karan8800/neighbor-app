package app

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// Food v1, plan 2: addresses, orders, payment, refunds and the ledger.

const (
	billToPay  = 24143 // the design's worked example: ₹189 dish within 3 km
	gatewayFee = 483   // what the fake Razorpay says it kept
)

type foodWorld struct {
	t                     *testing.T
	srvURL                string
	rz                    *fakeRazorpay
	owner, chef, customer *tc
	rest, item, addr      string
	payN                  int
}

func newFoodWorld(t *testing.T) (*foodWorld, func(string) *tc) {
	t.Helper()
	srv, client := setup(t)
	w := &foodWorld{t: t, srvURL: srv.URL, rz: newFakeRazorpay(t)}
	testApp.cfg.RazorpayKeyID, testApp.cfg.RazorpayKeySecret, testApp.cfg.RazorpayWebhookSecret, testApp.cfg.RazorpayAPI =
		"rzp_test_key", "rzp_test_secret", "whsec_test", w.rz.srv.URL
	testApp.foodOrderBurst = 1000
	w.owner = foodOwner(t, client)
	w.chef, w.customer = client("chef"), client("customer")
	w.chef.login("+919876500061", foodLat, foodLng, "Chef")
	w.customer.login("+919876500062", foodLat, foodLng, "Asha")
	if _, err := testApp.db.Exec(`UPDATE users SET name = 'Asha Verma' WHERE phone = '+919876500062'`); err != nil {
		t.Fatal(err)
	}
	w.rest, _, w.item = liveRestaurantWithDish(t, w.owner, w.chef, "Sharma Kitchen", "+919876500061")
	foodOn(t, w.owner)
	w.addr = w.address(w.customer)
	return w, client
}

// address saves a home address 1 km north of the restaurant.
func (w *foodWorld) address(c *tc) string {
	w.t.Helper()
	lat, lng := northOf(1000)
	return c.must("POST", "/v1/food/addresses", map[string]any{"flat": "B-204", "landmark": "Near the park", "area": "Sector 62, Noida", "lat": lat, "lng": lng})["id"].(string)
}

func (w *foodWorld) orderBody(key string, qty int) map[string]any {
	return map[string]any{"restaurantId": w.rest, "addressId": w.addr, "idempotencyKey": key, "lines": []map[string]any{{"itemId": w.item, "qty": qty}}}
}

// place creates an order for one dish and returns its id and its Razorpay order id.
func (w *foodWorld) place(key string) (orderID, rzpOrderID string) {
	w.t.Helper()
	out := w.customer.must("POST", "/v1/food/orders", w.orderBody(key, 1))
	return out["order"].(map[string]any)["id"].(string), out["checkout"].(map[string]any)["rzpOrderId"].(string)
}

// paid registers a payment at the fake Razorpay, as if the customer had paid in the checkout.
func (w *foodWorld) paid(rzpOrderID, status string, amount int) string {
	w.t.Helper()
	w.payN++
	id := fmt.Sprintf("pay_Food%04d", w.payN)
	w.rz.mu.Lock()
	w.rz.payments[id] = map[string]any{"id": id, "order_id": rzpOrderID, "status": status, "amount": amount, "fee": gatewayFee, "method": "upi"}
	w.rz.mu.Unlock()
	return id
}

func (w *foodWorld) verify(orderID, rzpOrderID, paymentID string) (int, map[string]any) {
	return w.customer.do("POST", "/v1/food/orders/"+orderID+"/pay", map[string]any{"paymentId": paymentID,
		"signature": hmacHex("rzp_test_secret", rzpOrderID+"|"+paymentID)})
}

// placeAndPay returns a `placed` order.
func (w *foodWorld) placeAndPay(key string) (orderID, paymentID string) {
	w.t.Helper()
	orderID, rzpOrderID := w.place(key)
	paymentID = w.paid(rzpOrderID, "captured", billToPay)
	if code, out := w.verify(orderID, rzpOrderID, paymentID); code != 200 || out["order"].(map[string]any)["status"] != "placed" {
		w.t.Fatalf("pay: %d %v", code, out)
	}
	return
}

func (w *foodWorld) webhook(rzpOrderID, paymentID string, amount int) int {
	w.t.Helper()
	body := []byte(fmt.Sprintf(`{"event":"payment.captured","payload":{"payment":{"entity":{"id":%q,"order_id":%q,"status":"captured","amount":%d}}}}`, paymentID, rzpOrderID, amount))
	req, _ := http.NewRequest("POST", w.srvURL+"/hooks/razorpay", bytes.NewReader(body))
	req.Header.Set("X-Razorpay-Signature", hmacHex("whsec_test", string(body)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// partner does one of the kitchen's actions. "ready" needs a photo of the sealed bag, so one is taken.
func (w *foodWorld) partner(orderID, action, reason string) (int, map[string]any) {
	body := map[string]any{"action": action, "reason": reason}
	if action == "ready" {
		body["photoId"] = w.chef.uploadPNG()
	}
	return w.chef.do("POST", "/v1/food/partner/restaurants/"+w.rest+"/orders/"+orderID, body)
}

func (w *foodWorld) status(orderID string) string {
	w.t.Helper()
	return w.customer.must("GET", "/v1/food/orders/"+orderID, nil)["order"].(map[string]any)["status"].(string)
}

// ledger returns an order's rows as "party/kind" → paise. It fails the test when the rows of a settled
// order do not sum to zero.
func (w *foodWorld) ledger(orderID string) map[string]int64 {
	w.t.Helper()
	rows, err := testApp.db.Query(`SELECT l.party || '/' || l.kind, l.amount_paise FROM food_ledger l JOIN food_orders o ON o.id = l.order_id WHERE o.public_id = $1`, orderID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int64{}
	var sum int64
	for rows.Next() {
		var k string
		var v int64
		if err := rows.Scan(&k, &v); err != nil {
			w.t.Fatal(err)
		}
		out[k] += v
		sum += v
	}
	var settled bool
	if err := testApp.db.QueryRow(`SELECT settled_at IS NOT NULL FROM food_orders WHERE public_id = $1`, orderID).Scan(&settled); err != nil {
		w.t.Fatal(err)
	}
	if settled && sum != 0 {
		w.t.Fatalf("ledger of settled order %s is off by %d paise: %v", orderID, sum, out)
	}
	return out
}

func wantLedger(t *testing.T, got map[string]int64, want map[string]int64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("ledger rows: got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("ledger %s = %d, want %d (all: %v)", k, got[k], v, got)
		}
	}
}

// refundsSent sends what is pending and returns the amounts the fake Razorpay was asked to refund so far.
func (w *foodWorld) refundsSent() []int64 {
	w.t.Helper()
	// kickFoodRefunds may be sending in the background; claimed rows are skipped, so wait until none is pending.
	for i := 0; i < 100; i++ {
		if _, err := testApp.sendFoodRefunds(context.Background()); err != nil {
			w.t.Fatal(err)
		}
		var pending int
		if err := testApp.db.QueryRow(`SELECT count(*) FROM food_refunds WHERE status = 'pending' AND rzp_refund_id IS NULL AND tries = 0`).Scan(&pending); err != nil {
			w.t.Fatal(err)
		}
		if pending == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // let an in-flight background send finish its write
	w.rz.mu.Lock()
	defer w.rz.mu.Unlock()
	var out []int64
	for _, r := range w.rz.refunds {
		out = append(out, int64(r["amount"].(float64)))
	}
	return out
}

func TestFoodOrderPlacePayCookCancel(t *testing.T) {
	w, client := newFoodWorld(t)
	stranger, chefB := client("stranger"), client("chefB")
	stranger.login("+919876500063", foodLat, foodLng, "Stranger")
	chefB.login("+919876500064", foodLat, foodLng, "ChefB")
	restB, _, _ := liveRestaurantWithDish(t, w.owner, chefB, "Other Kitchen", "+919876500064")

	// Addresses: a flat number and a pin are required, and an address belongs to one person.
	lat, lng := northOf(1000)
	for name, body := range map[string]map[string]any{
		"no flat":     {"area": "Sector 62", "lat": lat, "lng": lng},
		"no area":     {"flat": "B-204", "lat": lat, "lng": lng},
		"no pin":      {"flat": "B-204", "area": "Sector 62"},
		"bad label":   {"flat": "B-204", "area": "Sector 62", "lat": lat, "lng": lng, "label": "castle"},
		"off the map": {"flat": "B-204", "area": "Sector 62", "lat": 95, "lng": lng},
	} {
		if code, out := w.customer.do("POST", "/v1/food/addresses", body); code != 400 {
			t.Fatalf("address %s: %d %v", name, code, out)
		}
	}
	if list := w.customer.must("GET", "/v1/food/addresses", nil)["items"].([]any); len(list) != 1 {
		t.Fatalf("addresses: %v", list)
	}
	if list := stranger.must("GET", "/v1/food/addresses", nil)["items"].([]any); len(list) != 0 {
		t.Fatalf("a stranger sees someone's addresses: %v", list)
	}
	if code, _ := stranger.do("DELETE", "/v1/food/addresses/"+w.addr, nil); code != 404 {
		t.Fatalf("a stranger removed someone's address: %d", code)
	}
	body := w.orderBody("stranger-key-1", 1)
	if code, out := stranger.do("POST", "/v1/food/orders", body); code != 404 || errCode(out) != "address_gone" {
		t.Fatalf("an order to someone else's address: %d %v", code, out)
	}

	// Place: the amount is the server's, and the same key is the same order.
	out := w.customer.must("POST", "/v1/food/orders", w.orderBody("order-key-0001", 1))
	order, checkout := out["order"].(map[string]any), out["checkout"].(map[string]any)
	id, rzpOrder := order["id"].(string), checkout["rzpOrderId"].(string)
	if order["status"] != "pending_payment" || order["bill"].(map[string]any)["toPay"] != float64(billToPay) || checkout["amountPaise"] != float64(billToPay) ||
		checkout["keyId"] != "rzp_test_key" || !strings.HasPrefix(order["ref"].(string), "ND-") {
		t.Fatalf("new order: %v", out)
	}
	w.rz.mu.Lock()
	asked := w.rz.orders[rzpOrder]["amount"]
	w.rz.mu.Unlock()
	if asked != float64(billToPay) {
		t.Fatalf("Razorpay was asked for %v, want %d", asked, billToPay)
	}
	again := w.customer.must("POST", "/v1/food/orders", w.orderBody("order-key-0001", 5)) // even with another cart
	if again["order"].(map[string]any)["id"] != id || again["checkout"].(map[string]any)["rzpOrderId"] != rzpOrder ||
		again["order"].(map[string]any)["bill"].(map[string]any)["toPay"] != float64(billToPay) {
		t.Fatalf("the same key made a different order: %v", again)
	}
	// An unpaid order never reaches the kitchen, and nobody else can see or pay it.
	orders := "/v1/food/partner/restaurants/" + w.rest + "/orders"
	if list := w.chef.must("GET", orders, nil)["items"].([]any); len(list) != 0 {
		t.Fatalf("the kitchen sees an unpaid order: %v", list)
	}
	if code, _ := w.partner(id, "accept", ""); code != 404 {
		t.Fatalf("the kitchen accepted an unpaid order: %d", code)
	}
	if code, _ := stranger.do("GET", "/v1/food/orders/"+id, nil); code != 404 {
		t.Fatalf("a stranger read an order: %d", code)
	}
	pay := w.paid(rzpOrder, "captured", billToPay)
	if code, _ := stranger.do("POST", "/v1/food/orders/"+id+"/pay", map[string]any{"paymentId": pay, "signature": hmacHex("rzp_test_secret", rzpOrder+"|"+pay)}); code != 404 {
		t.Fatalf("a stranger confirmed someone's payment: %d", code)
	}
	if code, _ := stranger.do("POST", "/v1/food/orders/"+id+"/cancel", map[string]any{}); code != 404 {
		t.Fatalf("a stranger cancelled an order: %d", code)
	}
	if code, _ := w.customer.do("POST", "/v1/food/orders/"+id+"/pay", map[string]any{"paymentId": pay, "signature": strings.Repeat("0", 64)}); code != 400 {
		t.Fatalf("a forged signature was accepted: %d", code)
	}
	if w.status(id) != "pending_payment" {
		t.Fatal("a refused payment changed the order")
	}

	// Pay: placed once, however many times the answer arrives.
	if code, out := w.verify(id, rzpOrder, pay); code != 200 || out["order"].(map[string]any)["status"] != "placed" {
		t.Fatalf("pay: %d %v", code, out)
	}
	if code, _ := w.verify(id, rzpOrder, pay); code != 200 {
		t.Fatalf("the same answer twice: %d", code)
	}
	if code := w.webhook(rzpOrder, pay, billToPay); code != 200 {
		t.Fatalf("webhook after the callback: %d", code)
	}
	wantLedger(t, w.ledger(id), map[string]int64{"customer/payment": -billToPay})

	// The kitchen sees what to cook and a first name. Nothing else about the customer.
	list := w.chef.must("GET", orders+"?tab=new", nil)["items"].([]any)
	if len(list) != 1 {
		t.Fatalf("new orders: %v", list)
	}
	seen := list[0].(map[string]any)
	if seen["customer"] != "Asha" || seen["itemTotalPaise"] != float64(18900) || len(seen["items"].([]any)) != 1 {
		t.Fatalf("kitchen view: %v", seen)
	}
	if s := fmt.Sprint(seen); strings.Contains(s, "Verma") || strings.Contains(s, "B-204") || strings.Contains(s, "98765") || strings.Contains(s, "toPay") || strings.Contains(s, "ommission") {
		t.Fatalf("the kitchen view leaks private data: %v", seen)
	}
	// Another restaurant cannot touch it, not even through its own URL.
	if code, _ := chefB.do("POST", orders+"/"+id, map[string]any{"action": "accept"}); code != 404 {
		t.Fatalf("another restaurant accepted the order: %d", code)
	}
	if code, _ := chefB.do("POST", "/v1/food/partner/restaurants/"+restB+"/orders/"+id, map[string]any{"action": "accept"}); code != 404 {
		t.Fatalf("another restaurant accepted the order through its own URL: %d", code)
	}
	if code, _ := w.customer.do("POST", orders+"/"+id, map[string]any{"action": "accept"}); code != 404 {
		t.Fatalf("the customer accepted their own order: %d", code)
	}

	// Cook: steps only go forward.
	if code, out := w.partner(id, "ready", ""); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("ready before accept: %d %v", code, out)
	}
	if code, _ := w.partner(id, "dance", ""); code != 400 {
		t.Fatalf("unknown action: %d", code)
	}
	if code, out := w.partner(id, "accept", ""); code != 200 || out["order"].(map[string]any)["status"] != "accepted" {
		t.Fatalf("accept: %d %v", code, out)
	}
	for _, action := range []string{"accept", "reject"} {
		if code, out := w.partner(id, action, "too late"); code != 409 || errCode(out) != "wrong_step" {
			t.Fatalf("%s after accept: %d %v", action, code, out)
		}
	}
	if code, _ := w.partner(id, "ready", ""); code != 200 {
		t.Fatalf("ready: %d", code)
	}
	if list := w.chef.must("GET", orders+"?tab=active", nil)["items"].([]any); len(list) != 1 {
		t.Fatalf("active orders: %v", list)
	}

	// The customer cancels after the food is cooked: the delivery fee comes back, the food does not.
	done := w.customer.must("POST", "/v1/food/orders/"+id+"/cancel", map[string]any{"reason": "Changed my mind"})["order"].(map[string]any)
	if done["status"] != "cancelled" || done["cancelBy"] != "customer" || done["refundedPaise"] != float64(3000) {
		t.Fatalf("cancel after accept: %v", done)
	}
	wantLedger(t, w.ledger(id), map[string]int64{
		"customer/payment": -billToPay, "customer/refund": 3000,
		"restaurant/food":  15109, // ₹189.00 − 17% commission (₹32.13) − 18% GST on it (₹5.78)
		"tax/gst":          1721,  // ₹9.45 food + ₹1.98 on the platform fee + ₹5.78 on the commission
		"gateway/fee":      gatewayFee,
		"platform/earning": billToPay - 3000 - 15109 - 1721 - gatewayFee,
	})
	if sent := w.refundsSent(); len(sent) != 1 || sent[0] != 3000 {
		t.Fatalf("refunds sent to Razorpay: %v", sent)
	}
	// A second tap, or the kitchen acting late, changes nothing and refunds nothing more.
	w.customer.must("POST", "/v1/food/orders/"+id+"/cancel", map[string]any{})
	if code, _ := w.partner(id, "cancel", "we also cancel"); code != 409 {
		t.Fatalf("the kitchen cancelled a cancelled order: %d", code)
	}
	if sent := w.refundsSent(); len(sent) != 1 {
		t.Fatalf("a second refund was sent: %v", sent)
	}
	var trail string
	if err := testApp.db.QueryRow(`SELECT string_agg(e.to_status, ' > ' ORDER BY e.id) FROM food_order_events e JOIN food_orders o ON o.id = e.order_id WHERE o.public_id = $1`, id).Scan(&trail); err != nil ||
		trail != "pending_payment > placed > accepted > ready > cancelled" {
		t.Fatalf("event trail: %q (%v)", trail, err)
	}
	if mine := w.customer.must("GET", "/v1/food/orders", nil)["items"].([]any); len(mine) != 1 || mine[0].(map[string]any)["id"] != id {
		t.Fatalf("my orders: %v", mine)
	}
	if list := w.chef.must("GET", orders+"?tab=done", nil)["items"].([]any); len(list) != 1 {
		t.Fatalf("done orders: %v", list)
	}
}

func TestFoodOrderRefundPaths(t *testing.T) {
	w, _ := newFoodWorld(t)
	fullRefund := map[string]int64{"customer/payment": -billToPay, "customer/refund": billToPay, "gateway/fee": gatewayFee, "platform/gateway_cost": -gatewayFee}
	db := testApp.db
	expectRefunds := 0
	refunded := func(name string) {
		t.Helper()
		expectRefunds++
		if sent := w.refundsSent(); len(sent) != expectRefunds || sent[len(sent)-1] != billToPay {
			t.Fatalf("%s: refunds sent %v, want %d of %d", name, sent, expectRefunds, billToPay)
		}
	}

	// The restaurant rejects: a reason is required, everything comes back, NeighborDoor bears the gateway fee.
	id, _ := w.placeAndPay("refund-key-0001")
	if code, _ := w.partner(id, "reject", ""); code != 400 {
		t.Fatalf("reject without a reason: %d", code)
	}
	if code, out := w.partner(id, "reject", "Out of paneer today"); code != 200 || out["order"].(map[string]any)["status"] != "rejected" {
		t.Fatalf("reject: %d %v", code, out)
	}
	wantLedger(t, w.ledger(id), fullRefund)
	refunded("rejected")
	if o := w.customer.must("GET", "/v1/food/orders/"+id, nil)["order"].(map[string]any); o["refundedPaise"] != float64(billToPay) || o["cancelReason"] != "Out of paneer today" ||
		!strings.Contains(fmt.Sprint(o["refundNote"]), "Refund started") {
		t.Fatalf("rejected order as the customer sees it: %v", o)
	}

	// Nobody answers within the time: missed, full refund.
	id, _ = w.placeAndPay("refund-key-0002")
	testApp.sweepFoodOrders(context.Background())
	if w.status(id) != "placed" {
		t.Fatal("the sweep closed an order that still had time")
	}
	if _, err := db.Exec(`UPDATE food_orders SET accept_by = now() - interval '1 second' WHERE public_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	testApp.sweepFoodOrders(context.Background())
	if w.status(id) != "missed" {
		t.Fatalf("unanswered order: %s", w.status(id))
	}
	wantLedger(t, w.ledger(id), fullRefund)
	refunded("missed")
	if code, _ := w.partner(id, "accept", ""); code != 409 {
		t.Fatalf("the kitchen accepted a missed order: %d", code)
	}

	// Never paid: expires with no money rows. A payment that arrives afterwards is refunded in full.
	id, rzpOrder := w.place("refund-key-0003")
	if _, err := db.Exec(`UPDATE food_orders SET pay_by = now() - interval '1 second' WHERE public_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	testApp.sweepFoodOrders(context.Background())
	if w.status(id) != "expired" {
		t.Fatalf("unpaid order: %s", w.status(id))
	}
	wantLedger(t, w.ledger(id), map[string]int64{})
	late := w.paid(rzpOrder, "captured", billToPay)
	if code := w.webhook(rzpOrder, late, billToPay); code != 200 {
		t.Fatalf("late payment webhook: %d", code)
	}
	if w.status(id) != "expired" {
		t.Fatalf("a late payment revived an expired order: %s", w.status(id))
	}
	wantLedger(t, w.ledger(id), fullRefund)
	refunded("late payment")
	if code := w.webhook(rzpOrder, late, billToPay); code != 200 { // Razorpay repeats webhooks
		t.Fatalf("repeated webhook: %d", code)
	}
	if sent := w.refundsSent(); len(sent) != expectRefunds {
		t.Fatalf("a repeated webhook refunded again: %v", sent)
	}

	// The customer cancels before paying: nothing to refund.
	id, rzpOrder = w.place("refund-key-0004")
	if o := w.customer.must("POST", "/v1/food/orders/"+id+"/cancel", map[string]any{})["order"].(map[string]any); o["status"] != "cancelled" || o["refundedPaise"] != float64(0) {
		t.Fatalf("cancel before paying: %v", o)
	}
	// …and an authorized (not yet captured) payment for it is left alone: nothing is charged.
	held := w.paid(rzpOrder, "authorized", billToPay)
	if code, out := w.verify(id, rzpOrder, held); code != 409 || errCode(out) != "checkout_gone" {
		t.Fatalf("paying a cancelled order: %d %v", code, out)
	}
	w.rz.mu.Lock()
	captures := len(w.rz.captured)
	w.rz.mu.Unlock()
	if captures != 0 {
		t.Fatal("money was captured for a cancelled order")
	}
	wantLedger(t, w.ledger(id), map[string]int64{})

	// The customer cancels before the restaurant accepts: free, full refund.
	id, _ = w.placeAndPay("refund-key-0005")
	w.customer.must("POST", "/v1/food/orders/"+id+"/cancel", map[string]any{"reason": "Ordered by mistake"})
	wantLedger(t, w.ledger(id), fullRefund)
	refunded("cancelled before accept")

	// The restaurant cancels after accepting: full refund, and it earns nothing.
	id, _ = w.placeAndPay("refund-key-0006")
	w.partner(id, "accept", "")
	if code, _ := w.partner(id, "cancel", ""); code != 400 {
		t.Fatalf("restaurant cancel without a reason: %d", code)
	}
	if code, out := w.partner(id, "cancel", "Gas ran out"); code != 200 || out["order"].(map[string]any)["cancelBy"] != "restaurant" {
		t.Fatalf("restaurant cancel: %d %v", code, out)
	}
	wantLedger(t, w.ledger(id), fullRefund)
	refunded("cancelled by the restaurant")

	// The kitchen closes between the order and the payment: the money is taken back out, in full.
	id, rzpOrder = w.place("refund-key-0007")
	w.chef.must("PUT", "/v1/food/partner/restaurants/"+w.rest+"/open", map[string]any{"open": false})
	gone := w.paid(rzpOrder, "captured", billToPay)
	if code, out := w.verify(id, rzpOrder, gone); code != 200 || out["order"].(map[string]any)["status"] != "cancelled" || out["order"].(map[string]any)["cancelBy"] != "system" {
		t.Fatalf("payment for a closed kitchen: %d %v", code, out)
	}
	wantLedger(t, w.ledger(id), fullRefund)
	refunded("kitchen closed before payment")
	w.chef.must("PUT", "/v1/food/partner/restaurants/"+w.rest+"/open", map[string]any{"open": true})

	// Razorpay is down when the refund is sent: it stays queued and goes out once, later.
	id, _ = w.placeAndPay("refund-key-0008")
	w.rz.mu.Lock()
	w.rz.failRefunds = true
	w.rz.mu.Unlock()
	w.partner(id, "reject", "Kitchen closed early")
	if sent := w.refundsSent(); len(sent) != expectRefunds {
		t.Fatalf("a refund went out while Razorpay was down: %v", sent)
	}
	var status, lastErr string
	var tries int
	if err := db.QueryRow(`SELECT f.status, f.tries, f.last_error FROM food_refunds f JOIN food_orders o ON o.id = f.order_id WHERE o.public_id = $1`, id).Scan(&status, &tries, &lastErr); err != nil ||
		status != "pending" || tries < 1 || lastErr == "" {
		t.Fatalf("a failed refund must stay queued with its error: %s tries=%d %q (%v)", status, tries, lastErr, err)
	}
	w.rz.mu.Lock()
	w.rz.failRefunds = false
	w.rz.mu.Unlock()
	if _, err := db.Exec(`UPDATE food_refunds SET next_try_at = now() - interval '1 second' WHERE status = 'pending'`); err != nil {
		t.Fatal(err)
	}
	refunded("retried refund")
	var open int
	if err := db.QueryRow(`SELECT count(*) FROM food_refunds WHERE status NOT IN ('processed', 'started')`).Scan(&open); err != nil || open != 0 {
		t.Fatalf("refunds left unsent: %d (%v)", open, err)
	}
	// Settling is once per order: running it again on a settled order adds no refund and no rows.
	ctx := context.Background()
	tx, err := testApp.begin(ctx, "sweep")
	if err != nil {
		t.Fatal(err)
	}
	settled, err := loadFoodOrder(ctx, tx, true, `o.public_id = $1`, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := testApp.settleFoodOrderTx(ctx, tx, settled, settleRefundAll, nil); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var again int
	if err := db.QueryRow(`SELECT count(*) FROM food_refunds f JOIN food_orders o ON o.id = f.order_id WHERE o.public_id = $1`, id).Scan(&again); err != nil || again != 1 {
		t.Fatalf("settling twice made %d refunds (%v)", again, err)
	}
	// Every paid order in this test is closed, settled and balanced.
	var unbalanced int
	if err := db.QueryRow(`SELECT count(*) FROM (SELECT order_id FROM food_ledger GROUP BY order_id HAVING sum(amount_paise) <> 0) x`).Scan(&unbalanced); err != nil || unbalanced != 0 {
		t.Fatalf("orders whose ledger does not balance: %d (%v)", unbalanced, err)
	}
}

func TestFoodOrderGuards(t *testing.T) {
	w, client := newFoodWorld(t)
	db := testApp.db

	// What may not be ordered.
	for name, change := range map[string]func(map[string]any){
		"no key":             func(m map[string]any) { delete(m, "idempotencyKey") },
		"short key":          func(m map[string]any) { m["idempotencyKey"] = "abc" },
		"key with odd chars": func(m map[string]any) { m["idempotencyKey"] = "key with spaces!" },
		"empty cart":         func(m map[string]any) { m["lines"] = []map[string]any{} },
		"negative quantity":  func(m map[string]any) { m["lines"] = []map[string]any{{"itemId": w.item, "qty": -1}} },
		"negative tip":       func(m map[string]any) { m["tipPaise"] = -500 },
		"own price":          func(m map[string]any) { m["lines"] = []map[string]any{{"itemId": w.item, "qty": 1, "unitPaise": 100}} },
		"own total":          func(m map[string]any) { m["toPayPaise"] = 100 },
	} {
		body := w.orderBody("guard-key-0001", 1)
		change(body)
		if code, out := w.customer.do("POST", "/v1/food/orders", body); code != 400 {
			t.Fatalf("%s: expected 400, got %d %v", name, code, out)
		}
	}
	body := w.orderBody("guard-key-0002", 1)
	body["addressId"] = "a_doesnotexist"
	if code, out := w.customer.do("POST", "/v1/food/orders", body); code != 404 || errCode(out) != "address_gone" {
		t.Fatalf("unknown address: %d %v", code, out)
	}
	w.owner.must("PATCH", "/v1/admin/food/restaurants/"+w.rest, map[string]any{"minOrderPaise": 25000, "reason": "small orders lose money"})
	if code, out := w.customer.do("POST", "/v1/food/orders", w.orderBody("guard-key-0003", 1)); code != 409 || errCode(out) != "below_minimum" ||
		!strings.Contains(fmt.Sprint(out), "₹61 more") {
		t.Fatalf("below the minimum order: %d %v", code, out)
	}
	w.owner.must("PATCH", "/v1/admin/food/restaurants/"+w.rest, map[string]any{"minOrderPaise": 0, "reason": "back to no minimum"})
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM food_orders`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("refused orders were stored: %d (%v)", n, err)
	}

	// A tip is part of the amount, and comes back with the delivery fee when the customer cancels late.
	tipped := w.orderBody("guard-key-0004", 1)
	tipped["tipPaise"] = 2000
	out := w.customer.must("POST", "/v1/food/orders", tipped)
	id, rzpOrder := out["order"].(map[string]any)["id"].(string), out["checkout"].(map[string]any)["rzpOrderId"].(string)
	if out["checkout"].(map[string]any)["amountPaise"] != float64(billToPay+2000) {
		t.Fatalf("tip not in the amount: %v", out)
	}
	// Paying less than the bill, or with a payment made for another order, places nothing.
	short := w.paid(rzpOrder, "captured", billToPay)
	if code, _ := w.verify(id, rzpOrder, short); code != 400 {
		t.Fatalf("an underpayment was accepted: %d", code)
	}
	otherID, otherRzp := w.place("guard-key-0005")
	foreign := w.paid(otherRzp, "captured", billToPay+2000)
	if code, _ := w.verify(id, rzpOrder, foreign); code != 400 {
		t.Fatalf("another order's payment was accepted: %d", code)
	}
	if w.status(id) != "pending_payment" || w.status(otherID) != "pending_payment" {
		t.Fatal("a refused payment changed an order")
	}
	exact := w.paid(rzpOrder, "authorized", billToPay+2000) // authorized only: the server captures it
	if code, out := w.verify(id, rzpOrder, exact); code != 200 || out["order"].(map[string]any)["status"] != "placed" {
		t.Fatalf("authorized payment: %d %v", code, out)
	}
	w.rz.mu.Lock()
	captured := append([]string{}, w.rz.captured...)
	w.rz.mu.Unlock()
	if len(captured) != 1 || captured[0] != exact {
		t.Fatalf("captures: %v", captured)
	}
	w.partner(id, "accept", "")
	w.customer.must("POST", "/v1/food/orders/"+id+"/cancel", map[string]any{})
	if l := w.ledger(id); l["customer/refund"] != 5000 || l["restaurant/food"] != 15109 {
		t.Fatalf("late cancel with a tip must return delivery fee + tip: %v", l)
	}

	// The same key from many phones at once is still one order and one Razorpay order.
	racer := client("racer")
	racer.login("+919876500065", foodLat, foodLng, "Racer")
	raceBody := w.orderBody("race-key-00001", 1)
	raceBody["addressId"] = w.address(racer)
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if code, out := racer.do("POST", "/v1/food/orders", raceBody); code == 200 {
				ids[i] = out["order"].(map[string]any)["id"].(string) + "/" + out["checkout"].(map[string]any)["rzpOrderId"].(string)
			}
		}(i)
	}
	wg.Wait()
	for _, got := range ids {
		if got == "" || got != ids[0] {
			t.Fatalf("parallel requests with one key: %v", ids)
		}
	}
	if err := db.QueryRow(`SELECT count(*) FROM food_orders o JOIN users u ON u.id = o.customer_id WHERE u.phone = '+919876500065'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("one key made %d orders (%v)", n, err)
	}

	// Paying and cancelling at the same moment: whichever wins, the books balance and nothing is paid twice.
	for i := 0; i < 4; i++ {
		raceID, raceRzp := w.place(fmt.Sprintf("paycancel-key-%04d", i))
		racePay := w.paid(raceRzp, "captured", billToPay)
		wg.Add(2)
		go func() { defer wg.Done(); w.verify(raceID, raceRzp, racePay) }()
		go func() {
			defer wg.Done()
			w.customer.do("POST", "/v1/food/orders/"+raceID+"/cancel", map[string]any{})
		}()
		wg.Wait()
		w.webhook(raceRzp, racePay, billToPay) // the webhook always arrives in the end
		st, l := w.status(raceID), w.ledger(raceID)
		switch {
		case st == "placed" && len(l) == 1 && l["customer/payment"] == -billToPay:
		case st == "cancelled" && l["customer/payment"] == -billToPay && l["customer/refund"] == billToPay:
		default:
			t.Fatalf("pay/cancel race left the order %s with ledger %v", st, l)
		}
	}

	// The database itself refuses broken money.
	for name, q := range map[string]string{
		"a bill that does not add up": `UPDATE food_orders SET to_pay_paise = to_pay_paise - 100`,
		"a refund above the payment":  `UPDATE food_orders SET refunded_paise = to_pay_paise + 1`,
		"an unknown status":           `UPDATE food_orders SET status = 'teleported'`,
		"rewriting the ledger":        `UPDATE food_ledger SET amount_paise = 0`,
		"deleting ledger rows":        `DELETE FROM food_ledger`,
		"rewriting ordered items":     `UPDATE food_order_items SET unit_paise = 1`,
		"rewriting the event trail":   `DELETE FROM food_order_events`,
	} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("the database accepted %s", name)
		}
	}

	// With the food switch off nothing new starts, but an existing order stays reachable to its owner.
	w.owner.must("PUT", "/v1/admin/services/food", map[string]any{"enabled": false, "reason": "pausing the beta"})
	if code, out := w.customer.do("POST", "/v1/food/orders", w.orderBody("guard-key-0009", 1)); code != 503 || errCode(out) != "service_off" {
		t.Fatalf("ordering with food off: %d %v", code, out)
	}
	if w.status(otherID) != "pending_payment" {
		t.Fatal("an existing order vanished with the switch")
	}
	w.customer.must("POST", "/v1/food/orders/"+otherID+"/cancel", map[string]any{})
	w.owner.must("PUT", "/v1/admin/services/food", map[string]any{"enabled": true, "reason": "beta resumes"})

	// Without Razorpay keys nothing can be ordered (there is no cash on delivery).
	testApp.cfg.RazorpayKeySecret = ""
	if code, out := w.customer.do("POST", "/v1/food/orders", w.orderBody("guard-key-0010", 1)); code != 503 || errCode(out) != "pay_off" {
		t.Fatalf("ordering without a payment gateway: %d %v", code, out)
	}
}

// Answers get lost: the app closes, a webhook never comes, Razorpay is down, our own write fails. Money must
// still end up as either an order or a refund, exactly once.
func TestFoodOrderLostAnswers(t *testing.T) {
	w, _ := newFoodWorld(t)
	db := testApp.db
	ctx := context.Background()
	overdue := func(id string) {
		t.Helper()
		if _, err := db.Exec(`UPDATE food_orders SET pay_by = now() - interval '1 second' WHERE public_id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	setDown := func(field *bool, v bool) {
		w.rz.mu.Lock()
		*field = v
		w.rz.mu.Unlock()
	}

	// The customer paid, but neither the app's answer nor the webhook ever reached us. Before the order
	// expires the sweep asks Razorpay, finds the payment and places the order.
	id, rzpOrder := w.place("lost-key-0001")
	w.paid(rzpOrder, "captured", billToPay)
	overdue(id)
	testApp.sweepFoodOrders(ctx)
	if st := w.status(id); st != "placed" {
		t.Fatalf("a paid order whose answer was lost ended as %s", st)
	}
	wantLedger(t, w.ledger(id), map[string]int64{"customer/payment": -billToPay})

	// Razorpay cannot be reached when the time runs out: the order is not expired blind.
	id, rzpOrder = w.place("lost-key-0002")
	w.paid(rzpOrder, "captured", billToPay)
	overdue(id)
	setDown(&w.rz.down, true)
	testApp.sweepFoodOrders(ctx)
	if st := w.status(id); st != "pending_payment" {
		t.Fatalf("an order was closed while Razorpay could not be asked: %s", st)
	}
	setDown(&w.rz.down, false)
	overdue(id)
	testApp.sweepFoodOrders(ctx)
	if st := w.status(id); st != "placed" {
		t.Fatalf("after Razorpay came back: %s", st)
	}

	// Razorpay made the refund but its answer was lost. The retry must find it, not refund a second time.
	id, _ = w.placeAndPay("lost-key-0003")
	setDown(&w.rz.loseRefundAnswer, true)
	w.partner(id, "reject", "Out of paneer today")
	if sent := w.refundsSent(); len(sent) != 1 {
		t.Fatalf("the fake should hold the one refund whose answer was lost: %v", sent)
	}
	var st string
	if err := db.QueryRow(`SELECT f.status FROM food_refunds f JOIN food_orders o ON o.id = f.order_id WHERE o.public_id = $1`, id).Scan(&st); err != nil || st != "pending" {
		t.Fatalf("a refund with a lost answer must stay queued: %s (%v)", st, err)
	}
	setDown(&w.rz.loseRefundAnswer, false)
	if _, err := db.Exec(`UPDATE food_refunds SET next_try_at = now() - interval '1 second' WHERE status = 'pending'`); err != nil {
		t.Fatal(err)
	}
	if sent := w.refundsSent(); len(sent) != 1 {
		t.Fatalf("the retry paid the refund again: %v", sent)
	}
	var rzpRefund string
	if err := db.QueryRow(`SELECT f.status, COALESCE(f.rzp_refund_id, '') FROM food_refunds f JOIN food_orders o ON o.id = f.order_id WHERE o.public_id = $1`, id).Scan(&st, &rzpRefund); err != nil ||
		st != "processed" || rzpRefund == "" {
		t.Fatalf("the found refund must be adopted: %s %q (%v)", st, rzpRefund, err)
	}

	// A refund that keeps failing ends in the staff queue instead of retrying forever.
	id, _ = w.placeAndPay("lost-key-0004")
	setDown(&w.rz.failRefunds, true)
	w.partner(id, "reject", "Kitchen closed early")
	w.refundsSent()
	if _, err := db.Exec(`UPDATE food_refunds SET tries = $1, next_try_at = now() - interval '1 second' WHERE status = 'pending'`, foodRefundMaxTries-1); err != nil {
		t.Fatal(err)
	}
	// kickFoodRefunds from the reject above may claim the row while this test calls sendFoodRefunds, so
	// poll briefly until either sender finishes writing the final "failed" status.
	var lastErr error
	for i := 0; i < 100; i++ {
		if _, err := testApp.sendFoodRefunds(ctx); err != nil {
			t.Fatal(err)
		}
		if lastErr = db.QueryRow(`SELECT f.status FROM food_refunds f JOIN food_orders o ON o.id = f.order_id WHERE o.public_id = $1`, id).Scan(&st); lastErr == nil && st == "failed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if lastErr != nil || st != "failed" {
		t.Fatalf("a refund that failed %d times: %s (%v)", foodRefundMaxTries, st, lastErr)
	}
	setDown(&w.rz.failRefunds, false)

	// A dish runs out between the order and the payment: the money comes straight back.
	id, rzpOrder = w.place("lost-key-0005")
	w.chef.must("PUT", "/v1/food/partner/restaurants/"+w.rest+"/items/"+w.item+"/available", map[string]any{"available": false})
	gone := w.paid(rzpOrder, "captured", billToPay)
	if code, out := w.verify(id, rzpOrder, gone); code != 200 || out["order"].(map[string]any)["status"] != "cancelled" || out["order"].(map[string]any)["refundedPaise"] != float64(billToPay) {
		t.Fatalf("payment for a dish that ran out: %d %v", code, out)
	}
	w.chef.must("PUT", "/v1/food/partner/restaurants/"+w.rest+"/items/"+w.item+"/available", map[string]any{"available": true})

	// Food is switched off while an order waits for its payment: no checkout is offered any more, and a
	// payment that still arrives is refunded instead of reaching the kitchen.
	id, rzpOrder = w.place("lost-key-0006")
	w.owner.must("PUT", "/v1/admin/services/food", map[string]any{"enabled": false, "reason": "pausing the beta"})
	if got := w.customer.must("GET", "/v1/food/orders/"+id, nil); got["checkout"] != nil {
		t.Fatalf("a checkout was offered with food switched off: %v", got)
	}
	off := w.paid(rzpOrder, "captured", billToPay)
	if code, out := w.verify(id, rzpOrder, off); code != 200 || out["order"].(map[string]any)["status"] != "cancelled" {
		t.Fatalf("payment with food switched off: %d %v", code, out)
	}
	if list := w.chef.must("GET", "/v1/food/partner/restaurants/"+w.rest+"/orders?tab=new", nil)["items"].([]any); len(list) != 0 {
		for _, o := range list {
			if o.(map[string]any)["id"] == id {
				t.Fatal("an order paid with food switched off reached the kitchen")
			}
		}
	}
	w.owner.must("PUT", "/v1/admin/services/food", map[string]any{"enabled": true, "reason": "beta resumes"})

	// The key of an order that has ended cannot be used to start again by accident.
	if code, out := w.customer.do("POST", "/v1/food/orders", w.orderBody("lost-key-0006", 1)); code != 409 || errCode(out) != "order_closed" {
		t.Fatalf("re-using the key of a closed order: %d %v", code, out)
	}

	// One order that cannot be closed must not hold up the ones behind it.
	stuck, _ := w.placeAndPay("lost-key-0007")
	behind, _ := w.placeAndPay("lost-key-0008")
	if _, err := db.Exec(`INSERT INTO food_ledger (order_id, party, kind, amount_paise) SELECT id, 'platform', 'test_imbalance', 1 FROM food_orders WHERE public_id = $1`, stuck); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE food_orders SET accept_by = now() - interval '1 second' WHERE public_id IN ($1, $2)`, stuck, behind); err != nil {
		t.Fatal(err)
	}
	testApp.sweepFoodOrders(ctx)
	if w.status(stuck) != "placed" {
		t.Fatalf("an order whose books do not balance was closed anyway: %s", w.status(stuck))
	}
	if w.status(behind) != "missed" {
		t.Fatalf("the order behind a stuck one was not closed: %s", w.status(behind))
	}

	// No webhook secret, no food orders: the webhook is the safety net for lost answers.
	testApp.cfg.RazorpayWebhookSecret = ""
	if code, out := w.customer.do("POST", "/v1/food/orders", w.orderBody("lost-key-0009", 1)); code != 503 || errCode(out) != "pay_off" {
		t.Fatalf("ordering without the webhook secret: %d %v", code, out)
	}
}
