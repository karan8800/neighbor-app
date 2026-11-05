package app

import "testing"

// One login, two sides: customer actions only on the customer side, shop tools only on the shop side.
func TestAccountSwitchingSides(t *testing.T) {
	_, client := setup(t)
	c := client("ramesh")
	c.login("+919876562001", 12.9121, 77.6446, "Ramesh")

	if me := c.must("GET", "/v1/me", nil); me["mode"] != "customer" {
		t.Fatalf("new sessions start on the customer side: %v", me)
	}
	acc := c.must("GET", "/v1/me/accounts", nil)
	if len(acc["accounts"].([]any)) != 1 || acc["mode"] != "customer" {
		t.Fatalf("accounts before a shop: %v", acc)
	}
	if code, out := c.do("PUT", "/v1/me/mode", map[string]any{"mode": "shop"}); code != 409 || errCode(out) != "not_registered" {
		t.Fatalf("switching to a shop that doesn't exist: %d %v", code, out)
	}
	if code, _ := c.do("PUT", "/v1/me/mode", map[string]any{"mode": "admin"}); code != 400 {
		t.Fatalf("unknown side: %d", code)
	}
	if code, _ := c.do("PUT", "/v1/me/mode", map[string]any{"mode": "captain"}); code != 409 {
		t.Fatalf("captain is not open yet: %d", code)
	}

	// opening a shop happens from the customer side; its tools need the shop side
	c.must("PUT", "/v1/me/shop", map[string]any{"name": "Ramesh Kirana", "category": "grocery", "address": "27th Main", "lat": 12.9121, "lng": 77.6446})
	if code, out := c.do("GET", "/v1/me/shop/products", nil); code != 403 || errCode(out) != "switch_to_shop" {
		t.Fatalf("shop tools from the customer side: %d %v", code, out)
	}
	acc = c.must("GET", "/v1/me/accounts", nil)
	if len(acc["accounts"].([]any)) != 2 {
		t.Fatalf("accounts after opening a shop: %v", acc)
	}
	if me := c.must("PUT", "/v1/me/mode", map[string]any{"mode": "shop"}); me["mode"] != "shop" {
		t.Fatalf("switch to shop: %v", me)
	}
	c.must("GET", "/v1/me/shop/products", nil)
	// on the shop side, customer actions are refused by the server, not just hidden
	for _, call := range [][2]string{{"GET", "/v1/bazaar"}, {"GET", "/v1/bazaar/search?q=atta"}, {"GET", "/v1/rides"}} {
		if code, out := c.do(call[0], call[1], nil); code != 403 || errCode(out) != "switch_to_customer" {
			t.Fatalf("%s %s from the shop side: %d %v", call[0], call[1], code, out)
		}
	}
	if code, _ := c.do("POST", "/v1/posts", map[string]any{"kind": "food", "title": "Dal rice", "price": 100, "plates": 1, "until": "Tonight",
		"drop": map[string]any{"landmark": "Gate", "lat": 12.91, "lng": 77.64}}); code != 403 {
		t.Fatalf("posting a request from the shop side: %d", code)
	}
	// shared things still work on both sides
	c.must("GET", "/v1/me", nil)
	c.must("GET", "/v1/support", nil)

	// the side belongs to this session only: another device stays where it was
	other := client("ramesh-2")
	other.login("+919876562001", 12.9121, 77.6446, "Ramesh")
	if me := other.must("GET", "/v1/me", nil); me["mode"] != "customer" {
		t.Fatalf("a new login starts on the customer side: %v", me)
	}
	other.must("GET", "/v1/bazaar", nil)

	other.must("PUT", "/v1/me/mode", map[string]any{"mode": "customer"})
}
