package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type retryFCM struct {
	mu     sync.Mutex
	calls  map[string]int
	status map[string]int
	body   map[string]string
	srv    *httptest.Server
}

func newRetryFCM(t *testing.T, a *App) *retryFCM {
	t.Helper()
	f := &retryFCM{calls: map[string]int{}, status: map[string]int{}, body: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"test-access","expires_in":3600}`))
			return
		}
		var msg struct {
			Message struct {
				Token string `json:"token"`
			} `json:"message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls[msg.Message.Token]++
		code := f.status[msg.Message.Token]
		if code == 0 {
			code = 200
		}
		if code == 429 {
			w.Header().Set("Retry-After", "180")
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(f.body[msg.Message.Token]))
	}))
	t.Cleanup(f.srv.Close)
	a.cfg.FCM = testServiceAccount(t, f.srv.URL+"/token")
	a.cfg.FCMAPI = f.srv.URL
	return f
}

func queueTestPush(t *testing.T, a *App, publicID string) {
	t.Helper()
	_, err := a.db.Exec(`INSERT INTO push_outbox (user_id, kind, title, body, data)
		SELECT id, 'news', 'NeighborDoor', 'Test alert', '{"type":"news"}'::jsonb FROM users WHERE public_id = $1`, publicID)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPushRetriesOnlyFailedDevice(t *testing.T) {
	_, client := setup(t)
	a := testApp
	f := newRetryFCM(t, a)
	c := client("recipient")
	u := c.login("+919876512001", 12.91, 77.64, "Recipient")
	good, flaky := "good-0123456789abcdefghij", "flaky-0123456789abcdefghij"
	c.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": good})
	c.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": flaky})
	f.status[flaky] = 503
	queueTestPush(t, a, u)
	if n := a.sendPushes(context.Background()); n != 1 {
		t.Fatalf("first delivery count %d", n)
	}
	var pending, attempts int
	var due time.Time
	if err := a.db.QueryRow(`SELECT count(*), max(attempts), min(next_attempt_at) FROM push_deliveries`).Scan(&pending, &attempts, &due); err != nil {
		t.Fatal(err)
	}
	if pending != 1 || attempts != 1 || time.Until(due) < 50*time.Second {
		t.Fatalf("retry missing/backoff too short: %d %d %v", pending, attempts, due)
	}
	if n := a.sendPushes(context.Background()); n != 0 {
		t.Fatal("immediate retry ignored backoff")
	}
	f.mu.Lock()
	f.status[flaky] = 0
	f.mu.Unlock()
	if _, err := a.db.Exec(`UPDATE push_deliveries SET next_attempt_at = now()`); err != nil {
		t.Fatal(err)
	}
	if n := a.sendPushes(context.Background()); n != 1 {
		t.Fatalf("retry delivered %d", n)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls[good] != 1 || f.calls[flaky] != 2 {
		t.Fatalf("partial success replayed or failure lost: %v", f.calls)
	}
}

func TestPushLeaseRecoveryAndFencing(t *testing.T) {
	_, client := setup(t)
	a := testApp
	newRetryFCM(t, a)
	c := client("recipient")
	u := c.login("+919876512002", 12.91, 77.64, "Recipient")
	c.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": "lease-0123456789abcdefghij"})
	queueTestPush(t, a, u)
	first, err := a.claimPushes(context.Background())
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim %v %v", first, err)
	}
	other := New(a.db, a.cfg)
	if jobs, err := other.claimPushes(context.Background()); err != nil || len(jobs) != 0 {
		t.Fatalf("active lease stolen: %v %v", jobs, err)
	}
	if _, err := a.db.Exec(`UPDATE push_deliveries SET lease_until = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	next, err := other.claimPushes(context.Background())
	if err != nil || len(next) != 1 || next[0].attempt != 2 {
		t.Fatalf("crashed lease not recovered: %v %v", next, err)
	}
	if err := a.finishPush(context.Background(), first[0], true, true, 0); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := a.db.QueryRow(`SELECT count(*) FROM push_deliveries`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("old ACK removed new claim: %d %v", left, err)
	}
	if err := a.db.QueryRow(`SELECT count(*) FROM push_devices`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("old worker removed device: %d %v", left, err)
	}
	if err := other.finishPush(context.Background(), next[0], true, false, 0); err != nil {
		t.Fatal(err)
	}
}

func TestPushProviderErrorsKeepValidDevices(t *testing.T) {
	_, client := setup(t)
	a := testApp
	f := newRetryFCM(t, a)
	c := client("recipient")
	u := c.login("+919876512003", 12.91, 77.64, "Recipient")
	tokens := []string{"project-0123456789abcdefghij", "quota-0123456789abcdefghij", "dead-0123456789abcdefghij"}
	for _, token := range tokens {
		c.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": token})
	}
	f.status[tokens[0]], f.status[tokens[1]], f.status[tokens[2]] = 404, 429, 404
	f.body[tokens[0]] = `{"error":{"status":"NOT_FOUND","message":"Project not found"}}`
	f.body[tokens[2]] = `{"error":{"details":[{"errorCode":"UNREGISTERED"}]}}`
	queueTestPush(t, a, u)
	a.sendPushes(context.Background())
	var left int
	if err := a.db.QueryRow(`SELECT count(*) FROM push_devices`).Scan(&left); err != nil || left != 2 {
		t.Fatalf("wrong dead-token classification: %d %v", left, err)
	}
	var due time.Time
	if err := a.db.QueryRow(`SELECT next_attempt_at FROM push_deliveries q JOIN push_devices d ON d.id = q.device_id WHERE d.token = $1`, tokens[1]).Scan(&due); err != nil || time.Until(due) < 170*time.Second {
		t.Fatalf("Retry-After ignored: %v %v", due, err)
	}
}

func TestPushSessionSnapshotAndAtomicEnqueue(t *testing.T) {
	_, client := setup(t)
	a := testApp
	f := newRetryFCM(t, a)
	c := client("recipient")
	u := c.login("+919876512004", 12.91, 77.64, "Recipient")
	token := "session-0123456789abcdefghij"
	c.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": token})
	var uid int64
	if err := a.db.QueryRow(`SELECT id FROM users WHERE public_id=$1`, u).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	tx, err := a.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.enqueuePushTx(context.Background(), tx, []int64{uid}, pushNote{Kind: "news", Title: "Rolled back", Data: map[string]string{"type": "news"}}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n := a.sendPushes(context.Background()); n != 0 {
		t.Fatal("rollback sent notification")
	}
	queueTestPush(t, a, u)
	c2 := client("replacement")
	c2.login("+919876512004", 12.91, 77.64, "Recipient")
	c2.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": token})
	a.sendPushes(context.Background())
	f.mu.Lock()
	count := f.calls[token]
	f.mu.Unlock()
	if count != 0 {
		t.Fatal("new login inherited previous session's private alert")
	}
	queueTestPush(t, a, u)
	c2.must("DELETE", "/v1/push/device", map[string]bool{"all": true})
	if n := a.sendPushes(context.Background()); n != 0 {
		t.Fatal("unsubscribe left queued delivery")
	}
}

func TestPushExpiredAndExhaustedWorkIsBounded(t *testing.T) {
	_, client := setup(t)
	a := testApp
	f := newRetryFCM(t, a)
	c := client("recipient")
	u := c.login("+919876512005", 12.91, 77.64, "Recipient")
	token := "exhausted-0123456789abcdefghij"
	c.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": token})
	f.status[token] = 503
	queueTestPush(t, a, u)
	for i := 0; i < pushAttemptLimit+2; i++ {
		if _, err := a.db.Exec(`UPDATE push_deliveries SET next_attempt_at=now()`); err != nil {
			t.Fatal(err)
		}
		a.sendPushes(context.Background())
	}
	f.mu.Lock()
	count := f.calls[token]
	f.mu.Unlock()
	if count != pushAttemptLimit {
		t.Fatalf("attempt budget exceeded: %d", count)
	}
	if _, err := a.db.Exec(`UPDATE push_outbox SET created_at=now()-interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	a.sendPushes(context.Background())
	var left int
	if err := a.db.QueryRow(`SELECT count(*) FROM push_deliveries`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("expired alerts retained: %d %v", left, err)
	}
}

func TestPushRegistrationRequiresConfiguredServer(t *testing.T) {
	_, client := setup(t)
	c := client("recipient")
	c.login("+919876512006", 12.91, 77.64, "Recipient")
	code, out := c.do("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": "valid-0123456789abcdefghij"})
	if code != 503 || errCode(out) != "push_unavailable" {
		t.Fatalf("false registration success: %d %v", code, out)
	}
}

func TestPushTokenRefreshReplacesOnlyCurrentAndroidSession(t *testing.T) {
	_, client := setup(t)
	a := testApp
	f := newRetryFCM(t, a)
	c := client("recipient")
	u := c.login("+919876512007", 12.91, 77.64, "Recipient")
	c.must("PUT", "/v1/push/device", map[string]any{"kind": "fcm", "token": "old-0123456789abcdefghij"})
	queueTestPush(t, a, u)
	c.must("PUT", "/v1/push/device", map[string]any{"kind": "fcm", "token": "new-0123456789abcdefghij", "replace": true})
	var token string
	if err := a.db.QueryRow(`SELECT token FROM push_devices`).Scan(&token); err != nil || token != "new-0123456789abcdefghij" {
		t.Fatalf("token refresh failed: %q %v", token, err)
	}
	var count int
	if err := a.db.QueryRow(`SELECT count(*) FROM push_devices`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("old token retained: %d %v", count, err)
	}
	if n := a.sendPushes(context.Background()); n != 1 {
		t.Fatalf("refresh lost queued alert: %d", n)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls["old-0123456789abcdefghij"] != 0 || f.calls["new-0123456789abcdefghij"] != 1 {
		t.Fatalf("wrong refreshed target: %v", f.calls)
	}
}

func TestPushRetryDelayAndErrorPrivacy(t *testing.T) {
	for i := 1; i <= 20; i++ {
		delay := pushRetryDelay(i, 23)
		if delay < time.Minute || delay > 16*time.Minute {
			t.Fatalf("unsafe retry delay: %v", delay)
		}
	}
	res := &http.Response{StatusCode: 503, Header: http.Header{"Retry-After": []string{"999999999"}}}
	err := providerFailure("fcm", res)
	if strings.Contains(err.Error(), "token") {
		t.Fatal("provider body leaked")
	}
	if err.(*pushProviderError).retryAfter != pushMaxAge {
		t.Fatal("unbounded retry-after")
	}
	if fcmUnregistered([]byte(`{"error":{"message":"not UNREGISTERED"}}`)) {
		t.Fatal("message text treated as dead token")
	}
}
