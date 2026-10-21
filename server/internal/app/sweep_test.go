package app

import (
	"context"
	"testing"
	"time"
)

func TestRequestsExpireAndRepost(t *testing.T) {
	_, client := setup(t)
	asha, ravi, meena := client("asha"), client("ravi"), client("meena")
	asha.login("+919876500091", 12.9121, 77.6446, "Asha")
	raviID := ravi.login("+919876500092", 12.9130, 77.6450, "Ravi")
	meena.login("+919876500093", 12.9110, 77.6440, "Meena")

	food := asha.must("POST", "/v1/posts", map[string]any{"kind": "food", "title": "Dal rice", "price": 150, "plates": 1, "until": "Within 1 hour"})["id"].(string)
	p := findPost(asha.must("GET", "/v1/feed", nil), food)
	left := time.Until(time.UnixMilli(int64(p["expiresAt"].(float64))))
	if left < 29*time.Minute || left > 31*time.Minute {
		t.Fatalf("a request should last 30 minutes, got %v", left)
	}
	// rent: "need it within" decides how long it stays up
	if code, _ := meena.do("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "price": 50, "dur": "1 day", "need": "1 week"}); code != 400 {
		t.Fatal("unknown need time accepted")
	}
	rent := meena.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "price": 50, "dur": "1 day", "need": "2 hours"})["id"].(string)
	rp := findPost(meena.must("GET", "/v1/feed", nil), rent)
	if left := time.Until(time.UnixMilli(int64(rp["expiresAt"].(float64)))); left < 119*time.Minute || left > 121*time.Minute || rp["need"] != "2 hours" {
		t.Fatalf("rent window: %v %v", left, rp["need"])
	}

	// someone accepts just before the end: the poster gets 15 more minutes to confirm
	if _, err := testApp.db.Exec(`UPDATE posts SET expires_at = now() + interval '1 minute' WHERE public_id = $1`, food); err != nil {
		t.Fatal(err)
	}
	ravi.must("PUT", "/v1/posts/"+food+"/offer", map[string]any{"price": 140, "eta": 60})
	p = findPost(asha.must("GET", "/v1/feed", nil), food)
	if left := time.Until(time.UnixMilli(int64(p["expiresAt"].(float64)))); left < 14*time.Minute {
		t.Fatalf("offer grace not applied: %v", left)
	}

	// time runs out with nobody confirmed: closed for everyone, kept in the poster's history
	if _, err := testApp.db.Exec(`UPDATE posts SET expires_at = now() - interval '1 second' WHERE public_id = $1`, food); err != nil {
		t.Fatal(err)
	}
	n, err := testApp.expireRequests(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("expired %d (%v)", n, err)
	}
	if findPost(asha.must("GET", "/v1/feed", nil), food) != nil || findPost(ravi.must("GET", "/v1/feed", nil), food) != nil {
		t.Fatal("expired request still showing")
	}
	if findPost(meena.must("GET", "/v1/feed", nil), rent) == nil {
		t.Fatal("rent request with time left was removed")
	}
	var offers int
	_ = testApp.db.QueryRow(`SELECT COUNT(*) FROM offers o JOIN posts p ON p.id = o.post_id WHERE p.public_id = $1`, food).Scan(&offers)
	if offers != 0 {
		t.Fatal("offers on an expired request should be removed")
	}
	if code, out := asha.do("POST", "/v1/posts/"+food+"/actions", map[string]any{"action": "choose", "helper": raviID}); code != 409 {
		t.Fatalf("chose a helper on an expired request: %d %v", code, out)
	}
	h := asha.must("GET", "/v1/me/history", nil)
	ex := h["expired"].([]any)
	if len(ex) != 1 || ex[0].(map[string]any)["id"] != food || ex[0].(map[string]any)["expiredAt"] == nil {
		t.Fatalf("history: %v", ex)
	}
	if len(ravi.must("GET", "/v1/me/history", nil)["expired"].([]any)) != 0 {
		t.Fatal("someone else's expired request in history")
	}

	// post it again as a fresh request
	if code, _ := ravi.do("POST", "/v1/posts/"+food+"/repost", nil); code != 404 {
		t.Fatal("reposted someone else's request")
	}
	if code, _ := meena.do("POST", "/v1/posts/"+rent+"/repost", nil); code != 400 {
		t.Fatal("reposted a request that hasn't expired")
	}
	testApp.rl.mu.Lock() // skip the posting gap (8 s) in the test
	testApp.rl.buckets = map[string]*bucket{}
	testApp.rl.mu.Unlock()
	again := asha.must("POST", "/v1/posts/"+food+"/repost", nil)["id"].(string)
	np := findPost(ravi.must("GET", "/v1/feed", nil), again)
	if np == nil || np["status"] != "open" || np["title"] != "Dal rice" {
		t.Fatalf("reposted request: %v", np)
	}

	// marketplace listings don't expire this way
	sid := meena.must("POST", "/v1/posts", map[string]any{"kind": "sell", "title": "Old chair", "price": 300, "cat": "furniture", "cond": "Good", "age": "2-5 years", "photos": []string{meena.uploadPNG()}})
	_ = sid
	if _, err := testApp.db.Exec(`UPDATE posts SET expires_at = now() - interval '1 second' WHERE kind = 'sell'`); err != nil {
		t.Fatal(err)
	}
	if n, _ := testApp.expireRequests(context.Background()); n != 0 {
		t.Fatal("a marketplace listing was expired by the request sweep")
	}

	// careers: notify me
	if out := asha.must("PUT", "/v1/me/careers", map[string]any{"notify": true}); out["notify"] != true {
		t.Fatal("careers notify not saved")
	}
	if out := asha.must("GET", "/v1/me/careers", nil); out["notify"] != true {
		t.Fatal("careers notify not read back")
	}
	if out := asha.must("PUT", "/v1/me/careers", map[string]any{"notify": false}); out["notify"] != false {
		t.Fatal("careers notify not turned off")
	}
}
