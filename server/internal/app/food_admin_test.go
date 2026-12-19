package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// Food v1, plan 4a: what staff can see and do about food orders.

const (
	dishRestaurantPaise = 15109 // what the kitchen earns on the ₹189 dish
	baseDeliveryPaise   = 3000
)

func (w *foodWorld) staff(client func(string) *tc, nick, phone, scope string) *tc {
	w.t.Helper()
	c := client(nick)
	makeStaff(w.t, c, c.login(phone, foodLat, foodLng, nick), scope)
	return c
}

func staffAct(c *tc, orderID string, body map[string]any) (int, map[string]any) {
	return c.do("POST", "/v1/admin/food/orders/"+orderID, body)
}

func (w *foodWorld) staffMust(c *tc, orderID string, body map[string]any) map[string]any {
	w.t.Helper()
	code, out := staffAct(c, orderID, body)
	if code != 200 {
		w.t.Fatalf("staff %v: %d %v", body["action"], code, out)
	}
	return out["order"].(map[string]any)
}

func staffList(t *testing.T, c *tc, query string) []any {
	t.Helper()
	return c.must("GET", "/v1/admin/food/orders"+query, nil)["items"].([]any)
}

func hasFlag(order map[string]any, flag string) bool {
	for _, f := range order["flags"].([]any) {
		if f == flag {
			return true
		}
	}
	return false
}

// deliver takes a paid order all the way to the customer's hands.
func (w *foodWorld) deliver(orderID string, r *foodRider) {
	w.t.Helper()
	taskID := w.atDoor(orderID, r)
	r.mustAct(taskID, "deliver", map[string]any{"otp": w.detail(orderID)["deliveryOtp"]})
}

