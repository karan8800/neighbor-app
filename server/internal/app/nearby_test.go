package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func nearbyOf(t *testing.T, me map[string]any) map[string]any {
	t.Helper()
	n, ok := me["nearby"].(map[string]any)
	if !ok {
		t.Fatalf("missing private nearby state: %v", me)
	}
	return n
}

func nearbySample(rev float64, lat, lng float64, at time.Time) map[string]any {
	return map[string]any{"mode": "auto", "revision": rev, "lat": lat, "lng": lng, "area": "Current area", "observedAt": at.UnixMilli(), "accuracyMeters": 30}
}

func (c *tc) nearbyDo(body map[string]any) (int, map[string]any) {
	c.t.Helper()
	if _, exists := body["context"]; !exists {
		body["context"] = nearbyOf(c.t, c.must("GET", "/v1/me", nil))["context"]
	}
	return c.do("PUT", "/v1/me/nearby", body)
}

func (c *tc) nearbyMust(body map[string]any) map[string]any {
	c.t.Helper()
	code, out := c.nearbyDo(body)
	if code != 200 {
		c.t.Fatalf("nearby update: %d %v", code, out)
	}
	return out
}

func TestNearbyLocationContract(t *testing.T) {
	_, client := setup(t)
	c := client("traveller")
	c.login("+919876507001", 12.912, 77.645, "Traveller")
	me := c.must("GET", "/v1/me", nil)
	n := nearbyOf(t, me)
	if n["mode"] != "auto" || n["source"] != "saved" || n["revision"] != float64(0) {
		t.Fatalf("initial profile changed auto policy: %v", n)
	}
	at := time.Now().Add(-time.Second)
	payload := nearbySample(0, 28.42316, 77.33818, at)
	me = c.nearbyMust(payload)
	n = nearbyOf(t, me)
	if n["source"] != "gps" || n["lat"] != 28.423 || n["lng"] != 77.338 || me["lat"] != 12.912 || me["area"] != "HSR Layout" {
		t.Fatalf("GPS overwrote saved profile or was not coarse: %v", me)
	}
	if code, out := c.nearbyDo(payload); code != 409 || errCode(out) != "location_changed" {
		t.Fatalf("lost-ACK duplicate must conflict: %d %v", code, out)
	}
	me = c.nearbyMust(map[string]any{"mode": "manual", "revision": 1, "lat": 19.076, "lng": 72.878, "area": "Mumbai"})
	if n = nearbyOf(t, me); n["source"] != "manual" || n["revision"] != float64(2) {
		t.Fatalf("manual selection: %v", n)
	}
	if code, out := c.nearbyDo(nearbySample(1, 28.423, 77.338, time.Now())); code != 409 || errCode(out) != "location_changed" {
		t.Fatalf("old GPS beat manual choice: %d %v", code, out)
	}
	if code, out := c.nearbyDo(nearbySample(2, 28.423, 77.338, time.Now())); code != 409 || errCode(out) != "location_changed" {
		t.Fatalf("GPS silently re-enabled auto: %d %v", code, out)
	}
	c.nearbyMust(map[string]any{"mode": "auto", "revision": 2})
	n = nearbyOf(t, c.must("GET", "/v1/me", nil))
	if n["source"] != "saved" || n["lat"] != 12.912 {
		t.Fatalf("mode reset retained old sample: %v", n)
	}
}

func TestNearbyRejectsInvalidSamples(t *testing.T) {
	_, client := setup(t)
	changes := []map[string]any{
		{"accuracyMeters": 0}, {"accuracyMeters": 501}, {"observedAt": time.Now().Add(-3 * time.Minute).UnixMilli()},
		{"observedAt": time.Now().Add(time.Minute).UnixMilli()}, {"lat": 91}, {"lng": 181}, {"lng": nil},
		{"observedAt": nil}, {"accuracyMeters": nil}, {"revision": nil}, {"mode": "manual"}, {"unexpected": true},
	}
	for i, change := range changes {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			c := client(fmt.Sprint(i))
			c.login(fmt.Sprintf("+919876508%03d", i), 12.912, 77.645, "Traveller")
			p := nearbySample(0, 28.423, 77.338, time.Now())
			for k, v := range change {
				p[k] = v
			}
			if code, out := c.nearbyDo(p); code != 400 {
				t.Fatalf("invalid sample accepted: %d %v", code, out)
			}
			if n := nearbyOf(t, c.must("GET", "/v1/me", nil)); n["revision"] != float64(0) {
				t.Fatalf("invalid sample changed state: %v", n)
			}
		})
	}
}

