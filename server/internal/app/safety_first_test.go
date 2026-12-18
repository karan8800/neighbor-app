package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A stolen, still-logged-in phone must not be a way to guess the account PIN: wrong "current PIN" tries on
// the change-PIN screen count against the same lock as wrong PINs at login.
func TestChangePinLocksAfterWrongTries(t *testing.T) {
	_, client := setup(t)
	c := client("user")
	c.login("+919876511101", 12.91, 77.64, "Asha")
	for i := 1; i < pinMaxFails; i++ {
		if code, out := c.do("PUT", "/v1/me/pin", map[string]any{"current": "0000", "pin": "6142"}); code != 400 || errCode(out) != "pin_wrong" {
			t.Fatalf("wrong try %d: %d %v", i, code, out)
		}
	}
	if code, out := c.do("PUT", "/v1/me/pin", map[string]any{"current": "0000", "pin": "6142"}); code != 429 || errCode(out) != "pin_locked" {
		t.Fatalf("the %dth wrong try must lock: %d %v", pinMaxFails, code, out)
	}
	// While locked, even the right PIN is refused, so the lock cannot be used to keep guessing.
	if code, out := c.do("PUT", "/v1/me/pin", map[string]any{"current": testPin, "pin": "6142"}); code != 429 || errCode(out) != "pin_locked" {
		t.Fatalf("locked account accepted a try: %d %v", code, out)
	}
	var until time.Time
	if err := testApp.db.QueryRow(`SELECT pin_locked_until FROM users WHERE phone = '+919876511101'`).Scan(&until); err != nil || time.Until(until) < 10*time.Minute {
		t.Fatalf("the lock must be stored on the account, not in memory: %v (%v)", until, err)
	}
	// After the lock, the right PIN works and clears the counter.
	if _, err := testApp.db.Exec(`UPDATE users SET pin_locked_until = now() - interval '1 second' WHERE phone = '+919876511101'`); err != nil {
		t.Fatal(err)
	}
	c.must("PUT", "/v1/me/pin", map[string]any{"current": testPin, "pin": "6142"})
	var fails int
	if err := testApp.db.QueryRow(`SELECT pin_fails FROM users WHERE phone = '+919876511101'`).Scan(&fails); err != nil || fails != 0 {
		t.Fatalf("a correct PIN must clear the counter: %d (%v)", fails, err)
	}
}

// A request that hangs must not hold a database connection forever.
func TestRequestDeadline(t *testing.T) {
	setup(t)
	if requestTimeout < 5*time.Second || requestTimeout > 60*time.Second {
		t.Fatalf("unreasonable request timeout: %v", requestTimeout)
	}
	var left time.Duration
	var has bool
	handler := testApp.deadline(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var d time.Time
		d, has = r.Context().Deadline()
		left = time.Until(d)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/v1/me", nil))
	if !has || left > requestTimeout || left < requestTimeout-2*time.Second {
		t.Fatalf("an API request must carry the deadline: has=%v left=%v", has, left)
	}
	// Long-lived connections are exempt: the realtime socket and file transfers.
	for _, path := range []string{"/v1/ws", "/v1/uploads", "/v1/uploads/abc", "/v1/app-update/apk/1/2"} {
		has = true
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
		if has {
			t.Fatalf("%s must not get the request deadline", path)
		}
	}
}
