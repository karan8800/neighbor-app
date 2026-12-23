package app

import (
	"fmt"
	"strings"
	"testing"
)

func TestRestaurantBestFor(t *testing.T) {
	w, _ := newFoodWorld(t)
	adminPath := "/v1/admin/food/restaurants/" + w.rest

	// Staff sets "Best for" with audit reason; overlong values and non-staff callers are rejected.
	if code, _ := w.customer.do("PATCH", adminPath, map[string]any{"bestFor": "Hack", "reason": "nope"}); code != 403 {
		t.Fatalf("customer updated bestFor: %d", code)
	}
	if code, _ := w.chef.do("PATCH", adminPath, map[string]any{"bestFor": "Self promo", "reason": "nope"}); code != 403 {
		t.Fatalf("partner updated bestFor: %d", code)
	}
	if code, _ := w.owner.do("PATCH", adminPath, map[string]any{"bestFor": strings.Repeat("a", 51), "reason": "too long"}); code != 400 {
		t.Fatalf("overlong bestFor should 400, got %d", code)
	}
	out := w.owner.must("PATCH", adminPath, map[string]any{"bestFor": "  Wood-fired Pizza & Rolls  ", "reason": "popular dishes"})
	if out["bestFor"] != "Wood-fired Pizza & Rolls" {
		t.Fatalf("admin bestFor: %v", out["bestFor"])
	}
	if got := auditCount(t, "food.restaurant.update"); got != 1 {
		t.Fatalf("expected 1 restaurant update audit row, got %d", got)
	}

	// Customer /home and /restaurants/{id} both return bestFor.
	homeRests := w.customer.must("GET", fmt.Sprintf("/v1/food/home?lat=%f&lng=%f", foodLat, foodLng), nil)["restaurants"].([]any)
	if len(homeRests) == 0 || homeRests[0].(map[string]any)["bestFor"] != "Wood-fired Pizza & Rolls" {
		t.Fatalf("home bestFor: %v", homeRests)
	}
	if got := w.customer.must("GET", "/v1/food/restaurants/"+w.rest, nil)["restaurant"].(map[string]any)["bestFor"]; got != "Wood-fired Pizza & Rolls" {
		t.Fatalf("restaurant bestFor: %v", got)
	}

	// Clearing bestFor returns empty string cleanly.
	w.owner.must("PATCH", adminPath, map[string]any{"bestFor": "", "reason": "clear tagline"})
	if got := w.customer.must("GET", "/v1/food/restaurants/"+w.rest, nil)["restaurant"].(map[string]any)["bestFor"]; got != "" {
		t.Fatalf("cleared bestFor: %v", got)
	}
}
