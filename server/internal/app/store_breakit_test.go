package app

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// Break-it pass for store orders (commit a18c4f7). Tests named "...Finding" reproduced a defect the review found;
// all are fixed and stay as regressions. The others pin behaviour that was attacked and held.

func storeJobOf(ref string) (jid string) {
	testApp.db.QueryRow(`SELECT j.public_id FROM delivery_jobs j JOIN store_orders o ON o.id = j.order_id WHERE 'ND-' || o.number = $1`, ref).Scan(&jid)
	return
}

func storeCopyID(t *testing.T, s *tc, name string) string {
	t.Helper()
	for _, p := range s.must("GET", "/v1/me/shop/products", nil)["items"].([]any) {
		if m := p.(map[string]any); m["name"] == name {
			return m["id"].(string)
		}
	}
	t.Fatalf("no copy of %s", name)
	return ""
}

// FINDING: giving reserved stock back can break products.stock's CHECK (0..100000). The shop resets its count to
// the maximum after an order reserved some; then the customer's cancel (and the admin's, and a shop's
// can't-supply) fails with a 500, so the order can't be cancelled by anyone.
func TestStoreBreakStockRestoreOverflowFinding(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71100)
	salt := storeCopyID(t, f.s2, "Tata Salt")
	f.s2.must("POST", "/v1/me/shop/products/"+salt+"/stock", map[string]any{"inStock": true, "stock": 100000})
	ref := f.cust.must("POST", "/v1/store/orders", storeCart(f.salt, 10))["id"].(string)
	// the shop counts its shelf again and types the maximum
	f.s2.must("POST", "/v1/me/shop/products/"+salt+"/stock", map[string]any{"inStock": true, "stock": 100000})
	if code, out := f.cust.do("POST", "/v1/store/orders/"+ref+"/cancel", map[string]any{"reason": "Mistake"}); code != 200 {
		t.Fatalf("customer cancel failed when stock is given back over the maximum: %d %v", code, out)
	}
}

// FINDING: the admin may cancel an order after the captain has already collected some bags (order still "ready").
// The collected bag stays "picked" and open forever, its stock is not given back and the shop gets no share for
// goods it handed over; the captain is freed while holding them.
func TestStoreBreakAdminCancelAfterPartialPickupFinding(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71200)
	ravi := client("ravi")
	approvedCaptainNear(t, f.admin, ravi, "+919876571211", "Ravi", 12.9130, 77.6452)
	ref, codes, _, _ := readyTwoBagOrder(t, f)
	jid := storeJobOf(ref)
	ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"})
	ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": f.shop1, "code": codes[f.shop1]})
	code, _ := f.admin.do("POST", "/v1/admin/store-orders/"+ref, map[string]any{"action": "cancel", "reason": "Customer called support"})
	if code == 409 {
		return // refused while goods are with the captain: fine
	}
	var dangling int
	testApp.db.QueryRow(`SELECT count(*) FROM store_bags b JOIN store_orders o ON o.id = b.order_id
		WHERE 'ND-' || o.number = $1 AND o.status = 'cancelled' AND b.status = 'picked' AND b.closed_at IS NULL`, ref).Scan(&dangling)
	if dangling != 0 {
		t.Fatalf("cancel (%d) left %d collected bag(s) open on a cancelled order; the captain holds goods nobody tracks", code, dangling)
	}
}

// FINDING: a paused user who is an approved, online captain can still accept jobs (accept checks the captain's
// status but never users.paused; only the push list excludes paused users).
func TestStoreBreakPausedCaptainAcceptsFinding(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71300)
	ravi := client("ravi")
	approvedCaptainNear(t, f.admin, ravi, "+919876571311", "Ravi", 12.9130, 77.6452)
	var rid string
	testApp.db.QueryRow(`SELECT public_id FROM users WHERE phone = '+919876571311'`).Scan(&rid)
	f.admin.must("POST", "/v1/admin/users/"+rid, map[string]any{"action": "pause", "reason": "Fraud complaints"})
	ref, _, _, _ := readyTwoBagOrder(t, f)
	if code, out := ravi.do("POST", "/v1/me/captain/jobs/"+storeJobOf(ref), map[string]any{"action": "accept"}); code == 200 {
		t.Fatalf("paused user accepted a delivery: %d %v", code, out["status"])
	}
}

