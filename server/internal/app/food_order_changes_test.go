package app

import (
	"context"
	"testing"
)

// Food v1, plan 3b: a dish that cannot be made, more time, busy mode.

const (
	ricePaise    = 9000
	riceBack     = 9450                 // the dish and its 5% tax
	twoDishToPay = billToPay + riceBack // ₹189 + ₹90 dishes within 3 km
)

// twoDishOrder returns a `placed` order for the world's dish and `rice`.
func (w *foodWorld) twoDishOrder(key, rice string) string {
	w.t.Helper()
	body := w.orderBody(key, 1)
	body["lines"] = []map[string]any{{"itemId": w.item, "qty": 1}, {"itemId": rice, "qty": 1}}
	out := w.customer.must("POST", "/v1/food/orders", body)
	orderID, rzpOrderID := out["order"].(map[string]any)["id"].(string), out["checkout"].(map[string]any)["rzpOrderId"].(string)
	if code, out := w.verify(orderID, rzpOrderID, w.paid(rzpOrderID, "captured", twoDishToPay)); code != 200 {
		w.t.Fatalf("pay: %d %v", code, out)
	}
	return orderID
}

func (w *foodWorld) riceGone(orderID, rice string) (int, map[string]any) {
	return w.chefDo(orderID, map[string]any{"action": "unavailable", "itemIds": []string{rice}})
}

func (w *foodWorld) choose(orderID, choice string) (int, map[string]any) {
	return w.customer.do("POST", "/v1/food/orders/"+orderID+"/choice", map[string]any{"choice": choice})
}

