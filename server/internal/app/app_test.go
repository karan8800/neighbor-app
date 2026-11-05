package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neighbor-app/server/internal/config"
	"github.com/neighbor-app/server/internal/db"
)

// Integration tests against a real PostgreSQL + PostGIS database.
// Run with: TEST_DATABASE_URL=postgres://.../neighbor_test go test ./...

type tc struct {
	t    *testing.T
	srv  *httptest.Server
	c    *http.Client
	name string
}

var testApp *App // the app behind the last setup(), for tests that call internals

func setup(t *testing.T) (*httptest.Server, func(name string) *tc) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := db.Open(ctx, url, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{DatabaseURL: url, DevMode: true, OTPPepper: "test-pepper-0123456789", SMSProvider: "console",
		WebDir: t.TempDir(), UploadDir: t.TempDir(), AdminPhones: []string{"+919999900001"}, DevShowAdminOTP: true, GeoURL: testGeoURL, OrderDeliveryFee: 20}
	a := New(conn, cfg)
	testApp = a
	a.otpIPBurst, a.verifyIPBurst = 1000, 1000
	srv := httptest.NewServer(a.Routes())
	t.Cleanup(func() { srv.Close(); conn.Close() })
	return srv, func(name string) *tc {
		jar, _ := cookiejar.New(nil)
		return &tc{t: t, srv: srv, c: &http.Client{Jar: jar}, name: name}
	}
}

func (c *tc) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Requested-With", "neighbor")
	req.Header.Set("Origin", c.srv.URL)
	res, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (c *tc) must(method, path string, body any) map[string]any {
	c.t.Helper()
	code, out := c.do(method, path, body)
	if code != 200 {
		c.t.Fatalf("%s %s %s -> %d %v", c.name, method, path, code, out)
	}
	return out
}

func (c *tc) login(phone string, lat, lng float64, nick string) string {
	c.t.Helper()
	out := c.must("POST", "/v1/auth/otp", map[string]string{"phone": phone})
	code := out["devCode"].(string)
	c.pin(c.must("POST", "/v1/auth/verify", map[string]string{"phone": phone, "code": code}))
	me := c.must("PATCH", "/v1/me", map[string]any{"nick": nick, "area": "HSR Layout", "lat": lat, "lng": lng, "upi": strings.ToLower(nick) + "@okaxis"})
	return me["id"].(string)
}

const testPin = "4826"

// pin finishes a login (step 2): creates the PIN for a new account, or enters it.
func (c *tc) pin(step map[string]any) map[string]any {
	c.t.Helper()
	if s := step["step"]; s != "pin" && s != "set_pin" {
		c.t.Fatalf("%s: expected the PIN step, got %v", c.name, step)
	}
	return c.must("POST", "/v1/auth/pin", map[string]any{"ticket": step["ticket"], "pin": testPin})
}

// memMail keeps the emailed codes for tests.
type memMail struct{ last map[string]string }

func (m *memMail) SendCode(_ context.Context, to, code string) error { m.last[to] = code; return nil }

func errCode(out map[string]any) string {
	if e, ok := out["error"].(map[string]any); ok {
		return fmt.Sprint(e["code"])
	}
	return ""
}

func findPost(feed map[string]any, id string) map[string]any {
	for _, p := range feed["posts"].([]any) {
		if pm := p.(map[string]any); pm["id"] == id {
			return pm
		}
	}
	return nil
}