// FINDING: support staff (view_orders only) see NeighborDoor's money split (margin, shops' share, rider fee) in
// GET /v1/admin/store-orders; elsewhere that is gated by view_finance. And finance staff, who are the only ones
// allowed to mark a UPI store order paid, can't list store orders at all.
func TestStoreBreakAdminStoreOrdersPermissionsFinding(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71400)
	staff := client("staff")
	sid := staff.login("+919876571402", 12.91, 77.64, "Support")
	if _, err := testApp.db.Exec(`UPDATE users SET role='admin', admin_scope='support' WHERE public_id=$1`, sid); err != nil {
		t.Fatal(err)
	}
	staff.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	upi := storeCart(f.atta, 1)
	upi["payment"] = "upi"
	f.cust.must("POST", "/v1/store/orders", upi)
	var problems []string
	list := staff.must("GET", "/v1/admin/store-orders", nil)["items"].([]any)
	if len(list) == 1 {
		m := list[0].(map[string]any)
		for _, k := range []string{"margin", "shopsShare", "riderFee"} {
			if _, has := m[k]; has {
				problems = append(problems, "support sees "+k)
			}
		}
	}
	if _, err := testApp.db.Exec(`UPDATE users SET admin_scope='finance' WHERE public_id=$1`, sid); err != nil {
		t.Fatal(err)
	}
	if code, _ := staff.do("GET", "/v1/admin/store-orders?open=1", nil); code != 200 {
		problems = append(problems, fmt.Sprintf("finance can mark UPI paid but can't list store orders (%d)", code))
	}
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "; "))
	}
}

// FINDING: one captain accepting two different offers at the same moment: both pass the "busy" check, the partial
// unique index rejects the second, and the captain gets a 500 instead of 409 "busy".
func TestStoreBreakSameCaptainTwoAcceptsFinding(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71500)
	ravi := client("ravi")
	approvedCaptainNear(t, f.admin, ravi, "+919876571511", "Ravi", 12.9130, 77.6452)
	refA, _, _, _ := readyTwoBagOrder(t, f)
	refB, _, _, _ := readyTwoBagOrder(t, f)
	jobs := []string{storeJobOf(refA), storeJobOf(refB)}
	for round := 0; round < 9; round++ { // 18 accepts: under the 20-burst job rate limit
		testApp.db.Exec(`UPDATE delivery_jobs SET status = 'offered', captain_id = NULL, assigned_at = NULL WHERE public_id = ANY($1)`, "{"+jobs[0]+","+jobs[1]+"}")
		testApp.db.Exec(`UPDATE store_orders SET rider_id = NULL`)
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i := range jobs {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				codes[i], _ = ravi.do("POST", "/v1/me/captain/jobs/"+jobs[i], map[string]any{"action": "accept"})
			}(i)
		}
		wg.Wait()
		for _, c := range codes {
			if c >= 500 {
				t.Fatalf("round %d: concurrent accepts by one captain answered %v (want one 200 and one 409 busy)", round, codes)
			}
		}
	}
}

// Held: two captains race for one job — exactly one wins, the rest get 409 taken; one rider on the order.
func TestStoreBreakCaptainsRaceAccept(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71600)
	caps := []*tc{client("c1"), client("c2"), client("c3")}
	for i, c := range caps {
		approvedCaptainNear(t, f.admin, c, fmt.Sprintf("+91987657161%d", i+1), fmt.Sprintf("Cap%d", i+1), 12.9130, 77.6452)
	}
	ref, _, _, _ := readyTwoBagOrder(t, f)
	jid := storeJobOf(ref)
	codes := make([]int, len(caps))
	var wg sync.WaitGroup
	for i, c := range caps {
		wg.Add(1)
		go func(i int, c *tc) {
			defer wg.Done()
			codes[i], _ = c.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"})
		}(i, c)
	}
	wg.Wait()
	wins := 0
	for _, c := range codes {
		switch c {
		case 200:
			wins++
		case 409:
		default:
			t.Fatalf("race answers: %v", codes)
		}
	}
	if wins != 1 {
		t.Fatalf("winners: %v", codes)
	}
}