func TestFoodStaffSeesOrders(t *testing.T) {
	w, client := newFoodWorld(t)
	support := w.staff(client, "Sara", "+919876500071", "support")
	finance := w.staff(client, "Farid", "+919876500072", "finance")
	orderID, _ := w.placeAndPay("staff-view-0001")

	for name, c := range map[string]*tc{"customer": w.customer, "chef": w.chef, "finance": finance} {
		for _, path := range []string{"/orders", "/orders/" + orderID, "/overview", "/refunds", "/riders", "/kitchens/health"} {
			if code, _ := c.do("GET", "/v1/admin/food"+path, nil); code != 403 {
				t.Fatalf("%s read %s: %d", name, path, code)
			}
		}
	}
	if live := staffList(t, support, "?view=live"); len(live) != 1 || live[0].(map[string]any)["id"] != orderID {
		t.Fatalf("live: %v", live)
	}
	if got := staffList(t, support, ""); len(got) != 0 {
		t.Fatalf("a healthy order needs nobody: %v", got)
	}
	if code, _ := support.do("GET", "/v1/admin/food/orders?view=nonsense", nil); code != 400 {
		t.Fatalf("bad view: %d", code)
	}

	// the kitchen accepts, a rider takes it: the detail shows everything but the two codes
	rider := w.rider(client, "Ravi", "+919876500073", 200)
	if code, out := w.partner(orderID, "accept", ""); code != 200 {
		t.Fatalf("accept: %d %v", code, out)
	}
	rider.take()
	before := auditCount(t, "admin.food.order.contacts")
	d := w.owner.must("GET", "/v1/admin/food/orders/"+orderID, nil)["order"].(map[string]any)
	if d["customer"].(map[string]any)["phone"] != "+919876500062" || auditCount(t, "admin.food.order.contacts") != before+1 {
		t.Fatalf("the Owner sees the number and the read is logged: %v", d["customer"])
	}
	raw, _ := json.Marshal(d)
	for _, code := range []string{w.taskField(orderID, "pickup_otp"), w.taskField(orderID, "delivery_otp")} {
		if strings.Contains(string(raw), `"`+code+`"`) {
			t.Fatalf("a hand-over code leaked to staff")
		}
	}
	if strings.Contains(strings.ToLower(string(raw)), "otp") {
		t.Fatalf("staff detail mentions a code: %s", raw)
	}
	if d["payment"].(map[string]any)["status"] != "captured" || len(d["ledger"].([]any)) != 1 || len(d["events"].([]any)) < 3 ||
		d["delivery"].(map[string]any)["rider"].(map[string]any)["name"] != "Ravi" || len(d["delivery"].(map[string]any)["offers"].([]any)) != 1 {
		t.Fatalf("detail: %s", raw)
	}
	s := support.must("GET", "/v1/admin/food/orders/"+orderID, nil)["order"].(map[string]any)
	if phone := s["customer"].(map[string]any)["phone"].(string); !strings.Contains(phone, "•") {
		t.Fatalf("support sees a masked number, got %q", phone)
	}
	if acts := s["actions"].([]any); len(acts) != 1 || acts[0] != "note" {
		t.Fatalf("support may only leave a note on a live order: %v", acts)
	}

	// search
	ref := d["ref"].(string)
	for q, want := range map[string]int{ref: 1, strings.TrimPrefix(ref, "ND-"): 1, "sharma": 1, orderID: 1, "nobody": 0, "ND-999999999": 0} {
		if got := staffList(t, support, "?view=all&q="+q); len(got) != want {
			t.Fatalf("search %q: %d results", q, len(got))
		}
	}

	// it runs late and its code entry is locked: now it needs a person
	w.exec(`UPDATE food_orders SET promised_at = now() - interval '11 minutes' WHERE public_id = $1`, orderID)
	w.exec(`UPDATE delivery_tasks t SET pickup_locked_until = now() + interval '1 minute' FROM food_orders o WHERE o.id = t.order_id AND o.public_id = $1`, orderID)
	att := staffList(t, support, "")
	if len(att) != 1 || !hasFlag(att[0].(map[string]any), "late") || !hasFlag(att[0].(map[string]any), "code_locked") {
		t.Fatalf("attention: %v", att)
	}
	ov := support.must("GET", "/v1/admin/food/overview", nil)
	if ov["live"] != 1.0 || ov["attention"] != 1.0 || ov["ridersBusy"] != 1.0 || ov["kitchensOpen"] != 1.0 || ov["today"].(map[string]any)["placed"] != 1.0 {
		t.Fatalf("overview: %v", ov)
	}
	riders := support.must("GET", "/v1/admin/food/riders", nil)["items"].([]any)
	if len(riders) != 1 || riders[0].(map[string]any)["task"].(map[string]any)["order"].(map[string]any)["ref"] != ref ||
		!strings.Contains(riders[0].(map[string]any)["phone"].(string), "•") {
		t.Fatalf("riders: %v", riders)
	}
	health := support.must("GET", "/v1/admin/food/kitchens/health", nil)["items"].([]any)
	if len(health) != 1 || health[0].(map[string]any)["orders"] != 1.0 || health[0].(map[string]any)["acceptSeconds"] == nil {
		t.Fatalf("kitchen health: %v", health)
	}
	if code, _ := support.do("GET", "/v1/admin/food/kitchens/health?days=0", nil); code != 400 {
		t.Fatalf("bad days: %d", code)
	}
}

