package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// Food v1, plan 1 (foundation): switches, settings, restaurants, menu, browse and quote.

const (
	foodLat, foodLng = 28.6280, 77.3649 // Noida Sector 62
	ownerPhone       = "+919999900001"
)

// foodOwner logs the one Owner in (login leaves the admin panel unlocked) and returns their client.
func foodOwner(t *testing.T, client func(string) *tc) *tc {
	t.Helper()
	testApp.cfg.OwnerPhones = []string{ownerPhone}
	owner := client("owner")
	owner.login(ownerPhone, foodLat, foodLng, "Owner")
	return owner
}

// makeStaff turns a logged-in user into NeighborDoor staff with the given scope and unlocks their panel.
func makeStaff(t *testing.T, c *tc, userID, scope string) {
	t.Helper()
	if _, err := testApp.db.Exec(`UPDATE users SET role = 'admin', admin_scope = $2 WHERE public_id = $1`, userID, scope); err != nil {
		t.Fatal(err)
	}
	c.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
}

func foodOn(t *testing.T, owner *tc) {
	t.Helper()
	owner.must("PUT", "/v1/admin/services/food", map[string]any{"enabled": true, "reason": "closed beta starts"})
	owner.must("POST", "/v1/admin/food/areas", map[string]any{"name": "Sector 62", "lat": foodLat, "lng": foodLng, "radiusM": 6000, "reason": "launch area"})
}

// draftRestaurant creates a restaurant owned by the given (already signed-up) phone and returns its id.
func draftRestaurant(t *testing.T, owner *tc, name, phone string) string {
	t.Helper()
	out := owner.must("POST", "/v1/admin/food/restaurants", map[string]any{"name": name, "address": "Shop 4, C Block Market, Sector 62",
		"lat": foodLat, "lng": foodLng, "commissionBps": 1700, "ownerPhone": phone})
	if out["status"] != "draft" || out["isOpen"] != false {
		t.Fatalf("a new restaurant must start as a closed draft: %v", out)
	}
	return out["id"].(string)
}

// liveRestaurantWithDish takes a restaurant all the way to live and open, with one ₹189 dish.
func liveRestaurantWithDish(t *testing.T, owner, partner *tc, name, phone string) (restID, catID, itemID string) {
	t.Helper()
	restID = draftRestaurant(t, owner, name, phone)
	base := "/v1/admin/food/restaurants/" + restID
	owner.must("POST", base+"/inspection", map[string]any{"passed": true, "checklist": map[string]any{"cleanKitchen": true}})
	owner.must("POST", base+"/status", map[string]any{"to": "live", "reason": "inspection passed"})
	p := "/v1/food/partner/restaurants/" + restID
	catID = partner.must("POST", p+"/categories", map[string]any{"name": "Mains"})["id"].(string)
	itemID = partner.must("POST", p+"/items", map[string]any{"categoryId": catID, "name": "Paneer Butter Masala", "pricePaise": 18900,
		"isVeg": true, "portion": "300 g · serves 1"})["id"].(string)
	partner.must("PUT", p+"/open", map[string]any{"open": true})
	return
}

