package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/neighbor-app/server/internal/db"
)

// approvedCaptainNear makes c an approved, online captain at lat,lng (admin approves from the panel).
func approvedCaptainNear(t *testing.T, admin, c *tc, phone, name string, lat, lng float64) string {
	t.Helper()
	c.login(phone, lat, lng, name)
	c.must("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "bike"})
	var id string
	for _, p := range admin.must("GET", "/v1/admin/captains?view=pending", nil)["items"].([]any) {
		if m := p.(map[string]any); m["nick"] == name {
			id = m["id"].(string)
		}
	}
	if id == "" {
		t.Fatalf("captain %s not pending", name)
	}
	number := admin.must("POST", "/v1/admin/captains/"+id, map[string]any{"action": "approve", "reason": "Known neighbour"})["number"].(string)
	c.must("PUT", "/v1/me/mode", map[string]any{"mode": "captain"})
	c.must("PUT", "/v1/me/captain/online", map[string]any{"online": true, "lat": lat, "lng": lng})
	return number
}

// a two-bag cash order (tea at shop 1, 2 × salt at shop 2), both packed: the job is on offer.
func readyTwoBagOrder(t *testing.T, f *storeFixture) (ref string, codes map[string]string, otp string, total float64) {
	t.Helper()
	for _, p := range f.s1.must("GET", "/v1/me/shop/products", nil)["items"].([]any) {
		if m := p.(map[string]any); m["name"] == "Tata Tea" {
			f.s1.must("POST", "/v1/me/shop/products/"+m["id"].(string)+"/stock", map[string]any{"inStock": true})
		}
	}
	o := f.cust.must("POST", "/v1/store/orders", storeCart(f.tea, 1, f.salt, 2))
	ref, otp, total = o["id"].(string), o["otp"].(string), o["total"].(float64)
	codes = map[string]string{}
	for shop, s := range map[string]*tc{f.shop1: f.s1, f.shop2: f.s2} {
		for _, b := range s.must("GET", "/v1/me/shop/bags", nil)["items"].([]any) {
			if m := b.(map[string]any); m["order"] == ref {
				codes[shop] = m["pickupCode"].(string)
			}
		}
		s.must("POST", "/v1/me/shop/bags/"+ref, map[string]any{"action": "packed"})
	}
	if len(codes) != 2 {
		t.Fatalf("bags: %v", codes)
	}
	return
}

func jobOffers(c *tc) []any { return c.must("GET", "/v1/me/captain/jobs", nil)["offers"].([]any) }

// Step 5: a captain near the store takes the job, collects each bag with its shop's code, delivers with the
// customer's OTP; delivery writes the ledger for both shops and the captain.
func TestStoreCaptainJob(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70400)
	ravi, vikram, far := client("ravi"), client("vikram"), client("far")
	cpt := approvedCaptainNear(t, f.admin, ravi, "+919876570411", "Ravi", 12.9130, 77.6452)
	approvedCaptainNear(t, f.admin, vikram, "+919876570412", "Vikram", 12.9140, 77.6440)
	approvedCaptainNear(t, f.admin, far, "+919876570413", "Farhan", 12.9900, 77.7000)

	if offers := jobOffers(ravi); len(offers) != 0 {
		t.Fatalf("offers before any order: %v", offers)
	}
	ref, codes, otp, total := readyTwoBagOrder(t, f)
	if o := f.cust.must("GET", "/v1/store/orders/"+ref, nil); o["status"] != "ready" {
		t.Fatalf("both bags packed, order should be ready: %v", o)
	}
	offers := jobOffers(ravi)
	if len(offers) != 1 {
		t.Fatalf("ravi offers: %v", offers)
	}
	job := offers[0].(map[string]any)
	jid := job["id"].(string)
	if job["order"] != ref || job["collect"] != total || job["bagCount"] != 2.0 || job["bags"] != nil || job["drop"] != nil {
		t.Fatalf("offer shows too much or too little: %v", job)
	}
	if len(jobOffers(far)) != 0 {
		t.Fatal("a captain 9 km away was offered the job")
	}
	if code, out := far.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"}); code != 409 || errCode(out) != "too_far" {
		t.Fatalf("far captain accepted by id: %d %v", code, out)
	}
	if code, _ := f.cust.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"}); code != 403 {
		t.Fatalf("customer side reached captain jobs: %d", code)
	}

	got := ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"})
	if got["status"] != "assigned" || len(got["bags"].([]any)) != 2 || got["drop"] != nil {
		t.Fatalf("accepted job: %v", got)
	}
	if code, out := vikram.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"}); code != 409 || errCode(out) != "taken" {
		t.Fatalf("second accept: %d %v", code, out)
	}
	if len(jobOffers(vikram)) != 0 {
		t.Fatal("a taken job is still offered")
	}
	if code, out := ravi.do("PUT", "/v1/me/captain/online", map[string]any{"online": false}); code != 409 || errCode(out) != "has_job" {
		t.Fatalf("offline with a job: %d %v", code, out)
	}
	if o := f.cust.must("GET", "/v1/store/orders/"+ref, nil); o["rider"].(map[string]any)["number"] != cpt {
		t.Fatalf("customer doesn't see the captain: %v", o["rider"])
	}
	// vikram can't act on ravi's job
	if code, _ := vikram.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": f.shop1, "code": codes[f.shop1]}); code != 409 {
		t.Fatalf("other captain picked up: %d", code)
	}

	// pickups: unknown shop, wrong code, deliver too early, right code
	if code, out := ravi.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": "G-9999", "code": "1234"}); code != 404 || errCode(out) != "no_bag" {
		t.Fatalf("pickup at a shop with no bag: %d %v", code, out)
	}
	wrong := "0000"
	if codes[f.shop1] == wrong {
		wrong = "1111"
	}
	if code, out := ravi.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": f.shop1, "code": wrong}); code != 409 || errCode(out) != "wrong_code" {
		t.Fatalf("wrong pickup code: %d %v", code, out)
	}
	var tries int
	testApp.db.QueryRow(`SELECT code_tries FROM delivery_jobs WHERE public_id = $1`, jid).Scan(&tries)
	if tries != 1 {
		t.Fatalf("a wrong code must be counted (saved before the error): %d", tries)
	}
	ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": f.shop1, "code": codes[f.shop1]})
	if code, out := ravi.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "deliver", "otp": otp}); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("deliver with a bag still at a shop: %d %v", code, out)
	}
	// five wrong codes lock the job for a while; even the right code waits
	for i := 0; i < jobMaxTries; i++ {
		ravi.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": f.shop2, "code": wrong})
	}
	if code, out := ravi.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": f.shop2, "code": codes[f.shop2]}); code != 409 || errCode(out) != "locked" {
		t.Fatalf("locked job accepted a code: %d %v", code, out)
	}
	testApp.db.Exec(`UPDATE delivery_jobs SET locked_until = now() - interval '1 second' WHERE public_id = $1`, jid)
	picked := ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": f.shop2, "code": codes[f.shop2]})
	if picked["status"] != "picked" || picked["drop"].(map[string]any)["address"] != "Flat 302, Sunrise Apartments" {
		t.Fatalf("all bags picked: %v", picked)
	}
	if o := f.cust.must("GET", "/v1/store/orders/"+ref, nil); o["status"] != "picked" {
		t.Fatalf("order on the way: %v", o["status"])
	}

	// delivery: wrong OTP, then right
	badOTP := "0000"
	if otp == badOTP {
		badOTP = "1111"
	}
	if code, out := ravi.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "deliver", "otp": badOTP}); code != 409 || errCode(out) != "otp_wrong" {
		t.Fatalf("wrong OTP: %d %v", code, out)
	}
	done := ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "deliver", "otp": otp})
	if done["status"] != "delivered" {
		t.Fatalf("delivered: %v", done)
	}
	if code, _ := ravi.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "deliver", "otp": otp}); code != 409 {
		t.Fatalf("delivered twice: %d", code)
	}
	o := f.cust.must("GET", "/v1/store/orders/"+ref, nil)
	if o["status"] != "delivered" || o["payment"].(map[string]any)["state"] != "paid" || o["open"] != false || o["otp"] != nil {
		t.Fatalf("delivered order: %v", o)
	}

	// ledger: shop 1 is owed the tea share, shop 2 two salts; ravi earned the fee and holds the cash
	if l := f.s1.must("GET", "/v1/me/shop/ledger", nil); l["balance"] != 120.0 || len(l["items"].([]any)) != 1 {
		t.Fatalf("shop 1 ledger: %v", l)
	}
	if l := f.s2.must("GET", "/v1/me/shop/ledger", nil); l["balance"] != 50.0 {
		t.Fatalf("shop 2 ledger: %v", l)
	}
	payout := done["pay"].(float64)
	l := ravi.must("GET", "/v1/me/captain/ledger", nil)
	if l["balance"] != payout-total || len(l["items"].([]any)) != 2 {
		t.Fatalf("captain ledger: %v (payout %v, total %v)", l, payout, total)
	}
	me := ravi.must("GET", "/v1/me/captain", nil)
	if today := me["today"].(map[string]any); today["drops"] != 1.0 || today["earned"] != payout {
		t.Fatalf("today: %v", today)
	}
	ravi.must("PUT", "/v1/me/captain/online", map[string]any{"online": false})

	// the ledger is append-only, even for the database owner
	if _, err := testApp.db.Exec(`UPDATE store_ledger SET amount = 1`); err == nil {
		t.Fatal("ledger rows could be changed")
	}
	var events int
	testApp.db.QueryRow(`SELECT count(*) FROM store_order_events e JOIN store_orders o ON o.id = e.order_id WHERE 'ND-' || o.number = $1`, ref).Scan(&events)
	if events < 4 { // placed, ready, rider, picked, delivered
		t.Fatalf("order events: %d", events)
	}
}