func TestFoodDealEndToEnd(t *testing.T) {
	_, client := setup(t)
	asha, cook, other, far := client("asha"), client("cook"), client("other"), client("far")
	ashaID := asha.login("+919876500001", 12.9121, 77.6446, "Asha")
	cookID := cook.login("+919876500002", 12.9150, 77.6400, "Ravi")
	other.login("+919876500003", 12.9130, 77.6450, "Meena")
	far.login("+919876500004", 13.1986, 77.7066, "Faraway")

	out := asha.must("POST", "/v1/posts", map[string]any{"kind": "food", "title": "Dal rice", "details": "less spicy", "price": 150, "plates": 2,
		"until": "Tonight", "drop": map[string]any{"landmark": "Block B, flat 302", "lat": 12.91225, "lng": 77.64470}})
	pid := out["id"].(string)

	// nearby cook sees it but not the private landmark; far user doesn't see it at all
	fp := findPost(cook.must("GET", "/v1/feed", nil), pid)
	if fp == nil || fp["drop"] != nil || fp["myDrop"] != nil {
		t.Fatalf("cook view wrong: %v", fp)
	}
	if findPost(far.must("GET", "/v1/feed", nil), pid) != nil {
		t.Fatal("post leaked outside 3 km")
	}
	if p := findPost(asha.must("GET", "/v1/feed", nil), pid); p["myDrop"] == nil {
		t.Fatal("owner should see her private drop")
	}

	// offers: cook offers 130, other offers 140; neither sees the other's offer
	cook.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 130, "eta": 45, "note": "fresh"})
	other.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 140, "eta": 30})
	if offers := findPost(cook.must("GET", "/v1/feed", nil), pid)["offers"].(map[string]any); len(offers) != 1 {
		t.Fatalf("cook should only see own offer, got %v", offers)
	}
	if offers := findPost(asha.must("GET", "/v1/feed", nil), pid)["offers"].(map[string]any); len(offers) != 2 {
		t.Fatalf("owner should see both offers, got %v", offers)
	}

	// attacks: someone else can't choose, can't offer on own post, can't confirm payment, can't track
	if code, _ := other.do("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": cookID}); code != 403 {
		t.Fatalf("non-owner choose should be 403, got %d", code)
	}
	if code, _ := asha.do("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 1, "eta": 30}); code != 400 {
		t.Fatalf("self offer should fail, got %d", code)
	}

	// choose cook: price becomes the offer price; drop now visible to cook only
	asha.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": cookID})
	cp := findPost(cook.must("GET", "/v1/feed", nil), pid)
	if cp["price"].(float64) != 130 || cp["drop"] == nil {
		t.Fatalf("after choose: %v", cp)
	}
	if op := findPost(other.must("GET", "/v1/feed", nil), pid); op != nil && op["drop"] != nil {
		t.Fatal("drop leaked to another cook")
	}
	if code, _ := other.do("POST", "/v1/posts/"+pid+"/track", map[string]any{"stage": "cooking"}); code != 403 {
		t.Fatalf("non-cook track should be 403, got %d", code)
	}
	cook.must("POST", "/v1/posts/"+pid+"/track", map[string]any{"stage": "cooking", "note": "on stove", "eta": 20})
	if code, out := cook.do("POST", "/v1/posts/"+pid+"/track", map[string]any{"stage": "shopping"}); code != 409 {
		t.Fatalf("stage back should be 409, got %d %v", code, out)
	}

	// chat both ways; a third person can't read the thread
	asha.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"with": cookID, "body": "Hi Ravi!"})
	cook.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"body": "Hi Asha, 20 min"})
	msgs := asha.must("GET", "/v1/posts/"+pid+"/messages?with="+cookID, nil)["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %v", msgs)
	}
	if theirs := other.must("GET", "/v1/posts/"+pid+"/messages", nil)["messages"].([]any); len(theirs) != 0 {
		t.Fatal("third person read someone else's chat")
	}

	// payments: commission off until admin sets UPI
	asha.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payer", "method": "upi", "ref": "123456789012"})
	if code, _ := asha.do("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed"}); code != 403 {
		t.Fatal("payer must not confirm her own payment")
	}
	admin := client("admin")
	admin.login("+919999900001", 12.92, 77.64, "Whatever")
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	admin.must("PUT", "/v1/admin/config", map[string]any{"reason": "Test commission setup", "adminName": "Karan", "notice": "", "fee": 5, "adminUpi": "karan@okaxis"})
	cook.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed"})
	feed := cook.must("GET", "/v1/feed", nil)
	pay := findPost(feed, pid)["pay"].(map[string]any)
	if pay["state"] != "confirmed" || pay["fee"].(float64) != 7 { // 5% of 130 = 6.5 -> 7
		t.Fatalf("payment wrong: %v", pay)
	}
	if st := findPost(feed, pid)["status"]; st != "done" {
		t.Fatalf("confirming the payment should complete the order, status=%v", st)
	}
	if e := feed["earnings"].(map[string]any); e["online"].(float64) != 130 || e["fees"].(float64) != 7 {
		t.Fatalf("earnings wrong: %v", e)
	}
	if code, _ := cook.do("POST", "/v1/me/dues", map[string]any{"amount": 500}); code != 400 {
		t.Fatal("claiming more dues than owed should fail")
	}
	cook.must("POST", "/v1/me/dues", map[string]any{"amount": 7})
	// the dues payment covers this order: it no longer asks for its fee, and paying it again is refused
	if pay := findPost(cook.must("GET", "/v1/feed", nil), pid)["pay"].(map[string]any); pay["feePaid"] != true {
		t.Fatalf("dues payment didn't mark the order's fee paid: %v", pay)
	}
	if code, out := cook.do("POST", "/v1/posts/"+pid+"/fee", map[string]any{"ref": "123456"}); code != 409 || errCode(out) != "feepaid" {
		t.Fatalf("fee paid twice: %d %v", code, out)
	}
	if code, _ := cook.do("POST", "/v1/me/dues", map[string]any{"amount": 7}); code != 400 {
		t.Fatal("the same dues were claimed twice")
	}
	if e := cook.must("GET", "/v1/feed", nil)["earnings"].(map[string]any); e["claimed"].(float64) != 7 {
		t.Fatalf("claimed dues wrong: %v", e)
	}
	// older data: dues were claimed before orders got marked; paying the fee must not charge it again
	if _, err := testApp.db.Exec(`UPDATE payments SET fee_paid_at = NULL, fee_ref = '' WHERE post_id = (SELECT id FROM posts WHERE public_id = $1)`, pid); err != nil {
		t.Fatal(err)
	}
	if code, out := cook.do("POST", "/v1/posts/"+pid+"/fee", map[string]any{"ref": "123456"}); code != 409 || errCode(out) != "feepaid" {
		t.Fatalf("already-claimed fee charged again: %d %v", code, out)
	}
	if pay := findPost(cook.must("GET", "/v1/feed", nil), pid)["pay"].(map[string]any); pay["feePaid"] != true {
		t.Fatalf("covered fee should now show as paid: %v", pay)
	}
	if e := cook.must("GET", "/v1/feed", nil)["earnings"].(map[string]any); e["claimed"].(float64) != 7 {
		t.Fatalf("claimed dues changed: %v", e)
	}
	// quick repeated taps: only one claim of the same dues goes through
	if _, err := testApp.db.Exec(`UPDATE users SET dues_claimed = 0 WHERE public_id = $1`, cookID); err != nil {
		t.Fatal(err)
	}
	if _, err := testApp.db.Exec(`UPDATE payments SET fee_paid_at = NULL, fee_ref = '' WHERE post_id = (SELECT id FROM posts WHERE public_id = $1)`, pid); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var wins atomic.Int32
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code, _ := cook.do("POST", "/v1/me/dues", map[string]any{"amount": 7}); code == 200 {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if e := cook.must("GET", "/v1/feed", nil)["earnings"].(map[string]any); wins.Load() != 1 || e["claimed"].(float64) != 7 {
		t.Fatalf("parallel dues claims: %d succeeded, earnings %v", wins.Load(), e)
	}

	// already completed by the payment; rating only by owner
	if code, _ := asha.do("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "done"}); code != 409 {
		t.Fatal("order should already be done")
	}
	if code, _ := cook.do("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "rate", "stars": 5}); code != 403 {
		t.Fatal("cook must not rate himself")
	}
	asha.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "rate", "stars": 5})
	if people := asha.must("GET", "/v1/feed", nil)["people"].(map[string]any); people[cookID] == nil {
		t.Fatal("cook missing from people")
	}
	_ = ashaID
}