func TestFoodItemUnavailable(t *testing.T) {
	w, client := newFoodWorld(t)
	p := "/v1/food/partner/restaurants/" + w.rest
	cat := w.chef.must("POST", p+"/categories", map[string]any{"name": "Rice"})["id"].(string)
	rice := w.chef.must("POST", p+"/items", map[string]any{"categoryId": cat, "name": "Jeera Rice", "pricePaise": ricePaise,
		"isVeg": true, "portion": "250 g · serves 1"})["id"].(string)
	riceBackOn := func() { w.chef.must("PUT", p+"/items/"+rice+"/available", map[string]any{"available": true}) }
	r := w.rider(client, "Ravi", "+919876500071", 100)

	// ---- the customer takes the rest ----
	orderID := w.twoDishOrder("gone-rest", rice)
	if code, out := w.choose(orderID, "send_rest"); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("a choice nobody asked for: %d %v", code, out)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "unavailable", "itemIds": []string{"m_nope"}}); code != 400 {
		t.Fatalf("a dish that is not on the order: %d %v", code, out)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "unavailable", "itemIds": []string{rice, w.item}}); code != 409 || errCode(out) != "all_gone" {
		t.Fatalf("every dish unavailable: %d %v", code, out)
	}
	if code, out := w.customer.do("POST", p+"/orders/"+orderID, map[string]any{"action": "unavailable", "itemIds": []string{rice}}); code != 404 {
		t.Fatalf("the customer acted as the kitchen: %d %v", code, out)
	}
	if code, out := w.riceGone(orderID, rice); code != 200 {
		t.Fatalf("unavailable: %d %v", code, out)
	}
	d := w.detail(orderID)
	items := d["items"].([]any)
	if d["status"] != "placed" || d["holdUntil"] == nil || items[0].(map[string]any)["removed"] != false || items[1].(map[string]any)["removed"] != true ||
		d["cancelRefundPaise"] != float64(twoDishToPay) || d["bill"].(map[string]any)["toPay"] != float64(twoDishToPay) {
		t.Fatalf("order while the customer chooses: %v", d)
	}
	var onMenu bool
	if err := testApp.db.QueryRow(`SELECT available FROM menu_items WHERE public_id = $1`, rice).Scan(&onMenu); err != nil || onMenu {
		t.Fatalf("the missing dish is still on the menu: %v %v", onMenu, err)
	}
	// the kitchen waits for the answer: no second report, no accept, and its own timer does not run out
	if code, out := w.riceGone(orderID, rice); code != 409 || errCode(out) != "waiting_customer" {
		t.Fatalf("second report: %d %v", code, out)
	}
	if code, out := w.partner(orderID, "accept", ""); code != 409 || errCode(out) != "waiting_customer" {
		t.Fatalf("accept while the customer chooses: %d %v", code, out)
	}
	w.exec(`UPDATE food_orders SET accept_by = now() - interval '1 minute' WHERE public_id = $1`, orderID)
	testApp.sweepFoodOrders(context.Background())
	if got := w.status(orderID); got != "placed" {
		t.Fatalf("the kitchen's timer ran during the customer's choice: %s", got)
	}
	stranger := client("stranger")
	stranger.login("+919876500081", foodLat, foodLng, "Vikram")
	if code, _ := stranger.do("POST", "/v1/food/orders/"+orderID+"/choice", map[string]any{"choice": "send_rest"}); code != 404 {
		t.Fatalf("someone else chose: %d", code)
	}
	if code, out := w.choose(orderID, "maybe"); code != 400 {
		t.Fatalf("unknown choice: %d %v", code, out)
	}
	code, out := w.choose(orderID, "send_rest")
	if code != 200 {
		t.Fatalf("send the rest: %d %v", code, out)
	}
	d = out["order"].(map[string]any)
	if d["status"] != "accepted" || d["holdUntil"] != nil || d["removedPaise"] != float64(riceBack) || d["refundedPaise"] != float64(riceBack) ||
		d["bill"].(map[string]any)["toPay"] != float64(billToPay) || d["delivery"] == nil {
		t.Fatalf("after send the rest: %v", d)
	}
	if code, out := w.choose(orderID, "send_rest"); code != 409 {
		t.Fatalf("choosing twice: %d %v", code, out)
	}
	if code, out := w.riceGone(orderID, rice); code != 409 {
		t.Fatalf("a report after cooking started: %d %v", code, out)
	}
	if sent := w.refundsSent(); len(sent) != 1 || sent[0] != riceBack {
		t.Fatalf("refunds for the missing dish: %v", sent)
	}

	// more time: 5 or 10 minutes, once
	promised := func() (min float64) {
		if err := testApp.db.QueryRow(`SELECT EXTRACT(EPOCH FROM promised_at - accepted_at) / 60 FROM food_orders WHERE public_id = $1`, orderID).Scan(&min); err != nil {
			t.Fatal(err)
		}
		return
	}
	before := promised()
	if code, out := w.chefDo(orderID, map[string]any{"action": "extend", "minutes": 7}); code != 400 {
		t.Fatalf("7 more minutes: %d %v", code, out)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "extend", "minutes": 10}); code != 200 || out["order"].(map[string]any)["extendedMin"] != float64(10) {
		t.Fatalf("extend: %d %v", code, out)
	}
	if got := promised(); got < before+9.9 || got > before+10.1 {
		t.Fatalf("promised time moved from %.1f to %.1f minutes", before, got)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "extend", "minutes": 5}); code != 409 || errCode(out) != "extended_once" {
		t.Fatalf("second extension: %d %v", code, out)
	}

	// delivered: the kitchen is paid for what it made, and the books close on the smaller bill
	task := r.take()
	taskID := task["id"].(string)
	r.at(0)
	r.mustAct(taskID, "at_restaurant", nil)
	if code, out := w.partner(orderID, "ready", ""); code != 200 {
		t.Fatalf("ready: %d %v", code, out)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "extend", "minutes": 5}); code != 409 {
		t.Fatalf("extension after ready: %d %v", code, out)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": task["pickupOtp"]}); code != 200 {
		t.Fatalf("pickup: %d %v", code, out)
	}
	r.at(1000)
	r.mustAct(taskID, "arrived", nil)
	r.mustAct(taskID, "deliver", map[string]any{"otp": w.detail(orderID)["deliveryOtp"]})
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -twoDishToPay, "customer/refund": riceBack, "restaurant/food": 15109,
		"rider/delivery_fee": 3000, "tax/gst": 1721, "gateway/fee": gatewayFee, "platform/earning": 3830})

	// ---- the customer cancels instead: everything back ----
	riceBackOn()
	orderID = w.twoDishOrder("gone-cancel", rice)
	if code, out := w.riceGone(orderID, rice); code != 200 {
		t.Fatalf("unavailable: %d %v", code, out)
	}
	if code, out := w.choose(orderID, "cancel"); code != 200 || out["order"].(map[string]any)["status"] != "cancelled" ||
		out["order"].(map[string]any)["holdUntil"] != nil || out["order"].(map[string]any)["refundedPaise"] != float64(twoDishToPay) {
		t.Fatalf("cancel instead: %d %v", code, out)
	}
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -twoDishToPay, "customer/refund": twoDishToPay,
		"gateway/fee": gatewayFee, "platform/gateway_cost": -gatewayFee})

	// ---- no answer in time: cancelled with a full refund, and not a miss for the kitchen ----
	riceBackOn()
	orderID = w.twoDishOrder("gone-silent", rice)
	if code, out := w.riceGone(orderID, rice); code != 200 {
		t.Fatalf("unavailable: %d %v", code, out)
	}
	w.exec(`UPDATE food_orders SET hold_until = now() - interval '1 second' WHERE public_id = $1`, orderID)
	if code, out := w.choose(orderID, "send_rest"); code != 409 || errCode(out) != "choice_gone" {
		t.Fatalf("a late choice: %d %v", code, out)
	}
	testApp.sweepFoodOrders(context.Background())
	d = w.detail(orderID)
	if d["status"] != "cancelled" || d["cancelBy"] != "system" || d["refundedPaise"] != float64(twoDishToPay) {
		t.Fatalf("no answer: %v", d)
	}
	var open bool
	if err := testApp.db.QueryRow(`SELECT is_open FROM restaurants WHERE public_id = $1`, w.rest).Scan(&open); err != nil || !open {
		t.Fatalf("kitchen after an unanswered choice: open=%v %v", open, err)
	}

	// ---- the kitchen cancels after the customer took the rest: the rest goes back too, never more than was paid ----
	riceBackOn()
	orderID = w.twoDishOrder("gone-then-cancel", rice)
	if code, out := w.riceGone(orderID, rice); code != 200 {
		t.Fatalf("unavailable: %d %v", code, out)
	}
	if code, out := w.choose(orderID, "send_rest"); code != 200 {
		t.Fatalf("send the rest: %d %v", code, out)
	}
	if code, out := w.partner(orderID, "cancel", "gas ran out"); code != 200 {
		t.Fatalf("kitchen cancel: %d %v", code, out)
	}
	if d = w.detail(orderID); d["refundedPaise"] != float64(twoDishToPay) {
		t.Fatalf("refunded after the kitchen cancelled: %v", d["refundedPaise"])
	}
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -twoDishToPay, "customer/refund": twoDishToPay,
		"gateway/fee": gatewayFee, "platform/gateway_cost": -gatewayFee})
	var sum int64
	for _, x := range w.refundsSent() {
		sum += x
	}
	if want := int64(riceBack + 2*twoDishToPay + twoDishToPay); sum != want {
		t.Fatalf("refunded in all: %d, want %d", sum, want)
	}
}

