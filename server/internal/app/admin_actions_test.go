package app

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"testing"
)

func adminForActionTest(client func(string) *tc) *tc {
	admin := client("operations")
	admin.login("+919999900001", 28.4231, 77.3381, "Operator")
	return admin
}

func newAdminActionClient(t *testing.T, existing *tc) *tc {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	admin := &tc{t: t, srv: existing.srv, c: &http.Client{Jar: jar}, name: "operations"}
	admin.login("+919999900001", 28.4231, 77.3381, "Operator")
	return admin
}

// These cases were first run with the legacy body (without reason) to prove the
// old close/delete/cancel failures, then moved to the new audited request shape.
func TestAdminActionsLifecycleRegressions(t *testing.T) {
	for _, action := range []string{"close", "delete"} {
		t.Run(action, func(t *testing.T) {
			_, client := setup(t)
			buyer, helper := client("buyer"), client("helper")
			buyer.login("+919876555231", 28.4231, 77.3381, "Asha")
			hid := helper.login("+919876555232", 28.4231, 77.3381, "Ravi")
			admin := adminForActionTest(client)
			pid := buyer.must("POST", "/v1/posts", map[string]any{"kind": "bike", "price": 60, "toName": "Metro", "toLat": 28.43, "toLng": 77.34, "when": "Now"})["id"].(string)
			helper.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 60})
			buyer.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": hid})
			helper.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "cash"})
			code, out := admin.do("POST", "/v1/admin/posts/"+pid, map[string]any{"action": action, "reason": "Review customer request"})
			if code != 409 {
				t.Fatalf("legacy %s mutated paid booking: %d %v", action, code, out)
			}
		})
	}
	t.Run("food_cancel", func(t *testing.T) {
		_, buyer, _, dish := homeFoodRetryFixture(t, 3)
		admin := newAdminActionClient(t, buyer)
		order := buyer.must("POST", "/v1/posts/"+dish+"/order", foodRetryRequest("legacy-admin-cancel-test"))["id"].(string)
		admin.must("POST", "/v1/admin/posts/"+order, map[string]any{"action": "cancel", "reason": "Customer asked to cancel"})
		var left int
		var status string
		if err := testApp.db.QueryRow(`SELECT (d.extra->'items'->0->>'left')::int,o.status FROM posts o JOIN posts d ON d.id=o.from_dish WHERE o.public_id=$1`, order).Scan(&left, &status); err != nil || left != 3 || status != "closed" {
			t.Fatalf("legacy cancellation lost stock/lifecycle: left=%d status=%s err=%v", left, status, err)
		}
	})
}

func TestAdminActionsRequireReasonAndPreserveHistory(t *testing.T) {
	_, client := setup(t)
	owner := client("customer")
	owner.login("+919876555201", 28.4231, 77.3381, "Customer")
	admin := adminForActionTest(client)
	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "price": 50, "dur": "3 hours"})["id"].(string)
	path := "/v1/admin/posts/" + pid
	for _, reason := range []string{"", "ab", strings.Repeat("a", 301)} {
		if code, out := admin.do("POST", path, map[string]any{"action": "hide", "reason": reason}); code != 400 {
			t.Fatalf("invalid reason accepted: %d %v", code, out)
		}
	}
	if code, out := admin.do("POST", path, map[string]any{"action": "delete", "reason": "Remove a duplicate"}); code != 409 || errCode(out) != "archive_required" {
		t.Fatalf("permanent deletion must be unavailable: %d %v", code, out)
	}
	if code, out := admin.do("POST", path, map[string]any{"action": "archive", "reason": "Remove a duplicate"}); code != 409 {
		t.Fatalf("active request was archived: %d %v", code, out)
	}
	admin.must("POST", path, map[string]any{"action": "edit", "title": "Bike helmet", "details": "Corrected description", "reason": "Customer requested correction"})
	var detail []byte
	if err := testApp.db.QueryRow(`SELECT detail FROM audit_log WHERE action='admin.post.edit' AND target=$1 ORDER BY id DESC LIMIT 1`, pid).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	var audit map[string]any
	if err := json.Unmarshal(detail, &audit); err != nil {
		t.Fatal(err)
	}
	if audit["reason"] != "Customer requested correction" || audit["before"] == nil || audit["after"] == nil {
		t.Fatalf("audit must record reason and before/after values: %s", detail)
	}
	admin.must("POST", path, map[string]any{"action": "close", "reason": "Customer no longer needs it"})
	admin.must("POST", path, map[string]any{"action": "archive", "reason": "Resolved customer request"})
	var status, title string
	var hidden bool
	if err := testApp.db.QueryRow(`SELECT status,title,hidden FROM posts WHERE public_id=$1`, pid).Scan(&status, &title, &hidden); err != nil || status != "closed" || title != "Bike helmet" || !hidden {
		t.Fatalf("archive lost historical row: %s %s %v %v", status, title, hidden, err)
	}
}