func TestAdminAndAuthGuards(t *testing.T) {
	_, client := setup(t)
	u, admin := client("u"), client("admin")
	uid := u.login("+919876500011", 12.9121, 77.6446, "Sam")
	admin.login("+919999900001", 12.92, 77.64, "Boss")

	// reserved names and bad UPI
	if code, out := u.do("PATCH", "/v1/me", map[string]any{"nick": "Karan", "area": "x", "lat": 12.9, "lng": 77.6}); code != 400 {
		t.Fatalf("reserved admin name allowed: %v", out)
	}
	if code, _ := u.do("PATCH", "/v1/me", map[string]any{"nick": "Sam", "area": "x", "lat": 12.9, "lng": 77.6, "upi": "javascript:alert(1)"}); code != 400 {
		t.Fatal("bad UPI allowed")
	}
	// non-admin can't reach admin endpoints
	if code, _ := u.do("GET", "/v1/admin/overview", nil); code != 403 {
		t.Fatalf("non-admin overview: %d", code)
	}
	// CSRF: missing header is blocked
	req, _ := http.NewRequest("POST", u.srv.URL+"/v1/posts", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	res, _ := u.c.Do(req)
	if res.StatusCode != 403 {
		t.Fatalf("csrf not enforced: %d", res.StatusCode)
	}
	res.Body.Close()

	// admin PIN: set, lock, overview blocked, unlock, works
	pin := admin.must("PUT", "/v1/admin/pin", map[string]any{"pin": "4826"})
	if pin["recoveryCode"] == nil {
		t.Fatal("no recovery code")
	}
	admin.must("POST", "/v1/admin/pin/lock", map[string]any{})
	if code, _ := admin.do("GET", "/v1/admin/overview", nil); code != http.StatusLocked {
		t.Fatalf("locked admin should get 423, got %d", code)
	}
	if code, _ := admin.do("POST", "/v1/admin/pin/unlock", map[string]any{"pin": "1111"}); code != 400 {
		t.Fatal("wrong PIN accepted")
	}
	admin.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": "4826"})
	ov := admin.must("GET", "/v1/admin/overview", nil)
	if ov["stats"] == nil {
		t.Fatal("no stats")
	}

	// pause stops posting
	admin.must("POST", "/v1/admin/users/"+uid, map[string]any{"reason": "Test account moderation", "action": "pause"})
	if code, out := u.do("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "price": 50, "dur": "3 hours"}); code != 403 || errCode(out) != "paused" {
		t.Fatalf("paused user posted: %d %v", code, out)
	}
	admin.must("POST", "/v1/admin/users/"+uid, map[string]any{"reason": "Test account moderation", "action": "unpause"})
	out := u.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "price": 50, "dur": "3 hours"})
	// admin hides it: owner's feed no longer shows it
	admin.must("POST", "/v1/admin/posts/"+out["id"].(string), map[string]any{"reason": "Test account moderation", "action": "hide"})
	if findPost(u.must("GET", "/v1/feed", nil), out["id"].(string)) != nil {
		t.Fatal("hidden post still visible")
	}
}