func auditCount(t *testing.T, action string) int {
	t.Helper()
	var n int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = $1`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFoodMigrationSeedsAndConstraints(t *testing.T) {
	setup(t)
	db := testApp.db
	rows, err := db.Query(`SELECT key, enabled FROM services`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	on := map[string]bool{}
	for rows.Next() {
		var k string
		var v bool
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		on[k] = v
	}
	// Production must not change when this migration runs: existing sections stay on, food starts off.
	for _, k := range []string{"bike", "oldfood", "rent", "market", "bazaar", "store"} {
		if !on[k] {
			t.Fatalf("service %q must be seeded on: %v", k, on)
		}
	}
	if v, seeded := on["food"]; !seeded || v {
		t.Fatalf("food must be seeded off: %v", on)
	}
	s, err := loadFoodSettings(context.Background(), db, false)
	if err != nil {
		t.Fatal(err)
	}
	if s.PlatformFeePaise != 1100 || s.PlatformGSTBps != 1800 || s.BaseDeliveryPaise != 3000 || s.BaseDistanceM != 3000 || s.PerKmPaise != 800 ||
		s.MaxDistanceM != 5000 || s.CommissionCapBps != 1700 || s.CommissionGSTBps != 1800 || s.ReelShareNum != 4 || s.ReelShareDen != 17 ||
		s.DefaultFoodGSTBps != 500 || s.OrdersPaused {
		t.Fatalf("wrong default settings: %+v", s)
	}
	// The database itself refuses what the code must never write.
	for name, q := range map[string]string{
		"commission over 17%":       `INSERT INTO restaurants (public_id, name, address, loc, commission_bps) VALUES ('k_x', 'Test Kitchen', 'Some address', ST_SetSRID(ST_MakePoint(77.3, 28.6), 4326)::geography, 1701)`,
		"cap over 17%":              `UPDATE food_settings SET commission_cap_bps = 1701`,
		"second settings row":       `INSERT INTO food_settings (id) VALUES (2)`,
		"max below base":            `UPDATE food_settings SET max_distance_m = 1000`,
		"unknown restaurant status": `INSERT INTO restaurants (public_id, name, address, loc, commission_bps, status) VALUES ('k_y', 'Test Kitchen', 'Some address', ST_SetSRID(ST_MakePoint(77.3, 28.6), 4326)::geography, 1000, 'open')`,
	} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("the database accepted: %s", name)
		}
	}
}

func TestServiceSwitches(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	customer, support := client("customer"), client("support")
	customer.login("+919876500011", foodLat, foodLng, "Asha")
	makeStaff(t, support, support.login("+919876500012", foodLat, foodLng, "Support"), "support")

	if s := customer.must("GET", "/v1/auth/config", nil)["services"].(map[string]any); s["food"] != false || s["bike"] != true {
		t.Fatalf("auth config must list the switches: %v", s)
	}
	home := fmt.Sprintf("/v1/food/home?lat=%v&lng=%v", foodLat, foodLng)
	if code, out := customer.do("GET", home, nil); code != 503 || errCode(out) != "service_off" {
		t.Fatalf("food is off, expected 503 service_off, got %d %v", code, out)
	}
	if code, out := customer.do("POST", "/v1/food/quote", map[string]any{}); code != 503 || errCode(out) != "service_off" {
		t.Fatalf("quote while off: %d %v", code, out)
	}
	on := map[string]any{"enabled": true, "reason": "closed beta starts"}
	if code, _ := customer.do("PUT", "/v1/admin/services/food", on); code != 403 {
		t.Fatalf("a customer switched a service: %d", code)
	}
	if code, _ := support.do("PUT", "/v1/admin/services/food", on); code != 403 {
		t.Fatalf("support staff switched a service: %d", code)
	}
	if code, _ := support.do("GET", "/v1/admin/services", nil); code != 403 {
		t.Fatalf("support staff read the switches: %d", code)
	}
	if code, _ := owner.do("PUT", "/v1/admin/services/food", map[string]any{"enabled": true}); code != 400 {
		t.Fatalf("a switch without a reason was accepted: %d", code)
	}
	if code, _ := owner.do("PUT", "/v1/admin/services/food", map[string]any{"reason": "closed beta starts"}); code != 400 {
		t.Fatalf("a switch without a value was accepted: %d", code)
	}
	if code, _ := owner.do("PUT", "/v1/admin/services/nosuch", on); code != 404 {
		t.Fatalf("unknown service: %d", code)
	}
	// A switch the server does not enforce yet must not pretend to work.
	if code, out := owner.do("PUT", "/v1/admin/services/bike", map[string]any{"enabled": false, "reason": "food only now"}); code != 409 || errCode(out) != "not_ready" {
		t.Fatalf("an unenforced switch was accepted: %d %v", code, out)
	}
	if s := customer.must("GET", "/v1/auth/config", nil)["services"].(map[string]any); s["bike"] != true {
		t.Fatalf("a refused switch changed: %v", s)
	}
	if n := auditCount(t, "service.set"); n != 0 {
		t.Fatalf("refused changes were audited: %d", n)
	}
	owner.must("PUT", "/v1/admin/services/food", on)
	// The change is visible at once, not after the cache expires.
	if out := customer.must("GET", home, nil); out["served"] != false {
		t.Fatalf("no area exists yet, so nowhere is served: %v", out)
	}
	if s := owner.must("GET", "/v1/admin/services", nil)["services"].(map[string]any); s["food"] != true {
		t.Fatalf("admin list: %v", s)
	}
	if n := auditCount(t, "service.set"); n != 1 {
		t.Fatalf("expected one audit row, got %d", n)
	}
	owner.must("PUT", "/v1/admin/services/food", map[string]any{"enabled": false, "reason": "pausing the beta"})
	if code, _ := customer.do("GET", home, nil); code != 503 {
		t.Fatalf("food was switched off again but still answers: %d", code)
	}
}

func TestFoodSettingsAdmin(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	ops := client("ops")
	makeStaff(t, ops, ops.login("+919876500021", foodLat, foodLng, "Ops"), "operations")

	if code, _ := ops.do("GET", "/v1/admin/food/settings", nil); code != 403 {
		t.Fatalf("operations staff read money settings: %d", code)
	}
	if code, _ := ops.do("PUT", "/v1/admin/food/settings", map[string]any{"perKmPaise": 100, "reason": "cheaper rides"}); code != 403 {
		t.Fatalf("operations staff changed money settings: %d", code)
	}
	if s := owner.must("GET", "/v1/admin/food/settings", nil); s["platformFeePaise"] != float64(1100) || s["commissionCapBps"] != float64(1700) {
		t.Fatalf("defaults: %v", s)
	}
	for name, body := range map[string]map[string]any{
		"no reason":             {"perKmPaise": 900},
		"cap over 17%":          {"commissionCapBps": 1701, "reason": "testing the cap"},
		"negative fee":          {"platformFeePaise": -1, "reason": "testing the fee"},
		"max below base":        {"maxDistanceM": 2000, "reason": "testing distance"},
		"reel share over whole": {"reelShareNum": 18, "reason": "testing the share"},
		"zero denominator":      {"reelShareDen": 0, "reason": "testing the share"},
		"gst over 28%":          {"platformGstBps": 2801, "reason": "testing tax"},
		"nothing changes":       {"perKmPaise": 800, "reason": "same value"},
		"unknown field":         {"perKmPaisa": 900, "reason": "a typo"},
	} {
		if code, out := owner.do("PUT", "/v1/admin/food/settings", body); code != 400 {
			t.Fatalf("%s: expected 400, got %d %v", name, code, out)
		}
	}
	if n := auditCount(t, "food.settings"); n != 0 {
		t.Fatalf("refused changes were audited: %d", n)
	}
	s := owner.must("PUT", "/v1/admin/food/settings", map[string]any{"perKmPaise": 900, "reason": "fuel got costlier"})
	if s["perKmPaise"] != float64(900) || s["platformFeePaise"] != float64(1100) || s["maxDistanceM"] != float64(5000) {
		t.Fatalf("only the sent field may change: %v", s)
	}
	var before, after float64
	if err := testApp.db.QueryRow(`SELECT (detail->'before'->>'perKmPaise')::float8, (detail->'after'->>'perKmPaise')::float8
		FROM audit_log WHERE action = 'food.settings'`).Scan(&before, &after); err != nil {
		t.Fatal(err)
	}
	if before != 800 || after != 900 {
		t.Fatalf("audit must hold before and after: %v → %v", before, after)
	}
}

func TestRestaurantLifecycle(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	partner, ops, support, customer := client("partner"), client("ops"), client("support"), client("customer")
	partner.login("+919876500031", foodLat, foodLng, "Chef")
	makeStaff(t, ops, ops.login("+919876500032", foodLat, foodLng, "Ops"), "operations")
	makeStaff(t, support, support.login("+919876500033", foodLat, foodLng, "Support"), "support")
	customer.login("+919876500034", foodLat, foodLng, "Asha")

	good := func() map[string]any {
		return map[string]any{"name": "Sharma Kitchen", "address": "Shop 4, C Block Market, Sector 62", "lat": foodLat, "lng": foodLng,
			"commissionBps": 1500, "ownerPhone": "+919876500031"}
	}
	for name, change := range map[string]func(map[string]any){
		"commission over the cap": func(m map[string]any) { m["commissionBps"] = 1701 },
		"negative commission":     func(m map[string]any) { m["commissionBps"] = -1 },
		"no commission":           func(m map[string]any) { delete(m, "commissionBps") },
		"owner never signed up":   func(m map[string]any) { m["ownerPhone"] = "+919876599999" },
		"no owner phone":          func(m map[string]any) { delete(m, "ownerPhone") },
		"no name":                 func(m map[string]any) { m["name"] = " " },
		"location at 0,0":         func(m map[string]any) { m["lat"], m["lng"] = 0, 0 },
		"location off the planet": func(m map[string]any) { m["lat"] = 120 },
		"cooking time too short":  func(m map[string]any) { m["prepMinutes"] = 1 },
		"minimum order too large": func(m map[string]any) { m["minOrderPaise"] = 500001 },
	} {
		body := good()
		change(body)
		if code, out := owner.do("POST", "/v1/admin/food/restaurants", body); code != 400 {
			t.Fatalf("%s: expected 400, got %d %v", name, code, out)
		}
	}
	for name, c := range map[string]*tc{"customer": customer, "support": support, "partner": partner} {
		if code, _ := c.do("POST", "/v1/admin/food/restaurants", good()); code != 403 {
			t.Fatalf("%s created a restaurant: %d", name, code)
		}
		if code, _ := c.do("GET", "/v1/admin/food/restaurants", nil); code != 403 {
			t.Fatalf("%s listed restaurants: %d", name, code)
		}
	}
	var n int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM restaurants`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("refused requests left %d restaurants behind (%v)", n, err)
	}

	// Operations staff run restaurants day to day.
	id := ops.must("POST", "/v1/admin/food/restaurants", good())["id"].(string)
	base := "/v1/admin/food/restaurants/" + id
	status := func(c *tc, to string) (int, map[string]any) {
		return c.do("POST", base+"/status", map[string]any{"to": to, "reason": "lifecycle test"})
	}
	if code, out := status(owner, "live"); code != 409 || errCode(out) != "not_inspected" {
		t.Fatalf("a kitchen nobody visited went live: %d %v", code, out)
	}
	if code, out := partner.do("PUT", "/v1/food/partner/restaurants/"+id+"/open", map[string]any{"open": true}); code != 409 || errCode(out) != "not_live" {
		t.Fatalf("a draft restaurant opened: %d %v", code, out)
	}
	if code, _ := owner.do("POST", base+"/inspection", map[string]any{"note": "forgot the result"}); code != 400 {
		t.Fatalf("an inspection without a result was saved: %d", code)
	}
	if out := owner.must("POST", base+"/inspection", map[string]any{"passed": false, "note": "dirty floor"}); out["status"] != "draft" {
		t.Fatalf("a failed inspection moved the restaurant: %v", out)
	}
	if code, out := status(owner, "live"); code != 409 || errCode(out) != "not_inspected" {
		t.Fatalf("live after a failed inspection: %d %v", code, out)
	}
	if code, _ := support.do("POST", base+"/inspection", map[string]any{"passed": true}); code != 403 {
		t.Fatalf("support staff passed an inspection: %d", code)
	}
	if out := ops.must("POST", base+"/inspection", map[string]any{"passed": true, "checklist": map[string]any{"cleanKitchen": true, "fssaiOnWall": true}}); out["status"] != "inspected" {
		t.Fatalf("a passed inspection must move draft to inspected: %v", out)
	}
	// The latest visit decides: a failed re-inspection keeps the kitchen off the app until it passes again.
	owner.must("POST", base+"/inspection", map[string]any{"passed": false, "note": "pests found on the second visit"})
	if code, out := status(owner, "live"); code != 409 || errCode(out) != "not_inspected" {
		t.Fatalf("live after a failed re-inspection: %d %v", code, out)
	}
	owner.must("POST", base+"/inspection", map[string]any{"passed": true})
	if _, err := testApp.db.Exec(`UPDATE restaurant_inspections SET passed = true`); err == nil {
		t.Fatal("inspection history was rewritten")
	}
	if _, err := testApp.db.Exec(`DELETE FROM restaurant_inspections`); err == nil {
		t.Fatal("inspection history was deleted")
	}
	if code, _ := owner.do("POST", base+"/status", map[string]any{"to": "live"}); code != 400 {
		t.Fatalf("a status change without a reason was accepted: %d", code)
	}
	if code, _ := status(customer, "live"); code != 403 {
		t.Fatalf("a customer changed a status: %d", code)
	}
	if code, out := status(owner, "live"); code != 200 || out["status"] != "live" || out["isOpen"] != false {
		t.Fatalf("going live: %d %v", code, out)
	}
	partner.must("PUT", "/v1/food/partner/restaurants/"+id+"/open", map[string]any{"open": true})
	// Pausing must also close the kitchen, or a paused restaurant would keep taking orders when resumed.
	if code, out := status(owner, "paused"); code != 200 || out["isOpen"] != false {
		t.Fatalf("pausing left the kitchen open: %d %v", code, out)
	}
	for _, to := range []string{"draft", "inspected", "paused", "nonsense", ""} {
		if code, out := status(owner, to); code != 409 || errCode(out) != "wrong_step" {
			t.Fatalf("paused → %q: expected 409 wrong_step, got %d %v", to, code, out)
		}
	}
	if code, _ := status(owner, "closed"); code != 200 {
		t.Fatalf("closing: %d", code)
	}
	if code, out := status(owner, "live"); code != 409 {
		t.Fatalf("a closed restaurant reopened: %d %v", code, out)
	}
	if code, out := owner.do("POST", base+"/inspection", map[string]any{"passed": true}); code != 409 {
		t.Fatalf("a closed restaurant was inspected: %d %v", code, out)
	}

	// Editing: reason required, the cap is the current cap, and what was not sent stays.
	id2 := draftRestaurant(t, owner, "Second Kitchen", "+919876500031")
	base2 := "/v1/admin/food/restaurants/" + id2
	if code, _ := owner.do("PATCH", base2, map[string]any{"commissionBps": 1200}); code != 400 {
		t.Fatalf("an edit without a reason was accepted: %d", code)
	}
	out := owner.must("PATCH", base2, map[string]any{"commissionBps": 1200, "reason": "negotiated rate"})
	if out["commissionBps"] != float64(1200) || out["name"] != "Second Kitchen" {
		t.Fatalf("partial edit: %v", out)
	}
	owner.must("PUT", "/v1/admin/food/settings", map[string]any{"commissionCapBps": 1000, "reason": "launch offer for restaurants"})
	if code, _ := owner.do("PATCH", base2, map[string]any{"commissionBps": 1100, "reason": "above the new cap"}); code != 400 {
		t.Fatalf("commission above the lowered cap was accepted: %d", code)
	}
	// A restaurant left above a lowered cap can still be edited; only its rate may not stay above the cap.
	if out := owner.must("PATCH", base2, map[string]any{"name": "Second Kitchen (Sector 62)", "reason": "clearer name"}); out["commissionBps"] != float64(1200) {
		t.Fatalf("an unrelated edit changed the commission: %v", out)
	}
	if code, _ := owner.do("PATCH", "/v1/admin/food/restaurants/k_doesnotexist", map[string]any{"name": "Ghost", "reason": "no such row"}); code != 404 {
		t.Fatalf("editing a missing restaurant: %d", code)
	}

	list := owner.must("GET", "/v1/admin/food/restaurants", nil)["items"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["id"] != id2 {
		t.Fatalf("list must be newest first: %v", list)
	}
	if closed := owner.must("GET", "/v1/admin/food/restaurants?status=closed", nil)["items"].([]any); len(closed) != 1 || closed[0].(map[string]any)["id"] != id {
		t.Fatalf("status filter: %v", closed)
	}
	if older := owner.must("GET", "/v1/admin/food/restaurants?after="+id2, nil)["items"].([]any); len(older) != 1 || older[0].(map[string]any)["id"] != id {
		t.Fatalf("paging: %v", older)
	}
	if code, _ := owner.do("GET", "/v1/admin/food/restaurants?status=nonsense", nil); code != 400 {
		t.Fatalf("unknown status filter: %d", code)
	}
	for action, want := range map[string]int{"food.restaurant.create": 2, "food.restaurant.inspect": 4, "food.restaurant.status": 3, "food.restaurant.update": 2} {
		if got := auditCount(t, action); got != want {
			t.Fatalf("audit rows for %s: got %d, want %d", action, got, want)
		}
	}
}

