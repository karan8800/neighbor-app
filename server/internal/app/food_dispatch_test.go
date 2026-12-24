package app

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/lib/pq"
)

// Food v1, plan 3: riders, offers, hand-over codes, the seal photo, tracking, and how each ending pays.

type foodRider struct {
	c  *tc
	id string // the rider's user id
}

// rider signs a user up, has the Owner approve them as a rider and puts them online `metres` north of the restaurant.
func (w *foodWorld) rider(client func(string) *tc, nick, phone string, metres float64) *foodRider {
	w.t.Helper()
	c := client(nick)
	r := &foodRider{c: c, id: c.login(phone, foodLat, foodLng, nick)}
	c.must("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "bike"})
	w.owner.must("POST", "/v1/admin/captains/"+r.id, map[string]any{"action": "approve", "reason": "documents checked"})
	r.online(metres)
	return r
}

func (r *foodRider) online(metres float64) {
	r.c.t.Helper()
	lat, lng := northOf(metres)
	r.c.must("PUT", "/v1/food/rider/online", map[string]any{"online": true, "lat": lat, "lng": lng, "battery": 80})
}

// at moves the rider `metres` north of the restaurant.
func (r *foodRider) at(metres float64) {
	r.c.t.Helper()
	lat, lng := northOf(metres)
	r.c.must("PUT", "/v1/food/rider/loc", map[string]any{"lat": lat, "lng": lng, "battery": 80})
}

func (r *foodRider) home() map[string]any { return r.c.must("GET", "/v1/food/rider/", nil) }

// offer is the offer waiting for this rider's answer, or nil.
func (r *foodRider) offer() map[string]any {
	o, _ := r.home()["offer"].(map[string]any)
	return o
}

func (r *foodRider) answer(offerID, action string) (int, map[string]any) {
	return r.c.do("POST", "/v1/food/rider/offers/"+offerID, map[string]any{"action": action})
}

func (r *foodRider) act(taskID, action string, extra map[string]any) (int, map[string]any) {
	body := map[string]any{"action": action}
	for k, v := range extra {
		body[k] = v
	}
	return r.c.do("POST", "/v1/food/rider/tasks/"+taskID, body)
}

func (r *foodRider) mustAct(taskID, action string, extra map[string]any) map[string]any {
	r.c.t.Helper()
	code, out := r.act(taskID, action, extra)
	if code != 200 {
		r.c.t.Fatalf("rider %s: %d %v", action, code, out)
	}
	return out
}

// take accepts the offer the rider has and returns the task.
func (r *foodRider) take() map[string]any {
	r.c.t.Helper()
	offer := r.offer()
	if offer == nil {
		r.c.t.Fatalf("%s has no offer", r.c.name)
	}
	code, out := r.answer(offer["id"].(string), "accept")
	if code != 200 {
		r.c.t.Fatalf("accept: %d %v", code, out)
	}
	return out["task"].(map[string]any)
}

func (w *foodWorld) detail(orderID string) map[string]any {
	w.t.Helper()
	return w.customer.must("GET", "/v1/food/orders/"+orderID, nil)["order"].(map[string]any)
}

func (w *foodWorld) chefDo(orderID string, body map[string]any) (int, map[string]any) {
	return w.chef.do("POST", "/v1/food/partner/restaurants/"+w.rest+"/orders/"+orderID, body)
}

func (w *foodWorld) dispatch() {
	w.t.Helper()
	if _, err := testApp.dispatchFood(context.Background()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *foodWorld) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := testApp.db.Exec(query, args...); err != nil {
		w.t.Fatal(err)
	}
}

// due makes the dispatcher look at the order's delivery now, as if its open offer had run out of time.
func (w *foodWorld) due(orderID string) {
	w.t.Helper()
	w.exec(`UPDATE delivery_offers f SET expires_at = now() - interval '1 second' FROM delivery_tasks t, food_orders o
		WHERE t.id = f.task_id AND o.id = t.order_id AND o.public_id = $1 AND f.result = 'open'`, orderID)
	w.exec(`UPDATE delivery_tasks t SET next_offer_at = now() - interval '1 second' FROM food_orders o WHERE o.id = t.order_id AND o.public_id = $1`, orderID)
	w.dispatch()
}

func (w *foodWorld) taskField(orderID, col string) string {
	w.t.Helper()
	var v string
	if err := testApp.db.QueryRow(`SELECT COALESCE(t.`+col+`::text, '') FROM delivery_tasks t JOIN food_orders o ON o.id = t.order_id WHERE o.public_id = $1`,
		orderID).Scan(&v); err != nil {
		w.t.Fatal(err)
	}
	return v
}

// pickedUp takes a paid order to "the rider has the food": accept, rider accepts, reaches the kitchen, sealed, code entered.
func (w *foodWorld) pickedUp(orderID string, r *foodRider) (taskID string) {
	w.t.Helper()
	if code, out := w.partner(orderID, "accept", ""); code != 200 {
		w.t.Fatalf("accept: %d %v", code, out)
	}
	task := r.take()
	taskID = task["id"].(string)
	r.at(0)
	r.mustAct(taskID, "at_restaurant", nil)
	if code, out := w.partner(orderID, "ready", ""); code != 200 {
		w.t.Fatalf("ready: %d %v", code, out)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": task["pickupOtp"]}); code != 200 {
		w.t.Fatalf("pickup: %d %v", code, out)
	}
	return taskID
}

// atDoor continues from pickedUp to "the rider is at the customer's door".
func (w *foodWorld) atDoor(orderID string, r *foodRider) (taskID string) {
	w.t.Helper()
	taskID = w.pickedUp(orderID, r)
	r.at(1000) // the address is 1 km north of the restaurant
	r.mustAct(taskID, "arrived", nil)
	return taskID
}

var fourDigits = regexp.MustCompile(`^[0-9]{4}$`)

func TestFoodDeliveryHappyPath(t *testing.T) {
	w, client := newFoodWorld(t)
	near := w.rider(client, "Ravi", "+919876500071", 200)
	far := w.rider(client, "Sunil", "+919876500072", 1500)
	orderID, _ := w.placeAndPay("delivery-happy-1")

	if near.offer() != nil {
		t.Fatal("a rider was asked before the kitchen accepted")
	}
	if code, out := w.partner(orderID, "accept", ""); code != 200 {
		t.Fatalf("accept: %d %v", code, out)
	}
	// the nearest rider is asked first, alone
	offer := near.offer()
	if offer == nil || offer["payPaise"] != float64(3000) || offer["distanceM"] == float64(0) || offer["dropArea"] != "Sector 62, Noida" || offer["orderStatus"] != "accepted" {
		t.Fatalf("offer: %v", offer)
	}
	if b, _ := json.Marshal(offer); strings.Contains(string(b), "B-204") {
		t.Fatalf("an offer must not show the flat: %s", b)
	}
	if far.offer() != nil {
		t.Fatal("riders are asked one at a time")
	}
	d := w.detail(orderID)
	if d["delivery"].(map[string]any)["status"] != "searching" || d["delivery"].(map[string]any)["rider"] != nil ||
		!fourDigits.MatchString(d["deliveryOtp"].(string)) || d["promisedAt"] == nil || d["cancelRefundPaise"] != float64(3000) {
		t.Fatalf("customer view while searching: %v", d)
	}
	deliveryOTP := d["deliveryOtp"].(string)

	// somebody else's offer is a 404
	if code, _ := far.answer(offer["id"].(string), "accept"); code != 404 {
		t.Fatalf("another rider accepted the offer: %d", code)
	}
	task := near.take()
	taskID := task["id"].(string)
	pickupOTP := task["pickupOtp"].(string)
	if task["status"] != "assigned" || !fourDigits.MatchString(pickupOTP) || task["drop"].(map[string]any)["area"] != "Sector 62, Noida" ||
		task["customer"].(map[string]any)["name"] != "Asha" {
		t.Fatalf("task: %v", task)
	}
	// before pickup the rider gets the area only: not the flat, not the customer's number
	if b, _ := json.Marshal(task); strings.Contains(string(b), "B-204") || strings.Contains(string(b), "+919876500062") {
		t.Fatalf("flat or phone shown before pickup: %s", b)
	}
	if b, _ := json.Marshal(task); strings.Contains(string(b), "deliveryOtp") {
		t.Fatalf("the rider must never be sent the customer's code: %s", b)
	}
	if code, out := near.answer(offer["id"].(string), "accept"); code != 200 || out["task"].(map[string]any)["id"] != taskID {
		t.Fatalf("a second tap on Accept must change nothing: %d %v", code, out)
	}
	d = w.detail(orderID)
	rider := d["delivery"].(map[string]any)["rider"].(map[string]any)
	if rider["name"] != "Ravi" || rider["phone"] != "+919876500071" || rider["lat"] == nil || d["cancelRefundPaise"] != float64(1000) {
		t.Fatalf("customer view with a rider: %v", d)
	}
	// the kitchen sees who is coming, and neither code
	list := w.chef.must("GET", "/v1/food/partner/restaurants/"+w.rest+"/orders?tab=active", nil)
	b, _ := json.Marshal(list)
	if !strings.Contains(string(b), `"rider":"Ravi"`) || strings.Contains(string(b), "Otp") || strings.Contains(string(b), "B-204") {
		t.Fatalf("kitchen view: %s", b)
	}

	// "I'm at the restaurant" is checked against where the rider really is
	near.at(1200)
	if code, out := near.act(taskID, "at_restaurant", nil); code != 409 || errCode(out) != "not_there" {
		t.Fatalf("at_restaurant from far away: %d %v", code, out)
	}
	near.at(50)
	near.mustAct(taskID, "at_restaurant", nil)

	// no hand-over before the bag is sealed and photographed by the kitchen's own staff
	if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": pickupOTP}); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("pickup before ready: %d %v", code, out)
	}
	if code, _ := w.chefDo(orderID, map[string]any{"action": "ready"}); code != 400 {
		t.Fatalf("ready without a seal photo: %d", code)
	}
	if code, _ := w.chefDo(orderID, map[string]any{"action": "ready", "photoId": w.customer.uploadPNG()}); code != 400 {
		t.Fatalf("ready with someone else's photo: %d", code)
	}
	seal := w.chef.uploadPNG()
	if code, out := w.chefDo(orderID, map[string]any{"action": "ready", "photoId": seal}); code != 200 {
		t.Fatalf("ready: %d %v", code, out)
	}
	if got := w.detail(orderID)["sealPhoto"]; got != seal {
		t.Fatalf("seal photo: %v", got)
	}
	// the seal photo is for the people on this order only
	stranger := client("stranger")
	stranger.login("+919876500079", foodLat, foodLng, "Stranger")
	for name, want := range map[*tc]int{w.customer: 200, near.c: 200, far.c: 404, stranger: 404} {
		if code, _ := name.do("GET", "/v1/uploads/"+seal, nil); code != want {
			t.Fatalf("%s reading the seal photo: %d, want %d", name.name, code, want)
		}
	}

	// three wrong codes lock entry; the right code is refused while locked
	wrong := "0000"
	if wrong == pickupOTP {
		wrong = "1111"
	}
	for i, want := range []string{"otp_wrong", "otp_wrong", "otp_locked", "otp_locked"} {
		otp := wrong
		if i == 3 {
			otp = pickupOTP
		}
		if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": otp}); code != 409 || errCode(out) != want {
			t.Fatalf("pickup try %d: %d %v, want %s", i, code, out, want)
		}
	}
	w.exec(`UPDATE delivery_tasks SET pickup_locked_until = now() - interval '1 second'`)
	// only this restaurant's team can hand over
	if code, _ := w.customer.do("POST", "/v1/food/partner/restaurants/"+w.rest+"/orders/"+orderID, map[string]any{"action": "pickup", "otp": pickupOTP}); code != 404 {
		t.Fatalf("a customer entered the pickup code: %d", code)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": pickupOTP}); code != 200 || out["order"].(map[string]any)["status"] != "picked_up" {
		t.Fatalf("pickup: %d %v", code, out)
	}
	carrying := near.home()["task"].(map[string]any)
	if carrying["drop"].(map[string]any)["flat"] != "B-204" || carrying["customer"].(map[string]any)["phone"] != "+919876500062" || carrying["pickupOtp"] != nil {
		t.Fatalf("task after pickup: %v", carrying)
	}

	// after pickup neither the rider nor the customer can walk away
	if code, out := near.act(taskID, "drop", map[string]any{"note": "bike broke down"}); code != 409 || errCode(out) != "cant_drop" {
		t.Fatalf("drop after pickup: %d %v", code, out)
	}
	if code, out := w.customer.do("POST", "/v1/food/orders/"+orderID+"/cancel", map[string]any{"reason": "changed my mind"}); code != 409 {
		t.Fatalf("cancel after pickup: %d %v", code, out)
	}
	if code, out := near.c.do("PUT", "/v1/food/rider/online", map[string]any{"online": false}); code != 409 || errCode(out) != "has_task" {
		t.Fatalf("offline with food in hand: %d %v", code, out)
	}

	if code, out := near.act(taskID, "arrived", nil); code != 409 || errCode(out) != "not_there" {
		t.Fatalf("arrived from the restaurant: %d %v", code, out)
	}
	near.at(1000)
	near.mustAct(taskID, "arrived", nil)
	if got := w.status(orderID); got != "arrived" {
		t.Fatalf("status %s", got)
	}
	var points int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM rider_track WHERE rider_id = (SELECT id FROM users WHERE public_id = $1)`, near.id).Scan(&points); err != nil || points == 0 {
		t.Fatalf("no track points were kept during the delivery: %d %v", points, err)
	}

	wrong = "0000"
	if wrong == deliveryOTP {
		wrong = "1111"
	}
	if code, out := near.act(taskID, "deliver", map[string]any{"otp": wrong}); code != 409 || errCode(out) != "otp_wrong" {
		t.Fatalf("wrong delivery code: %d %v", code, out)
	}
	if code, out := far.act(taskID, "deliver", map[string]any{"otp": deliveryOTP}); code != 404 {
		t.Fatalf("another rider delivered it: %d %v", code, out)
	}
	near.mustAct(taskID, "deliver", map[string]any{"otp": deliveryOTP})
	if got := w.status(orderID); got != "delivered" {
		t.Fatalf("status %s", got)
	}
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -billToPay, "restaurant/food": 15109, "rider/delivery_fee": 3000,
		"tax/gst": 1721, "gateway/fee": gatewayFee, "platform/earning": 3830})
	if sent := w.refundsSent(); len(sent) != 0 {
		t.Fatalf("a delivered order was refunded: %v", sent)
	}

	// once it is over: no code, no phone numbers, nothing in hand
	d = w.detail(orderID)
	if _, has := d["deliveryOtp"]; has || d["delivery"].(map[string]any)["rider"].(map[string]any)["phone"] != nil || d["canCancel"] != false {
		t.Fatalf("customer view after delivery: %v", d)
	}
	home := near.home()
	if home["task"] != nil || home["today"].(map[string]any)["deliveries"] != float64(1) || home["today"].(map[string]any)["earnedPaise"] != float64(3000) {
		t.Fatalf("rider home after delivery: %v", home)
	}
	earned := near.c.must("GET", "/v1/food/rider/earnings", nil)["items"].([]any)
	if len(earned) != 1 || earned[0].(map[string]any)["amountPaise"] != float64(3000) || earned[0].(map[string]any)["kind"] != "delivery_fee" {
		t.Fatalf("earnings: %v", earned)
	}
	if code, _ := near.act(taskID, "deliver", map[string]any{"otp": deliveryOTP}); code != 409 {
		t.Fatalf("a second delivery of the same order: %d", code)
	}
	if code, _ := near.c.do("GET", "/v1/uploads/"+seal, nil); code != 404 {
		t.Fatalf("the rider still reads the seal photo after the delivery: %d", code)
	}
	near.c.must("PUT", "/v1/food/rider/online", map[string]any{"online": false})
}

func TestFoodDispatchOffers(t *testing.T) {
	w, client := newFoodWorld(t)
	a := w.rider(client, "Ravi", "+919876500071", 100)
	b := w.rider(client, "Sunil", "+919876500072", 800)
	c := w.rider(client, "Imran", "+919876500073", 2000)

	// who is never asked: offline, on a break, a stale position, a weak battery, too far, the customer themself
	off := w.rider(client, "Offline", "+919876500074", 10)
	off.c.must("PUT", "/v1/food/rider/online", map[string]any{"online": false})
	resting := w.rider(client, "Resting", "+919876500075", 10)
	resting.c.must("PUT", "/v1/food/rider/break", map[string]any{"minutes": 15})
	stale := w.rider(client, "Stale", "+919876500076", 10)
	w.exec(`UPDATE captains SET loc_at = now() - interval '5 minutes' WHERE user_id = (SELECT id FROM users WHERE public_id = $1)`, stale.id)
	weak := w.rider(client, "Weak", "+919876500077", 10)
	if code, out := weak.c.do("PUT", "/v1/food/rider/online", map[string]any{"online": true, "lat": foodLat, "lng": foodLng, "battery": 9}); code != 409 || errCode(out) != "battery_low" {
		t.Fatalf("online at 9%% battery: %d %v", code, out)
	}
	w.exec(`UPDATE captains SET battery_pct = 9 WHERE user_id = (SELECT id FROM users WHERE public_id = $1)`, weak.id)
	distant := w.rider(client, "Distant", "+919876500078", 9000)
	w.customer.must("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "bike"})
	var customerID string
	if err := testApp.db.QueryRow(`SELECT public_id FROM users WHERE phone = '+919876500062'`).Scan(&customerID); err != nil {
		t.Fatal(err)
	}
	w.owner.must("POST", "/v1/admin/captains/"+customerID, map[string]any{"action": "approve", "reason": "documents checked"})
	w.customer.must("PUT", "/v1/food/rider/online", map[string]any{"online": true, "lat": foodLat, "lng": foodLng, "battery": 90})

	orderID, _ := w.placeAndPay("dispatch-offers-1")
	w.partner(orderID, "accept", "")
	// read from the database: the test clients share one IP address and its request limit
	never := []string{off.id, resting.id, stale.id, weak.id, distant.id, customerID}
	noneOfNever := func(step string) {
		t.Helper()
		var asked int
		if err := testApp.db.QueryRow(`SELECT count(*) FROM delivery_offers f JOIN users u ON u.id = f.rider_id WHERE u.public_id = ANY($1)`,
			pq.Array(never)).Scan(&asked); err != nil || asked != 0 {
			t.Fatalf("%s: %d offers went to riders who must not be asked (%v)", step, asked, err)
		}
	}
	offerA := a.offer()
	if offerA == nil || b.offer() != nil || c.offer() != nil {
		t.Fatal("the nearest rider must be asked first, alone")
	}
	noneOfNever("first offer")

	// A declines: B is asked at once
	if code, _ := a.answer(offerA["id"].(string), "decline"); code != 200 {
		t.Fatalf("decline: %d", code)
	}
	if a.offer() != nil || b.offer() == nil || c.offer() != nil {
		t.Fatal("after a decline the next nearest rider is asked")
	}
	offerB := b.offer()

	// B does not answer: the offer times out and C is asked
	w.due(orderID)
	if b.offer() != nil || c.offer() == nil {
		t.Fatal("after a timeout the next rider is asked")
	}
	if code, out := b.answer(offerB["id"].(string), "accept"); code != 409 || errCode(out) != "offer_gone" {
		t.Fatalf("accepting a timed-out offer: %d %v", code, out)
	}
	// C declines: nobody is left in this round
	if code, _ := c.answer(c.offer()["id"].(string), "decline"); code != 200 {
		t.Fatal("decline")
	}
	noneOfNever("round one ended")
	if a.offer() != nil || b.offer() != nil || c.offer() != nil {
		t.Fatal("nobody should hold an offer between rounds")
	}
	// round two: B, who only failed to answer, is asked again; A and C, who said no, are not
	w.due(orderID)
	if b.offer() == nil || a.offer() != nil || c.offer() != nil {
		t.Fatalf("round two: a=%v b=%v c=%v round=%s", a.offer(), b.offer(), c.offer(), w.taskField(orderID, "offer_round"))
	}
	task := b.take()
	taskID := task["id"].(string)

	// B drops before pickup, for the fourth time today: the search starts again and B's offers pause for an hour
	if code, _ := b.act(taskID, "drop", nil); code != 400 {
		t.Fatalf("a drop needs a reason: %d", code)
	}
	w.exec(`INSERT INTO captain_events (captain_id, kind, note) SELECT id, 'food_drop', 'earlier today' FROM users, generate_series(1, 3) WHERE public_id = $1`, b.id)
	b.mustAct(taskID, "drop", map[string]any{"note": "flat tyre"})
	if got := w.taskField(orderID, "status"); got != "searching" {
		t.Fatalf("task after a drop: %s", got)
	}
	if b.home()["rider"].(map[string]any)["offersPausedUntil"] == nil {
		t.Fatal("four drops in a day must pause the rider's offers")
	}
	if got := w.taskField(orderID, "pickup_otp"); got == task["pickupOtp"] {
		t.Log("the pickup code happened to repeat (1 in 10,000)")
	}
	if code, _ := b.act(taskID, "at_restaurant", nil); code != 404 {
		t.Fatalf("a rider who dropped still reaches the task: %d", code)
	}
	w.due(orderID)
	w.due(orderID)
	if a.offer() != nil || b.offer() != nil || c.offer() != nil {
		t.Fatal("riders who declined or dropped must not be asked again")
	}

	// ten minutes without a rider: staff and the kitchen are told, once
	if got := w.taskField(orderID, "staff_alerted_at"); got != "" {
		t.Fatalf("alert raised too early: %s", got)
	}
	w.exec(`UPDATE delivery_tasks SET search_started_at = now() - interval '11 minutes'`)
	w.due(orderID)
	alerted := w.taskField(orderID, "staff_alerted_at")
	if alerted == "" {
		t.Fatal("no alert after ten minutes without a rider")
	}
	w.due(orderID)
	if again := w.taskField(orderID, "staff_alerted_at"); again != alerted {
		t.Fatalf("the alert was raised twice: %s then %s", alerted, again)
	}

	// a new rider comes online and takes it; then the customer cancels: ₹20 for the rider out of the delivery fee
	fresh := w.rider(client, "Fresh", "+919876500080", 300)
	w.due(orderID)
	freshTask := fresh.take()
	if got := w.detail(orderID)["cancelRefundPaise"]; got != float64(1000) {
		t.Fatalf("cancel preview with a rider assigned: %v", got)
	}
	out := w.customer.must("POST", "/v1/food/orders/"+orderID+"/cancel", map[string]any{"reason": "changed my mind"})
	if out["order"].(map[string]any)["refundedPaise"] != float64(1000) {
		t.Fatalf("cancel: %v", out)
	}
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -billToPay, "customer/refund": 1000, "restaurant/food": 15109,
		"rider/cancel_pay": 2000, "tax/gst": 1721, "gateway/fee": gatewayFee, "platform/earning": 3830})
	if got := w.taskField(orderID, "status"); got != "cancelled" {
		t.Fatalf("task after cancel: %s", got)
	}
	if code, _ := fresh.act(freshTask["id"].(string), "at_restaurant", nil); code != 409 {
		t.Fatalf("acting on a cancelled delivery: %d", code)
	}
	if home := fresh.home(); home["task"] != nil || home["today"].(map[string]any)["earnedPaise"] != float64(2000) {
		t.Fatalf("rider after the cancel: %v", home)
	}

	// the freed rider is asked about the next order
	next, _ := w.placeAndPay("dispatch-offers-2")
	w.partner(next, "accept", "")
	if a.offer() == nil {
		t.Fatal("a rider who declined one order is still asked about the next")
	}
	noneOfNever("second order")
}

func TestFoodDeliveryEndings(t *testing.T) {
	w, client := newFoodWorld(t)
	r := w.rider(client, "Ravi", "+919876500071", 100)

	// customer not found: two calls and the full wait, then everyone is paid and nothing goes back
	orderID, _ := w.placeAndPay("ending-notfound")
	taskID := w.atDoor(orderID, r)
	if code, out := r.act(taskID, "not_found", nil); code != 409 || errCode(out) != "call_first" {
		t.Fatalf("not_found without calling: %d %v", code, out)
	}
	r.mustAct(taskID, "called", nil)
	if code, out := r.act(taskID, "called", nil); code != 409 || errCode(out) != "call_wait" {
		t.Fatalf("two calls in the same minute: %d %v", code, out)
	}
	w.exec(`UPDATE delivery_tasks SET last_call_at = now() - interval '3 minutes' WHERE public_id = $1`, taskID)
	r.mustAct(taskID, "called", nil)
	if code, out := r.act(taskID, "not_found", nil); code != 409 || errCode(out) != "wait_more" {
		t.Fatalf("not_found without waiting: %d %v", code, out)
	}
	w.exec(`UPDATE delivery_tasks SET arrived_at = now() - interval '11 minutes' WHERE public_id = $1`, taskID)
	r.at(3000) // waited the time, but walked away from the door
	if code, out := r.act(taskID, "not_found", nil); code != 409 || errCode(out) != "not_there" {
		t.Fatalf("not_found from somewhere else: %d %v", code, out)
	}
	r.at(1000)
	r.mustAct(taskID, "not_found", nil)
	if got := w.status(orderID); got != "not_found" {
		t.Fatalf("status %s", got)
	}
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -billToPay, "restaurant/food": 15109, "rider/delivery_fee": 3000,
		"tax/gst": 1721, "gateway/fee": gatewayFee, "platform/earning": 3830})

	// refused at the door: a photo is required; everything goes back, the kitchen and the rider are still paid
	orderID, _ = w.placeAndPay("ending-refused")
	taskID = w.atDoor(orderID, r)
	if code, _ := r.act(taskID, "refused", map[string]any{"note": "seal was torn"}); code != 400 {
		t.Fatalf("refused without a photo: %d", code)
	}
	if code, _ := r.act(taskID, "refused", map[string]any{"note": "seal was torn", "photoId": w.chef.uploadPNG()}); code != 400 {
		t.Fatalf("refused with someone else's photo: %d", code)
	}
	r.mustAct(taskID, "refused", map[string]any{"note": "seal was torn", "photoId": r.c.uploadPNG()})
	if got := w.status(orderID); got != "refused" {
		t.Fatalf("status %s", got)
	}
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -billToPay, "customer/refund": billToPay, "restaurant/food": 15109,
		"rider/delivery_fee": 3000, "tax/gst": 578, "gateway/fee": gatewayFee, "platform/refused_cost": -(15109 + 3000 + 578 + gatewayFee)})

	// the restaurant cancels with a rider on the way: full refund, and NeighborDoor pays the rider's ₹20
	orderID, _ = w.placeAndPay("ending-restaurant-cancel")
	w.partner(orderID, "accept", "")
	r.at(100)
	r.take()
	if code, out := w.partner(orderID, "cancel", "ran out of gas"); code != 200 {
		t.Fatalf("restaurant cancel: %d %v", code, out)
	}
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -billToPay, "customer/refund": billToPay, "rider/cancel_pay": 2000,
		"gateway/fee": gatewayFee, "platform/gateway_cost": -gatewayFee, "platform/rider_cost": -2000})

	// a tip, a long wait at the counter, and hand-over straight from "picked up"
	body := w.orderBody("ending-tip-wait", 1)
	body["tipPaise"] = 2000
	placed := w.customer.must("POST", "/v1/food/orders", body)
	orderID = placed["order"].(map[string]any)["id"].(string)
	rzpOrder := placed["checkout"].(map[string]any)["rzpOrderId"].(string)
	if code, out := w.verify(orderID, rzpOrder, w.paid(rzpOrder, "captured", billToPay+2000)); code != 200 {
		t.Fatalf("pay: %d %v", code, out)
	}
	w.partner(orderID, "accept", "")
	task := r.take()
	taskID = task["id"].(string)
	r.at(0)
	r.mustAct(taskID, "at_restaurant", nil)
	// eleven minutes at the counter, all of them after the food was due
	w.exec(`UPDATE delivery_tasks SET at_restaurant_at = now() - interval '11 minutes' WHERE public_id = $1`, taskID)
	w.exec(`UPDATE food_orders SET ready_by = now() - interval '11 minutes' WHERE public_id = $1`, orderID)

	// the rider finds the seal wrong: back to the kitchen, which must seal and photograph again
	w.partner(orderID, "ready", "")
	firstSeal := w.detail(orderID)["sealPhoto"]
	// an old photo is not evidence for this order
	used := r.c.uploadPNG()
	w.exec(`UPDATE uploads SET created_at = now() - interval '1 day' WHERE id = $1`, used)
	if code, _ := r.act(taskID, "seal_problem", map[string]any{"note": "sticker missing", "photoId": used}); code != 400 {
		t.Fatalf("a photo from yesterday was accepted: %d", code)
	}
	if code, _ := r.act(taskID, "seal_problem", map[string]any{"note": "sticker missing"}); code != 400 {
		t.Fatalf("seal problem without a photo: %d", code)
	}
	r.mustAct(taskID, "seal_problem", map[string]any{"note": "sticker missing", "photoId": r.c.uploadPNG()})
	if got := w.status(orderID); got != "accepted" {
		t.Fatalf("after a seal problem the order must go back to the kitchen: %s", got)
	}
	if code, _ := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": task["pickupOtp"]}); code != 409 {
		t.Fatalf("pickup with a bad seal: %d", code)
	}
	if code, _ := w.chefDo(orderID, map[string]any{"action": "ready", "photoId": firstSeal}); code != 400 {
		t.Fatalf("the same seal photo was accepted twice: %d", code)
	}
	w.partner(orderID, "ready", "")
	if again := w.detail(orderID)["sealPhoto"]; again == firstSeal {
		t.Fatal("a new seal photo must replace the old one")
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": task["pickupOtp"]}); code != 200 {
		t.Fatalf("pickup: %d %v", code, out)
	}
	r.mustAct(taskID, "deliver", map[string]any{"otp": w.detail(orderID)["deliveryOtp"]})
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -(billToPay + 2000), "restaurant/food": 15109, "rider/delivery_fee": 3000,
		"rider/tip": 2000, "rider/wait_bonus": 1000, "tax/gst": 1721, "gateway/fee": gatewayFee, "platform/earning": 2830})

	// refunds actually sent: the refused order and the restaurant's cancel, in full
	sent := w.refundsSent()
	if len(sent) != 2 || sent[0] != billToPay || sent[1] != billToPay {
		t.Fatalf("refunds sent: %v", sent)
	}
}

func TestFoodRiderGuards(t *testing.T) {
	w, client := newFoodWorld(t)
	r := w.rider(client, "Ravi", "+919876500071", 100)
	other := w.rider(client, "Sunil", "+919876500072", 4000)

	// only approved riders reach the rider app's endpoints
	applicant := client("applicant")
	applicant.login("+919876500081", foodLat, foodLng, "Applicant")
	applicant.must("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "cycle"})
	for name, c := range map[string]*tc{"customer": w.customer, "applicant": applicant, "chef": w.chef} {
		for _, call := range [][2]string{{"GET", "/v1/food/rider/"}, {"GET", "/v1/food/rider/earnings"}} {
			if code, out := c.do(call[0], call[1], nil); code != 403 || errCode(out) != "not_rider" {
				t.Fatalf("%s %s %s: %d %v", name, call[0], call[1], code, out)
			}
		}
		if code, _ := c.do("PUT", "/v1/food/rider/online", map[string]any{"online": true, "lat": foodLat, "lng": foodLng, "battery": 80}); code != 403 {
			t.Fatalf("%s went online as a rider: %d", name, code)
		}
		if code, _ := c.do("PUT", "/v1/food/rider/loc", map[string]any{"lat": foodLat, "lng": foodLng}); code != 409 {
			t.Fatalf("%s sent a rider position: %d", name, code)
		}
	}

	orderID, _ := w.placeAndPay("guards-1")
	w.partner(orderID, "accept", "")
	offerID := r.offer()["id"].(string)

	// two taps on Accept at the same moment: one delivery, one rider
	var wg sync.WaitGroup
	codes := make([]int, 4)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i], _ = r.answer(offerID, "accept")
		}(i)
	}
	wg.Wait()
	for _, code := range codes {
		if code != 200 {
			t.Fatalf("parallel accepts: %v", codes)
		}
	}
	var accepted int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM delivery_offers WHERE result = 'accepted'`).Scan(&accepted); err != nil || accepted != 1 {
		t.Fatalf("accepted offers: %d %v", accepted, err)
	}
	taskID := r.home()["task"].(map[string]any)["id"].(string)

	// another rider cannot see or touch it
	for _, action := range []string{"at_restaurant", "arrived", "called", "deliver", "not_found", "drop"} {
		if code, _ := other.act(taskID, action, map[string]any{"otp": "0000", "note": "not mine"}); code != 404 {
			t.Fatalf("another rider did %s: %d", action, code)
		}
	}
	if code, _ := r.act(taskID, "fly", nil); code != 400 {
		t.Fatalf("unknown action: %d", code)
	}
	// steps out of order
	for _, action := range []string{"arrived", "called", "not_found"} {
		if code, out := r.act(taskID, action, nil); code != 409 || errCode(out) != "wrong_step" {
			t.Fatalf("%s before pickup: %d %v", action, code, out)
		}
	}
	if code, out := r.act(taskID, "deliver", map[string]any{"otp": w.detail(orderID)["deliveryOtp"]}); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("deliver before pickup: %d %v", code, out)
	}
	// another restaurant's team cannot hand this order over
	chef2 := client("chef2")
	chef2.login("+919876500082", foodLat, foodLng, "Chef2")
	rest2, _, _ := liveRestaurantWithDish(t, w.owner, chef2, "Gupta Dhaba", "+919876500082")
	for _, path := range []string{"/v1/food/partner/restaurants/" + rest2 + "/orders/" + orderID, "/v1/food/partner/restaurants/" + w.rest + "/orders/" + orderID} {
		if code, _ := chef2.do("POST", path, map[string]any{"action": "pickup", "otp": "0000"}); code != 404 {
			t.Fatalf("another kitchen reached the order at %s: %d", path, code)
		}
	}

	// a rider suspended before pickup loses the order to the next search; the suspended rider cannot act
	w.owner.must("POST", "/v1/admin/captains/"+r.id, map[string]any{"action": "suspend", "reason": "documents expired"})
	if code, out := r.act(taskID, "at_restaurant", nil); code != 403 || errCode(out) != "rider_suspended" {
		t.Fatalf("a suspended rider acted: %d %v", code, out)
	}
	w.dispatch()
	if got := w.taskField(orderID, "status"); got != "searching" {
		t.Fatalf("the order stayed with a suspended rider: %s", got)
	}
	w.owner.must("POST", "/v1/admin/captains/"+r.id, map[string]any{"action": "reinstate", "reason": "documents renewed"})

	// the next rider is asked in the same step; deliver twice at the same moment: one settlement
	taskID = w.atDoor2(orderID, other)
	otp := w.detail(orderID)["deliveryOtp"]
	codes = make([]int, 4)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i], _ = other.act(taskID, "deliver", map[string]any{"otp": otp})
		}(i)
	}
	wg.Wait()
	delivered := 0
	for _, code := range codes {
		if code == 200 {
			delivered++
		}
	}
	if delivered != 1 {
		t.Fatalf("parallel deliveries: %v", codes)
	}
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -billToPay, "restaurant/food": 15109, "rider/delivery_fee": 3000,
		"tax/gst": 1721, "gateway/fee": gatewayFee, "platform/earning": 3830})

	// three unanswered orders in a day close the kitchen
	for i, key := range []string{"guards-miss-1", "guards-miss-2", "guards-miss-3"} {
		id, _ := w.placeAndPay(key)
		w.exec(`UPDATE food_orders SET accept_by = now() - interval '1 second' WHERE public_id = $1`, id)
		testApp.sweepFoodOrders(context.Background())
		if got := w.status(id); got != "missed" {
			t.Fatalf("order %d: %s", i, got)
		}
		var open bool
		if err := testApp.db.QueryRow(`SELECT is_open FROM restaurants WHERE public_id = $1`, w.rest).Scan(&open); err != nil || open != (i < 2) {
			t.Fatalf("after %d misses the kitchen is open=%v (%v)", i+1, open, err)
		}
	}
	if code, _ := w.customer.do("POST", "/v1/food/orders", w.orderBody("guards-closed", 1)); code == 200 {
		t.Fatal("an order was taken by a kitchen that was closed for missing orders")
	}
}

