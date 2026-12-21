package app

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"
)

// Deals (docs/designs/food-deals.md): the food of a cancelled order sold once, away from where it was going,
// at a price that falls with a clock no app can see.

type dealWorld struct {
	*foodWorld
	buyer, buyer2, neighbour             *tc
	buyerAddr, buyer2Addr, neighbourAddr string
}

func (w *foodWorld) addressAt(c *tc, metresNorth float64) string {
	w.t.Helper()
	lat, lng := northOf(metresNorth)
	return c.must("POST", "/v1/food/addresses", map[string]any{"flat": "C-11", "area": "Sector 62, Noida", "lat": lat, "lng": lng})["id"].(string)
}

// newDealWorld: the usual customer lives 1 km north of the restaurant. Two buyers live south of it (2 km and
// 3 km from that customer) and a neighbour lives 500 m from that customer. Chance is switched off (everyone
// is picked) so the tests are exact; chance itself is tested on its own below.
func newDealWorld(t *testing.T) (*dealWorld, func(string) *tc) {
	fw, client := newFoodWorld(t)
	w := &dealWorld{foodWorld: fw, buyer: client("buyer"), buyer2: client("buyer2"), neighbour: client("neighbour")}
	w.buyer.login("+919876500301", foodLat, foodLng, "Bela")
	w.buyer2.login("+919876500302", foodLat, foodLng, "Chirag")
	w.neighbour.login("+919876500303", foodLat, foodLng, "Nina")
	w.buyerAddr, w.buyer2Addr, w.neighbourAddr = w.addressAt(w.buyer, -1000), w.addressAt(w.buyer2, -2000), w.addressAt(w.neighbour, 1500)
	w.exec(`UPDATE deal_settings SET area_pct = 100, show_pct = 100`)
	return w, client
}

// bag makes `c` order the dish, pay, have it accepted and then cancel: the kitchen is left with the food.
func (w *dealWorld) bag(c *tc, addr, key string) (orderID string) {
	w.t.Helper()
	orderID = w.paidOrder(c, "/v1/food/orders", map[string]any{"restaurantId": w.rest, "addressId": addr, "idempotencyKey": key,
		"lines": []map[string]any{{"itemId": w.item, "qty": 1}}})
	if code, out := w.partner(orderID, "accept", ""); code != 200 {
		w.t.Fatalf("accept: %d %v", code, out)
	}
	c.must("POST", "/v1/food/orders/"+orderID+"/cancel", map[string]any{"reason": "changed my mind"})
	return orderID
}

// paidOrder posts an order (a normal one or a deal), pays its exact amount and returns the `placed` order's id.
func (w *dealWorld) paidOrder(c *tc, path string, body map[string]any) string {
	w.t.Helper()
	out := c.must("POST", path, body)
	return w.pay(c, out)
}

func (w *dealWorld) pay(c *tc, out map[string]any) string {
	w.t.Helper()
	id, rzp := out["order"].(map[string]any)["id"].(string), out["checkout"].(map[string]any)["rzpOrderId"].(string)
	payID := w.paid(rzp, "captured", int(out["checkout"].(map[string]any)["amountPaise"].(float64)))
	code, res := c.do("POST", "/v1/food/orders/"+id+"/pay", map[string]any{"paymentId": payID, "signature": hmacHex("rzp_test_secret", rzp+"|"+payID)})
	if code != 200 || res["order"].(map[string]any)["status"] != "placed" {
		w.t.Fatalf("pay: %d %v", code, res)
	}
	return id
}

func (w *dealWorld) deals(c *tc, metresNorth float64) []any {
	w.t.Helper()
	lat, lng := northOf(metresNorth)
	return c.must("GET", "/v1/food/deals?lat="+ftoa(lat)+"&lng="+ftoa(lng), nil)["deals"].([]any)
}

