package app

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/neighbor-app/server/internal/db"
)

func TestParseStoreCode(t *testing.T) {
	for in, want := range map[string]int64{"SP1": 1, "sp12": 12, " SP 7 ": 7, "Sp-3": 3} {
		if got, ok := parseStoreCode(in); !ok || got != want {
			t.Errorf("parseStoreCode(%q) = %d %v, want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "SP", "SP0", "S1", "SPX", "SP1234567", "1"} {
		if _, ok := parseStoreCode(in); ok {
			t.Errorf("parseStoreCode(%q) accepted", in)
		}
	}
}

// The owner groups shops that stand next to each other into a NeighborDoor store ("SP1"): a dark store
// made of real shops. A shop is in one store at most, and stands within 1 km of the store's centre.
func TestStoreGroups(t *testing.T) {
	_, client := setup(t)
	admin := adminForActionTest(client)
	kirana, chemist, hardware, cust := client("kirana"), client("chemist"), client("hardware"), client("cust")
	kirana.login("+919876567001", 12.9121, 77.6446, "Ramesh")
	chemist.login("+919876567002", 12.9148, 77.6446, "Suresh")
	hardware.login("+919876567003", 12.9256, 77.6446, "Mohan")
	cust.login("+919876567004", 12.9130, 77.6446, "Neha")
	k := openShop(t, kirana, "Ramesh Kirana", 12.9121, 77.6446)                                                        // the centre
	c := chemist.must("PUT", "/v1/me/shop", map[string]any{"name": "Apollo Medical", "type": "C", "address": "Shop 9", // ~300 m
		"area": "HSR Layout", "lat": 12.9148, "lng": 77.6446})["shop"].(map[string]any)
	h := hardware.must("PUT", "/v1/me/shop", map[string]any{"name": "Mohan Hardware", "type": "H", "address": "Shop 1", // ~1.5 km
		"area": "HSR Layout", "lat": 12.9256, "lng": 77.6446})["shop"].(map[string]any)
	kcode, ccode, hcode := k["code"].(string), c["code"].(string), h["code"].(string)

	// customers can't see or touch stores
	if code, _ := cust.do("GET", "/v1/admin/stores", nil); code != 403 {
		t.Fatalf("customer listed stores: %d", code)
	}
	body := func(extra map[string]any) map[string]any {
		b := map[string]any{"name": "HSR Sector 2 Market", "area": "HSR Layout", "lat": 12.9121, "lng": 77.6446, "serveKm": 3, "reason": "First store in HSR"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	for _, bad := range []map[string]any{{"reason": ""}, {"name": "X"}, {"serveKm": 9}, {"serveKm": 0.2}, {"lat": 0, "lng": 0}} {
		if code, out := admin.do("POST", "/v1/admin/stores", body(bad)); code != 400 {
			t.Fatalf("bad store %v: %d %v", bad, code, out)
		}
	}
	if code, _ := cust.do("POST", "/v1/admin/stores", body(nil)); code != 403 {
		t.Fatalf("customer created a store: %d", code)
	}

	st := admin.must("POST", "/v1/admin/stores", body(nil))["store"].(map[string]any)
	sp := st["code"].(string)
	if !regexp.MustCompile(`^SP\d+$`).MatchString(sp) || st["status"] != "active" || st["serveKm"] != 3.0 || st["shops"] != 0.0 {
		t.Fatalf("new store: %v", st)
	}
	st2 := admin.must("POST", "/v1/admin/stores", body(map[string]any{"name": "HSR Sector 1", "lat": 12.9148}))["store"].(map[string]any)
	sp2 := st2["code"].(string)
	if sp2 == sp {
		t.Fatalf("two stores share a code: %s", sp)
	}

	// the store page suggests free shops within 1 km of its centre
	d := admin.must("GET", "/v1/admin/stores/"+sp, nil)
	if got := codesOf(d["nearby"]); fmt.Sprint(got) != fmt.Sprint([]string{kcode, ccode}) {
		t.Fatalf("nearby free shops: %v", got)
	}
	add := func(store, shop string) (int, map[string]any) {
		return admin.do("POST", "/v1/admin/stores/"+store, map[string]any{"action": "add-shop", "shop": shop, "reason": "Next to the market"})
	}
	// any spelling of the shop code works
	if code, out := add(sp, fmt.Sprintf("  %s ", lowerDash(kcode))); code != 200 {
		t.Fatalf("add kirana: %d %v", code, out)
	}
	if code, out := add(sp, ccode); code != 200 {
		t.Fatalf("add chemist: %d %v", code, out)
	}
	d = admin.must("GET", "/v1/admin/stores/"+sp, nil)
	if got := codesOf(d["shops"]); fmt.Sprint(got) != fmt.Sprint([]string{kcode, ccode}) || len(d["nearby"].([]any)) != 0 {
		t.Fatalf("store shops %v, nearby %v", got, d["nearby"])
	}
	if s := d["shops"].([]any)[1].(map[string]any); s["distanceM"].(float64) < 250 || s["distanceM"].(float64) > 350 || s["name"] != "Apollo Medical" {
		t.Fatalf("chemist row: %v", s)
	}
	// too far, already in a store, adding twice, unknown or malformed codes
	if code, out := add(sp, hcode); code != 409 || errCode(out) != "too_far" {
		t.Fatalf("far shop: %d %v", code, out)
	}
	if code, out := add(sp2, kcode); code != 409 || errCode(out) != "in_other_store" {
		t.Fatalf("shop in two stores: %d %v", code, out)
	}
	if code, out := add(sp, kcode); code != 409 || errCode(out) != "in_store" {
		t.Fatalf("added twice: %d %v", code, out)
	}
	if code, out := add(sp, "G-999999"); code != 404 {
		t.Fatalf("unknown shop: %d %v", code, out)
	}
	if code, out := add(sp, "Ramesh"); code != 400 {
		t.Fatalf("not a code: %d %v", code, out)
	}
	if code, _ := admin.do("GET", "/v1/admin/stores/SP999999", nil); code != 404 {
		t.Fatalf("unknown store: %d", code)
	}

	// moving the centre may not leave a shop more than 1 km away
	if code, out := admin.do("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "edit", "name": "HSR Sector 2 Market", "area": "HSR Layout",
		"lat": 12.9256, "lng": 77.6446, "serveKm": 3, "reason": "Move north"}); code != 409 || errCode(out) != "too_far" {
		t.Fatalf("move away from shops: %d %v", code, out)
	}
	ed := admin.must("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "edit", "name": "HSR 27th Main", "area": "HSR Layout",
		"lat": 12.9130, "lng": 77.6446, "serveKm": 2.5, "reason": "Better name"})["store"].(map[string]any)
	if ed["name"] != "HSR 27th Main" || ed["serveKm"] != 2.5 || ed["code"] != sp || ed["shops"] != 2.0 {
		t.Fatalf("edited store: %v", ed)
	}

	// remove a shop; it can then join the other store
	if code, out := admin.do("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "remove-shop", "shop": kcode, "reason": "Moving to SP2"}); code != 200 {
		t.Fatalf("remove: %d %v", code, out)
	}
	if code, out := admin.do("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "remove-shop", "shop": kcode, "reason": "Again"}); code != 409 || errCode(out) != "not_in_store" {
		t.Fatalf("remove twice: %d %v", code, out)
	}
	if code, out := add(sp2, kcode); code != 200 {
		t.Fatalf("join the other store: %d %v", code, out)
	}

	// pause and activate; the list shows both stores with their shop counts
	if code, out := admin.do("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "pause", "reason": "Shops closed for Diwali"}); code != 200 {
		t.Fatalf("pause: %d %v", code, out)
	}
	if code, out := admin.do("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "pause", "reason": "Again"}); code != 409 {
		t.Fatalf("pause twice: %d %v", code, out)
	}
	list := admin.must("GET", "/v1/admin/stores", nil)["items"].([]any)
	byCode := map[string]map[string]any{}
	for _, it := range list {
		m := it.(map[string]any)
		byCode[m["code"].(string)] = m
	}
	if byCode[sp]["status"] != "paused" || byCode[sp]["shops"] != 1.0 || byCode[sp2]["shops"] != 1.0 {
		t.Fatalf("store list: %v", list)
	}
	admin.must("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "activate", "reason": "Back after Diwali"})
	if code, out := admin.do("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "explode", "reason": "Nope"}); code != 400 {
		t.Fatalf("unknown action: %d %v", code, out)
	}

	// every change left an audit receipt
	var n int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action LIKE 'store.%'`).Scan(&n); err != nil || n != 9 {
		t.Fatalf("audit rows: %d %v", n, err)
	}
}

// Support staff can look at stores but only operations (and the owner) may change them.
func TestStoreGroupsStaffPermissions(t *testing.T) {
	_, client := setup(t)
	staff := client("staff")
	id := staff.login("+919876567101", 12.9121, 77.6446, "Support")
	if _, err := testApp.db.Exec(`UPDATE users SET role='admin', admin_scope='support' WHERE public_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	staff.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	staff.must("GET", "/v1/admin/stores", nil)
	if code, out := staff.do("POST", "/v1/admin/stores", map[string]any{"name": "HSR", "lat": 12.9121, "lng": 77.6446, "serveKm": 3, "reason": "Trying"}); code != 403 {
		t.Fatalf("support staff created a store: %d %v", code, out)
	}
	fin := client("finance")
	fid := fin.login("+919876567102", 12.9121, 77.6446, "Accounts")
	if _, err := testApp.db.Exec(`UPDATE users SET role='admin', admin_scope='finance' WHERE public_id=$1`, fid); err != nil {
		t.Fatal(err)
	}
	fin.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	if code, _ := fin.do("GET", "/v1/admin/stores", nil); code != 403 {
		t.Fatalf("finance staff listed stores: %d", code)
	}
}

func codesOf(v any) []string {
	out := []string{}
	for _, it := range v.([]any) {
		out = append(out, it.(map[string]any)["code"].(string))
	}
	return out
}

func lowerDash(code string) string {
	b := []byte(code)
	for i, ch := range b {
		if ch >= 'A' && ch <= 'Z' {
			b[i] = ch + 32
		}
	}
	return string(b)
}

func TestStoreKmText(t *testing.T) {
	for m, want := range map[float64]string{40: "40 m", 999.6: "1000 m", 1000.6: "1001 m", 1099: "1099 m", 1500: "1.5 km", 17377: "17.4 km", 3000: "3 km"} {
		if got := kmText(m); got != want {
			t.Errorf("kmText(%v) = %q, want %q", m, got, want)
		}
	}
}

// Found by the break-it review: a shop in a store may not wander away from it (that would also lock every
// store edit), its code (on the rider's bags) stays the same, and odd input gives friendly answers, not 500s.
func TestStoreShopsStayTogether(t *testing.T) {
	_, client := setup(t)
	admin := adminForActionTest(client)
	kirana := client("kirana")
	kirana.login("+919876567201", 12.9121, 77.6446, "Ramesh")
	k := openShop(t, kirana, "Ramesh Kirana", 12.9121, 77.6446)
	sp := admin.must("POST", "/v1/admin/stores", map[string]any{"name": "HSR 27th Main", "lat": 12.9121, "lng": 77.6446, "serveKm": 3, "reason": "First store"})["store"].(map[string]any)["code"].(string)
	admin.must("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "add-shop", "shop": k["code"], "reason": "Kirana"})
	move := func(lat float64, extra map[string]any) (int, map[string]any) {
		b := map[string]any{"name": "Ramesh Kirana", "category": "grocery", "address": "Shop 4", "area": "HSR Layout", "lat": lat, "lng": 77.6446}
		for k, v := range extra {
			b[k] = v
		}
		return kirana.do("PUT", "/v1/me/shop", b)
	}
	// a small fix of the pin is fine; moving 17 km away is not
	if code, out := move(12.9148, nil); code != 200 {
		t.Fatalf("small move: %d %v", code, out)
	}
	if code, out := move(13.07, nil); code != 409 || errCode(out) != "store_far" {
		t.Fatalf("seller moved out of the store: %d %v", code, out)
	}
	// the type (the letters on the bags) can't change while the shop is in a store; the same type can be resent
	if code, out := move(12.9121, map[string]any{"type": "C"}); code != 409 || errCode(out) != "store_type" {
		t.Fatalf("type changed inside a store: %d %v", code, out)
	}
	if code, out := move(12.9121, map[string]any{"type": "G"}); code != 200 {
		t.Fatalf("same type resent: %d %v", code, out)
	}
	// so the store can still be edited without moving its centre
	if code, out := admin.do("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "edit", "name": "HSR 27th Main Road", "lat": 12.9121, "lng": 77.6446, "serveKm": 3, "reason": "Rename"}); code != 200 {
		t.Fatalf("rename after seller moves: %d %v", code, out)
	}
	// once out of the store the shop can move and change type freely
	admin.must("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "remove-shop", "shop": k["code"], "reason": "Shop moving"})
	if code, out := move(13.07, map[string]any{"type": "C"}); code != 200 {
		t.Fatalf("free shop move: %d %v", code, out)
	}

	// invisible names and NUL characters get friendly answers
	if code, out := admin.do("POST", "/v1/admin/stores", map[string]any{"name": "​​", "lat": 12.9121, "lng": 77.6446, "serveKm": 3, "reason": "Invisible"}); code != 400 {
		t.Fatalf("invisible name: %d %v", code, out)
	}
	if code, out := admin.do("POST", "/v1/admin/stores/"+sp, map[string]any{"action": "pause", "reason": "abc\u0000def"}); code != 200 {
		t.Fatalf("NUL in reason: %d %v", code, out)
	}
}

// Migration 0025 on a database that already has shops: they stay as they are, in no store, and can join one.
func TestStoresMigrationKeepsExistingShops(t *testing.T) {
	_, client := setup(t)
	admin := adminForActionTest(client)
	seller := client("seller")
	seller.login("+919876567301", 12.9121, 77.6446, "Asha")
	shop := openShop(t, seller, "Asha Kirana", 12.9121, 77.6446)
	if _, err := testApp.db.Exec(undoStoreOrders + `
		ALTER TABLE shops DROP COLUMN store_id;
		DROP TABLE stores;
		DELETE FROM schema_migrations WHERE version = '0025_store_groups'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(context.Background(), testApp.db); err != nil {
		t.Fatal(err)
	}
	var inStore bool
	if err := testApp.db.QueryRow(`SELECT store_id IS NOT NULL FROM shops WHERE public_id = $1`, shop["id"]).Scan(&inStore); err != nil || inStore {
		t.Fatalf("existing shop after migration: in store %v, %v", inStore, err)
	}
	sp := admin.must("POST", "/v1/admin/stores", map[string]any{"name": "HSR 27th Main", "lat": 12.9121, "lng": 77.6446, "serveKm": 3, "reason": "After migration"})["store"].(map[string]any)
	if sp["code"] != "SP1" {
		t.Fatalf("first store after migration: %v", sp)
	}
	admin.must("POST", "/v1/admin/stores/SP1", map[string]any{"action": "add-shop", "shop": shop["code"], "reason": "Existing shop joins"})
}