func TestNearbyProfileAndExpiry(t *testing.T) {
	_, client := setup(t)
	c := client("traveller")
	id := c.login("+919876507002", 12.912, 77.645, "Traveller")
	c.nearbyMust(nearbySample(0, 28.423, 77.338, time.Now().Add(-time.Second)))
	me := c.must("PATCH", "/v1/me", map[string]any{"nick": "New name", "area": "HSR Layout", "lat": 12.912, "lng": 77.645, "upi": "changed@okaxis"})
	if n := nearbyOf(t, me); n["mode"] != "auto" || n["revision"] != float64(1) || n["source"] != "gps" {
		t.Fatalf("name/UPI save reset GPS: %v", n)
	}
	if _, err := testApp.db.Exec(`UPDATE sessions SET nearby_observed_at = now() - interval '31 minutes' WHERE user_id = (SELECT id FROM users WHERE public_id=$1)`, id); err != nil {
		t.Fatal(err)
	}
	if n := nearbyOf(t, c.must("GET", "/v1/me", nil)); n["source"] != "saved" || n["lat"] != 12.912 {
		t.Fatalf("stale GPS should fall back: %v", n)
	}
	me = c.must("PATCH", "/v1/me", map[string]any{"nick": "New name", "area": "New home", "lat": 19.076, "lng": 72.878})
	if n := nearbyOf(t, me); n["mode"] != "manual" || n["source"] != "saved" || n["revision"] != float64(2) || n["lat"] != 19.076 {
		t.Fatalf("explicit profile location must fence GPS: %v", n)
	}
}

func TestNearbyConcurrentAndRevokedSession(t *testing.T) {
	_, client := setup(t)
	c := client("traveller")
	id := c.login("+919876507003", 12.912, 77.645, "Traveller")
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := c.nearbyDo(nearbySample(0, 28.423, 77.338, time.Now()))
			codes <- code
		}()
	}
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for code := range codes {
		counts[code]++
	}
	if counts[200] != 1 || counts[409] != 1 {
		t.Fatalf("same revision had multiple winners: %v", counts)
	}
	payload := nearbySample(1, 19.076, 72.878, time.Now())
	payload["context"] = nearbyOf(t, c.must("GET", "/v1/me", nil))["context"]
	if _, err := testApp.db.Exec(`UPDATE sessions SET revoked_at=now() WHERE user_id=(SELECT id FROM users WHERE public_id=$1)`, id); err != nil {
		t.Fatal(err)
	}
	if code, out := c.nearbyDo(payload); code != 401 || errCode(out) != "signed_out_elsewhere" {
		t.Fatalf("revoked session updated GPS: %d %v", code, out)
	}
}