// A captain can't take their own order; a suspended captain's untouched job goes back on offer, but a captain
// carrying goods can't be suspended until delivery.
func TestStoreCaptainOwnOrderAndSuspend(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70500)
	ravi := client("ravi")
	cpt := approvedCaptainNear(t, f.admin, ravi, "+919876570511", "Ravi", 12.9130, 77.6452)

	// Neha is a captain too: she orders as a customer, then switches to her captain side; her own order is
	// neither offered to her nor takeable
	f.cust.must("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "scooter"})
	for _, p := range f.admin.must("GET", "/v1/admin/captains?view=pending", nil)["items"].([]any) {
		if m := p.(map[string]any); m["nick"] == "Neha" {
			f.admin.must("POST", "/v1/admin/captains/"+m["id"].(string), map[string]any{"action": "approve", "reason": "Known neighbour"})
		}
	}
	ref, _, _, _ := readyTwoBagOrder(t, f)
	var jid string
	testApp.db.QueryRow(`SELECT j.public_id FROM delivery_jobs j JOIN store_orders o ON o.id = j.order_id WHERE 'ND-' || o.number = $1`, ref).Scan(&jid)
	f.cust.must("PUT", "/v1/me/mode", map[string]any{"mode": "captain"})
	f.cust.must("PUT", "/v1/me/captain/online", map[string]any{"online": true, "lat": 12.9130, "lng": 77.6452})
	if len(jobOffers(f.cust)) != 0 {
		t.Fatal("captain offered their own order")
	}
	if code, out := f.cust.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"}); code != 409 || errCode(out) != "own_order" {
		t.Fatalf("own order: %d %v", code, out)
	}
	f.cust.must("PUT", "/v1/me/captain/online", map[string]any{"online": false})
	f.cust.must("PUT", "/v1/me/mode", map[string]any{"mode": "customer"})

	// a real order for vikram; the admin suspends him before pickup → the job is offered again
	vikram := client("vikram")
	approvedCaptainNear(t, f.admin, vikram, "+919876570512", "Vikram", 12.9140, 77.6440)
	ref2, codes2, _, _ := readyTwoBagOrder(t, f)
	var jid2 string
	testApp.db.QueryRow(`SELECT j.public_id FROM delivery_jobs j JOIN store_orders o ON o.id = j.order_id WHERE 'ND-' || o.number = $1`, ref2).Scan(&jid2)
	vikram.must("POST", "/v1/me/captain/jobs/"+jid2, map[string]any{"action": "accept"})
	vid := ""
	for _, p := range f.admin.must("GET", "/v1/admin/captains?view=approved", nil)["items"].([]any) {
		if m := p.(map[string]any); m["nick"] == "Vikram" {
			vid = m["id"].(string)
		}
	}
	f.admin.must("POST", "/v1/admin/captains/"+vid, map[string]any{"action": "suspend", "reason": "Complaints"})
	var status string
	var rider *int64
	testApp.db.QueryRow(`SELECT j.status, o.rider_id FROM delivery_jobs j JOIN store_orders o ON o.id = j.order_id WHERE j.public_id = $1`, jid2).Scan(&status, &rider)
	if status != "offered" || rider != nil {
		t.Fatalf("suspended captain's job should be offered again: %s %v", status, rider)
	}

	// ravi takes it and picks up both bags; now the admin can't suspend him
	ravi.must("POST", "/v1/me/captain/jobs/"+jid2, map[string]any{"action": "accept"})
	for shop, code := range codes2 {
		ravi.must("POST", "/v1/me/captain/jobs/"+jid2, map[string]any{"action": "pickup", "shop": shop, "code": code})
	}
	rid := ""
	for _, p := range f.admin.must("GET", "/v1/admin/captains?view=approved", nil)["items"].([]any) {
		if m := p.(map[string]any); m["number"] == cpt {
			rid = m["id"].(string)
		}
	}
	if code, out := f.admin.do("POST", "/v1/admin/captains/"+rid, map[string]any{"action": "suspend", "reason": "Complaints"}); code != 409 || errCode(out) != "has_job" {
		t.Fatalf("suspend while carrying goods: %d %v", code, out)
	}
}