func TestFoodStaffCancelAndFail(t *testing.T) {
	w, client := newFoodWorld(t)
	ops := w.staff(client, "Omar", "+919876500074", "operations")
	support := w.staff(client, "Sara", "+919876500071", "support")
	rider := w.rider(client, "Ravi", "+919876500073", 200)

	// before the kitchen accepts: everything goes back
	a, _ := w.placeAndPay("staff-cancel-0001")
	if code, _ := staffAct(support, a, map[string]any{"action": "cancel", "reason": "customer asked"}); code != 403 {
		t.Fatalf("support cancel: %d", code)
	}
	if code, _ := staffAct(w.customer, a, map[string]any{"action": "cancel", "reason": "let me in"}); code != 403 {
		t.Fatalf("customer on the staff endpoint: %d", code)
	}
	if code, _ := staffAct(ops, a, map[string]any{"action": "cancel", "reason": "x"}); code != 400 {
		t.Fatalf("a reason is required: %d", code)
	}
	if code, out := staffAct(ops, a, map[string]any{"action": "fail", "reason": "wrong tool", "fault": "platform"}); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("fail before pickup: %d %v", code, out)
	}
	audits := auditCount(t, "admin.food.order.cancel")
	got := w.staffMust(ops, a, map[string]any{"action": "cancel", "reason": "kitchen had a power cut"})
	if got["status"] != "cancelled" || got["cancelBy"] != "admin" || got["refundedPaise"] != float64(billToPay) || auditCount(t, "admin.food.order.cancel") != audits+1 {
		t.Fatalf("cancel: %v", got)
	}
	if reason := w.detail(a)["cancelReason"]; reason != "Cancelled by NeighborDoor support." {
		t.Fatalf("the customer must not read staff's own words: %v", reason)
	}
	wantLedger(t, w.ledger(a), map[string]int64{"customer/payment": -billToPay, "customer/refund": billToPay, "gateway/fee": gatewayFee, "platform/gateway_cost": -gatewayFee})
	if code, out := staffAct(ops, a, map[string]any{"action": "cancel", "reason": "second tap"}); code != 409 {
		t.Fatalf("cancel twice: %d %v", code, out)
	}

	// after Accept with a rider on the way, nobody's fault: kitchen and rider are paid, the customer loses nothing
	b, _ := w.placeAndPay("staff-cancel-0002")
	w.partner(b, "accept", "")
	rider.take()
	if code, _ := staffAct(ops, b, map[string]any{"action": "cancel", "reason": "flooded road"}); code != 400 {
		t.Fatalf("fault is required after accept: %d", code)
	}
	w.staffMust(ops, b, map[string]any{"action": "cancel", "reason": "flooded road", "fault": "platform"})
	l := w.ledger(b)
	if l["restaurant/food"] != dishRestaurantPaise || l["rider/cancel_pay"] != 2000 || l["customer/refund"] != billToPay || l["platform/staff_cancel_cost"] >= 0 {
		t.Fatalf("platform cancel: %v", l)
	}
	if w.taskField(b, "status") != "cancelled" || rider.home()["task"] != nil {
		t.Fatalf("the rider is free again")
	}

	// the kitchen's fault: it earns nothing
	c, _ := w.placeAndPay("staff-cancel-0003")
	w.partner(c, "accept", "")
	w.staffMust(ops, c, map[string]any{"action": "cancel", "reason": "kitchen shut without telling us", "fault": "restaurant"})
	if l := w.ledger(c); l["restaurant/food"] != 0 || l["customer/refund"] != billToPay {
		t.Fatalf("restaurant-fault cancel: %v", l)
	}

	// the customer phones support to cancel: the same terms as cancelling in the app
	d, _ := w.placeAndPay("staff-cancel-0004")
	w.partner(d, "accept", "")
	w.exec(`UPDATE delivery_offers SET result = 'declined', answered_at = now() WHERE result = 'open'`)
	w.staffMust(ops, d, map[string]any{"action": "cancel", "reason": "customer called to cancel", "fault": "customer"})
	if l := w.ledger(d); l["restaurant/food"] != dishRestaurantPaise || l["customer/refund"] != baseDeliveryPaise || l["platform/earning"] <= 0 {
		t.Fatalf("customer-fault cancel: %v", l)
	}

	// after pickup only Fail ends it
	e, _ := w.placeAndPay("staff-fail-0001")
	w.pickedUp(e, rider)
	if code, out := staffAct(ops, e, map[string]any{"action": "cancel", "reason": "bike broke down", "fault": "platform"}); code != 409 || errCode(out) != "use_fail" {
		t.Fatalf("cancel after pickup: %d %v", code, out)
	}
	if code, _ := staffAct(ops, e, map[string]any{"action": "fail", "reason": "bike broke down"}); code != 400 {
		t.Fatalf("fail needs a fault: %d", code)
	}
	got = w.staffMust(ops, e, map[string]any{"action": "fail", "reason": "bike broke down", "fault": "platform"})
	if got["status"] != "failed" || w.taskField(e, "status") != "failed" || !hasFlag(got, "review") {
		t.Fatalf("fail: %v", got)
	}
	if l := w.ledger(e); l["restaurant/food"] != dishRestaurantPaise || l["rider/delivery_fee"] != baseDeliveryPaise || l["customer/refund"] != billToPay || l["platform/failed_cost"] >= 0 {
		t.Fatalf("failed, nobody's fault: %v", l)
	}
	if att := staffList(t, support, ""); len(att) != 1 {
		t.Fatalf("a failed order waits for a review: %v", att)
	}
	w.staffMust(support, e, map[string]any{"action": "note", "reason": "rider sent a photo of the bike"})
	if code, _ := staffAct(support, e, map[string]any{"action": "reviewed", "reason": "checked"}); code != 403 {
		t.Fatalf("support marks reviewed: %d", code)
	}
	got = w.staffMust(ops, e, map[string]any{"action": "reviewed", "reason": "genuine breakdown, nobody charged"})
	if hasFlag(got, "review") || len(got["notes"].([]any)) != 2 || len(staffList(t, support, "")) != 0 {
		t.Fatalf("reviewed: %v", got["notes"])
	}

	// the rider's fault: the rider is not paid
	f, _ := w.placeAndPay("staff-fail-0002")
	w.pickedUp(f, rider)
	w.staffMust(ops, f, map[string]any{"action": "fail", "reason": "rider ate the food", "fault": "rider"})
	if l := w.ledger(f); l["rider/delivery_fee"] != 0 || l["restaurant/food"] != dishRestaurantPaise || l["customer/refund"] != billToPay {
		t.Fatalf("failed, rider's fault: %v", l)
	}
	if sent := w.refundsSent(); len(sent) != 6 {
		t.Fatalf("six refunds went to Razorpay: %v", sent)
	}

	// nobody acts on an order they are part of
	g, _ := w.placeAndPay("staff-own-0001")
	w.exec(`UPDATE users SET role = 'admin', admin_scope = 'operations' WHERE phone IN ('+919876500062', '+919876500061')`)
	for name, c := range map[string]*tc{"customer": w.customer, "chef": w.chef} {
		c.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
		if code, out := staffAct(c, g, map[string]any{"action": "cancel", "reason": "my own order"}); code != 403 || errCode(out) != "own_order" {
			t.Fatalf("%s acting on their own order: %d %v", name, code, out)
		}
	}
	if w.status(g) != "placed" {
		t.Fatalf("the order was touched")
	}
}

