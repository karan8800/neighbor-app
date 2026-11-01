package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Safety-net tests for code paths that had no coverage: realtime updates, withdrawing an offer or a saved
// ride search, the website's page routing, the finance review queue and the "until tonight" clock.

func TestUntilTonight(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	for _, tc := range []struct {
		now  time.Time
		want time.Duration
	}{
		{time.Date(2026, 11, 1, 9, 0, 0, 0, ist), 14 * time.Hour},                 // morning: until 11 pm
		{time.Date(2026, 11, 1, 20, 30, 0, 0, ist), 2*time.Hour + 30*time.Minute}, // evening: still 11 pm
		{time.Date(2026, 11, 1, 22, 0, 0, 0, ist), 2 * time.Hour},                 // late: at least 2 hours
		{time.Date(2026, 11, 1, 23, 45, 0, 0, ist), 2 * time.Hour},                // after 11 pm
		{time.Date(2026, 11, 1, 3, 30, 0, 0, time.UTC), 14 * time.Hour},           // 9 am IST given in UTC
	} {
		if got := untilTonight(tc.now); got != tc.want {
			t.Errorf("untilTonight(%v) = %v, want %v", tc.now, got, tc.want)
		}
	}
}

// waitForListener blocks until the realtime LISTEN connection is up, so no NOTIFY is missed.
func waitForListener(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var n int
		if err := testApp.db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE query ILIKE 'LISTEN %'`).Scan(&n); err == nil && n > 0 {
			return
		}
	}
	t.Fatal("realtime listener did not start")
}

func dialWS(t *testing.T, c *tc, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(c.srv.URL, "http")+"/v1/ws",
		&websocket.DialOptions{HTTPClient: c.c, HTTPHeader: http.Header{"Origin": {origin}}})
}

// nextWS returns the next event of the wanted type, skipping others.
func nextWS(t *testing.T, conn *websocket.Conn, want string) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, b, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %q event: %v", want, err)
		}
		var ev map[string]any
		if json.Unmarshal(b, &ev) == nil && ev["type"] == want {
			return ev
		}
	}
}

func TestRealtimeUpdatesReachTheRightPeople(t *testing.T) {
	srv, client := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go testApp.hub.listen(ctx)
	waitForListener(t)

	owner, helper, stranger := client("owner"), client("helper"), client("stranger")
	owner.login("+919876500801", 12.9121, 77.6446, "Neha")
	helperPub := helper.login("+919876500802", 12.9150, 77.6400, "Ravi")

	// signed-out visitors and foreign websites can't open the live channel
	if _, res, err := dialWS(t, stranger, srv.URL); err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed-out websocket: %v %v", res, err)
	}
	if _, res, err := dialWS(t, helper, "https://evil.example"); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign-origin websocket: %v %v", res, err)
	}

	conn, _, err := dialWS(t, helper, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "details": "", "price": 60, "dur": "1 day"})["id"].(string)
	helper.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 60})
	owner.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": helperPub})
	if ev := nextWS(t, conn, "changed"); ev["post"] == nil {
		t.Fatalf("change event without a post: %v", ev)
	}

	// logging in on another device signs the old live connection out
	other := client("helper-phone")
	other.login("+919876500802", 12.9150, 77.6400, "Ravi")
	nextWS(t, conn, "signed_out")
}

func TestWithdrawOfferAndSavedRideSearch(t *testing.T) {
	_, client := setup(t)
	owner, helper := client("owner"), client("helper")
	owner.login("+919876500811", 12.9121, 77.6446, "Neha")
	helperPub := helper.login("+919876500812", 12.9150, 77.6400, "Ravi")

	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Ladder", "details": "", "price": 50, "dur": "1 day"})["id"].(string)
	helper.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 50})
	helper.must("DELETE", "/v1/posts/"+pid+"/offer", nil)
	if offers, _ := findPost(owner.must("GET", "/v1/feed", nil), pid)["offers"].(map[string]any); len(offers) != 0 {
		t.Fatalf("withdrawn offer still shown: %v", offers)
	}

	// once chosen, the helper can't walk away by deleting the offer
	helper.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 50})
	owner.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": helperPub})
	if code, out := helper.do("DELETE", "/v1/posts/"+pid+"/offer", nil); code != 409 || errCode(out) != "state" {
		t.Fatalf("chosen helper withdrew: %d %v", code, out)
	}

	// a saved ride search is closed by its owner only
	helperID := userID(t, helperPub)
	if _, err := testApp.db.Exec(`INSERT INTO ride_wants (public_id, user_id, from_lat, from_lng, to_lat, to_lng, at)
		VALUES ('w_test1', $1, 12.91, 77.64, 12.97, 77.59, now() + interval '1 hour')`, helperID); err != nil {
		t.Fatal(err)
	}
	owner.must("DELETE", "/v1/rides/want", nil)
	var status string
	if err := testApp.db.QueryRow(`SELECT status FROM ride_wants WHERE public_id = 'w_test1'`).Scan(&status); err != nil || status != "open" {
		t.Fatalf("someone else closed the saved search: %q %v", status, err)
	}
	helper.must("DELETE", "/v1/rides/want", nil)
	if err := testApp.db.QueryRow(`SELECT status FROM ride_wants WHERE public_id = 'w_test1'`).Scan(&status); err != nil || status != "closed" {
		t.Fatalf("saved search not closed: %q %v", status, err)
	}
}

func TestWebsitePagesAndAppRouting(t *testing.T) {
	srv, _ := setup(t)
	dir := testApp.cfg.WebDir
	for name, body := range map[string]string{"index.html": "APP", "privacy.html": "PRIVACY", "terms.html": "TERMS", "sw.js": "SW"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	get := func(method, path string) (int, string, http.Header) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b), res.Header
	}
	for path, want := range map[string]string{"/": "APP", "/privacy": "PRIVACY", "/terms": "TERMS", "/sw.js": "SW", "/some/deep/link": "APP"} {
		if code, body, _ := get("GET", path); code != 200 || body != want {
			t.Errorf("GET %s = %d %q, want %q", path, code, body, want)
		}
	}
	if _, _, h := get("GET", "/"); h.Get("Cache-Control") != "no-cache" || h.Get("Content-Security-Policy") == "" {
		t.Errorf("home page headers: %v", h)
	}
	if _, _, h := get("GET", "/privacy"); !strings.Contains(h.Get("Cache-Control"), "max-age") {
		t.Errorf("policy page should be cacheable: %v", h)
	}
	if code, body, _ := get("GET", "/../../etc/passwd"); code != 200 || body != "APP" {
		t.Errorf("path escape: %d %q", code, body)
	}
	if code, _, _ := get("DELETE", "/"); code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE / = %d", code)
	}
}

func TestFinancePaymentReviewQueue(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	owner, fin, customer := client("owner"), client("finance"), client("customer")
	owner.login("+919999900001", 12.91, 77.64, "Owner")
	finID := fin.login("+919876500821", 12.91, 77.64, "Finance")
	customerID := customer.login("+919876500822", 12.91, 77.64, "Customer")
	if _, err := testApp.db.Exec(`UPDATE users SET role='admin', admin_scope='finance' WHERE public_id=$1`, finID); err != nil {
		t.Fatal(err)
	}
	cid := userID(t, customerID)
	if _, err := testApp.db.Exec(`INSERT INTO rzp_payment_reviews (payment_id, order_id, post_id, post_public_id, payer_id, payee_id, amount, reason)
		VALUES ('pay_Review1', 'order_Review1', 1, 'p_gone', $1, $1, 250, 'deal_changed'),
		       ('pay_Review2', 'order_Review2', 1, 'p_gone', $1, $1, 90, 'payment_confirmed')`, cid); err != nil {
		t.Fatal(err)
	}
	if _, err := testApp.db.Exec(`UPDATE rzp_payment_reviews SET resolved_at = now() WHERE payment_id = 'pay_Review2'`); err != nil {
		t.Fatal(err)
	}

	if code, _ := customer.do("GET", "/v1/admin/payment-reviews", nil); code != 403 {
		t.Fatalf("customer read the review queue: %d", code)
	}
	if code, _ := fin.do("GET", "/v1/admin/payment-reviews", nil); code != 423 {
		t.Fatalf("locked panel should refuse with 423, got %d", code)
	}
	fin.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	out := fin.must("GET", "/v1/admin/payment-reviews", nil)
	items := out["items"].([]any)
	if out["total"] != float64(1) || len(items) != 1 {
		t.Fatalf("only the unresolved review should be listed: %v", out)
	}
	if it := items[0].(map[string]any); it["paymentId"] != "pay_Review1" || it["amount"] != float64(250) || it["payer"] != customerID {
		t.Fatalf("review row: %v", it)
	}
	if audit := owner.must("GET", "/v1/admin/audit?q=admin.reconciliation.view", nil); audit["total"].(float64) < 1 {
		t.Fatal("reading the review queue was not audited")
	}
}