func TestOTPLimitsAndConcurrentOffers(t *testing.T) {
	_, client := setup(t)
	c := client("c")
	c.must("POST", "/v1/auth/otp", map[string]string{"phone": "9876500021"})
	if code, out := c.do("POST", "/v1/auth/otp", map[string]string{"phone": "9876500021"}); code != 429 || errCode(out) != "otp_wait" {
		t.Fatalf("resend gap not enforced: %d %v", code, out)
	}
	for i := 0; i < 5; i++ {
		c.do("POST", "/v1/auth/verify", map[string]string{"phone": "9876500021", "code": "000000"})
	}
	if code, out := c.do("POST", "/v1/auth/verify", map[string]string{"phone": "9876500021", "code": "000000"}); code != 429 || errCode(out) != "otp_locked" {
		t.Fatalf("attempt limit not enforced: %d %v", code, out)
	}
	if code, _ := c.do("POST", "/v1/auth/otp", map[string]string{"phone": "12345"}); code != 400 {
		t.Fatal("bad phone accepted")
	}

	// many neighbors offer on the same ride at once; owner then picks one
	owner := client("owner")
	owner.login("+919876500030", 12.9121, 77.6446, "Owner")
	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "bike", "price": 60, "toName": "MG Road", "toLat": 12.9756, "toLng": 77.6066, "when": "Now"})["id"].(string)
	var wg sync.WaitGroup
	ids := make([]string, 10)
	for i := 0; i < 10; i++ {
		h := client(fmt.Sprint("h", i))
		ids[i] = h.login(fmt.Sprintf("+91987650%04d", 100+i), 12.913, 77.645, fmt.Sprint("Helper", i))
		wg.Add(1)
		go func() { defer wg.Done(); h.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{}) }()
	}
	wg.Wait()
	p := findPost(owner.must("GET", "/v1/feed", nil), pid)
	if len(p["offers"].(map[string]any)) != 10 {
		t.Fatalf("expected 10 offers, got %d", len(p["offers"].(map[string]any)))
	}
	if p["roadKm"].(float64) <= 0 {
		t.Fatal("server should compute road distance")
	}
	owner.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": ids[3]})
	if code, _ := owner.do("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": ids[4]}); code != 409 {
		t.Fatal("second choose should conflict")
	}
}

