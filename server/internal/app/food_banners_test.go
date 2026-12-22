package app

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestFoodBannersPermissionsValidationAndLifecycle(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	ops, chef, cust, other := client("ops"), client("chef"), client("cust"), client("other")
	opsID := ops.login("+919876511001", foodLat, foodLng, "Ops")
	makeStaff(t, ops, opsID, "operations")
	chef.login("+919876511002", foodLat, foodLng, "Chef")
	cust.login("+919876511003", foodLat, foodLng, "Asha")
	other.login("+919876511004", foodLat, foodLng, "Ravi")

	restID, _, dishID := liveRestaurantWithDish(t, owner, chef, "Pizza Hub", "+919876511002")
	ownerPhoto := owner.uploadPNG()
	strangerPhoto := other.uploadPNG()

	// Customer endpoints obey the food switch.
	if code, out := cust.do("GET", fmt.Sprintf("/v1/food/banners?lat=%f&lng=%f", foodLat, foodLng), nil); code != 503 || errCode(out) != "service_off" {
		t.Fatalf("banners while food is off: %d %v", code, out)
	}
	foodOn(t, owner)

	// Only Owner (manage_settings) may manage banners.
	validBody := map[string]any{
		"title":        "Best Biryani",
		"subtitle":     "Fresh near Sector 62",
		"badge":        "featured",
		"imageId":      ownerPhoto,
		"actionType":   "restaurant",
		"actionTarget": restID,
		"priority":     10,
		"reason":       "launch spotlight",
	}
	for name, c := range map[string]*tc{"customer": cust, "operations": ops} {
		if code, _ := c.do("GET", "/v1/admin/food/banners", nil); code != 403 {
			t.Fatalf("%s listed banners: %d", name, code)
		}
		if code, _ := c.do("POST", "/v1/admin/food/banners", validBody); code != 403 {
			t.Fatalf("%s created banner: %d", name, code)
		}
	}

	// Validation rejects unsafe links, undisclosed external ads, bad targets, partial area, and stranger photos.
	badCases := []struct {
		name string
		edit map[string]any
	}{
		{"short title", map[string]any{"title": "A"}},
		{"bad photo id", map[string]any{"imageId": "../secret"}},
		{"bad badge", map[string]any{"badge": "promo"}},
		{"bad action", map[string]any{"actionType": "webview"}},
		{"http link", map[string]any{"actionType": "url", "actionTarget": "http://flipkart.com", "badge": "affiliate"}},
		{"javascript link", map[string]any{"actionType": "url", "actionTarget": "javascript:alert(1)", "badge": "affiliate"}},
		{"userinfo link", map[string]any{"actionType": "url", "actionTarget": "https://user:pass@flipkart.com/deal", "badge": "affiliate"}},
		{"space in link", map[string]any{"actionType": "url", "actionTarget": "https://flipkart.com/a b", "badge": "affiliate"}},
		{"url without disclosure badge", map[string]any{"actionType": "url", "actionTarget": "https://flipkart.com/iphone", "badge": "none"}},
		{"missing restaurant", map[string]any{"actionType": "restaurant", "actionTarget": "k_missing1234"}},
		{"missing dish", map[string]any{"actionType": "dish", "actionTarget": "i_missing1234"}},
		{"bad fee", map[string]any{"feePaise": -100}},
		{"bad priority", map[string]any{"priority": 1001}},
		{"partial geo", map[string]any{"lat": foodLat, "lng": foodLng}},
		{"tiny radius", map[string]any{"lat": foodLat, "lng": foodLng, "radiusM": 100}},
		{"end before start", map[string]any{"startsAt": "2027-01-10T00:00:00Z", "endsAt": "2027-01-09T00:00:00Z"}},
		{"stranger photo", map[string]any{"imageId": strangerPhoto}},
	}
	for _, tc := range badCases {
		body := map[string]any{}
		for k, v := range validBody {
			body[k] = v
		}
		for k, v := range tc.edit {
			body[k] = v
		}
		if code, out := owner.do("POST", "/v1/admin/food/banners", body); code < 400 || code >= 500 {
			t.Fatalf("%s expected 4xx, got %d %v", tc.name, code, out)
		}
	}

	// Create live global restaurant banner, live geo-targeted affiliate banner, scheduled, ended, and off banners.
	bGlobal := owner.must("POST", "/v1/admin/food/banners", validBody)
	globalID := bGlobal["id"].(string)
	if bGlobal["status"] != "live" {
		t.Fatalf("expected live status: %v", bGlobal)
	}

	// Published banner image is readable by customers via /v1/uploads/{id}.
	res, _ := cust.get("/v1/uploads/"+ownerPhoto, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("customer could not load banner image: %d", res.StatusCode)
	}

	affPhoto := owner.uploadPNG()
	bGeo := owner.must("POST", "/v1/admin/food/banners", map[string]any{
		"title":        "iPhone Launch Deal",
		"subtitle":     "Buy on Flipkart",
		"badge":        "affiliate",
		"imageId":      affPhoto,
		"actionType":   "url",
		"actionTarget": "https://www.flipkart.com/iphone?affid=demo",
		"sponsorName":  "Flipkart Affiliate",
		"feePaise":     250000,
		"lat":          foodLat,
		"lng":          foodLng,
		"radiusM":      2000,
		"priority":     50,
		"reason":       "affiliate campaign",
	})
	geoID := bGeo["id"].(string)

	now := time.Now().UTC()
	owner.must("POST", "/v1/admin/food/banners", map[string]any{
		"title":      "Future Banner",
		"badge":      "new",
		"imageId":    owner.uploadPNG(),
		"actionType": "deals",
		"startsAt":   now.Add(24 * time.Hour).Format(time.RFC3339),
		"endsAt":     now.Add(48 * time.Hour).Format(time.RFC3339),
		"reason":     "scheduled test",
	})
	owner.must("POST", "/v1/admin/food/banners", map[string]any{
		"title":      "Ended Banner",
		"badge":      "ad",
		"imageId":    owner.uploadPNG(),
		"actionType": "dish",
		"actionTarget": dishID,
		"startsAt":   now.Add(-48 * time.Hour).Format(time.RFC3339),
		"endsAt":     now.Add(-24 * time.Hour).Format(time.RFC3339),
		"reason":     "ended test",
	})
	owner.must("POST", "/v1/admin/food/banners", map[string]any{
		"title":      "Paused Banner",
		"badge":      "featured",
		"imageId":    owner.uploadPNG(),
		"actionType": "deals",
		"enabled":    false,
		"reason":     "off test",
	})

	// Near Sector 62: sees geo affiliate banner first (priority 50), then global banner (priority 10).
	near := cust.must("GET", fmt.Sprintf("/v1/food/banners?lat=%f&lng=%f", foodLat, foodLng), nil)["items"].([]any)
	if len(near) != 2 {
		t.Fatalf("expected 2 live nearby banners, got %d: %v", len(near), near)
	}
	first := near[0].(map[string]any)
	second := near[1].(map[string]any)
	if first["id"] != geoID || second["id"] != globalID {
		t.Fatalf("expected priority order [%s, %s], got [%v, %v]", geoID, globalID, first["id"], second["id"])
	}
	for _, secret := range []string{"sponsorName", "feePaise", "impressions", "clicks", "ctrPct", "createdAt"} {
		if _, leaked := first[secret]; leaked {
			t.Fatalf("customer banner leaked internal field %q: %v", secret, first)
		}
	}

	// 10 km away: only the global banner matches.
	farLat, farLng := northOf(10000)
	far := cust.must("GET", fmt.Sprintf("/v1/food/banners?lat=%f&lng=%f", farLat, farLng), nil)["items"].([]any)
	if len(far) != 1 || far[0].(map[string]any)["id"] != globalID {
		t.Fatalf("expected only global banner far away, got %v", far)
	}

	// Impressions are deduplicated per request and increment both totals and daily stats.
	seenOut := cust.must("POST", "/v1/food/banners/seen", map[string]any{"ids": []string{geoID, geoID, globalID, "b_unknown123"}})
	if seenOut["counted"] != float64(2) {
		t.Fatalf("expected 2 counted impressions, got %v", seenOut)
	}

	// Click returns target and spam-throttles rapid repeats while still returning destination.
	for i := 0; i < 3; i++ {
		clk := cust.must("POST", "/v1/food/banners/"+geoID+"/click", nil)
		if clk["actionType"] != "url" || clk["actionTarget"] != "https://www.flipkart.com/iphone?affid=demo" {
			t.Fatalf("unexpected click answer %d: %v", i, clk)
		}
	}
	var impr, clicks int64
	if err := testApp.db.QueryRow(`SELECT impressions, clicks FROM food_banners WHERE public_id = $1`, geoID).Scan(&impr, &clicks); err != nil {
		t.Fatal(err)
	}
	if impr != 1 || clicks != 2 {
		t.Fatalf("expected impressions=1 clicks=2 (3rd rapid tap throttled), got %d/%d", impr, clicks)
	}
	var dayImpr, dayClicks int
	if err := testApp.db.QueryRow(`
		SELECT d.impressions, d.clicks FROM food_banner_daily_stats d
		JOIN food_banners b ON b.id = d.banner_id
		WHERE b.public_id = $1`, geoID).Scan(&dayImpr, &dayClicks); err != nil {
		t.Fatal(err)
	}
	if dayImpr != 1 || dayClicks != 2 {
		t.Fatalf("expected daily stats 1/2, got %d/%d", dayImpr, dayClicks)
	}

	// PATCH updates title and clears geo targeting so the banner becomes global.
	patched := owner.must("PATCH", "/v1/admin/food/banners/"+geoID, map[string]any{
		"title":     "iPhone Festival Deal",
		"clearArea": true,
		"reason":    "expand nationwide",
	})
	if patched["title"] != "iPhone Festival Deal" || patched["lat"] != nil || patched["radiusM"] != nil {
		t.Fatalf("patch did not clear area: %v", patched)
	}
	farAfter := cust.must("GET", fmt.Sprintf("/v1/food/banners?lat=%f&lng=%f", farLat, farLng), nil)["items"].([]any)
	if len(farAfter) != 2 {
		t.Fatalf("expected 2 global banners after clearArea, got %d", len(farAfter))
	}

	// DELETE soft-archives: hidden from lists, row and stats preserved in DB.
	owner.must("DELETE", "/v1/admin/food/banners/"+geoID, map[string]any{"reason": "campaign finished"})
	var archived bool
	if err := testApp.db.QueryRow(`SELECT archived_at IS NOT NULL AND NOT enabled FROM food_banners WHERE public_id = $1`, geoID).Scan(&archived); err != nil {
		t.Fatal(err)
	}
	if !archived {
		t.Fatal("banner should be soft-archived and disabled")
	}
	adminList := owner.must("GET", "/v1/admin/food/banners", nil)
	for _, it := range adminList["items"].([]any) {
		if it.(map[string]any)["id"] == geoID {
			t.Fatalf("archived banner should not appear in admin list: %v", adminList)
		}
	}
	if code, _ := cust.do("POST", "/v1/food/banners/"+geoID+"/click", nil); code != 404 {
		t.Fatalf("archived banner click should 404, got %d", code)
	}

	// All admin mutations are audited.
	for _, act := range []string{"food.banner.create", "food.banner.update", "food.banner.archive"} {
		if auditCount(t, act) == 0 {
			t.Fatalf("missing audit log for %s", act)
		}
	}
}
