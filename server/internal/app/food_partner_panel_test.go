package app

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The restaurant's own website: its restaurants, logo, earnings and order history.
func TestPartnerPanel(t *testing.T) {
	w, client := newFoodWorld(t)
	base := "/v1/food/partner/restaurants"
	one := base + "/" + w.rest

	mine := w.chef.must("GET", base, nil)["items"].([]any)
	if len(mine) != 1 {
		t.Fatalf("my restaurants: %v", mine)
	}
	if m := mine[0].(map[string]any); m["id"] != w.rest || m["role"] != "owner" || m["logo"] != "" || m["name"] != "Sharma Kitchen" {
		t.Fatalf("my restaurant: %v", m)
	}

	// someone who is not on the team: an empty list, and the same 404 as for an id that does not exist
	if got := w.customer.must("GET", base, nil)["items"].([]any); len(got) != 0 {
		t.Fatalf("a customer runs no restaurant: %v", got)
	}
	for _, path := range []string{"", "/earnings", "/history", "/reels"} {
		if code, _ := w.customer.do("GET", one+path, nil); code != 404 {
			t.Fatalf("customer read %q: %d", path, code)
		}
		if code, _ := w.chef.do("GET", base+"/k_nothere"+path, nil); code != 404 {
			t.Fatalf("unknown restaurant %q: %d", path, code)
		}
	}
	strangerPhoto := w.customer.uploadPNG()
	if code, _ := w.customer.do("PUT", one+"/logo", map[string]any{"photoId": strangerPhoto}); code != 404 {
		t.Fatalf("customer set the logo: %d", code)
	}

	// the logo is the team member's own upload
	if code, _ := w.chef.do("PUT", one+"/logo", map[string]any{"photoId": strangerPhoto}); code != 400 {
		t.Fatalf("someone else's photo as logo: %d", code)
	}
	if code, _ := w.chef.do("PUT", one+"/logo", map[string]any{}); code != 400 {
		t.Fatalf("no photo: %d", code)
	}
	photo := w.chef.uploadPNG()
	if got := w.chef.must("PUT", one+"/logo", map[string]any{"photoId": photo})["logo"]; got != photo {
		t.Fatalf("logo: %v", got)
	}
	w.chef.must("PUT", one+"/logo", map[string]any{"photoId": photo}) // the same picture again is fine
	if got := w.chef.must("GET", one, nil)["restaurant"].(map[string]any)["logo"]; got != photo {
		t.Fatalf("logo on the profile: %v", got)
	}
	if code, _ := w.customer.do("GET", "/v1/uploads/"+photo, nil); code != 200 {
		t.Fatalf("a logo is a public picture: %d", code)
	}
	if got := w.chef.must("PUT", one+"/logo", map[string]any{"photoId": ""})["logo"]; got != "" {
		t.Fatalf("logo removed: %v", got)
	}

	// nothing earned yet
	if tot := w.chef.must("GET", one+"/earnings", nil)["totals"].(map[string]any); tot["orders"] != float64(0) || tot["netPaise"] != float64(0) {
		t.Fatalf("empty earnings: %v", tot)
	}

	// one delivered order and one the kitchen rejected
	rider := w.rider(client, "Ravi", "+919876500081", 300)
	delivered, _ := w.placeAndPay("panel-order-0001")
	w.deliver(delivered, rider)
	rejected, _ := w.placeAndPay("panel-order-0002")
	if code, out := w.partner(rejected, "reject", "Out of gas"); code != 200 {
		t.Fatalf("reject: %d %v", code, out)
	}

	today := time.Now().In(ist).Format("2006-01-02")
	earn := w.chef.must("GET", one+"/earnings", nil)
	tot := earn["totals"].(map[string]any)
	if tot["orders"] != float64(1) || tot["foodPaise"] != float64(18900) || tot["netPaise"] != float64(15109) || tot["deductedPaise"] != float64(3791) {
		t.Fatalf("earnings: %v", tot)
	}
	days := earn["days"].([]any)
	if len(days) != 1 || days[0].(map[string]any)["date"] != today || days[0].(map[string]any)["netPaise"] != float64(15109) {
		t.Fatalf("days: %v", days)
	}
	yesterday := time.Now().In(ist).AddDate(0, 0, -1).Format("2006-01-02")
	if tot := w.chef.must("GET", one+"/earnings?from="+yesterday+"&to="+yesterday, nil)["totals"].(map[string]any); tot["orders"] != float64(0) {
		t.Fatalf("yesterday: %v", tot)
	}
	for _, q := range []string{"?from=" + today + "&to=" + yesterday, "?from=2026-01-01&to=2026-06-30", "?from=yesterday", "?to=2026-13-40"} {
		for _, path := range []string{"/earnings", "/history"} {
			if code, _ := w.chef.do("GET", one+path+q, nil); code != 400 {
				t.Fatalf("%s%s: %d", path, q, code)
			}
		}
	}

	hist := w.chef.must("GET", one+"/history", nil)
	items := hist["items"].([]any)
	if len(items) != 2 || hist["next"] != "" {
		t.Fatalf("history: %v", hist)
	}
	first, second := items[0].(map[string]any), items[1].(map[string]any)
	if first["id"] != rejected || first["status"] != "rejected" || first["youGetPaise"] != float64(0) || first["cancelReason"] != "Out of gas" {
		t.Fatalf("rejected order: %v", first)
	}
	if second["id"] != delivered || second["status"] != "delivered" || second["youGetPaise"] != float64(15109) || second["customer"] != "Asha" {
		t.Fatalf("delivered order: %v", second)
	}
	if len(second["items"].([]any)) != 1 || second["closedAt"] == nil {
		t.Fatalf("delivered order lines: %v", second)
	}
	for _, private := range []string{"address", "phone", "bill", "deliveryOtp", "toPayPaise", "customerPhone"} {
		if _, has := second[private]; has {
			t.Fatalf("the kitchen must not get %q", private)
		}
	}
	if got := w.chef.must("GET", one+"/history?from="+yesterday+"&to="+yesterday, nil)["items"].([]any); len(got) != 0 {
		t.Fatalf("yesterday's history: %v", got)
	}
	// pages: the cursor is the order number
	var number int64
	if err := testApp.db.QueryRow(`SELECT number FROM food_orders WHERE public_id = $1`, rejected).Scan(&number); err != nil {
		t.Fatal(err)
	}
	older := w.chef.must("GET", fmt.Sprintf("%s/history?after=%d", one, number), nil)["items"].([]any)
	if len(older) != 1 || older[0].(map[string]any)["id"] != delivered {
		t.Fatalf("older page: %v", older)
	}

	if got := w.chef.must("GET", one+"/reels", nil)["items"].([]any); len(got) != 0 {
		t.Fatalf("reels: %v", got)
	}
}