func TestAdminActionsPaidRideKeepsSeatAndPayment(t *testing.T) {
	_, client := setup(t)
	home := geoPt{28.4231, 77.3381}
	dest := roundGeo(offset(home, 5, 0))
	passenger, driver, other := client("passenger"), client("driver"), client("other")
	passenger.login("+919876555211", home.Lat, home.Lng, "Asha")
	driver.login("+919876555212", home.Lat, home.Lng, "Bala")
	other.login("+919876555213", home.Lat, home.Lng, "Meena")
	admin := adminForActionTest(client)
	trip := driver.must("POST", "/v1/trips", map[string]any{"to": pt(dest, "Metro"), "inMin": 10, "detourKm": 3})["id"].(string)
	book := passenger.must("POST", "/v1/rides/book", map[string]any{"to": pt(dest, "Metro"), "inMin": 0, "flex": 30, "trips": []string{trip}})
	leg := book["legs"].([]any)[0].(string)
	driver.must("POST", "/v1/posts/"+leg+"/respond", map[string]any{"accept": true})
	passenger.must("POST", "/v1/posts/"+leg+"/pay", map[string]any{"role": "payer", "method": "cash"})
	driver.must("POST", "/v1/posts/"+leg+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "cash"})
	for _, action := range []string{"close", "cancel", "delete", "archive", "edit"} {
		if code, out := admin.do("POST", "/v1/admin/posts/"+leg, map[string]any{"action": action, "reason": "Review customer request", "details": "Changed after payment"}); code != 409 {
			t.Fatalf("%s modified a paid active ride: %d %v", action, code, out)
		}
	}
	var status, state string
	if err := testApp.db.QueryRow(`SELECT p.status,py.state FROM posts p JOIN payments py ON py.post_id=p.id WHERE p.public_id=$1`, leg).Scan(&status, &state); err != nil || status != "accepted" || state != "confirmed" {
		t.Fatalf("paid ride history changed: %s %s %v", status, state, err)
	}
	if code, out := other.do("POST", "/v1/rides/book", map[string]any{"to": pt(dest, "Metro"), "inMin": 0, "flex": 30, "trips": []string{trip}}); code != 409 {
		t.Fatalf("admin action freed paid seat: %d %v", code, out)
	}
	admin.must("POST", "/v1/admin/posts/"+leg, map[string]any{"action": "hide", "reason": "Moderation review only"})
	admin.must("POST", "/v1/admin/posts/"+leg, map[string]any{"action": "unhide", "reason": "Moderation review complete"})
}