func TestMenuAndRestaurantIsolation(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	chefA, chefB, stranger := client("chefA"), client("chefB"), client("stranger")
	chefA.login("+919876500041", foodLat, foodLng, "ChefA")
	chefB.login("+919876500042", foodLat, foodLng, "ChefB")
	stranger.login("+919876500043", foodLat, foodLng, "Stranger")

	// The food switch is still off: restaurants set their menus up before launch.
	restA, catA, itemA := liveRestaurantWithDish(t, owner, chefA, "Kitchen A", "+919876500041")
	restB, catB, itemB := liveRestaurantWithDish(t, owner, chefB, "Kitchen B", "+919876500042")
	pA, pB := "/v1/food/partner/restaurants/"+restA, "/v1/food/partner/restaurants/"+restB

	dish := func() map[string]any {
		return map[string]any{"categoryId": catA, "name": "Dal Tadka", "pricePaise": 12000, "isVeg": true, "portion": "250 g · serves 1"}
	}
	for name, change := range map[string]func(map[string]any){
		"no portion":                 func(m map[string]any) { delete(m, "portion") },
		"blank portion":              func(m map[string]any) { m["portion"] = "  " },
		"price under ₹1":             func(m map[string]any) { m["pricePaise"] = 99 },
		"negative price":             func(m map[string]any) { m["pricePaise"] = -18900 },
		"price over ₹50,000":         func(m map[string]any) { m["pricePaise"] = 5_000_001 },
		"veg not stated":             func(m map[string]any) { delete(m, "isVeg") },
		"no category":                func(m map[string]any) { delete(m, "categoryId") },
		"another kitchen's category": func(m map[string]any) { m["categoryId"] = catB },
		"sets its own tax rate":      func(m map[string]any) { m["gstBps"] = 0 },
		"seven photos":               func(m map[string]any) { m["photos"] = []string{"a", "b", "c", "d", "e", "f", "g"} },
		"a photo that is not theirs": func(m map[string]any) { m["photos"] = []string{strings.Repeat("a", 32)} },
		"bad tag":                    func(m map[string]any) { m["tags"] = []string{"<script>"} },
		"sets its own commission":    func(m map[string]any) { m["commissionBps"] = 0 },
	} {
		body := dish()
		change(body)
		if code, out := chefA.do("POST", pA+"/items", body); code != 400 {
			t.Fatalf("%s: expected 400, got %d %v", name, code, out)
		}
	}
	if code, out := chefA.do("POST", pA+"/items", map[string]any{"categoryId": catA, "name": "Dal Tadka", "pricePaise": 12000, "isVeg": true}); code != 400 ||
		!strings.Contains(fmt.Sprint(out), "how much they get") {
		t.Fatalf("the portion message must tell the cook what to write: %d %v", code, out)
	}
	dal := chefA.must("POST", pA+"/items", dish())
	if dal["commissionBps"] != nil || dal["gstBps"] != float64(500) || dal["available"] != true {
		t.Fatalf("new dish: %v", dal)
	}
	dalID := dal["id"].(string)

	// Nobody outside a restaurant's team can see or touch its menu; the answer never reveals that it exists.
	for name, c := range map[string]*tc{"another restaurant's owner": chefB, "a stranger": stranger, "the app owner (not on the team)": owner} {
		for _, call := range []struct {
			method, path string
			body         any
		}{
			{"GET", pA + "/menu", nil},
			{"POST", pA + "/categories", map[string]any{"name": "Hacked"}},
			{"POST", pA + "/items", dish()},
			{"PATCH", pA + "/items/" + itemA, map[string]any{"pricePaise": 100}},
			{"PUT", pA + "/items/" + itemA + "/available", map[string]any{"available": false}},
			{"DELETE", pA + "/items/" + itemA, nil},
			{"PUT", pA + "/open", map[string]any{"open": false}},
		} {
			if code, out := c.do(call.method, call.path, call.body); code != 404 {
				t.Fatalf("%s: %s %s → %d %v, expected 404", name, call.method, call.path, code, out)
			}
		}
	}
	// A real team member still cannot reach another kitchen's dish through their own restaurant's URL.
	if code, _ := chefB.do("PATCH", pB+"/items/"+itemA, map[string]any{"pricePaise": 100}); code != 404 {
		t.Fatalf("kitchen B edited kitchen A's dish through its own URL: %d", code)
	}
	if code, _ := chefB.do("DELETE", pB+"/items/"+itemA, nil); code != 404 {
		t.Fatalf("kitchen B archived kitchen A's dish: %d", code)
	}
	if code, _ := chefB.do("PUT", pB+"/items/"+itemA+"/available", map[string]any{"available": false}); code != 404 {
		t.Fatalf("kitchen B switched kitchen A's dish off: %d", code)
	}
	var price int64
	var available bool
	if err := testApp.db.QueryRow(`SELECT price_paise, available FROM menu_items WHERE public_id = $1 AND archived_at IS NULL`, itemA).Scan(&price, &available); err != nil || price != 18900 || !available {
		t.Fatalf("kitchen A's dish changed: price %d available %v (%v)", price, available, err)
	}

	// Editing keeps what was not sent, and validates the whole dish again.
	edited := chefA.must("PATCH", pA+"/items/"+dalID, map[string]any{"pricePaise": 13000, "tags": []string{"Dal", " comfort "}})
	if edited["pricePaise"] != float64(13000) || edited["portion"] != "250 g · serves 1" || fmt.Sprint(edited["tags"]) != "[dal comfort]" {
		t.Fatalf("edit: %v", edited)
	}
	if code, _ := chefA.do("PATCH", pA+"/items/"+dalID, map[string]any{"portion": ""}); code != 400 {
		t.Fatalf("an edit removed the portion: %d", code)
	}
	if code, _ := chefA.do("PATCH", pA+"/items/"+dalID, map[string]any{"categoryId": catB}); code != 400 {
		t.Fatalf("a dish moved into another kitchen's category: %d", code)
	}
	if code, _ := chefA.do("PATCH", pA+"/items/"+dalID, map[string]any{"commissionBps": 0}); code != 400 {
		t.Fatalf("a restaurant set its own commission: %d", code)
	}
	if code, _ := chefA.do("PATCH", pA+"/items/"+dalID, map[string]any{"gstBps": 0}); code != 400 {
		t.Fatalf("a restaurant set its own tax rate: %d", code)
	}

	// Commission per dish: staff only, never above the cap, always with a reason.
	adminItem := "/v1/admin/food/restaurants/" + restA + "/items/" + dalID + "/commission"
	if code, _ := chefA.do("PATCH", adminItem, map[string]any{"commissionBps": 0, "reason": "my own dish"}); code != 403 {
		t.Fatalf("a restaurant reached the staff commission endpoint: %d", code)
	}
	if code, _ := owner.do("PATCH", adminItem, map[string]any{"commissionBps": 1701, "reason": "over the cap"}); code != 400 {
		t.Fatalf("dish commission above 17%%: %d", code)
	}
	if code, _ := owner.do("PATCH", adminItem, map[string]any{"commissionBps": 1200}); code != 400 {
		t.Fatalf("dish commission without a reason: %d", code)
	}
	if code, _ := owner.do("PATCH", "/v1/admin/food/restaurants/"+restB+"/items/"+dalID+"/commission", map[string]any{"commissionBps": 1200, "reason": "wrong restaurant"}); code != 404 {
		t.Fatalf("a dish was reached through the wrong restaurant: %d", code)
	}
	if out := owner.must("PATCH", adminItem, map[string]any{"commissionBps": 1200, "reason": "low margin dish"}); out["commissionBps"] != float64(1200) {
		t.Fatalf("dish commission: %v", out)
	}
	if out := owner.must("PATCH", adminItem, map[string]any{"commissionBps": nil, "reason": "back to the restaurant rate"}); out["commissionBps"] != nil {
		t.Fatalf("clearing the dish commission: %v", out)
	}
	owner.must("PATCH", adminItem, map[string]any{"commissionBps": 1200, "reason": "low margin dish"})

	// The team sees commission; customers never do.
	foodOn(t, owner)
	menu := chefA.must("GET", pA+"/menu", nil)
	if !strings.Contains(fmt.Sprint(menu), "commissionBps") {
		t.Fatalf("the restaurant's own menu must show commission: %v", menu)
	}
	public := stranger.must("GET", "/v1/food/restaurants/"+restA, nil)
	if s := fmt.Sprint(public); strings.Contains(s, "ommission") || strings.Contains(s, "gst") || strings.Contains(s, "fssai") {
		t.Fatalf("the customer view leaks private fields: %v", public)
	}
	if cats := public["categories"].([]any); len(cats) != 1 || len(cats[0].(map[string]any)["items"].([]any)) != 2 {
		t.Fatalf("customer menu: %v", public)
	}

	// Availability and archive.
	chefA.must("PUT", pA+"/items/"+dalID+"/available", map[string]any{"available": false})
	if code, _ := chefA.do("PUT", pA+"/items/"+dalID+"/available", map[string]any{}); code != 400 {
		t.Fatalf("availability without a value: %d", code)
	}
	chefA.must("DELETE", pA+"/items/"+dalID, nil)
	if code, _ := chefA.do("DELETE", pA+"/items/"+dalID, nil); code != 404 {
		t.Fatalf("archiving twice: %d", code)
	}
	if code, _ := stranger.do("GET", "/v1/food/items/"+dalID, nil); code != 404 {
		t.Fatalf("an archived dish is still public: %d", code)
	}
	var kept int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM menu_items WHERE public_id = $1 AND archived_at IS NOT NULL`, dalID).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("an archived dish must stay in the database: %d (%v)", kept, err)
	}
	if out := stranger.must("GET", "/v1/food/items/"+itemB, nil); out["item"].(map[string]any)["id"] != itemB || out["restaurant"].(map[string]any)["id"] != restB {
		t.Fatalf("dish page: %v", out)
	}
	// Photos: a dish takes only photos its own cook uploaded, and they become public with the menu.
	photo := chefB.uploadPNG()
	if code, _ := chefA.do("PATCH", pA+"/items/"+itemA, map[string]any{"photos": []string{photo}}); code != 400 {
		t.Fatalf("a dish took a photo somebody else uploaded: %d", code)
	}
	if code, _ := chefB.do("PATCH", pB+"/items/"+itemB, map[string]any{"photos": []string{photo, photo}}); code != 400 {
		t.Fatalf("the same photo twice was accepted: %d", code)
	}
	if out := chefB.must("PATCH", pB+"/items/"+itemB, map[string]any{"photos": []string{photo}}); fmt.Sprint(out["photos"]) != "["+photo+"]" {
		t.Fatalf("dish photo: %v", out)
	}
	var isPublic bool
	if err := testApp.db.QueryRow(`SELECT public FROM uploads WHERE id = $1`, photo).Scan(&isPublic); err != nil || !isPublic {
		t.Fatalf("a menu photo must be public: %v (%v)", isPublic, err)
	}
	// A later edit that keeps the photo does not ask for it again.
	chefB.must("PATCH", pB+"/items/"+itemB, map[string]any{"description": "Creamy and mild"})

	// Limits: 40 categories.
	if _, err := testApp.db.Exec(`INSERT INTO menu_categories (public_id, restaurant_id, name)
		SELECT 'm_fill' || g, (SELECT id FROM restaurants WHERE public_id = $1), 'Filler ' || g FROM generate_series(1, 39) g`, restA); err != nil {
		t.Fatal(err)
	}
	if code, out := chefA.do("POST", pA+"/categories", map[string]any{"name": "One too many"}); code != 409 || errCode(out) != "too_many" {
		t.Fatalf("41st category: %d %v", code, out)
	}
}

// customerAt returns a location the given number of metres north of the restaurant (straight line).
func northOf(metres float64) (lat, lng float64) { return foodLat + metres/110_850, foodLng }

func TestFoodBrowseAndQuote(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	chef, chefB, customer := client("chef"), client("chefB"), client("customer")
	chef.login("+919876500051", foodLat, foodLng, "Chef")
	chefB.login("+919876500052", foodLat, foodLng, "ChefB")
	customer.login("+919876500053", foodLat, foodLng, "Asha")
	rest, cat, item := liveRestaurantWithDish(t, owner, chef, "Sharma Kitchen", "+919876500051")
	restB, _, itemB := liveRestaurantWithDish(t, owner, chefB, "Other Kitchen", "+919876500052")
	foodOn(t, owner)
	p := "/v1/food/partner/restaurants/" + rest

	quote := func(lat, lng float64, tip int64, lines ...map[string]any) (int, map[string]any) {
		return customer.do("POST", "/v1/food/quote", map[string]any{"restaurantId": rest, "lat": lat, "lng": lng, "tipPaise": tip, "lines": lines})
	}
	line := func(id string, qty int) map[string]any { return map[string]any{"itemId": id, "qty": qty} }
	nearLat, nearLng := northOf(1000) // 1.0 km straight, 1.3 km by road

	// The design's worked example (§7.1): ₹189 dish, within 3 km → ₹241.43.
	code, out := quote(nearLat, nearLng, 0, line(item, 1))
	if code != 200 {
		t.Fatalf("quote: %d %v", code, out)
	}
	bill := out["bill"].(map[string]any)
	for k, want := range map[string]float64{"itemTotal": 18900, "deliveryFee": 3000, "foodTax": 945, "platformFee": 1100, "platformGst": 198, "tip": 0, "toPay": 24143} {
		if bill[k] != want {
			t.Fatalf("bill %s = %v, want %v (%v)", k, bill[k], want, bill)
		}
	}
	if d := out["distanceM"].(float64); d < 1250 || d > 1350 {
		t.Fatalf("1 km straight must count as about 1.3 km by road, got %v m", d)
	}
	if strings.Contains(fmt.Sprint(out), "ommission") {
		t.Fatalf("a quote leaks commission: %v", out)
	}
	// A tip is added on top, untouched by tax.
	if _, out := quote(nearLat, nearLng, 2000, line(item, 2)); out["bill"].(map[string]any)["toPay"] != float64(18900*2+3000+1890+1100+198+2000) {
		t.Fatalf("two dishes with a tip: %v", out)
	}
	// Past 3 km by road the fee grows by ₹8 for every started km: 3 km straight = 3.9 km road = one extra km.
	farLat, farLng := northOf(3000)
	if _, out := quote(farLat, farLng, 0, line(item, 1)); out["bill"].(map[string]any)["deliveryFee"] != float64(3800) {
		t.Fatalf("3.9 km by road must cost ₹38 to deliver: %v", out)
	}
	// Past 5 km by road we do not deliver, even inside the service area.
	tooFarLat, tooFarLng := northOf(4200)
	if code, out := quote(tooFarLat, tooFarLng, 0, line(item, 1)); code != 409 || errCode(out) != "too_far" {
		t.Fatalf("5.46 km by road: expected 409 too_far, got %d %v", code, out)
	}
	outsideLat, outsideLng := northOf(9000)
	if code, out := quote(outsideLat, outsideLng, 0, line(item, 1)); code != 409 || errCode(out) != "not_served" {
		t.Fatalf("outside every area: expected 409 not_served, got %d %v", code, out)
	}

	// Home: only what can actually be delivered here, and it agrees with the quote.
	home := func(lat, lng float64) map[string]any {
		return customer.must("GET", fmt.Sprintf("/v1/food/home?lat=%v&lng=%v", lat, lng), nil)
	}
	if h := home(nearLat, nearLng); h["served"] != true || h["area"] != "Sector 62" || len(h["restaurants"].([]any)) != 2 {
		t.Fatalf("home near: %v", h)
	}
	if h := home(tooFarLat, tooFarLng); h["served"] != true || len(h["restaurants"].([]any)) != 0 {
		t.Fatalf("home must not list a restaurant the quote would refuse: %v", h)
	}
	if h := home(outsideLat, outsideLng); h["served"] != false || len(h["restaurants"].([]any)) != 0 {
		t.Fatalf("home outside: %v", h)
	}
	if code, _ := customer.do("GET", "/v1/food/home", nil); code != 400 {
		t.Fatalf("home without a location: %d", code)
	}

	// Hostile carts. None may produce a bill.
	many := make([]map[string]any, 51)
	for i := range many {
		many[i] = line(fmt.Sprintf("i_fake%02d", i), 1)
	}
	for name, lines := range map[string][]map[string]any{
		"empty cart":                {},
		"zero quantity":             {line(item, 0)},
		"negative quantity":         {line(item, -3)},
		"huge quantity":             {line(item, 51)},
		"overflowing quantity":      {line(item, 1<<40)},
		"same dish twice":           {line(item, 1), line(item, 1)},
		"another restaurant's dish": {line(itemB, 1)},
		"mixed restaurants":         {line(item, 1), line(itemB, 1)},
		"a dish that never existed": {line("i_doesnotexist", 1)},
		"51 different dishes":       many,
	} {
		if code, out := quote(nearLat, nearLng, 0, lines...); code != 400 {
			t.Fatalf("%s: expected 400, got %d %v", name, code, out)
		}
	}
	if code, _ := quote(nearLat, nearLng, -100, line(item, 1)); code != 400 {
		t.Fatalf("a negative tip (a hidden discount) was accepted: %d", code)
	}
	if code, _ := quote(nearLat, nearLng, 100_001, line(item, 1)); code != 400 {
		t.Fatalf("a tip over ₹1,000 was accepted: %d", code)
	}
	if code, _ := quote(95, nearLng, 0, line(item, 1)); code != 400 {
		t.Fatalf("an impossible location was accepted: %d", code)
	}
	// A client-sent price is not a field at all.
	if code, _ := customer.do("POST", "/v1/food/quote", map[string]any{"restaurantId": rest, "lat": nearLat, "lng": nearLng,
		"lines": []map[string]any{{"itemId": item, "qty": 1, "unitPaise": 100}}}); code != 400 {
		t.Fatalf("a cart carrying its own price was accepted: %d", code)
	}

	// Minimum order is reported, not hidden.
	owner.must("PATCH", "/v1/admin/food/restaurants/"+rest, map[string]any{"minOrderPaise": 25000, "reason": "small orders lose money"})
	if _, out := quote(nearLat, nearLng, 0, line(item, 1)); out["belowMinimumBy"] != float64(6100) {
		t.Fatalf("belowMinimumBy: %v", out)
	}
	if _, out := quote(nearLat, nearLng, 0, line(item, 2)); out["belowMinimumBy"] != float64(0) {
		t.Fatalf("belowMinimumBy above the minimum: %v", out)
	}

	// Commission: the dish's own rate wins over the restaurant's, and the cap wins over both.
	ctx := context.Background()
	in := quoteIn{RestaurantID: rest, Lat: nearLat, Lng: nearLng, Lines: []quoteLineIn{{ItemID: item, Qty: 1}}}
	rate := func() int {
		fq, err := priceCart(ctx, testApp.db, in)
		if err != nil {
			t.Fatal(err)
		}
		return fq.Lines[0].CommissionBps
	}
	if got := rate(); got != 1700 {
		t.Fatalf("restaurant rate: %d", got)
	}
	owner.must("PATCH", "/v1/admin/food/restaurants/"+rest+"/items/"+item+"/commission", map[string]any{"commissionBps": 1200, "reason": "low margin dish"})
	if got := rate(); got != 1200 {
		t.Fatalf("dish rate must win: %d", got)
	}
	owner.must("PUT", "/v1/admin/food/settings", map[string]any{"commissionCapBps": 1000, "reason": "launch offer for restaurants"})
	if got := rate(); got != 1000 {
		t.Fatalf("a lowered cap must apply to rates set earlier: %d", got)
	}

	// Things that stop an order.
	chef.must("PUT", p+"/items/"+item+"/available", map[string]any{"available": false})
	if code, out := quote(nearLat, nearLng, 0, line(item, 1)); code != 409 || errCode(out) != "item_unavailable" {
		t.Fatalf("unavailable dish: %d %v", code, out)
	}
	chef.must("PUT", p+"/items/"+item+"/available", map[string]any{"available": true})
	chef.must("PUT", p+"/open", map[string]any{"open": false})
	if code, out := quote(nearLat, nearLng, 0, line(item, 1)); code != 409 || errCode(out) != "restaurant_closed" {
		t.Fatalf("closed kitchen: %d %v", code, out)
	}
	chef.must("PUT", p+"/open", map[string]any{"open": true})
	owner.must("PUT", "/v1/admin/food/settings", map[string]any{"ordersPaused": true, "reason": "heavy rain"})
	if code, out := quote(nearLat, nearLng, 0, line(item, 1)); code != 503 || errCode(out) != "orders_paused" {
		t.Fatalf("orders paused: %d %v", code, out)
	}
	if h := home(nearLat, nearLng); h["ordersPaused"] != true {
		t.Fatalf("home must say that orders are paused: %v", h)
	}
	owner.must("PUT", "/v1/admin/food/settings", map[string]any{"ordersPaused": false, "reason": "rain stopped"})
	owner.must("POST", "/v1/admin/food/restaurants/"+rest+"/status", map[string]any{"to": "suspended", "reason": "complaint under review"})
	if code, _ := quote(nearLat, nearLng, 0, line(item, 1)); code != 404 {
		t.Fatalf("a suspended restaurant still gives quotes: %d", code)
	}
	if code, _ := customer.do("GET", "/v1/food/restaurants/"+rest, nil); code != 404 {
		t.Fatalf("a suspended restaurant is still visible: %d", code)
	}
	if code, _ := customer.do("GET", "/v1/food/items/"+item, nil); code != 404 {
		t.Fatalf("a suspended restaurant's dish is still visible: %d", code)
	}
	if h := home(nearLat, nearLng); len(h["restaurants"].([]any)) != 1 || h["restaurants"].([]any)[0].(map[string]any)["id"] != restB {
		t.Fatalf("home after a suspension: %v", h)
	}
	_ = cat
	// And with the switch off, nothing on the customer side answers.
	owner.must("PUT", "/v1/admin/services/food", map[string]any{"enabled": false, "reason": "pausing the beta"})
	for _, path := range []string{fmt.Sprintf("/v1/food/home?lat=%v&lng=%v", nearLat, nearLng), "/v1/food/restaurants/" + restB, "/v1/food/items/" + itemB} {
		if code, out := customer.do("GET", path, nil); code != 503 || errCode(out) != "service_off" {
			t.Fatalf("%s with food off: %d %v", path, code, out)
		}
	}
	// The restaurant's own side keeps working.
	chefB.must("GET", "/v1/food/partner/restaurants/"+restB+"/menu", nil)
}