// In DEV_MODE a shared test link must not reveal admin login codes.
func TestDevModeHidesAdminOTP(t *testing.T) {
	srv, newClient := setup(t) // resets the schema
	_ = srv
	ctx := context.Background()
	conn, err := db.Open(ctx, os.Getenv("TEST_DATABASE_URL"), 5)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cfg := config.Config{DatabaseURL: "x", DevMode: true, OTPPepper: "test-pepper-0123456789", SMSProvider: "console",
		WebDir: t.TempDir(), UploadDir: t.TempDir(), AdminPhones: []string{"+919999900001"}}
	a := New(conn, cfg)
	a.otpIPBurst, a.verifyIPBurst = 1000, 1000
	safe := httptest.NewServer(a.Routes())
	defer safe.Close()
	c := newClient("probe")
	c.srv = safe

	out := c.must("POST", "/v1/auth/otp", map[string]string{"phone": "+919999900001"})
	if _, leaked := out["devCode"]; leaked || out["devAdmin"] != true {
		t.Fatalf("admin code leaked in dev mode: %v", out)
	}
	out = c.must("POST", "/v1/auth/otp", map[string]string{"phone": "+919000000077"})
	if _, ok := out["devCode"].(string); !ok {
		t.Fatalf("normal user should still see the test code: %v", out)
	}
	// A user promoted to admin later is protected too.
	if _, err := conn.Exec(`UPDATE users SET role = 'admin' WHERE phone = '+919000000077'`); err != nil {
		t.Fatal(err)
	}
	c.pin(c.must("POST", "/v1/auth/verify", map[string]string{"phone": "+919000000077", "code": out["devCode"].(string)}))
	if _, err := conn.Exec(`UPDATE users SET role = 'admin' WHERE phone = '+919000000077'`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(31 * time.Second) // resend gap
	out = c.must("POST", "/v1/auth/otp", map[string]string{"phone": "+919000000077"})
	if _, leaked := out["devCode"]; leaked {
		t.Fatalf("promoted admin code leaked: %v", out)
	}
}

// The receiver can confirm money that arrived without the payer pressing "I've paid",
// and that single confirmation completes the order. Only the receiver can do it.
func TestReceiverConfirmCompletesOrder(t *testing.T) {
	_, client := setup(t)
	owner, helper, admin := client("owner"), client("helper"), client("admin")
	owner.login("+919876500031", 12.9121, 77.6446, "Neha")
	helperID := helper.login("+919876500032", 12.9150, 77.6400, "Ravi")
	admin.login("+919999900001", 12.92, 77.64, "Boss")
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	admin.must("PUT", "/v1/admin/config", map[string]any{"reason": "Test commission setup", "adminName": "Karan", "notice": "", "fee": 10, "adminUpi": "karan@okaxis"})

	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "details": "", "price": 60, "dur": "1 day"})["id"].(string)
	helper.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 0, "eta": 0})
	owner.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": helperID})

	if code, _ := owner.do("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "upi"}); code != 403 {
		t.Fatal("the payer must not confirm receiving money")
	}
	helper.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "upi"})
	p := findPost(owner.must("GET", "/v1/feed", nil), pid)
	pay := p["pay"].(map[string]any)
	if p["status"] != "done" || pay["state"] != "confirmed" || pay["method"] != "upi" || pay["fee"].(float64) != 6 {
		t.Fatalf("expected completed order with UPI fee 6, got status=%v pay=%v", p["status"], pay)
	}
	if code, out := helper.do("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed"}); code != 409 || errCode(out) != "paydone" {
		t.Fatalf("second confirm should be refused: %d %v", code, out)
	}

	// chat is closed for both once the order is complete; history keeps the completion line
	if code, out := helper.do("POST", "/v1/posts/"+pid+"/messages", map[string]any{"body": "hi"}); code != 409 || errCode(out) != "chat_closed" {
		t.Fatalf("helper chat after completion: %d %v", code, out)
	}
	if code, out := owner.do("POST", "/v1/posts/"+pid+"/messages", map[string]any{"with": helperID, "body": "hi"}); code != 409 || errCode(out) != "chat_closed" {
		t.Fatalf("owner chat after completion: %d %v", code, out)
	}
	hist := owner.must("GET", "/v1/posts/"+pid+"/messages?with="+helperID, nil)
	if !strings.Contains(fmt.Sprint(hist), "Order completed") {
		t.Fatalf("completion message missing: %v", hist)
	}

	// app fee for this order: only the earner, only once
	if code, _ := owner.do("POST", "/v1/posts/"+pid+"/fee", map[string]any{"ref": ""}); code != 403 {
		t.Fatal("only the earner pays the app fee")
	}
	helper.must("POST", "/v1/posts/"+pid+"/fee", map[string]any{"ref": "UTR998877"})
	if code, out := helper.do("POST", "/v1/posts/"+pid+"/fee", map[string]any{"ref": ""}); code != 409 || errCode(out) != "feepaid" {
		t.Fatalf("fee paid twice: %d %v", code, out)
	}
	feed := helper.must("GET", "/v1/feed", nil)
	if findPost(feed, pid)["pay"].(map[string]any)["feePaid"] != true {
		t.Fatal("feePaid not shown")
	}
	if e := feed["earnings"].(map[string]any); e["claimed"].(float64) != 6 {
		t.Fatalf("dues not updated: %v", e)
	}
	// order history: both sides see the deal; only the earner sees the app fee
	hh := helper.must("GET", "/v1/me/history", nil)["items"].([]any)
	if len(hh) != 1 {
		t.Fatalf("helper history: %v", hh)
	}
	h0 := hh[0].(map[string]any)
	hp := h0["pay"].(map[string]any)
	if h0["status"] != "done" || h0["doneAt"] == nil || hp["fee"].(float64) != 6 || hp["feePaid"] != true || h0["by"].(map[string]any)["name"] != "Neha" {
		t.Fatalf("helper history item wrong: %v", h0)
	}
	oh := owner.must("GET", "/v1/me/history", nil)["items"].([]any)
	if op := oh[0].(map[string]any)["pay"].(map[string]any); op["fee"] != nil {
		t.Fatalf("payer must not see the earner's app fee: %v", op)
	}
	// profiles: open for people you've dealt with, hidden from strangers
	prof := owner.must("GET", "/v1/people/"+helperID, nil)
	if prof["name"] != "Ravi" || prof["helped"].(map[string]any)["rent"].(map[string]any)["n"].(float64) != 1 {
		t.Fatalf("profile wrong: %v", prof)
	}
	stranger := client("stranger")
	stranger.login("+919876500039", 12.9121, 77.6446, "Zoya")
	if code, _ := stranger.do("GET", "/v1/people/"+helperID, nil); code != 404 {
		t.Fatal("stranger should not see this profile")
	}
	ov := admin.must("GET", "/v1/admin/payments", nil)
	fl := ov["items"].([]any)
	if len(fl) != 1 || fl[0].(map[string]any)["feePaid"] != true || fl[0].(map[string]any)["fee"].(float64) != 6 {
		t.Fatalf("admin fee list wrong: %v", fl)
	}
}

// After a request goes to one neighbor, the others can't keep messaging about it.
func TestChatClosedForOthersAfterChoose(t *testing.T) {
	_, client := setup(t)
	owner, a1, a2 := client("owner"), client("a1"), client("a2")
	owner.login("+919876500041", 12.9121, 77.6446, "Neha")
	a1ID := a1.login("+919876500042", 12.9150, 77.6400, "Ravi")
	a2.login("+919876500043", 12.9130, 77.6450, "Meena")
	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Ladder", "details": "", "price": 50, "dur": "3 hours"})["id"].(string)
	a2.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"body": "I have one"})
	a1.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 0, "eta": 0})
	owner.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": a1ID})
	if code, out := a2.do("POST", "/v1/posts/"+pid+"/messages", map[string]any{"body": "still there?"}); code != 409 || errCode(out) != "chat_closed" {
		t.Fatalf("other neighbor should be blocked: %d %v", code, out)
	}
	a1.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"body": "coming in 10"})
}