func TestAdminActionsFoodCancelRestoresStockOnce(t *testing.T) {
	_, buyer, _, dish := homeFoodRetryFixture(t, 3)
	// A separate cookie jar keeps the customer session active for the retry race.
	admin := newAdminActionClient(t, buyer)
	order := buyer.must("POST", "/v1/posts/"+dish+"/order", foodRetryRequest("admin-cancel-order-one"))["id"].(string)
	admin.must("POST", "/v1/admin/posts/"+order, map[string]any{"action": "cancel", "reason": "Customer asked to cancel"})
	assertCancelledFood := func(id string) {
		t.Helper()
		var remaining int
		var status string
		var helperPreserved bool
		if err := testApp.db.QueryRow(`SELECT (d.extra->'items'->0->>'left')::int,o.status,o.helper_id IS NOT NULL FROM posts o JOIN posts d ON d.id=o.from_dish WHERE o.public_id=$1`, id).Scan(&remaining, &status, &helperPreserved); err != nil || remaining != 3 || status != "closed" || !helperPreserved {
			t.Fatalf("cancellation stock/history: %d %s %v %v", remaining, status, helperPreserved, err)
		}
	}
	assertCancelledFood(order)
	order = buyer.must("POST", "/v1/posts/"+dish+"/order", foodRetryRequest("admin-cancel-order-two"))["id"].(string)
	var wg sync.WaitGroup
	codes := make([]int, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		codes[0], _ = admin.do("POST", "/v1/admin/posts/"+order, map[string]any{"action": "cancel", "reason": "Customer asked to cancel"})
	}()
	go func() { defer wg.Done(); codes[1], _ = buyer.do("POST", "/v1/posts/"+order+"/cancel-order", nil) }()
	wg.Wait()
	if !((codes[0] == 200 && codes[1] == 409) || (codes[0] == 409 && codes[1] == 200)) {
		t.Fatalf("exactly one cancellation should win: %v", codes)
	}
	if code, _ := admin.do("POST", "/v1/admin/posts/"+order, map[string]any{"action": "cancel", "reason": "Retry after network error"}); code != 409 {
		t.Fatalf("closed order cancelled again: %d", code)
	}
	assertCancelledFood(order)
}

func TestAdminActionsAuditFailureRollsBack(t *testing.T) {
	_, client := setup(t)
	owner := client("customer")
	owner.login("+919876555221", 28.4231, 77.3381, "Customer")
	admin := adminForActionTest(client)
	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "price": 50, "dur": "3 hours"})["id"].(string)
	if _, err := testApp.db.Exec(`CREATE FUNCTION reject_admin_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='admin.post.hide' THEN RAISE EXCEPTION 'test audit unavailable'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_admin_audit BEFORE INSERT ON audit_log FOR EACH ROW EXECUTE FUNCTION reject_admin_audit()`); err != nil {
		t.Fatal(err)
	}
	code, out := admin.do("POST", "/v1/admin/posts/"+pid, map[string]any{"action": "hide", "reason": "Customer requested moderation"})
	if code != http.StatusInternalServerError {
		t.Fatalf("failed audit did not block mutation: %d %v", code, out)
	}
	var hidden bool
	if err := testApp.db.QueryRow(`SELECT hidden FROM posts WHERE public_id=$1`, pid).Scan(&hidden); err != nil || hidden {
		t.Fatalf("mutation survived missing audit: %v %v", hidden, err)
	}
}

func TestAdminActionsPaymentEvidenceAndResolvedHistory(t *testing.T) {
	seller, buyer, _, dish := homeFoodRetryFixture(t, 3)
	admin := newAdminActionClient(t, buyer)
	order := buyer.must("POST", "/v1/posts/"+dish+"/order", foodRetryRequest("admin-payment-evidence"))["id"].(string)
	buyer.must("POST", "/v1/posts/"+order+"/pay", map[string]any{"role": "payer", "method": "upi", "ref": "123456789012"})
	for _, action := range []string{"close", "cancel", "edit"} {
		if code, out := admin.do("POST", "/v1/admin/posts/"+order, map[string]any{"action": action, "reason": "Customer support request", "title": "Changed meal"}); code != 409 || errCode(out) != "paid" {
			t.Fatalf("unconfirmed payment claim bypassed by %s: %d %v", action, code, out)
		}
	}
	seller.must("POST", "/v1/posts/"+order+"/pay", map[string]any{"role": "payee", "state": "notreceived"})
	if _, err := testApp.db.Exec(`INSERT INTO rzp_payment_reviews (payment_id,order_id,post_id,post_public_id,payer_id,payee_id,amount,reason) SELECT 'pay_adminReview','order_adminReview',id,public_id,user_id,helper_id,price,'legacy_checkout' FROM posts WHERE public_id=$1`, order); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"close", "cancel", "edit"} {
		if code, out := admin.do("POST", "/v1/admin/posts/"+order, map[string]any{"action": action, "reason": "Customer support request", "title": "Changed meal"}); code != 409 || errCode(out) != "payment_review" {
			t.Fatalf("unresolved online payment bypassed by %s: %d %v", action, code, out)
		}
	}
	if _, err := testApp.db.Exec(`UPDATE rzp_payment_reviews SET resolved_at=now(),resolution_note='Test reconciliation completed' WHERE post_public_id=$1`, order); err != nil {
		t.Fatal(err)
	}
	admin.must("POST", "/v1/admin/posts/"+order, map[string]any{"action": "cancel", "reason": "Unpaid cancellation after reconciliation"})
	admin.must("POST", "/v1/admin/posts/"+order, map[string]any{"action": "archive", "reason": "Customer issue resolved"})
	var status, payState, ref string
	var reviews, stock int
	if err := testApp.db.QueryRow(`SELECT p.status,py.state,py.ref,(SELECT count(*) FROM rzp_payment_reviews r WHERE r.post_id=p.id),(d.extra->'items'->0->>'left')::int FROM posts p JOIN payments py ON py.post_id=p.id JOIN posts d ON d.id=p.from_dish WHERE p.public_id=$1`, order).Scan(&status, &payState, &ref, &reviews, &stock); err != nil || status != "closed" || payState != "notreceived" || ref != "123456789012" || reviews != 1 || stock != 3 {
		t.Fatalf("resolved payment evidence lost: %s %s %s reviews=%d stock=%d err=%v", status, payState, ref, reviews, stock, err)
	}
}

