package app

import (
	"fmt"
	"strings"
	"testing"
)

// Captains (delivery partners), PR 1 of docs/designs/delivery-captains.md: apply → admin approval →
// CPT number → the captain side of the app → online/offline → suspend.
func TestCaptainApplyApproveSwitchAndSuspend(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	t.Cleanup(func() { testApp.cfg.OwnerPhones = nil })
	ravi, other := client("ravi"), client("other")
	ravi.login("+919876566001", 12.9121, 77.6446, "Ravi")
	other.login("+919876566002", 12.9131, 77.6446, "Vikram")

	// nothing yet: the Start list offers Deliver & Earn, the captain side is closed
	acc := ravi.must("GET", "/v1/me/accounts", nil)
	if fmt.Sprint(startOf(acc, "captain")["available"]) != "true" {
		t.Fatalf("captain should be startable: %v", acc["start"])
	}
	if code, out := ravi.do("GET", "/v1/me/captain", nil); code != 403 || errCode(out) != "switch_to_captain" {
		t.Fatalf("captain tools from the customer side: %d %v", code, out)
	}
	if code, _ := ravi.do("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "rocket"}); code != 400 {
		t.Fatalf("bad vehicle accepted: %d", code)
	}
	app := ravi.must("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "bike", "note": "evenings"})
	if app["status"] != "pending" {
		t.Fatalf("apply: %v", app)
	}
	if code, out := ravi.do("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "bike"}); code != 409 || errCode(out) != "already_applied" {
		t.Fatalf("second apply: %d %v", code, out)
	}
	acc = ravi.must("GET", "/v1/me/accounts", nil)
	if s := startOf(acc, "captain"); fmt.Sprint(s["available"]) != "false" || fmt.Sprint(s["pending"]) != "true" {
		t.Fatalf("pending application should show: %v", acc["start"])
	}
	if code, out := ravi.do("PUT", "/v1/me/mode", map[string]any{"mode": "captain"}); code != 409 || errCode(out) != "not_registered" {
		t.Fatalf("switch while pending: %d %v", code, out)
	}

	// the owner approves from the admin panel; the action is audited
	owner := client("owner")
	owner.login("+919999900001", 12.91, 77.64, "Karan")
	if code, _ := other.do("GET", "/v1/admin/captains", nil); code != 403 {
		t.Fatalf("non-admin listed captains: %d", code)
	}
	owner.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	pending := owner.must("GET", "/v1/admin/captains?view=pending", nil)["items"].([]any)
	if len(pending) != 1 || pending[0].(map[string]any)["nick"] != "Ravi" || pending[0].(map[string]any)["vehicle"] != "bike" {
		t.Fatalf("pending list: %v", pending)
	}
	cid := pending[0].(map[string]any)["id"].(string)
	approved := owner.must("POST", "/v1/admin/captains/"+cid, map[string]any{"action": "approve", "reason": "known neighbour"})
	if approved["status"] != "approved" || approved["number"] != "CPT-1001" {
		t.Fatalf("approve: %v", approved)
	}
	var audits int
	testApp.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'admin.captain.approve'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("approval not audited: %d", audits)
	}

	// now the captain side opens: accounts list, switch, profile, online with a location
	acc = ravi.must("GET", "/v1/me/accounts", nil)
	var captainAcc map[string]any
	for _, a := range acc["accounts"].([]any) {
		if a.(map[string]any)["mode"] == "captain" {
			captainAcc = a.(map[string]any)
		}
	}
	if captainAcc == nil || captainAcc["id"] != "CPT-1001" || captainAcc["ready"] != true {
		t.Fatalf("captain account missing: %v", acc["accounts"])
	}
	if me := ravi.must("PUT", "/v1/me/mode", map[string]any{"mode": "captain"}); me["mode"] != "captain" {
		t.Fatalf("switch: %v", me)
	}
	prof := ravi.must("GET", "/v1/me/captain", nil)
	if prof["number"] != "CPT-1001" || prof["online"] != false || prof["status"] != "approved" {
		t.Fatalf("profile: %v", prof)
	}
	// the customer side is closed while on the captain side
	if code, out := ravi.do("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Drill", "price": 20, "dur": "3 hours"}); code != 403 || errCode(out) != "switch_to_customer" {
		t.Fatalf("customer action from the captain side: %d %v", code, out)
	}
	on := ravi.must("PUT", "/v1/me/captain/online", map[string]any{"online": true, "lat": 12.9121, "lng": 77.6446})
	if on["online"] != true {
		t.Fatalf("online: %v", on)
	}
	if code, _ := ravi.do("PUT", "/v1/me/captain/online", map[string]any{"online": true, "lat": 95, "lng": 77}); code != 400 {
		t.Fatalf("bad location accepted: %d", code)
	}
	var online bool
	var hasLoc bool
	testApp.db.QueryRow(`SELECT online, loc IS NOT NULL FROM captains WHERE number = 1001`).Scan(&online, &hasLoc)
	if !online || !hasLoc {
		t.Fatalf("online/loc not stored: %v %v", online, hasLoc)
	}

	// suspended: forced offline, the switch closes, the captain side answers plainly; reinstate reopens it
	susp := owner.must("POST", "/v1/admin/captains/"+cid, map[string]any{"action": "suspend", "reason": "two no-shows"})
	if susp["status"] != "suspended" || susp["online"] != false {
		t.Fatalf("suspend: %v", susp)
	}
	if code, out := ravi.do("PUT", "/v1/me/captain/online", map[string]any{"online": true, "lat": 12.9121, "lng": 77.6446}); code != 409 || errCode(out) != "suspended" {
		t.Fatalf("suspended captain went online: %d %v", code, out)
	}
	// the suspended captain still sees their own profile (number + the pause banner) while on the captain side
	if prof := ravi.must("GET", "/v1/me/captain", nil); prof["status"] != "suspended" || prof["number"] != "CPT-1001" {
		t.Fatalf("suspended profile: %v", prof)
	}
	ravi.must("PUT", "/v1/me/mode", map[string]any{"mode": "customer"})
	if code, out := ravi.do("PUT", "/v1/me/mode", map[string]any{"mode": "captain"}); code != 409 || errCode(out) != "suspended" {
		t.Fatalf("switch while suspended: %d %v", code, out)
	}
	if code, _ := ravi.do("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "bike"}); code != 409 {
		t.Fatalf("re-apply while suspended should be refused: %d", code)
	}
	if re := owner.must("POST", "/v1/admin/captains/"+cid, map[string]any{"action": "reinstate", "reason": "talked to him"}); re["status"] != "approved" || re["strikes"] != float64(0) {
		t.Fatalf("reinstate: %v", re)
	}
	if code, _ := owner.do("POST", "/v1/admin/captains/"+cid, map[string]any{"action": "approve", "reason": "again"}); code != 409 {
		t.Fatalf("approving an approved captain should be a wrong step: %d", code)
	}
	// every change left a history row, and history cannot be rewritten
	var events int
	testApp.db.QueryRow(`SELECT count(*) FROM captain_events`).Scan(&events)
	if events < 5 { // applied, approved, online, suspended(+offline), reinstated
		t.Fatalf("captain history rows: %d", events)
	}
	if _, err := testApp.db.Exec(`DELETE FROM captain_events`); err == nil {
		t.Fatal("captain history must be append-only")
	}
	// another user's accounts list never carries someone else's captain data
	if acc := other.must("GET", "/v1/me/accounts", nil); contains(fmt.Sprint(acc), "1001") {
		t.Fatalf("captain data leaked into another account list: %v", acc)
	}
	// trying to break it: unknown captain, action without a reason, a paused user applying
	if code, _ := owner.do("POST", "/v1/admin/captains/u_nobody", map[string]any{"action": "approve", "reason": "x y z"}); code != 404 {
		t.Fatalf("unknown captain: %d", code)
	}
	if code, _ := owner.do("POST", "/v1/admin/captains/"+cid, map[string]any{"action": "suspend"}); code != 400 {
		t.Fatalf("admin action without a reason: %d", code)
	}
	testApp.db.Exec(`UPDATE users SET paused = true WHERE id = (SELECT id FROM users WHERE name = 'Vikram')`)
	if code, out := other.do("POST", "/v1/me/captain/apply", map[string]any{"vehicle": "cycle"}); code != 403 || errCode(out) != "paused" {
		t.Fatalf("paused user applied: %d %v", code, out)
	}
}

func startOf(acc map[string]any, mode string) map[string]any {
	for _, s := range acc["start"].([]any) {
		if s.(map[string]any)["mode"] == mode {
			return s.(map[string]any)
		}
	}
	return map[string]any{}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