func (w *dealWorld) dealCount() int {
	w.t.Helper()
	var n int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM deals`).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *dealWorld) lastDeal() string {
	w.t.Helper()
	var id string
	if err := testApp.db.QueryRow(`SELECT public_id FROM deals ORDER BY id DESC LIMIT 1`).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// clock moves a deal's hidden clock: `passed` minutes of its keeping time are gone and `left` remain.
func (w *dealWorld) clock(dealID string, passed, left int) {
	w.t.Helper()
	w.exec(`UPDATE deals SET ready_at = now() - make_interval(mins => $2), fresh_until = now() + make_interval(mins => $3) WHERE public_id = $1`, dealID, passed, left)
}

func (w *dealWorld) buy(c *tc, dealID, addr, key string) (int, map[string]any) {
	return c.do("POST", "/v1/food/deals/"+dealID+"/order", map[string]any{"addressId": addr, "idempotencyKey": key})
}

func TestFoodDealFromCancelledOrder(t *testing.T) {
	w, client := newDealWorld(t)

	// Only food the kitchen already has becomes a deal: a cancel before Accept leaves nothing to sell.
	early, _ := w.placeAndPay("deal-early-0001")
	w.customer.must("POST", "/v1/food/orders/"+early+"/cancel", map[string]any{})
	if n := w.dealCount(); n != 0 {
		t.Fatalf("a cancel before Accept made %d deals", n)
	}
	// A dish that does not keep is never resold, and neither is anything while deals are switched off.
	w.exec(`UPDATE menu_items SET keeps_minutes = 0`)
	w.bag(w.customer, w.addr, "deal-nokeep-001")
	w.exec(`UPDATE menu_items SET keeps_minutes = NULL`)
	w.exec(`UPDATE deal_settings SET enabled = false`)
	w.bag(w.customer, w.addr, "deal-off-00001")
	w.exec(`UPDATE deal_settings SET enabled = true`)
	if n := w.dealCount(); n != 0 {
		t.Fatalf("food that does not keep, or deals switched off, made %d deals", n)
	}

	first := w.bag(w.customer, w.addr, "deal-first-0001")
	if n := w.dealCount(); n != 1 {
		t.Fatalf("deals after a cancel while cooking: %d", n)
	}
	dealID := w.lastDeal()
	firstRef := w.detail(first)["ref"].(string)
	// The kitchen is asked to keep the bag.
	done := w.chef.must("GET", "/v1/food/partner/restaurants/"+w.rest+"/orders?tab=done", nil)["items"].([]any)
	if got := done[0].(map[string]any); got["id"] != first || got["keepPacked"] != true {
		t.Fatalf("kitchen's view of the cancelled order: %v", got)
	}
	// The first customer's money is what it always was for a cancel after Accept: only the delivery fee comes back.
	wantLedger(t, w.ledger(first), map[string]int64{"customer/payment": -billToPay, "customer/refund": 3000, "restaurant/food": 15109,
		"tax/gst": 1721, "gateway/fee": gatewayFee, "platform/earning": 3830})

	// The list: the real menu price, the price now, and nothing that hints at time or at the first order.
	list := w.deals(w.buyer, -1000)
	if len(list) != 1 {
		t.Fatalf("buyer's deals: %v", list)
	}
	d := list[0].(map[string]any)
	if d["id"] != dealID || d["menuPaise"] != float64(18900) || d["pricePaise"] != float64(13200) ||
		d["restaurant"].(map[string]any)["name"] != "Sharma Kitchen" || d["items"].([]any)[0].(map[string]any)["name"] != "Paneer Butter Masala" {
		t.Fatalf("deal: %v", d)
	}
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if got := strings.Join(keys, ","); got != "distanceM,id,items,menuPaise,photo,pricePaise,restaurant" {
		t.Fatalf("a deal shows exactly these fields, got %s", got)
	}

	// Never the person who cancelled, wherever they say they are, and not with a new address far away.
	for _, at := range []float64{1000, -1000, -2500} {
		if got := w.deals(w.customer, at); len(got) != 0 {
			t.Fatalf("the canceller sees the deal from %v m: %v", at, got)
		}
	}
	farAddr := w.addressAt(w.customer, -2000)
	if code, out := w.buy(w.customer, dealID, farAddr, "deal-self-00001"); code != 409 || errCode(out) != "deal_gone" {
		t.Fatalf("the canceller bought their own bag: %d %v", code, out)
	}
	// Never within 1 km of where the first order was going: not at that spot, and not for a customer who has
	// an address there, even when they look from far away or add a far address.
	if got := w.deals(w.buyer, 1200); len(got) != 0 {
		t.Fatalf("the deal shows 200 m from the cancelled address: %v", got)
	}
	if got := w.deals(w.neighbour, -1000); len(got) != 0 {
		t.Fatalf("a customer with an address near the cancelled one sees the deal: %v", got)
	}
	neighbourFar := w.addressAt(w.neighbour, -1500)
	for _, addr := range []string{w.neighbourAddr, neighbourFar} {
		if code, out := w.neighbour.do("POST", "/v1/food/deals/"+dealID+"/quote", map[string]any{"addressId": addr}); code != 409 || errCode(out) != "deal_gone" {
			t.Fatalf("a neighbour of the cancelled address got a quote: %d %v", code, out)
		}
	}
	// Somebody else's address is not an address.
	if code, out := w.buy(w.buyer2, dealID, w.buyerAddr, "deal-addr-00001"); code != 404 || errCode(out) != "address_gone" {
		t.Fatalf("a deal to someone else's address: %d %v", code, out)
	}

	// Chance: a deal that picks no area, or nobody, is shown to nobody and cannot be bought by its id.
	for _, col := range []string{"area_pct", "show_pct"} {
		w.exec(`UPDATE deals SET ` + col + ` = 0`)
		if got := w.deals(w.buyer, -1000); len(got) != 0 {
			t.Fatalf("%s = 0 still shows the deal: %v", col, got)
		}
		if code, out := w.buy(w.buyer, dealID, w.buyerAddr, "deal-luck-"+col[:4]+"1"); code != 409 || errCode(out) != "deal_gone" {
			t.Fatalf("%s = 0: bought by id: %d %v", col, code, out)
		}
		w.exec(`UPDATE deals SET ` + col + ` = 100`)
	}

	// The quote is the normal bill with the food at the deal price.
	q := w.buyer.must("POST", "/v1/food/deals/"+dealID+"/quote", map[string]any{"addressId": w.buyerAddr})
	if bill := q["bill"].(map[string]any); bill["itemTotal"] != float64(13200) || bill["foodTax"] != float64(660) || bill["deliveryFee"] != float64(3000) ||
		bill["platformFee"] != float64(1100) || bill["platformGst"] != float64(198) || bill["toPay"] != float64(18158) {
		t.Fatalf("deal quote: %v", q)
	}

	// The price falls as the food's time passes. Nobody is told; the list just shows a lower price.
	w.clock(dealID, 31, 29)
	if got := w.deals(w.buyer, -1000)[0].(map[string]any)["pricePaise"]; got != float64(9500) {
		t.Fatalf("price after half the keeping time: %v", got)
	}

	// One bag, one buyer. While someone is paying, it is gone for everybody else; if they never pay, it comes back.
	code, held := w.buy(w.buyer2, dealID, w.buyer2Addr, "deal-b2-000001")
	if code != 200 || held["order"].(map[string]any)["status"] != "pending_payment" || held["checkout"].(map[string]any)["amountPaise"] != float64(14273) {
		t.Fatalf("buyer2's order: %d %v", code, held)
	}
	if code, again := w.buy(w.buyer2, dealID, w.buyer2Addr, "deal-b2-000001"); code != 200 || again["order"].(map[string]any)["id"] != held["order"].(map[string]any)["id"] {
		t.Fatalf("the same key made another order: %d %v", code, again)
	}
	if got := w.deals(w.buyer, -1000); len(got) != 0 {
		t.Fatalf("a bag someone is paying for is still listed: %v", got)
	}
	if code, out := w.buy(w.buyer, dealID, w.buyerAddr, "deal-b1-000001"); code != 409 || errCode(out) != "deal_gone" {
		t.Fatalf("two customers got one bag: %d %v", code, out)
	}
	w.exec(`UPDATE food_orders SET pay_by = now() - interval '1 minute' WHERE public_id = $1`, held["order"].(map[string]any)["id"])
	testApp.sweepFoodOrders(context.Background())
	if got := w.deals(w.buyer, -1000); len(got) != 1 {
		t.Fatalf("an unpaid bag did not come back: %v", got)
	}

	// The buyer's price is fixed when the payment page opens, whatever the clock does meanwhile.
	code, out := w.buy(w.buyer, dealID, w.buyerAddr, "deal-b1-000002")
	if code != 200 || out["checkout"].(map[string]any)["amountPaise"] != float64(14273) {
		t.Fatalf("buyer's order: %d %v", code, out)
	}
	w.clock(dealID, 50, 10)
	orderID := w.pay(w.buyer, out)

	// The kitchen learns which packed bag to hand over, and the promised time has no cooking in it.
	fresh := w.chef.must("GET", "/v1/food/partner/restaurants/"+w.rest+"/orders?tab=new", nil)["items"].([]any)
	if got := fresh[0].(map[string]any); got["id"] != orderID || got["bagOf"] != firstRef {
		t.Fatalf("kitchen's view of the deal order: %v", got)
	}
	rider := w.rider(client, "Ravi", "+919876500071", 200)
	taskID := w.pickedUp(orderID, rider)
	bought := w.buyer.must("GET", "/v1/food/orders/"+orderID, nil)["order"].(map[string]any)
	promised, err := time.Parse(time.RFC3339, bought["promisedAt"].(string))
	if err != nil || time.Until(promised) > 12*time.Minute {
		t.Fatalf("a packed bag was promised in %v (the kitchen's cooking time is 20 min)", time.Until(promised))
	}
	rider.at(-1000)
	rider.mustAct(taskID, "arrived", nil)
	rider.mustAct(taskID, "deliver", map[string]any{"otp": bought["deliveryOtp"]})

	// Money: the restaurant was paid by the first order and gets nothing more; the rider and the tax as always.
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -14273, "rider/delivery_fee": 3000, "tax/gst": 673,
		"gateway/fee": gatewayFee, "platform/earning": 14273 - 3000 - 673 - gatewayFee})
	if sent := w.refundsSent(); len(sent) != 4 { // the first customer's four cancels above, nothing for the deal
		t.Fatalf("refunds sent: %v", sent)
	}

	// A sold bag is gone for good, and the cancelled order no longer asks the kitchen to keep it.
	if got := w.deals(w.buyer2, -2000); len(got) != 0 {
		t.Fatalf("a delivered bag is still listed: %v", got)
	}
	done = w.chef.must("GET", "/v1/food/partner/restaurants/"+w.rest+"/orders?tab=done", nil)["items"].([]any)
	for _, x := range done {
		if x.(map[string]any)["id"] == first && x.(map[string]any)["keepPacked"] != false {
			t.Fatalf("the kitchen is still asked to keep a bag that was delivered: %v", x)
		}
	}
}

func TestFoodDealGuards(t *testing.T) {
	w, _ := newDealWorld(t)

	// Food that would not be good at the door is not offered, first to the customers farthest away.
	w.bag(w.customer, w.addr, "guard-fresh-001")
	stale := w.lastDeal()
	w.clock(stale, 45, 15) // 8 min to hand over + a 4 min ride + 5 spare = 17 > 15
	if got := w.deals(w.buyer, -1000); len(got) != 0 {
		t.Fatalf("food with 15 minutes left is offered 1 km away: %v", got)
	}
	if code, out := w.buy(w.buyer, stale, w.buyerAddr, "guard-stale-001"); code != 409 || errCode(out) != "deal_gone" {
		t.Fatalf("stale food was bought by id: %d %v", code, out)
	}
	w.clock(stale, 30, 30)
	if got := w.deals(w.buyer, -1000); len(got) != 1 {
		t.Fatalf("food with 30 minutes left is not offered 1 km away: %v", got)
	}
	w.clock(stale, 70, -10)
	if got := w.deals(w.buyer, -1000); len(got) != 0 {
		t.Fatalf("food past its time is offered: %v", got)
	}

	// A buyer who pays after the food's time gets everything back; nothing reaches the kitchen.
	w.clock(stale, 30, 30)
	_, out := w.buy(w.buyer, stale, w.buyerAddr, "guard-late-0001")
	w.clock(stale, 70, -10)
	id, rzp := out["order"].(map[string]any)["id"].(string), out["checkout"].(map[string]any)["rzpOrderId"].(string)
	amount := int(out["checkout"].(map[string]any)["amountPaise"].(float64))
	payID := w.paid(rzp, "captured", amount)
	w.buyer.do("POST", "/v1/food/orders/"+id+"/pay", map[string]any{"paymentId": payID, "signature": hmacHex("rzp_test_secret", rzp+"|"+payID)})
	late := w.buyer.must("GET", "/v1/food/orders/"+id, nil)["order"].(map[string]any)
	if late["status"] != "cancelled" || late["refundedPaise"] != float64(amount) {
		t.Fatalf("an order paid after the food's time: %v", late)
	}

	// A bag is offered once: when its buyer cancels after Accept, it does not become a deal again.
	w.bag(w.customer, w.addr, "guard-once-0001")
	once := w.lastDeal()
	before := w.dealCount()
	bought := w.paidOrder(w.buyer2, "/v1/food/deals/"+once+"/order", map[string]any{"addressId": w.buyer2Addr, "idempotencyKey": "guard-once-0002"})
	if code, res := w.partner(bought, "accept", ""); code != 200 {
		t.Fatalf("accept: %d %v", code, res)
	}
	w.buyer2.must("POST", "/v1/food/orders/"+bought+"/cancel", map[string]any{})
	if n := w.dealCount(); n != before {
		t.Fatalf("a deal's own order became a deal again: %d → %d", before, n)
	}
	// The buyer who cancels is treated like anyone: the delivery fee comes back, the restaurant is not paid twice.
	wantLedger(t, w.ledger(bought), map[string]int64{"customer/payment": -18158, "customer/refund": 3000, "tax/gst": 858,
		"gateway/fee": gatewayFee, "platform/earning": 18158 - 3000 - 858 - gatewayFee})

	// A customer who once bought a canceller's bag is never offered that person's bags again; others are.
	w.bag(w.customer, w.addr, "guard-pair-0001")
	if got := w.deals(w.buyer2, -2000); len(got) != 0 {
		t.Fatalf("the same buyer is offered the same canceller's bag again: %v", got)
	}
	if got := w.deals(w.buyer, -1000); len(got) != 1 {
		t.Fatalf("another customer is not offered the bag: %v", got)
	}

	// A closed restaurant, or orders paused, hides every deal.
	w.chef.must("PUT", "/v1/food/partner/restaurants/"+w.rest+"/open", map[string]any{"open": false})
	if got := w.deals(w.buyer, -1000); len(got) != 0 {
		t.Fatalf("a closed restaurant's deal is listed: %v", got)
	}
	w.chef.must("PUT", "/v1/food/partner/restaurants/"+w.rest+"/open", map[string]any{"open": true})
	if got := w.deals(w.buyer, -1000); len(got) != 1 {
		t.Fatalf("the deal did not come back when the restaurant opened: %v", got)
	}

	// Two customers buying the same bag at the same moment: exactly one gets it.
	raceID, third := w.lastDeal(), w.buyer
	results := make(chan int, 2)
	go func() { code, _ := w.buy(third, raceID, w.buyerAddr, "guard-race-0001"); results <- code }()
	go func() { code, _ := w.buy(third, raceID, w.buyerAddr, "guard-race-0002"); results <- code }()
	a, b := <-results, <-results
	if !((a == 200 && b == 409) || (a == 409 && b == 200)) {
		t.Fatalf("two purchases of one bag at once: %d and %d", a, b)
	}

	// The weekly limit: after it is reached the customer is offered no cancelled food at all.
	w.bag(w.neighbour, w.neighbourAddr, "guard-week-0001") // another canceller, so the rule above does not hide it
	if got := w.deals(w.buyer2, -2000); len(got) != 1 {
		t.Fatalf("buyer2 bought one bag this week and the limit is 3: %v", got)
	}
	w.exec(`UPDATE deal_settings SET weekly_limit = 1`)
	if got := w.deals(w.buyer2, -2000); len(got) != 0 {
		t.Fatalf("a customer over the weekly limit is offered a deal: %v", got)
	}
	if code, res := w.buy(w.buyer2, w.lastDeal(), w.buyer2Addr, "guard-limit-001"); code != 409 || errCode(res) != "deal_gone" {
		t.Fatalf("a customer over the weekly limit bought a deal: %d %v", code, res)
	}
}