func TestAdminActionsFoodAuditFailureRollsBackStock(t *testing.T) {
	_, buyer, _, dish := homeFoodRetryFixture(t, 3)
	admin := newAdminActionClient(t, buyer)
	order := buyer.must("POST", "/v1/posts/"+dish+"/order", foodRetryRequest("admin-food-audit-rollback"))["id"].(string)
	if _, err := testApp.db.Exec(`CREATE FUNCTION reject_order_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='admin.post.cancel' THEN RAISE EXCEPTION 'test audit unavailable'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_order_audit BEFORE INSERT ON audit_log FOR EACH ROW EXECUTE FUNCTION reject_order_audit()`); err != nil {
		t.Fatal(err)
	}
	code, out := admin.do("POST", "/v1/admin/posts/"+order, map[string]any{"action": "cancel", "reason": "Customer asked to cancel"})
	if code != http.StatusInternalServerError {
		t.Fatalf("failed audit did not block food cancellation: %d %v", code, out)
	}
	var status string
	var stock int
	if err := testApp.db.QueryRow(`SELECT o.status,(d.extra->'items'->0->>'left')::int FROM posts o JOIN posts d ON d.id=o.from_dish WHERE o.public_id=$1`, order).Scan(&status, &stock); err != nil || status != "accepted" || stock != 2 {
		t.Fatalf("failed audit changed order/stock: %s %d %v", status, stock, err)
	}
}

func TestAdminActionsCancellationRacesPayment(t *testing.T) {
	seller, buyer, _, dish := homeFoodRetryFixture(t, 3)
	admin := newAdminActionClient(t, buyer)
	order := buyer.must("POST", "/v1/posts/"+dish+"/order", foodRetryRequest("admin-cancel-payment-race"))["id"].(string)
	var wg sync.WaitGroup
	codes := make([]int, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		codes[0], _ = admin.do("POST", "/v1/admin/posts/"+order, map[string]any{"action": "cancel", "reason": "Customer asked to cancel"})
	}()
	go func() {
		defer wg.Done()
		codes[1], _ = seller.do("POST", "/v1/posts/"+order+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "cash"})
	}()
	wg.Wait()
	if !((codes[0] == 200 && codes[1] == 409) || (codes[0] == 409 && codes[1] == 200)) {
		t.Fatalf("cancellation and payment both changed the order: %v", codes)
	}
	var status string
	var stock, paid int
	if err := testApp.db.QueryRow(`SELECT o.status,(d.extra->'items'->0->>'left')::int,(SELECT count(*) FROM payments p WHERE p.post_id=o.id AND state='confirmed') FROM posts o JOIN posts d ON d.id=o.from_dish WHERE o.public_id=$1`, order).Scan(&status, &stock, &paid); err != nil {
		t.Fatal(err)
	}
	if codes[0] == 200 && (status != "closed" || stock != 3 || paid != 0) {
		t.Fatalf("cancelled order has payment/inventory corruption: %s %d %d", status, stock, paid)
	}
	if codes[1] == 200 && (status != "done" || stock != 2 || paid != 1) {
		t.Fatalf("paid order was cancelled or restocked: %s %d %d", status, stock, paid)
	}
}
