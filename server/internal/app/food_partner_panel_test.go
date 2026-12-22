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

// NeighborDoor staff add people to a restaurant's team and take them off again.
func TestRestaurantTeam(t *testing.T) {
	w, client := newFoodWorld(t)
	team := "/v1/admin/food/restaurants/" + w.rest + "/team"
	helper := client("helper")
	helperID := helper.login("+919876500091", foodLat, foodLng, "Helper")
	mine := func(c *tc) int { return len(c.must("GET", "/v1/food/partner/restaurants", nil)["items"].([]any)) }

	// only staff with the permission
	for name, c := range map[string]*tc{"customer": w.customer, "chef": w.chef} {
		if code, _ := c.do("GET", team, nil); code != 403 {
			t.Fatalf("%s read the team: %d", name, code)
		}
		if code, _ := c.do("POST", team, map[string]any{"action": "add", "phone": "+919876500091", "reason": "let me in"}); code != 403 {
			t.Fatalf("%s changed the team: %d", name, code)
		}
	}
	list := w.owner.must("GET", team, nil)["items"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["role"] != "owner" || strings.Contains(list[0].(map[string]any)["contact"].(string), "9876500061") {
		t.Fatalf("team: %v", list)
	}
	chefID := list[0].(map[string]any)["id"].(string)

	for name, b := range map[string]map[string]any{
		"no reason":      {"action": "add", "phone": "+919876500091"},
		"nobody":         {"action": "add", "reason": "listing the menu"},
		"bad phone":      {"action": "add", "phone": "123", "reason": "listing the menu"},
		"unknown person": {"action": "add", "email": "nobody@gmail.com", "reason": "listing the menu"},
		"odd action":     {"action": "promote", "phone": "+919876500091", "reason": "listing the menu"},
	} {
		if code, out := w.owner.do("POST", team, b); code != 400 {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	if mine(helper) != 0 {
		t.Fatal("nothing may have changed yet")
	}
	before := auditCount(t, "food.restaurant.team.add")
	out := w.owner.must("POST", team, map[string]any{"action": "add", "phone": "+919876500091", "reason": "listing the menu"})["items"].([]any)
	if len(out) != 2 || out[1].(map[string]any)["id"] != helperID || out[1].(map[string]any)["role"] != "staff" {
		t.Fatalf("after add: %v", out)
	}
	if auditCount(t, "food.restaurant.team.add") != before+1 {
		t.Fatal("adding to a team is audited")
	}
	if code, out := w.owner.do("POST", team, map[string]any{"action": "add", "phone": "+919876500091", "reason": "again"}); code != 409 || errCode(out) != "on_team" {
		t.Fatalf("twice: %d %v", code, out)
	}
	// the new member can open the restaurant and change its menu
	if mine(helper) != 1 {
		t.Fatal("the new member must see the restaurant")
	}
	helper.must("POST", "/v1/food/partner/restaurants/"+w.rest+"/categories", map[string]any{"name": "Starters"})

	// the owner stays; a member who is taken off loses access at once
	if code, out := w.owner.do("POST", team, map[string]any{"action": "remove", "userId": chefID, "reason": "testing"}); code != 409 || errCode(out) != "is_owner" {
		t.Fatalf("remove the owner: %d %v", code, out)
	}
	if code, _ := w.owner.do("POST", team, map[string]any{"action": "remove", "userId": "u_nobody", "reason": "testing"}); code != 404 {
		t.Fatalf("remove a stranger: %d", code)
	}
	out = w.owner.must("POST", team, map[string]any{"action": "remove", "userId": helperID, "reason": "menu is listed"})["items"].([]any)
	if len(out) != 1 || auditCount(t, "food.restaurant.team.remove") != 1 {
		t.Fatalf("after remove: %v", out)
	}
	if mine(helper) != 0 {
		t.Fatal("a removed member must not see the restaurant")
	}
	if code, _ := helper.do("GET", "/v1/food/partner/restaurants/"+w.rest+"/menu", nil); code != 404 {
		t.Fatalf("removed member read the menu: %d", code)
	}
}

// A live restaurant automatically serves customers within food_settings.max_distance_m by road — no manual
// delivery zone needed — and its team can update the kitchen pin from /partner.
func TestPartnerAutoAreaAndLocation(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	chef := client("chef")
	chef.login("+919876500092", foodLat, foodLng, "Chef")
	customer := client("customer")
	customer.login("+919876500093", foodLat, foodLng, "Asha")
	owner.must("PUT", "/v1/admin/services/food", map[string]any{"enabled": true, "reason": "auto area test"})
	restID, _, itemID := liveRestaurantWithDish(t, owner, chef, "Auto Pizza", "+919876500092")

	// No service_areas row exists, yet a customer near the live restaurant is served automatically.
	nearLat, nearLng := northOf(1000)
	if h := customer.must("GET", fmt.Sprintf("/v1/food/home?lat=%v&lng=%v", nearLat, nearLng), nil); h["served"] != true || len(h["restaurants"].([]any)) != 1 {
		t.Fatalf("near a live restaurant with no manual area: %v", h)
	}
	if g := customer.must("GET", fmt.Sprintf("/v1/food/gallery?lat=%v&lng=%v", nearLat, nearLng), nil); g["served"] != true || len(g["items"].([]any)) != 1 {
		t.Fatalf("gallery near a live restaurant with no manual area: %v", g)
	}
	if code, out := customer.do("POST", "/v1/food/quote", map[string]any{"restaurantId": restID, "lat": nearLat, "lng": nearLng, "lines": []map[string]any{{"itemId": itemID, "qty": 1}}}); code != 200 {
		t.Fatalf("quote near live restaurant: %d %v", code, out)
	}

	// Past 5 km by road (4.2 km straight = 5.46 km road): not served.
	farLat, farLng := northOf(4200)
	if h := customer.must("GET", fmt.Sprintf("/v1/food/home?lat=%v&lng=%v", farLat, farLng), nil); h["served"] != false || len(h["restaurants"].([]any)) != 0 {
		t.Fatalf("outside delivery radius: %v", h)
	}
	if code, out := customer.do("POST", "/v1/food/quote", map[string]any{"restaurantId": restID, "lat": farLat, "lng": farLng, "lines": []map[string]any{{"itemId": itemID, "qty": 1}}}); code != 409 || errCode(out) != "not_served" {
		t.Fatalf("quote outside delivery radius: %d %v", code, out)
	}

	// Permissions and validation for updating the restaurant location from /partner.
	locPath := "/v1/food/partner/restaurants/" + restID + "/location"
	if code, _ := customer.do("PUT", locPath, map[string]any{"lat": 19.076, "lng": 72.8777}); code != 404 {
		t.Fatalf("stranger updated location: %d", code)
	}
	for _, bad := range []map[string]any{
		{"lat": 0, "lng": 0},
		{"lat": 91, "lng": 77.3},
		{"lat": 28.6},
		{"lat": 28.628, "lng": 77.365, "accuracyM": -5},
	} {
		if code, _ := chef.do("PUT", locPath, bad); code != 400 {
			t.Fatalf("bad location %v: %d", bad, code)
		}
	}

	// Move the kitchen to Mumbai: old Noida point stops being served and Mumbai is served at once.
	before := auditCount(t, "food.restaurant.location")
	got := chef.must("PUT", locPath, map[string]any{"lat": 19.076, "lng": 72.8777, "accuracyM": 18})
	if got["lat"] != 19.076 || got["lng"] != 72.8777 || auditCount(t, "food.restaurant.location") != before+1 {
		t.Fatalf("move location: %v", got)
	}
	if h := customer.must("GET", fmt.Sprintf("/v1/food/home?lat=%v&lng=%v", nearLat, nearLng), nil); h["served"] != false {
		t.Fatalf("old point should no longer be served: %v", h)
	}
	if h := customer.must("GET", "/v1/food/home?lat=19.076&lng=72.8777", nil); h["served"] != true || len(h["restaurants"].([]any)) != 1 {
		t.Fatalf("new point should be served automatically: %v", h)
	}

	// Pausing the restaurant removes its automatic coverage.
	owner.must("POST", "/v1/admin/food/restaurants/"+restID+"/status", map[string]any{"to": "paused", "reason": "closed for repair"})
	if h := customer.must("GET", "/v1/food/home?lat=19.076&lng=72.8777", nil); h["served"] != false {
		t.Fatalf("paused restaurant should not serve area: %v", h)
	}
}