func TestNearbySessionContextFencesChangedCookie(t *testing.T) {
	_, client := setup(t)
	old, newLogin, other := client("old"), client("new login"), client("other")
	old.login("+919876507007", 12.912, 77.645, "Traveller")
	payload := nearbySample(0, 28.423, 77.338, time.Now())
	payload["context"] = nearbyOf(t, old.must("GET", "/v1/me", nil))["context"]
	if _, err := testApp.db.Exec(`UPDATE otp_codes SET last_sent_at=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	newLogin.login("+919876507007", 12.912, 77.645, "Traveller")
	other.login("+919876507008", 19.076, 72.878, "Other")
	for _, c := range []*tc{newLogin, other} {
		if code, out := c.nearbyDo(payload); code != 409 || errCode(out) != "location_changed" {
			t.Fatalf("old cookie context changed a new login: %d %v", code, out)
		}
		if n := nearbyOf(t, c.must("GET", "/v1/me", nil)); n["revision"] != float64(0) || n["source"] != "saved" {
			t.Fatalf("new login mutated: %v", n)
		}
	}
}

func TestNearbyInFlightSessionRecheck(t *testing.T) {
	for _, state := range []string{"revoked", "deleted", "expired"} {
		t.Run(state, func(t *testing.T) {
			_, client := setup(t)
			c := client("traveller")
			pub := c.login("+919876507009", 12.912, 77.645, "Traveller")
			u, s := &user{}, &session{}
			if err := testApp.db.QueryRow(`SELECT u.id,s.token_hash FROM users u JOIN sessions s ON s.user_id=u.id WHERE u.public_id=$1 AND s.revoked_at IS NULL`, pub).Scan(&u.ID, &s.TokenHash); err != nil {
				t.Fatal(err)
			}
			p := nearbySample(0, 28.423, 77.338, time.Now())
			p["context"] = sha("nearby:" + s.TokenHash)
			body, _ := json.Marshal(p)
			req := httptest.NewRequest("PUT", "/v1/me/nearby", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req = req.WithContext(context.WithValue(context.WithValue(req.Context(), keyUser, u), keySession, s))
			query := map[string]string{"revoked": `UPDATE sessions SET revoked_at=now() WHERE token_hash=$1`, "deleted": `DELETE FROM sessions WHERE token_hash=$1`, "expired": `UPDATE sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1`}[state]
			if _, err := testApp.db.Exec(query, s.TokenHash); err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			h(testApp.updateNearby)(w, req)
			if w.Code != 401 {
				t.Fatalf("middleware snapshot bypassed current %s session: %d", state, w.Code)
			}
		})
	}
}

func TestNearbyMonotonicSamplesAndRateBudget(t *testing.T) {
	_, client := setup(t)
	c := client("traveller")
	c.login("+919876507010", 12.912, 77.645, "Traveller")
	at := time.Now().Add(-time.Second)
	c.nearbyMust(nearbySample(0, 28.423, 77.338, at))
	if code, out := c.nearbyDo(nearbySample(1, 19.076, 72.878, at)); code != 409 || errCode(out) != "location_changed" {
		t.Fatalf("non-monotonic sample accepted: %d %v", code, out)
	}
	// Invalid field combinations must not be misinterpreted as a mode change.
	for _, p := range []map[string]any{
		{"mode": "manual", "revision": 1, "lat": nil, "lng": nil},
		{"mode": "manual", "revision": 1, "lat": 19.076, "lng": 72.878, "observedAt": nil},
		{"mode": "auto", "revision": 1, "area": nil},
	} {
		if code, _ := c.nearbyDo(p); code != 400 {
			t.Fatalf("null operation shape accepted: %d", code)
		}
	}
	for rev := 1; rev <= 4; rev++ {
		c.nearbyMust(map[string]any{"mode": "manual", "revision": rev})
	}
	if code, out := c.nearbyDo(map[string]any{"mode": "auto", "revision": 5}); code != 429 || errCode(out) != "rate_limited" {
		t.Fatalf("nearby request burst not bounded: %d %v", code, out)
	}
	if n := nearbyOf(t, c.must("GET", "/v1/me", nil)); n["revision"] != float64(5) {
		t.Fatalf("rejected update mutated state: %v", n)
	}
}

func TestNearbyRequiresAuthenticationAndCSRF(t *testing.T) {
	_, client := setup(t)
	c := client("traveller")
	if code, _ := c.do("PUT", "/v1/me/nearby", map[string]any{"mode": "auto", "revision": 0}); code != 401 {
		t.Fatalf("unauthenticated update accepted: %d", code)
	}
	c.login("+919876507011", 12.912, 77.645, "Traveller")
	req, _ := http.NewRequest("PUT", c.srv.URL+"/v1/me/nearby", bytes.NewBufferString(`{"mode":"auto","revision":0}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := c.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("CSRF-less update accepted: %d", res.StatusCode)
	}
}

func TestNearbyNewPostSnapshotAndManualPersistence(t *testing.T) {
	_, client := setup(t)
	c := client("traveller")
	uid := c.login("+919876507012", 12.912, 77.645, "Traveller")
	c.nearbyMust(nearbySample(0, 28.423, 77.338, time.Now()))
	pid := c.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Need a drill", "price": 100, "dur": "1 day"})["id"].(string)
	c.nearbyMust(map[string]any{"mode": "manual", "revision": 1, "lat": 19.076, "lng": 72.878, "area": "मुंबई"})
	if _, err := testApp.db.Exec(`UPDATE sessions SET nearby_observed_at=now()-interval '2 days' WHERE user_id=(SELECT id FROM users WHERE public_id=$1)`, uid); err != nil {
		t.Fatal(err)
	}
	if n := nearbyOf(t, c.must("GET", "/v1/me", nil)); n["source"] != "manual" || n["lat"] != 19.076 || n["area"] != "मुंबई" {
		t.Fatalf("manual choice expired or lost its label: %v", n)
	}
	if p := findPost(c.must("GET", "/v1/feed", nil), pid); p["lat"] != 28.423 || p["area"] != "Current area" {
		t.Fatalf("post failed to capture creation-time nearby point: %v", p)
	}
}

func TestNearbyMarketplaceOfferDistance(t *testing.T) {
	_, client := setup(t)
	seller, buyer := client("seller"), client("buyer")
	seller.login("+919876507013", 28.423, 77.338, "Seller")
	buyer.login("+919876507014", 12.912, 77.645, "Buyer")
	pid := seller.must("POST", "/v1/posts", map[string]any{"kind": "sell", "title": "Phone", "price": 5000, "cat": "mobile", "cond": "Good", "age": "1-2 years", "photos": []string{seller.uploadPNG()}})["id"].(string)
	if code, _ := buyer.do("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 4500}); code != 400 {
		t.Fatalf("distant offer accepted: %d", code)
	}
	buyer.nearbyMust(nearbySample(0, 28.423, 77.338, time.Now()))
	buyer.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 4500})
}