// atDoor2 is atDoor for an order the kitchen has already accepted.
func (w *foodWorld) atDoor2(orderID string, r *foodRider) string {
	w.t.Helper()
	task := r.take()
	taskID := task["id"].(string)
	r.at(0)
	r.mustAct(taskID, "at_restaurant", nil)
	if code, out := w.partner(orderID, "ready", ""); code != 200 {
		w.t.Fatalf("ready: %d %v", code, out)
	}
	if code, out := w.chefDo(orderID, map[string]any{"action": "pickup", "otp": task["pickupOtp"]}); code != 200 {
		w.t.Fatalf("pickup: %d %v", code, out)
	}
	r.at(1000)
	r.mustAct(taskID, "arrived", nil)
	return taskID
}

// The database itself refuses the states the dispatcher must never create, whatever the code does.
func TestFoodDispatchConstraints(t *testing.T) {
	w, client := newFoodWorld(t)
	r := w.rider(client, "Ravi", "+919876500071", 100)
	first, _ := w.placeAndPay("constraints-1")
	second, _ := w.placeAndPay("constraints-2")
	w.partner(first, "accept", "")
	w.partner(second, "accept", "") // the only rider is already being asked about the first order
	for name, stmt := range map[string]string{
		"a second open offer to one rider": `INSERT INTO delivery_offers (public_id, task_id, rider_id, round, expires_at)
			SELECT 'q_test', t.id, u.id, 1, now() + interval '30 seconds' FROM delivery_tasks t, food_orders o, users u
			WHERE o.id = t.order_id AND o.public_id = '` + second + `' AND u.public_id = '` + r.id + `'`,
		"a second open offer for one delivery": `INSERT INTO delivery_offers (public_id, task_id, rider_id, round, expires_at)
			SELECT 'q_test', t.id, u.id, 1, now() + interval '30 seconds' FROM delivery_tasks t, food_orders o, users u
			WHERE o.id = t.order_id AND o.public_id = '` + first + `' AND u.phone = '+919876500061'`,
		"a searching delivery with a rider":    `UPDATE delivery_tasks SET rider_id = (SELECT id FROM users WHERE public_id = '` + r.id + `')`,
		"an assigned delivery without a rider": `UPDATE delivery_tasks SET status = 'assigned'`,
		"a code that is not four digits":       `UPDATE delivery_tasks SET delivery_otp = '12a4'`,
		"editing a photo record":               `UPDATE order_photos SET note = 'x'`,
	} {
		if name == "editing a photo record" {
			w.exec(`INSERT INTO order_photos (order_id, kind, upload_id, by_id) SELECT o.id, 'seal', $2, o.customer_id FROM food_orders o WHERE o.public_id = $1`,
				first, w.customer.uploadPNG())
		}
		if _, err := testApp.db.Exec(stmt); err == nil {
			t.Fatalf("the database allowed %s", name)
		}
	}
	// one rider, two deliveries: the second waits until the rider is free
	r.take()
	w.due(second)
	if r.offer() != nil || w.taskField(second, "status") != "searching" {
		t.Fatal("a rider with an order in hand was asked about another")
	}
	if _, err := testApp.db.Exec(`UPDATE delivery_tasks t SET status = 'assigned', rider_id = u.id FROM users u, food_orders o
		WHERE u.public_id = $1 AND o.id = t.order_id AND o.public_id = $2`, r.id, second); err == nil {
		t.Fatal("the database allowed one rider to carry two orders")
	}
}