// The restaurant's page is served at /partner with its own policy: nothing from outside, pictures only from this server.
func TestPartnerPageIsServed(t *testing.T) {
	srv, _ := setup(t)
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "partner.html")) // the real page
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(testApp.cfg.WebDir, "partner.html"), page, 0o644); err != nil {
		t.Fatal(err)
	}
	code, body, h := getPage(t, srv.URL, "/partner")
	if code != 200 || !strings.Contains(body, "NeighborDoor Partner") || !strings.Contains(body, "noindex") || h.Get("Cache-Control") != "no-cache" {
		t.Fatalf("/partner page: %d %v", code, h)
	}
	csp := h.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "connect-src 'self'", "img-src 'self' blob:", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("/partner policy misses %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "http") {
		t.Fatalf("/partner policy allows an outside domain: %s", csp)
	}
	// the page itself is public; everything it shows needs a login
	if code, _ := (&tc{t: t, srv: srv, c: &http.Client{}}).do("GET", "/v1/food/partner/restaurants", nil); code != 401 {
		t.Fatalf("restaurants without a login: %d", code)
	}
}

// A restaurant's owner who signed up with Google has no phone number on the account: staff name them by email.
func TestRestaurantOwnerByGoogleEmail(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	chef := client("chef")
	chef.login("+919876500061", foodLat, foodLng, "Chef")
	if _, err := testApp.db.Exec(`UPDATE users SET email = 'Chef.Sharma@gmail.com' WHERE phone = '+919876500061'`); err != nil {
		t.Fatal(err)
	}
	body := func(extra map[string]any) map[string]any {
		b := map[string]any{"name": "Sharma Kitchen", "address": "Shop 4, C Block Market, Sector 62", "lat": foodLat, "lng": foodLng, "commissionBps": 1500}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	for name, b := range map[string]map[string]any{
		"nobody named":            body(nil),
		"unknown email":           body(map[string]any{"ownerEmail": "nobody@gmail.com", "phone": "+919876500063"}),
		"email, no kitchen phone": body(map[string]any{"ownerEmail": "chef.sharma@gmail.com"}),
		"bad owner phone":         body(map[string]any{"ownerPhone": "12345", "ownerEmail": "chef.sharma@gmail.com", "phone": "+919876500063"}),
	} {
		if code, out := owner.do("POST", "/v1/admin/food/restaurants", b); code != 400 {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	out := owner.must("POST", "/v1/admin/food/restaurants", body(map[string]any{"ownerEmail": " chef.sharma@GMAIL.com ", "phone": "+919876500063"}))
	if out["status"] != "draft" || out["phone"] != "+919876500063" {
		t.Fatalf("created: %v", out)
	}
	mine := chef.must("GET", "/v1/food/partner/restaurants", nil)["items"].([]any)
	if len(mine) != 1 || mine[0].(map[string]any)["id"] != out["id"] || mine[0].(map[string]any)["role"] != "owner" {
		t.Fatalf("the Google owner runs the restaurant: %v", mine)
	}
}