// Admin: store orders list and actions, and the accounts (ledger) desk with settlements; all permission-checked
// and audited.
func TestStoreAdminOrdersAndLedger(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70600)
	ravi := client("ravi")
	cpt := approvedCaptainNear(t, f.admin, ravi, "+919876570611", "Ravi", 12.9130, 77.6452)
	for _, c := range []*tc{f.cust, f.s1, ravi} {
		for _, p := range []string{"/v1/admin/ledger", "/v1/admin/store-orders"} {
			if code, _ := c.do("GET", p, nil); code != 403 {
				t.Fatalf("non-admin %s on %s: %d", c.name, p, code)
			}
		}
	}

	// a UPI order: admin marks it paid (only once, only UPI); a cash order can't be marked
	upi := storeCart(f.atta, 1)
	upi["payment"] = "upi"
	o := f.cust.must("POST", "/v1/store/orders", upi)
	ref := o["id"].(string)
	// operations staff run orders, not money
	if code, _ := f.admin.do("POST", "/v1/admin/store-orders/"+ref, map[string]any{"action": "paid", "reason": "UPI seen"}); code != 403 {
		t.Fatalf("operations marked a payment: %d", code)
	}
	if code, _ := f.admin.do("GET", "/v1/admin/ledger", nil); code != 403 {
		t.Fatalf("operations opened the accounts: %d", code)
	}
	if list := f.admin.must("GET", "/v1/admin/store-orders", nil)["items"].([]any); len(list) != 1 {
		t.Fatalf("operations sees store orders: %v", list)
	}
	testApp.cfg.OwnerPhones = []string{"+919999900001"} // the same login is now the owner
	t.Cleanup(func() { testApp.cfg.OwnerPhones = nil })
	if code, _ := f.admin.do("POST", "/v1/admin/store-orders/"+ref, map[string]any{"action": "paid"}); code != 400 {
		t.Fatalf("paid without a reason: %d", code)
	}
	// the bill is final only once every shop has packed (a shop could still drop an item)
	if code, out := f.admin.do("POST", "/v1/admin/store-orders/"+ref, map[string]any{"action": "paid", "reason": "UPI ref 4421 seen"}); code != 409 || errCode(out) != "bill_open" {
		t.Fatalf("paid before packing: %d %v", code, out)
	}
	for _, s := range []*tc{f.s1, f.s2} {
		for _, b := range s.must("GET", "/v1/me/shop/bags", nil)["items"].([]any) {
			if b.(map[string]any)["order"] == ref {
				s.must("POST", "/v1/me/shop/bags/"+ref, map[string]any{"action": "packed"})
			}
		}
	}
	paid := f.admin.must("POST", "/v1/admin/store-orders/"+ref, map[string]any{"action": "paid", "reason": "UPI ref 4421 seen"})
	if paid["payment"].(map[string]any)["state"] != "paid" || paid["otp"] != nil || paid["margin"] == nil {
		t.Fatalf("admin paid: %v", paid)
	}
	if code, out := f.admin.do("POST", "/v1/admin/store-orders/"+ref, map[string]any{"action": "paid", "reason": "again"}); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("paid twice: %d %v", code, out)
	}
	list := f.admin.must("GET", "/v1/admin/store-orders?open=1", nil)["items"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != ref || len(list[0].(map[string]any)["bags"].([]any)) != 1 {
		t.Fatalf("admin open orders: %v", list)
	}
	// a paid order can't be cancelled here (no refund flow yet)
	if code, out := f.admin.do("POST", "/v1/admin/store-orders/"+ref, map[string]any{"action": "cancel", "reason": "Customer called"}); code != 409 || errCode(out) != "paid" {
		t.Fatalf("cancel a paid order: %d %v", code, out)
	}
	// admin cancel of an unpaid order before pickup; the staff reason stays in the audit log
	ref3 := f.cust.must("POST", "/v1/store/orders", storeCart(f.atta, 1))["id"].(string)
	f.admin.must("POST", "/v1/admin/store-orders/"+ref3, map[string]any{"action": "cancel", "reason": "Fraud suspected"})
	if o := f.cust.must("GET", "/v1/store/orders/"+ref3, nil); o["status"] != "cancelled" || strings.Contains(fmt.Sprint(o), "Fraud") {
		t.Fatalf("admin cancel: %v", o)
	}
	if code, _ := f.admin.do("POST", "/v1/admin/store-orders/ND-1", map[string]any{"action": "cancel", "reason": "No such"}); code != 404 {
		t.Fatalf("unknown order: %d", code)
	}

	jobOf := func(ref string) (jid string) {
		testApp.db.QueryRow(`SELECT j.public_id FROM delivery_jobs j JOIN store_orders o ON o.id = j.order_id WHERE 'ND-' || o.number = $1`, ref).Scan(&jid)
		return
	}
	// the admin may still cancel once a captain has accepted (nothing collected yet): the captain is freed
	refA, _, _, _ := readyTwoBagOrder(t, f)
	ravi.must("POST", "/v1/me/captain/jobs/"+jobOf(refA), map[string]any{"action": "accept"})
	f.admin.must("POST", "/v1/admin/store-orders/"+refA, map[string]any{"action": "cancel", "reason": "Shop closed early"})
	if jobs := ravi.must("GET", "/v1/me/captain/jobs", nil); jobs["active"] != nil {
		t.Fatalf("captain still holds a cancelled job: %v", jobs["active"])
	}

	// a delivered cash order fills the ledger; once picked up it can't be cancelled
	ref2, codes, otp, total := readyTwoBagOrder(t, f)
	jid := jobOf(ref2)
	ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"})
	for shop, code := range codes {
		ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": shop, "code": code})
	}
	if code, out := f.admin.do("POST", "/v1/admin/store-orders/"+ref2, map[string]any{"action": "cancel", "reason": "Too late"}); code != 409 || errCode(out) != "too_late" {
		t.Fatalf("cancel after pickup: %d %v", code, out)
	}
	done := ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "deliver", "otp": otp})
	payout := done["pay"].(float64)

	desk := f.admin.must("GET", "/v1/admin/ledger", nil)["items"].([]any)
	byCode := map[string]float64{}
	for _, it := range desk {
		m := it.(map[string]any)
		byCode[m["code"].(string)] = m["balance"].(float64)
	}
	if byCode[f.shop1] != 120 || byCode[f.shop2] != 50 || byCode[cpt] != payout-total {
		t.Fatalf("ledger desk: %v", byCode)
	}
	one := f.admin.must("GET", "/v1/admin/ledger/"+f.shop1, nil)
	if one["balance"] != 120.0 || one["name"] != "Ramesh Kirana" {
		t.Fatalf("one party: %v", one)
	}
	if code, out := f.admin.do("GET", "/v1/admin/ledger/X-1", nil); code != 404 || errCode(out) != "no_party" {
		t.Fatalf("bad code: %d %v", code, out)
	}
	for _, bad := range []map[string]any{
		{"direction": "gift", "amount": 10, "note": "UPI 1", "reason": "Weekly"},
		{"direction": "paid_to", "amount": 0, "note": "UPI 1", "reason": "Weekly"},
		{"direction": "paid_to", "amount": 2000000, "note": "UPI 1", "reason": "Weekly"},
		{"direction": "paid_to", "amount": 10, "note": "", "reason": "Weekly"},
		{"direction": "paid_to", "amount": 10, "note": "UPI 1"},
	} {
		if code, _ := f.admin.do("POST", "/v1/admin/ledger/"+f.shop1, bad); code != 400 {
			t.Fatalf("bad settlement %v: %d", bad, code)
		}
	}
	if code, _ := f.s1.do("POST", "/v1/admin/ledger/"+f.shop1, map[string]any{"direction": "received_from", "amount": 10, "note": "self", "reason": "x"}); code != 403 {
		t.Fatalf("shop settled its own ledger: %d", code)
	}
	// NeighborDoor pays shop 1 its ₹120; ravi hands over the cash minus his fee
	if s := f.admin.must("POST", "/v1/admin/ledger/"+f.shop1, map[string]any{"direction": "paid_to", "amount": 120, "note": "UPI ref 9981", "reason": "Weekly payout"}); s["balance"] != 0.0 {
		t.Fatalf("shop settled: %v", s)
	}
	owed := int(total - payout)
	if s := f.admin.must("POST", "/v1/admin/ledger/"+cpt, map[string]any{"direction": "received_from", "amount": owed, "note": "Cash at office", "reason": "Daily cash"}); s["balance"] != 0.0 {
		t.Fatalf("captain settled: %v", s)
	}
	if l := f.s1.must("GET", "/v1/me/shop/ledger", nil); l["balance"] != 0.0 || len(l["items"].([]any)) != 2 {
		t.Fatalf("shop sees the payout: %v", l)
	}
	var audits int
	testApp.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action LIKE '%ledger.settle' OR action LIKE '%store_order.%'`).Scan(&audits)
	if audits != 5 {
		t.Fatalf("audits: %d", audits)
	}
	if desk := f.admin.must("GET", "/v1/admin/ledger", nil)["items"].([]any); len(desk) != 1 {
		t.Fatalf("settled parties should leave the desk: %v", desk)
	}
	_ = fmt.Sprint
}

// The sweep offers a job nobody took again, to captains who came online since.
func TestStoreJobReoffer(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70700)
	ref, _, _, _ := readyTwoBagOrder(t, f) // no captain online yet
	ravi := client("ravi")
	approvedCaptainNear(t, f.admin, ravi, "+919876570711", "Ravi", 12.9130, 77.6452)
	if _, err := testApp.db.Exec(`INSERT INTO push_devices (user_id, session_hash, kind, token) SELECT s.user_id, s.token_hash, 'fcm', 'reoffer-0123456789abcdefghij'
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.phone = '+919876570711' AND s.revoked_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	testApp.db.Exec(`UPDATE delivery_jobs SET updated_at = now() - interval '6 minutes'`)
	if err := testApp.reofferJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	var offers, pushed int
	testApp.db.QueryRow(`SELECT j.offers FROM delivery_jobs j JOIN store_orders o ON o.id = j.order_id WHERE 'ND-' || o.number = $1`, ref).Scan(&offers)
	testApp.db.QueryRow(`SELECT count(*) FROM push_outbox p JOIN users u ON u.id = p.user_id WHERE u.phone = '+919876570711' AND p.tag LIKE 'job-%'`).Scan(&pushed)
	if offers != 2 || pushed != 1 {
		t.Fatalf("re-offer: offers %d, pushes to the new captain %d", offers, pushed)
	}
	// a fresh offer is left alone
	if err := testApp.reofferJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	testApp.db.QueryRow(`SELECT offers FROM delivery_jobs`).Scan(&offers)
	if offers != 2 {
		t.Fatalf("re-offered too soon: %d", offers)
	}
}