func TestNearbyMovedFeedOffersOrdersAndRides(t *testing.T) {
	_, client := setup(t)
	c, seller, requester := client("traveller"), client("seller"), client("requester")
	uid := c.login("+919876507004", 12.912, 77.645, "Traveller")
	sid := seller.login("+919876507005", 28.423, 77.338, "Seller")
	requester.login("+919876507006", 28.424, 77.339, "Requester")
	old := c.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Old request", "price": 100, "dur": "1 day"})["id"].(string)
	dish := seller.must("POST", "/v1/posts", map[string]any{"kind": "dish", "title": "Dal", "items": []map[string]any{{"name": "Dal", "price": 80, "qty": 5}}, "photos": []string{seller.uploadPNG()}, "cookedAgo": 30, "avail": "2 hours", "veg": "veg", "pickup": true, "delivery": true})["id"].(string)
	request := requester.must("POST", "/v1/posts", map[string]any{"kind": "food", "title": "Lunch", "price": 100, "plates": 1, "until": "Within 1 hour"})["id"].(string)
	if findPost(c.must("GET", "/v1/feed", nil), dish) != nil {
		t.Fatal("distant listing visible before movement")
	}
	if code, _ := c.do("GET", "/v1/people/"+sid, nil); code != 404 {
		t.Fatalf("distant public profile access: %d", code)
	}
	c.nearbyMust(nearbySample(0, 28.423, 77.338, time.Now().Add(-time.Second)))
	feed := c.must("GET", "/v1/feed", nil)
	if findPost(feed, dish) == nil || findPost(feed, request) == nil {
		t.Fatal("feed did not follow movement")
	}
	c.must("GET", "/v1/people/"+sid, nil)
	c.must("PUT", "/v1/posts/"+request+"/offer", map[string]any{"price": 90, "eta": 30})
	orderBody := map[string]any{"requestId": "nearby-retry-0001", "items": []map[string]any{{"i": 0, "qty": 1}}, "mode": "delivery", "drop": map[string]any{"landmark": "Current gate", "lat": 28.4232, "lng": 77.3382}}
	order := c.must("POST", "/v1/posts/"+dish+"/order", orderBody)["id"].(string)
	trip := c.must("POST", "/v1/trips", map[string]any{"to": pt(geoPt{28.45, 77.38}, "Destination"), "inMin": 10, "detourKm": 3})["id"].(string)
	var postLat, orderLat, tripLat, savedLat float64
	if err := testApp.db.QueryRow(`SELECT ST_Y(loc::geometry) FROM posts WHERE public_id=$1`, old).Scan(&postLat); err != nil {
		t.Fatal(err)
	}
	if err := testApp.db.QueryRow(`SELECT ST_Y(loc::geometry) FROM posts WHERE public_id=$1`, order).Scan(&orderLat); err != nil {
		t.Fatal(err)
	}
	if err := testApp.db.QueryRow(`SELECT from_lat FROM trips WHERE public_id=$1`, trip).Scan(&tripLat); err != nil {
		t.Fatal(err)
	}
	if err := testApp.db.QueryRow(`SELECT ST_Y(loc::geometry) FROM users WHERE public_id=$1`, uid).Scan(&savedLat); err != nil {
		t.Fatal(err)
	}
	if postLat != 12.912 || savedLat != 12.912 || orderLat != 28.423 || tripLat != 28.423 {
		t.Fatalf("wrong snapshots: old=%v saved=%v order=%v trip=%v", postLat, savedLat, orderLat, tripLat)
	}
	// Returning home changes discovery, never an accepted delivery, trip, or idempotent replay.
	c.nearbyMust(nearbySample(1, 12.912, 77.645, time.Now()))
	if got := c.must("POST", "/v1/posts/"+dish+"/order", orderBody)["id"]; got != order {
		t.Fatalf("retry after movement duplicated order: %v", got)
	}
	if p := findPost(seller.must("GET", "/v1/feed", nil), order); p["lat"] != 28.423 {
		t.Fatalf("accepted order moved: %v", p)
	}
	if p := seller.must("GET", "/v1/feed", nil)["people"].(map[string]any)[uid].(map[string]any); p["lat"] != 12.912 {
		t.Fatalf("automatic GPS leaked as public profile: %v", p)
	}
	var pid, traveller int64
	if err := testApp.db.QueryRow(`SELECT id FROM posts WHERE public_id=$1`, dish).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if err := testApp.db.QueryRow(`SELECT id FROM users WHERE public_id=$1`, uid).Scan(&traveller); err != nil {
		t.Fatal(err)
	}
	c.nearbyMust(nearbySample(2, 28.423, 77.338, time.Now().Add(time.Millisecond)))
	found := false
	for _, id := range testApp.interested(context.Background(), pid, true) {
		if id == traveller {
			found = true
		}
	}
	if !found {
		t.Fatal("moved user excluded from nearby realtime fanout")
	}
}