func TestFoodStaffReassignAndUnlock(t *testing.T) {
	w, client := newFoodWorld(t)
	ops := w.staff(client, "Omar", "+919876500074", "operations")
	near := w.rider(client, "Ravi", "+919876500073", 100)
	far := w.rider(client, "Mohan", "+919876500075", 900)
	orderID, _ := w.placeAndPay("staff-move-0001")
	if code, out := staffAct(ops, orderID, map[string]any{"action": "reassign", "reason": "no task yet"}); code != 409 {
		t.Fatalf("reassign before accept: %d %v", code, out)
	}
	w.partner(orderID, "accept", "")
	if code, out := staffAct(ops, orderID, map[string]any{"action": "reassign", "reason": "nobody has it"}); code != 409 || errCode(out) != "no_rider" {
		t.Fatalf("reassign while searching: %d %v", code, out)
	}
	first := near.take()
	got := w.staffMust(ops, orderID, map[string]any{"action": "reassign", "reason": "rider's phone is dead"})
	if got["delivery"].(map[string]any)["status"] != "searching" || near.home()["task"] != nil || near.offer() != nil {
		t.Fatalf("the order left its rider: %v", got["delivery"])
	}
	var drops int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM captain_events WHERE kind = 'food_drop'`).Scan(&drops); err != nil || drops != 0 {
		t.Fatalf("a staff move is not the rider's drop: %d %v", drops, err)
	}
	task := far.take()
	if task["pickupOtp"] == first["pickupOtp"] && w.taskField(orderID, "offer_round") == "1" {
		t.Logf("same code by chance") // one in ten thousand
	}
	far.at(0)
	far.mustAct(task["id"].(string), "at_restaurant", nil)
	w.partner(orderID, "ready", "")

	// three wrong codes lock the kitchen out; staff unlock, and the right code still has to be entered
	wrong := "0000"
	if task["pickupOtp"] == wrong {
		wrong = "1111"
	}
	for i := 0; i < 3; i++ {
		w.chefDo(orderID, map[string]any{"action": "pickup", "otp": wrong})
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": task["pickupOtp"]}); code != 409 || errCode(out) != "otp_locked" {
		t.Fatalf("locked: %d %v", code, out)
	}
	if code, _ := staffAct(ops, orderID, map[string]any{"action": "unlock", "reason": "kitchen misheard", "which": "both"}); code != 400 {
		t.Fatalf("bad which: %d", code)
	}
	w.staffMust(ops, orderID, map[string]any{"action": "unlock", "reason": "kitchen misheard the code", "which": "pickup"})
	if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": wrong}); code != 409 || errCode(out) != "otp_wrong" {
		t.Fatalf("unlock must not skip the code: %d %v", code, out)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": task["pickupOtp"]}); code != 200 {
		t.Fatalf("pickup after unlock: %d %v", code, out)
	}
	if code, out := staffAct(ops, orderID, map[string]any{"action": "reassign", "reason": "too late"}); code != 409 || errCode(out) != "use_fail" {
		t.Fatalf("reassign after pickup: %d %v", code, out)
	}
	far.at(1000)
	far.mustAct(task["id"].(string), "arrived", nil)
	far.mustAct(task["id"].(string), "deliver", map[string]any{"otp": w.detail(orderID)["deliveryOtp"]})
	if code, out := staffAct(ops, orderID, map[string]any{"action": "unlock", "reason": "nothing to unlock", "which": "delivery"}); code != 409 {
		t.Fatalf("unlock on a closed order: %d %v", code, out)
	}
}

func TestFoodStaffRefund(t *testing.T) {
	w, client := newFoodWorld(t)
	ops := w.staff(client, "Omar", "+919876500074", "operations")
	support := w.staff(client, "Sara", "+919876500071", "support")
	rider := w.rider(client, "Ravi", "+919876500073", 200)

	// a ₹1,134 order (six dishes), delivered
	out := w.customer.must("POST", "/v1/food/orders", w.orderBody("staff-refund-0001", 6))
	big := out["order"].(map[string]any)["id"].(string)
	toPay := int64(out["order"].(map[string]any)["bill"].(map[string]any)["toPay"].(float64))
	rzpOrder := out["checkout"].(map[string]any)["rzpOrderId"].(string)
	if code, o := w.verify(big, rzpOrder, w.paid(rzpOrder, "captured", int(toPay))); code != 200 {
		t.Fatalf("pay: %d %v", code, o)
	}
	refund := func(c *tc, amount int64, bearer string) (int, map[string]any) {
		return staffAct(c, big, map[string]any{"action": "refund", "reason": "one dish was cold", "amountPaise": amount, "bearer": bearer})
	}
	if code, o := refund(ops, 10000, "platform"); code != 409 || errCode(o) != "wrong_step" {
		t.Fatalf("refund on a live order: %d %v", code, o)
	}
	w.deliver(big, rider)
	d := support.must("GET", "/v1/admin/food/orders/"+big, nil)["order"].(map[string]any)
	if d["refundablePaise"] != float64(toPay) || d["refundLimitPaise"] != float64(supportRefundLimitPaise) {
		t.Fatalf("what can be refunded: %v / %v", d["refundablePaise"], d["refundLimitPaise"])
	}
	for name, bad := range map[string]map[string]any{
		"no bearer":   {"action": "refund", "reason": "cold food", "amountPaise": 100},
		"zero":        {"action": "refund", "reason": "cold food", "amountPaise": 0, "bearer": "platform"},
		"negative":    {"action": "refund", "reason": "cold food", "amountPaise": -500, "bearer": "platform"},
		"odd bearer":  {"action": "refund", "reason": "cold food", "amountPaise": 100, "bearer": "rider"},
		"no reason":   {"action": "refund", "amountPaise": 100, "bearer": "platform"},
		"extra field": {"action": "refund", "reason": "cold food", "amountPaise": 100, "bearer": "platform", "orderTotal": 1},
	} {
		if code, o := staffAct(support, big, bad); code != 400 {
			t.Fatalf("%s: %d %v", name, code, o)
		}
	}
	if code, o := refund(support, toPay+1, "platform"); code != 409 || errCode(o) != "over_paid" {
		t.Fatalf("more than was paid: %d %v", code, o)
	}
	if code, _ := refund(support, 10000, "restaurant"); code != 403 {
		t.Fatalf("support may not charge a restaurant: %d", code)
	}
	if code, _ := refund(w.chef, 10000, "platform"); code != 403 {
		t.Fatalf("the kitchen on the staff endpoint: %d", code)
	}
	if code, o := refund(support, 40000, "platform"); code != 200 {
		t.Fatalf("support refund: %d %v", code, o)
	}
	// the limit is per order, so it cannot be split into two smaller refunds
	if code, o := refund(support, 15000, "platform"); code != 403 || errCode(o) != "over_limit" {
		t.Fatalf("support over its limit: %d %v", code, o)
	}
	if code, o := refund(ops, 15000, "restaurant"); code != 200 {
		t.Fatalf("operations refund: %d %v", code, o)
	}
	l := w.ledger(big)
	if l["customer/refund"] != 55000 || l["platform/refund_cost"] != -40000 || l["restaurant/refund_deduction"] != -15000 {
		t.Fatalf("refund ledger: %v", l)
	}
	if code, o := refund(ops, toPay-55000+1, "platform"); code != 409 || errCode(o) != "over_paid" {
		t.Fatalf("more than is left: %d %v", code, o)
	}
	if code, o := refund(ops, 50000, "platform"); code != 403 || errCode(o) != "over_limit" {
		t.Fatalf("operations over its limit: %d %v", code, o)
	}
	if code, o := refund(w.owner, toPay-55000, "platform"); code != 200 || o["order"].(map[string]any)["refundablePaise"] != 0.0 {
		t.Fatalf("the Owner refunds the rest: %d %v", code, o)
	}
	if code, o := refund(w.owner, 100, "platform"); code != 409 || errCode(o) != "nothing_left" {
		t.Fatalf("nothing left: %d %v", code, o)
	}
	if sent := w.refundsSent(); len(sent) != 3 || sent[0]+sent[1]+sent[2] != toPay {
		t.Fatalf("refunds sent: %v", sent)
	}

	// a restaurant is never charged more than it earned on the order
	small, _ := w.placeAndPay("staff-refund-0002")
	w.deliver(small, rider)
	if code, o := staffAct(w.owner, small, map[string]any{"action": "refund", "reason": "wrong dish sent", "amountPaise": dishRestaurantPaise + 1, "bearer": "restaurant"}); code != 409 || errCode(o) != "over_earned" {
		t.Fatalf("over what the kitchen earned: %d %v", code, o)
	}
	// two taps at once: only what was paid can ever go back
	done := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			code, _ := staffAct(w.owner, small, map[string]any{"action": "refund", "reason": "whole order refunded", "amountPaise": billToPay, "bearer": "platform"})
			done <- code
		}()
	}
	if a, b := <-done, <-done; a+b != 200+409 {
		t.Fatalf("parallel refunds: %d and %d", a, b)
	}
	w.ledger(small) // still sums to zero

	// a refund Razorpay would not take: staff see it and send it again, once
	w.refundsSent()
	w.exec(`UPDATE food_refunds f SET status = 'failed', last_error = 'bank is down', tries = 12 FROM food_orders o WHERE o.id = f.order_id AND o.public_id = $1`, small)
	failed := support.must("GET", "/v1/admin/food/refunds", nil)["items"].([]any)
	if len(failed) != 1 || failed[0].(map[string]any)["lastError"] != "bank is down" {
		t.Fatalf("failed refunds: %v", failed)
	}
	if att := staffList(t, support, ""); len(att) != 1 || !hasFlag(att[0].(map[string]any), "refund_failed") {
		t.Fatalf("a stuck refund needs a person: %v", att)
	}
	id := failed[0].(map[string]any)["id"].(string)
	if code, _ := w.customer.do("POST", "/v1/admin/food/refunds/"+id+"/retry", map[string]any{"reason": "give me my money"}); code != 403 {
		t.Fatalf("customer retry: %d", code)
	}
	if code, o := support.do("POST", "/v1/admin/food/refunds/"+id+"/retry", map[string]any{"reason": "bank is back"}); code != 200 {
		t.Fatalf("retry: %d %v", code, o)
	}
	if code, _ := support.do("POST", "/v1/admin/food/refunds/"+id+"/retry", map[string]any{"reason": "bank is back"}); code != 409 {
		t.Fatalf("retry twice: %d", code)
	}
	if code, _ := support.do("POST", "/v1/admin/food/refunds/f_nothing/retry", map[string]any{"reason": "bank is back"}); code != 404 {
		t.Fatalf("unknown refund: %d", code)
	}
	before := len(w.refundsSent())
	if got := len(w.refundsSent()); got != before {
		t.Fatalf("the retry must not pay a refund Razorpay already has: %d → %d", before, got)
	}
	if len(support.must("GET", "/v1/admin/food/refunds", nil)["items"].([]any)) != 0 || len(support.must("GET", "/v1/admin/food/refunds?view=all", nil)["items"].([]any)) != 4 {
		t.Fatalf("refund lists after the retry")
	}
}