// Deliveries that would otherwise hang: nobody to ask, a rider who goes silent, a rider who never answers.
func TestFoodDeliveryNeverHangs(t *testing.T) {
	w, client := newFoodWorld(t)

	// no rider at all: after the alert the customer may leave at no cost, and the kitchen is still paid
	orderID, _ := w.placeAndPay("hang-cancel")
	w.partner(orderID, "accept", "")
	if got := w.detail(orderID)["cancelRefundPaise"]; got != float64(3000) {
		t.Fatalf("cancel preview before the alert: %v", got)
	}
	w.exec(`UPDATE delivery_tasks SET search_started_at = now() - interval '11 minutes'`)
	w.due(orderID)
	if got := w.detail(orderID)["cancelRefundPaise"]; got != float64(billToPay) {
		t.Fatalf("cancel preview after ten minutes without a rider: %v", got)
	}
	w.customer.must("POST", "/v1/food/orders/"+orderID+"/cancel", map[string]any{"reason": "nobody is coming"})
	noRider := map[string]int64{"customer/payment": -billToPay, "customer/refund": billToPay, "restaurant/food": 15109, "tax/gst": 578,
		"gateway/fee": gatewayFee, "platform/no_rider_cost": -(15109 + 578 + gatewayFee)}
	wantLedger(t, w.ledger(orderID), noRider)

	// nobody cancels: the search gives up by itself after three times the alert time
	orderID, _ = w.placeAndPay("hang-giveup")
	w.partner(orderID, "accept", "")
	w.exec(`UPDATE delivery_tasks t SET search_started_at = now() - interval '29 minutes' FROM food_orders o WHERE o.id = t.order_id AND o.public_id = $1`, orderID)
	w.due(orderID)
	if got := w.status(orderID); got != "accepted" {
		t.Fatalf("gave up too early: %s", got)
	}
	w.exec(`UPDATE delivery_tasks t SET search_started_at = now() - interval '31 minutes' FROM food_orders o WHERE o.id = t.order_id AND o.public_id = $1`, orderID)
	w.due(orderID)
	if d := w.detail(orderID); d["status"] != "cancelled" || d["cancelBy"] != "system" || d["refundedPaise"] != float64(billToPay) {
		t.Fatalf("after thirty minutes without a rider: %v", d)
	}
	wantLedger(t, w.ledger(orderID), noRider)
	if got := w.taskField(orderID, "status"); got != "cancelled" {
		t.Fatalf("task: %s", got)
	}

	// a rider accepts and then sends nothing for three minutes: the order goes to the next search, and it counts as a drop
	silent := w.rider(client, "Ravi", "+919876500071", 100)
	orderID, _ = w.placeAndPay("hang-silent")
	w.partner(orderID, "accept", "")
	task := silent.take()
	w.dispatch()
	if got := w.taskField(orderID, "status"); got != "assigned" {
		t.Fatalf("a rider who is on the way lost the order: %s", got)
	}
	w.exec(`UPDATE captains SET loc_at = now() - interval '4 minutes' WHERE user_id = (SELECT id FROM users WHERE public_id = $1)`, silent.id)
	w.dispatch()
	if got := w.taskField(orderID, "status"); got != "searching" {
		t.Fatalf("the order stayed with a silent rider: %s", got)
	}
	var drops int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM captain_events WHERE kind = 'food_drop'`).Scan(&drops); err != nil || drops != 1 {
		t.Fatalf("drops recorded: %d %v", drops, err)
	}
	if code, _ := silent.act(task["id"].(string), "at_restaurant", nil); code != 404 {
		t.Fatalf("the silent rider still holds the order: %d", code)
	}
	// the restaurant cancels: nobody holds the order, so nobody gets cancel pay
	w.partner(orderID, "cancel", "closing early")
	wantLedger(t, w.ledger(orderID), map[string]int64{"customer/payment": -billToPay, "customer/refund": billToPay,
		"gateway/fee": gatewayFee, "platform/gateway_cost": -gatewayFee})

	// a phone that is online but never answers is taken offline after three missed offers
	idle := w.rider(client, "Idle", "+919876500072", 200)
	orderID, _ = w.placeAndPay("hang-idle")
	w.partner(orderID, "accept", "")
	for i := 0; i < 3; i++ {
		if idle.offer() == nil {
			t.Fatalf("round %d: the idle rider was not asked", i+1)
		}
		w.due(orderID) // the offer runs out; with nobody else, the next round starts
		w.due(orderID)
	}
	if idle.home()["rider"].(map[string]any)["online"] != false || idle.offer() != nil {
		t.Fatal("a rider who missed three offers in a row is still online")
	}

	// a paused account cannot run the kitchen
	w.exec(`UPDATE users SET paused = true WHERE phone = '+919876500061'`)
	if code, out := w.partner(orderID, "cancel", "closing early"); code != 403 {
		t.Fatalf("a paused chef acted on an order: %d %v", code, out)
	}
}