// Held: the customer cancelling while the shop packs is serialized on the order row; the end state is consistent.
func TestStoreBreakCancelVsPackRace(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71700)
	for round := 0; round < 5; round++ {
		ref := f.cust.must("POST", "/v1/store/orders", storeCart(f.salt, 1))["id"].(string)
		var wg sync.WaitGroup
		var cc, pc int
		wg.Add(2)
		go func() {
			defer wg.Done()
			cc, _ = f.cust.do("POST", "/v1/store/orders/"+ref+"/cancel", map[string]any{"reason": "x"})
		}()
		go func() {
			defer wg.Done()
			pc, _ = f.s2.do("POST", "/v1/me/shop/bags/"+ref, map[string]any{"action": "packed"})
		}()
		wg.Wait()
		var status, bag string
		testApp.db.QueryRow(`SELECT o.status, b.status FROM store_orders o JOIN store_bags b ON b.order_id = o.id WHERE 'ND-' || o.number = $1`, ref).Scan(&status, &bag)
		ok := (cc == 200 && pc == 409 && status == "cancelled" && bag == "cancelled") || (pc == 200 && cc == 409 && status == "ready" && bag == "packed")
		if !ok {
			t.Fatalf("round %d: cancel %d, pack %d → order %s, bag %s", round, cc, pc, status, bag)
		}
		if status == "ready" {
			f.admin.must("POST", "/v1/admin/store-orders/"+ref, map[string]any{"action": "cancel", "reason": "Test cleanup"})
		}
	}
}

// Held: two deliver calls at once write the ledger once.
func TestStoreBreakDoubleDeliver(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71800)
	ravi := client("ravi")
	approvedCaptainNear(t, f.admin, ravi, "+919876571811", "Ravi", 12.9130, 77.6452)
	ref, codes, otp, _ := readyTwoBagOrder(t, f)
	jid := storeJobOf(ref)
	ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"})
	for shop, code := range codes {
		ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "pickup", "shop": shop, "code": code})
	}
	res := make([]int, 4)
	var wg sync.WaitGroup
	for i := range res {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res[i], _ = ravi.do("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "deliver", "otp": otp})
		}(i)
	}
	wg.Wait()
	wins := 0
	for _, c := range res {
		if c == 200 {
			wins++
		} else if c != 409 {
			t.Fatalf("deliver answers: %v", res)
		}
	}
	var rows int
	testApp.db.QueryRow(`SELECT count(*) FROM store_ledger l JOIN store_orders o ON o.id = l.order_id WHERE 'ND-' || o.number = $1`, ref).Scan(&rows)
	if wins != 1 || rows != 4 { // 2 shop shares, rider fee, cash collected
		t.Fatalf("deliveries %v, ledger rows %d", res, rows)
	}
}

// Held: nobody else reads or acts on an order, bag or job: other customers, the shops (customer side), captains
// (customer side and other captains' jobs), and a shop without a bag.
func TestStoreBreakIDOR(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71900)
	ravi, vik := client("ravi"), client("vik")
	approvedCaptainNear(t, f.admin, ravi, "+919876571911", "Ravi", 12.9130, 77.6452)
	approvedCaptainNear(t, f.admin, vik, "+919876571912", "Vik", 12.9131, 77.6451)
	ref, codes, otp, _ := readyTwoBagOrder(t, f)
	jid := storeJobOf(ref)
	// shop owners on the customer side, and a guessed ref, see nothing
	for _, c := range []*tc{f.s1, f.s2} {
		c.must("PUT", "/v1/me/mode", map[string]any{"mode": "customer"})
		if code, _ := c.do("GET", "/v1/store/orders/"+ref, nil); code != 404 {
			t.Fatalf("%s read the customer's order: %d", c.name, code)
		}
		if code, _ := c.do("POST", "/v1/store/orders/"+ref+"/cancel", map[string]any{}); code != 404 {
			t.Fatalf("%s cancelled the customer's order: %d", c.name, code)
		}
		c.must("PUT", "/v1/me/mode", map[string]any{"mode": "shop"})
	}
	// the offer (another captain looking) has no address, no customer, no codes
	for _, o := range jobOffers(vik) {
		s := fmt.Sprint(o)
		if strings.Contains(s, "Sunrise") || strings.Contains(s, "Neha") || strings.Contains(s, otp) && len(otp) == 4 && strings.Contains(s, "otp") {
			t.Fatalf("offer leaks: %v", s)
		}
	}
	ravi.must("POST", "/v1/me/captain/jobs/"+jid, map[string]any{"action": "accept"})
	for _, a := range []map[string]any{{"action": "pickup", "shop": f.shop1, "code": codes[f.shop1]}, {"action": "deliver", "otp": otp}} {
		if code, _ := vik.do("POST", "/v1/me/captain/jobs/"+jid, a); code != 409 {
			t.Fatalf("other captain %v: %d", a["action"], code)
		}
	}
	// the assigned captain never gets the OTP or the customer's phone
	got := ravi.must("GET", "/v1/me/captain/jobs", nil)
	s := fmt.Sprint(got)
	if strings.Contains(s, "otp") || strings.Contains(s, "+9198765") {
		t.Fatalf("captain sees OTP/phone: %v", s)
	}
	// a shop's bag JSON never shows the customer, address or other shops
	for _, b := range f.s1.must("GET", "/v1/me/shop/bags", nil)["items"].([]any) {
		s := fmt.Sprint(b)
		if strings.Contains(s, "Sunrise") || strings.Contains(s, "Neha") || strings.Contains(s, f.shop2) || strings.Contains(s, otp+" ") {
			t.Fatalf("bag leaks: %v", s)
		}
	}
}

