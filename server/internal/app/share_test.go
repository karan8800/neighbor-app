package app

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// getPage fetches a public page without any login.
func getPage(t *testing.T, srv string, path string) (int, string, http.Header) {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(srv + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

func TestShareMarketItemAndDish(t *testing.T) {
	srv, client := setup(t)
	seller, buyer := client("seller"), client("buyer")
	sellerPub := seller.login("+919876500901", 12.9121, 77.6446, "Neha")
	if _, err := testApp.db.Exec(`UPDATE users SET name = 'Neha Sharma' WHERE public_id = $1`, sellerPub); err != nil {
		t.Fatal(err)
	}
	buyer.login("+919876500902", 12.9150, 77.6400, "Ravi")
	photo := seller.uploadPNG()
	pid := seller.must("POST", "/v1/posts", map[string]any{"kind": "sell", "title": "iPhone 12 <script>alert(1)</script>", "details": "Battery 86%",
		"price": 28000, "cat": "mobile", "cond": "Good", "age": "1-2 years", "photos": []string{photo}})["id"].(string)

	// any signed-in neighbor can share a listing; the link needs no key
	out := buyer.must("POST", "/v1/share", map[string]any{"post": pid})
	if out["url"] != "/s/"+pid || !strings.Contains(out["text"].(string), "₹28,000") {
		t.Fatalf("share link: %v", out)
	}
	code, page, h := getPage(t, srv.URL, "/s/"+pid)
	if code != 200 {
		t.Fatalf("share page: %d %s", code, page)
	}
	for _, want := range []string{`property="og:title"`, `property="og:image"`, "₹28,000", "Neha", "/download", "/#p=" + pid, "Battery 86%"} {
		if !strings.Contains(page, want) {
			t.Errorf("share page misses %q", want)
		}
	}
	for _, leak := range []string{"<script>alert(1)", "Sharma", "+919876500901", "9876500901"} {
		if strings.Contains(page, leak) {
			t.Errorf("share page leaks %q", leak)
		}
	}
	if !strings.Contains(h.Get("X-Robots-Tag"), "noindex") {
		t.Errorf("share page should not be indexed: %v", h)
	}

	// the preview image is public for an open listing only
	if code, _, h := getPage(t, srv.URL, "/s/"+pid+"/image"); code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "image/") {
		t.Fatalf("listing preview image: %d %v", code, h)
	}

	// a ready home-food listing is shareable by anyone too
	dish := buyer.must("POST", "/v1/posts", map[string]any{"kind": "dish", "title": "Rajma chawal", "items": []map[string]any{{"name": "Rajma chawal", "price": 90, "qty": 4}},
		"photos": []string{buyer.uploadPNG()}, "cookedAgo": 30, "avail": "2 hours", "veg": "veg", "pickup": true, "delivery": false})["id"].(string)
	seller.must("POST", "/v1/share", map[string]any{"post": dish})
	if code, page, _ := getPage(t, srv.URL, "/s/"+dish); code != 200 || !strings.Contains(page, "Rajma chawal") || !strings.Contains(page, "₹90") {
		t.Fatalf("dish page: %d", code)
	}

	// once sold/removed, the link says so and can't be shared again
	seller.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "close"})
	if code, page, _ := getPage(t, srv.URL, "/s/"+pid); code != 200 || !strings.Contains(page, "no longer available") || strings.Contains(page, "Battery 86%") {
		t.Fatalf("closed listing page: %d", code)
	}
	if code, _, _ := getPage(t, srv.URL, "/s/"+pid+"/image"); code != 404 {
		t.Fatalf("closed listing image: %d", code)
	}
	if code, out := buyer.do("POST", "/v1/share", map[string]any{"post": pid}); code != 409 {
		t.Fatalf("sharing a closed listing: %d %v", code, out)
	}

	// hidden by the admin: the page is gone
	if _, err := testApp.db.Exec(`UPDATE posts SET hidden = true WHERE public_id = $1`, dish); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := getPage(t, srv.URL, "/s/"+dish); code != 404 {
		t.Fatalf("hidden listing page: %d", code)
	}

	// unknown ids and signed-out sharing
	if code, _, _ := getPage(t, srv.URL, "/s/p_doesnotexist1"); code != 404 {
		t.Fatalf("unknown share page: %d", code)
	}
	anon := client("anon")
	if code, _ := anon.do("POST", "/v1/share", map[string]any{"post": pid}); code != 401 {
		t.Fatalf("signed-out share: %d", code)
	}
}