// Migration 0028 on a database that already has stores, a catalogue and one-shop orders: nothing changes for
// them, and store orders work right after.
func TestStoreOrdersMigrationOnExistingData(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70800)
	var catalog, products, orders int
	count := func() (int, int, int) {
		var a, b, c int
		testApp.db.QueryRow(`SELECT (SELECT count(*) FROM catalog_items), (SELECT count(*) FROM products), (SELECT count(*) FROM orders)`).Scan(&a, &b, &c)
		return a, b, c
	}
	catalog, products, orders = count()
	if _, err := testApp.db.Exec(undoStoreOrders); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(context.Background(), testApp.db); err != nil {
		t.Fatal(err)
	}
	if a, b, c := count(); a != catalog || b != products || c != orders {
		t.Fatalf("existing rows changed: %d/%d/%d → %d/%d/%d", catalog, products, orders, a, b, c)
	}
	o := f.cust.must("POST", "/v1/store/orders", storeCart(f.atta, 1))
	var event string
	testApp.db.QueryRow(`SELECT e.to_status FROM store_order_events e JOIN store_orders o ON o.id = e.order_id WHERE 'ND-' || o.number = $1`, o["id"]).Scan(&event)
	if o["status"] != "placed" || event != "placed" {
		t.Fatalf("store order after migration: %v / event %q", o["status"], event)
	}
}