// Held: hostile carts are refused before any locking (qty, duplicates, too many lines, bad ids, bad payment).
func TestStoreBreakHostileCarts(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 72000)
	bad := []map[string]any{storeCart(f.atta, 0), storeCart(f.atta, -5), storeCart(f.atta, 51), storeCart(f.atta, 1, f.atta, 1),
		storeCart("c_x'; DROP TABLE x;--", 1), storeCart(f.atta, 2147483647)}
	many := []any{}
	for i := 0; i < storeMaxLines+1; i++ {
		many = append(many, fmt.Sprintf("c_%020d", i), 1)
	}
	bad = append(bad, storeCart(many...))
	p := storeCart(f.atta, 1)
	p["payment"] = "card"
	bad = append(bad, p)
	for _, b := range bad {
		if code, out := f.cust.do("POST", "/v1/store/orders", b); code != 400 && code != 409 {
			t.Fatalf("hostile cart %v: %d %v", b["items"], code, out)
		}
	}
	var n int
	testApp.db.QueryRow(`SELECT count(*) FROM store_orders`).Scan(&n)
	if n != 0 {
		t.Fatalf("hostile carts made %d orders", n)
	}
}

// FINDING: lock ordering on product copies. Placing locks copies in id order; cancelling gives stock back with one
// UPDATE … FROM whose row order follows the order lines (cart order), not ids. Opposite orders can deadlock.
func TestStoreBreakPlaceVsCancelLockOrderFinding(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 72100)
	f.s2.must("POST", "/v1/me/shop/products/"+storeCopyID(t, f.s2, "Tata Salt")+"/stock", map[string]any{"inStock": true, "stock": 5000})
	f.s2.must("POST", "/v1/me/shop/products/"+storeCopyID(t, f.s2, "Aashirvaad Atta")+"/stock", map[string]any{"inStock": true, "stock": 5000})
	f.s1.must("PUT", "/v1/me/shop", map[string]any{"name": "Ramesh Kirana", "type": "G", "address": "Shop 1, 27th Main", "lat": 12.9121, "lng": 77.6446, "isOpen": false})
	custs := []*tc{f.cust}
	for i := 0; i < 5; i++ {
		c := client(fmt.Sprintf("k%d", i))
		c.login(fmt.Sprintf("+91987657219%d", i), 12.9211, 77.6446, fmt.Sprintf("K%d", i))
		custs = append(custs, c)
	}
	for round := 0; round < 5; round++ { // 2 orders per round stays inside the 10-order burst
		refs := make([]string, len(custs))
		for i, c := range custs {
			if i%2 == 0 {
				refs[i] = c.must("POST", "/v1/store/orders", storeCart(f.salt, 1, f.atta, 1))["id"].(string)
			}
		}
		codes := make([]int, len(custs))
		var wg sync.WaitGroup
		for i, c := range custs {
			wg.Add(1)
			go func(i int, c *tc) {
				defer wg.Done()
				if i%2 == 0 {
					codes[i], _ = c.do("POST", "/v1/store/orders/"+refs[i]+"/cancel", map[string]any{})
				} else {
					var out map[string]any
					codes[i], out = c.do("POST", "/v1/store/orders", storeCart(f.atta, 1, f.salt, 1))
					if codes[i] == 200 {
						c.must("POST", "/v1/store/orders/"+out["id"].(string)+"/cancel", map[string]any{})
					}
				}
			}(i, c)
		}
		wg.Wait()
		for _, code := range codes {
			if code >= 500 {
				t.Fatalf("round %d: %v", round, codes)
			}
		}
	}
}