func TestFoodBusyMode(t *testing.T) {
	w, client := newFoodWorld(t)
	p := "/v1/food/partner/restaurants/" + w.rest
	if code, out := w.chef.do("PUT", p+"/busy", map[string]any{"extraMinutes": 15}); code != 400 {
		t.Fatalf("15 minutes: %d %v", code, out)
	}
	if code, out := w.customer.do("PUT", p+"/busy", map[string]any{"extraMinutes": 20}); code != 404 {
		t.Fatalf("a customer set busy mode: %d %v", code, out)
	}
	if out := w.chef.must("PUT", p+"/busy", map[string]any{"extraMinutes": 20}); out["busyUntil"] == nil || out["busyExtraMin"] != float64(20) {
		t.Fatalf("busy on: %v", out)
	}
	_ = client
	shown := func() float64 {
		return w.customer.must("GET", "/v1/food/restaurants/"+w.rest, nil)["restaurant"].(map[string]any)["prepMinutes"].(float64)
	}
	if got := shown(); got != 40 {
		t.Fatalf("cooking time shown while busy: %v", got)
	}
	// promised = 20 cooking + 20 busy + 4 riding (1.3 km at 20 km/h) + 5
	orderID, _ := w.placeAndPay("busy-order")
	if code, out := w.partner(orderID, "accept", ""); code != 200 {
		t.Fatalf("accept: %d %v", code, out)
	}
	var min float64
	if err := testApp.db.QueryRow(`SELECT EXTRACT(EPOCH FROM promised_at - accepted_at) / 60 FROM food_orders WHERE public_id = $1`, orderID).Scan(&min); err != nil || min < 48.9 || min > 49.1 {
		t.Fatalf("promised in %.1f minutes, want 49 (%v)", min, err)
	}
	// it ends by itself after the hour, and can be switched off
	w.exec(`UPDATE restaurants SET busy_until = now() - interval '1 second' WHERE public_id = $1`, w.rest)
	if got := shown(); got != 20 {
		t.Fatalf("cooking time after busy mode ran out: %v", got)
	}
	w.chef.must("PUT", p+"/busy", map[string]any{"extraMinutes": 10})
	if out := w.chef.must("PUT", p+"/busy", map[string]any{"extraMinutes": 0}); out["busyUntil"] != nil {
		t.Fatalf("busy off: %v", out)
	}
	if got := shown(); got != 20 {
		t.Fatalf("cooking time after busy mode was switched off: %v", got)
	}
}