func TestShareRequestsOnlyByOwner(t *testing.T) {
	srv, client := setup(t)
	owner, other := client("owner"), client("other")
	ownerPub := owner.login("+919876500911", 12.9121, 77.6446, "Asha")
	if _, err := testApp.db.Exec(`UPDATE users SET name = 'Asha Verma' WHERE public_id = $1`, ownerPub); err != nil {
		t.Fatal(err)
	}
	other.login("+919876500912", 12.9150, 77.6400, "Ravi")
	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "food", "title": "Dal rice", "details": "less spicy", "price": 150, "plates": 2,
		"until": "Tonight", "drop": map[string]any{"landmark": "Block B, flat 302", "lat": 12.91225, "lng": 77.64470}})["id"].(string)

	if code, out := other.do("POST", "/v1/share", map[string]any{"post": pid}); code != 403 {
		t.Fatalf("a neighbor shared someone's request: %d %v", code, out)
	}
	url := owner.must("POST", "/v1/share", map[string]any{"post": pid})["url"].(string)
	if !strings.HasPrefix(url, "/s/"+pid+"?k=") {
		t.Fatalf("owner link should carry a key: %s", url)
	}
	for _, bad := range []string{"/s/" + pid, "/s/" + pid + "?k=0123456789abcdef0123"} {
		if code, _, _ := getPage(t, srv.URL, bad); code != 404 {
			t.Fatalf("request page opened without the owner's key (%s): %d", bad, code)
		}
	}
	code, page, _ := getPage(t, srv.URL, url)
	if code != 200 || !strings.Contains(page, "Dal rice") || !strings.Contains(page, "₹150") || !strings.Contains(page, "Asha") {
		t.Fatalf("owner-shared request page: %d", code)
	}
	for _, leak := range []string{"Block B", "flat 302", "Verma", "12.91225"} {
		if strings.Contains(page, leak) {
			t.Errorf("request page leaks %q", leak)
		}
	}
	if code, _, _ := getPage(t, srv.URL, "/s/"+pid+"/image"); code != 404 {
		t.Fatalf("requests have no public image: %d", code)
	}

	// a driver's own trip can be shared by the driver only
	trip := owner.must("POST", "/v1/trips", map[string]any{"to": map[string]any{"lat": 12.97, "lng": 77.59, "name": "MG Road Metro"}, "inMin": 30, "detourKm": 3})["id"].(string)
	if code, _ := other.do("POST", "/v1/share", map[string]any{"trip": trip}); code != 404 {
		t.Fatalf("a neighbor shared someone's trip: %d", code)
	}
	turl := owner.must("POST", "/v1/share", map[string]any{"trip": trip})["url"].(string)
	if code, _, _ := getPage(t, srv.URL, "/s/"+trip); code != 404 {
		t.Fatalf("trip page opened without a key: %d", code)
	}
	if code, page, _ := getPage(t, srv.URL, turl); code != 200 || !strings.Contains(page, "MG Road Metro") || !strings.Contains(page, "Asha") {
		t.Fatalf("trip page: %d %s", code, page)
	}
}

func TestDownloadLinkFallsBackToWebsite(t *testing.T) {
	srv, _ := setup(t)
	if code, _, h := getPage(t, srv.URL, "/download"); code != http.StatusFound || h.Get("Location") != "/" {
		t.Fatalf("download without a published release: %d %v", code, h)
	}
}
