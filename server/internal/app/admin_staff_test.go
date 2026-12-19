package app

import (
	"strings"
	"testing"
)

// Staff accounts: invitation only, a second person for big refunds, logged contact reveals, fresh codes.

func invite(c *tc, body map[string]any) (int, map[string]any) {
	return c.do("POST", "/v1/admin/staff/invites", body)
}

func accept(c *tc, code string) (int, map[string]any) {
	return c.do("POST", "/v1/staff/invite/accept", map[string]any{"code": code})
}

func TestStaffJoinByInviteOnly(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	const phone = "+919876500091"
	asha, stranger := client("asha"), client("stranger")
	ashaID := asha.login(phone, foodLat, foodLng, "Asha")
	stranger.login("+919876500092", foodLat, foodLng, "Stranger")

	// the panel can no longer turn an account into staff directly
	for _, body := range []map[string]any{
		{"action": "make_admin", "reason": "new teammate"},
		{"action": "set_role", "role": "support", "reason": "new teammate"},
	} {
		if code, out := owner.do("POST", "/v1/admin/users/"+ashaID, body); code != 409 || errCode(out) != "invite_only" {
			t.Fatalf("%v without an invite: %d %v", body["action"], code, out)
		}
	}
	for name, bad := range map[string]map[string]any{
		"no role":       {"phone": phone, "reason": "new teammate"},
		"owner role":    {"role": "owner", "phone": phone, "reason": "new teammate"},
		"nobody":        {"role": "support", "reason": "new teammate"},
		"two people":    {"role": "support", "phone": phone, "email": "a@example.com", "reason": "new teammate"},
		"bad phone":     {"role": "support", "phone": "12345", "reason": "new teammate"},
		"bad email":     {"role": "support", "email": "not-an-email", "reason": "new teammate"},
		"no reason":     {"role": "support", "phone": phone},
		"the Owner":     {"role": "support", "phone": ownerPhone, "reason": "new teammate"},
		"unknown field": {"role": "support", "phone": phone, "reason": "new teammate", "level": 3},
	} {
		if code, out := invite(owner, bad); code != 400 {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	if code, _ := invite(asha, map[string]any{"role": "support", "phone": phone, "reason": "let me in"}); code != 403 {
		t.Fatalf("a customer invited themselves: %d", code)
	}

	first := owner.must("POST", "/v1/admin/staff/invites", map[string]any{"role": "support", "phone": phone, "reason": "new teammate"})
	// a second invite for the same person closes the first: only the newest code works
	out := owner.must("POST", "/v1/admin/staff/invites", map[string]any{"role": "support_lead", "phone": phone, "reason": "lead, not agent"})
	code := out["code"].(string)
	if len(code) != 9 || out["role"] != "support_lead" || out["for"] != phone {
		t.Fatalf("invite: %v", out)
	}
	if n := auditCount(t, "admin.staff.invite"); n != 2 {
		t.Fatalf("invite audits: %d", n)
	}
	var stored string
	if err := testApp.db.QueryRow(`SELECT detail::text || code_hash FROM admin_invites i JOIN audit_log a ON a.target = i.public_id WHERE i.public_id = $1`, out["id"]).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if plain := strings.ReplaceAll(code, "-", ""); strings.Contains(stored, plain) || strings.Contains(stored, code) {
		t.Fatalf("the invite code was stored or audited in plain text")
	}

	if c, o := accept(stranger, code); c != 400 {
		t.Fatalf("someone else used the code: %d %v", c, o)
	}
	if c, o := accept(asha, first["code"].(string)); c != 400 {
		t.Fatalf("the replaced invite still worked: %d %v", c, o)
	}
	if c, o := accept(asha, "ABCD"); c != 400 {
		t.Fatalf("short code: %d %v", c, o)
	}
	if c, o := accept(asha, strings.ToLower(code)); c != 200 || o["role"] != "support_lead" {
		t.Fatalf("accept: %d %v", c, o)
	}
	if c, o := accept(asha, code); c != 409 || errCode(o) != "already_staff" {
		t.Fatalf("accepting twice: %d %v", c, o)
	}
	asha.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	access := asha.must("GET", "/v1/admin/access", nil)
	if access["role"] != "support_lead" || access["level"] != 2.0 {
		t.Fatalf("access after the invite: %v", access)
	}
	if n := auditCount(t, "admin.staff.invite_accepted"); n != 1 {
		t.Fatalf("accept audits: %d", n)
	}
	// staff other than the Owner cannot invite or see invites
	if c, _ := invite(asha, map[string]any{"role": "operations", "phone": "+919876500093", "reason": "friend"}); c != 403 {
		t.Fatalf("a support lead invited staff: %d", c)
	}
	if c, _ := asha.do("GET", "/v1/admin/staff/invites", nil); c != 403 {
		t.Fatalf("a support lead listed invites: %d", c)
	}
	if c, o := invite(owner, map[string]any{"role": "support", "phone": phone, "reason": "again"}); c != 409 || errCode(o) != "already_staff" {
		t.Fatalf("inviting someone who is staff: %d %v", c, o)
	}
	items := owner.must("GET", "/v1/admin/staff/invites", nil)["items"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["status"] != "accepted" || items[1].(map[string]any)["status"] != "revoked" {
		t.Fatalf("invite list: %v", items)
	}
	// the Owner can still change the role of someone who is staff, and end it
	owner.must("POST", "/v1/admin/users/"+ashaID, map[string]any{"action": "set_role", "role": "support", "reason": "back to agent"})
	owner.must("POST", "/v1/admin/users/"+ashaID, map[string]any{"action": "remove_admin", "reason": "left the team"})
	// inviting an existing account uses that account's own verified phone number
	if c, o := invite(owner, map[string]any{"role": "support", "userId": ashaID, "phone": phone, "reason": "back again"}); c != 400 {
		t.Fatalf("account and phone together: %d %v", c, o)
	}
	if c, _ := invite(owner, map[string]any{"role": "support", "userId": "u_nobodynobodynobo", "reason": "back again"}); c != 404 {
		t.Fatalf("inviting an unknown account: %d", c)
	}
	again := owner.must("POST", "/v1/admin/staff/invites", map[string]any{"role": "finance", "userId": ashaID, "reason": "back again"})
	if again["for"] != phone {
		t.Fatalf("invite by account: %v", again)
	}
	asha.login(phone, foodLat, foodLng, "Asha") // losing staff access ended the old login
	if c, o := accept(asha, again["code"].(string)); c != 200 || o["role"] != "finance" {
		t.Fatalf("accept after leaving: %d %v", c, o)
	}
}

func TestStaffInviteClosesItself(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	const phone, phone2, phone3 = "+919876500094", "+919876500095", "+919876500096"
	ben, cara, dev := client("ben"), client("cara"), client("dev")
	ben.login(phone, foodLat, foodLng, "Ben")
	cara.login(phone2, foodLat, foodLng, "Cara")
	dev.login(phone3, foodLat, foodLng, "Dev")
	body := func(p string) map[string]any {
		return map[string]any{"role": "support", "phone": p, "reason": "new teammate"}
	}

	// five wrong codes close the invite, even for the right code afterwards
	code := owner.must("POST", "/v1/admin/staff/invites", body(phone))["code"].(string)
	for i := 0; i < inviteMaxFails; i++ {
		if c, o := accept(ben, "ZZZZ-ZZZZ"); c != 400 {
			t.Fatalf("wrong code %d: %d %v", i, c, o)
		}
	}
	testApp.rl = newLimiter()
	if c, o := accept(ben, code); c != 400 {
		t.Fatalf("the invite survived five wrong codes: %d %v", c, o)
	}

	// an expired invite does not work
	out := owner.must("POST", "/v1/admin/staff/invites", body(phone2))
	if _, err := testApp.db.Exec(`UPDATE admin_invites SET expires_at = now() - interval '1 minute' WHERE public_id = $1`, out["id"]); err != nil {
		t.Fatal(err)
	}
	if c, o := accept(cara, out["code"].(string)); c != 400 {
		t.Fatalf("expired invite: %d %v", c, o)
	}

	// a revoked invite does not work, and cannot be revoked twice
	out = owner.must("POST", "/v1/admin/staff/invites", body(phone3))
	owner.must("POST", "/v1/admin/staff/invites/"+out["id"].(string)+"/revoke", map[string]any{"reason": "wrong person"})
	if c, o := owner.do("POST", "/v1/admin/staff/invites/"+out["id"].(string)+"/revoke", map[string]any{"reason": "wrong person"}); c != 409 || errCode(o) != "invite_closed" {
		t.Fatalf("revoking twice: %d %v", c, o)
	}
	if c, o := accept(dev, out["code"].(string)); c != 400 {
		t.Fatalf("revoked invite: %d %v", c, o)
	}
	for _, c := range []*tc{ben, cara, dev} {
		if code, _ := c.do("GET", "/v1/admin/pin", nil); code != 403 {
			t.Fatalf("someone became staff without a good invite: %d", code)
		}
	}
}

func TestFoodRefundApproval(t *testing.T) {
	w, client := newFoodWorld(t)
	ops := w.staff(client, "Omar", "+919876500074", "operations")
	lead := w.staff(client, "Lena", "+919876500075", "support_lead")
	support := w.staff(client, "Sara", "+919876500071", "support")
	rider := w.rider(client, "Ravi", "+919876500073", 200)

	// a ₹1,134 order (six dishes), delivered
	out := w.customer.must("POST", "/v1/food/orders", w.orderBody("approval-0001", 6))
	big := out["order"].(map[string]any)["id"].(string)
	toPay := int64(out["order"].(map[string]any)["bill"].(map[string]any)["toPay"].(float64))
	rzpOrder := out["checkout"].(map[string]any)["rzpOrderId"].(string)
	if code, o := w.verify(big, rzpOrder, w.paid(rzpOrder, "captured", int(toPay))); code != 200 {
		t.Fatalf("pay: %d %v", code, o)
	}
	w.deliver(big, rider)
	ask := func(c *tc, amount int64, bearer string) (int, map[string]any) {
		return staffAct(c, big, map[string]any{"action": "refund", "reason": "whole order was wrong", "amountPaise": amount, "bearer": bearer, "requestApproval": true})
	}
	decide := func(c *tc, id, action string) (int, map[string]any) {
		return c.do("POST", "/v1/admin/approvals/"+id, map[string]any{"action": action, "reason": "checked the photos"})
	}
	pending := func(c *tc) []any { return c.must("GET", "/v1/admin/approvals", nil)["items"].([]any) }

	if code, o := ask(support, 30000, "platform"); code != 409 || errCode(o) != "no_approval_needed" {
		t.Fatalf("asking for what you can do yourself: %d %v", code, o)
	}
	if code, o := ask(support, toPay+1, "platform"); code != 409 || errCode(o) != "over_paid" {
		t.Fatalf("asking for more than was paid: %d %v", code, o)
	}
	if code, _ := ask(w.chef, 80000, "platform"); code != 403 {
		t.Fatalf("the kitchen asked for a refund: %d", code)
	}
	if code, o := ask(support, 80000, "platform"); code != 200 {
		t.Fatalf("ask: %d %v", code, o)
	}
	if l := w.ledger(big); l["customer/refund"] != 0 {
		t.Fatalf("asking already moved money: %v", l)
	}
	if code, o := ask(lead, 110000, "platform"); code != 409 || errCode(o) != "approval_waiting" {
		t.Fatalf("a second request on the same order: %d %v", code, o)
	}
	items := pending(lead)
	if len(items) != 1 || items[0].(map[string]any)["canDecide"] != true || items[0].(map[string]any)["amountPaise"] != 80000.0 {
		t.Fatalf("what the lead sees: %v", items)
	}
	id := items[0].(map[string]any)["id"].(string)
	if mine := pending(support); len(mine) != 1 || mine[0].(map[string]any)["canDecide"] != false || mine[0].(map[string]any)["mine"] != true {
		t.Fatalf("what the requester sees: %v", mine)
	}
	// the requester cannot decide, nor can someone without the permission
	if code, _ := decide(support, id, "approve"); code != 403 {
		t.Fatalf("the requester approved: %d", code)
	}
	if code, _ := decide(w.chef, id, "approve"); code != 403 {
		t.Fatalf("the kitchen approved: %d", code)
	}
	if code, _ := decide(lead, id, "cancel"); code != 403 {
		t.Fatalf("someone else cancelled the request: %d", code)
	}
	if code, o := decide(lead, id, "approve"); code != 200 || o["status"] != "approved" {
		t.Fatalf("approve: %d %v", code, o)
	}
	if l := w.ledger(big); l["customer/refund"] != 80000 || l["platform/refund_cost"] != -80000 {
		t.Fatalf("ledger after approval: %v", l)
	}
	if n := w.refundsSent(); len(n) != 1 {
		t.Fatalf("refunds sent: %v", n)
	}
	if code, o := decide(ops, id, "approve"); code != 409 || errCode(o) != "approval_closed" {
		t.Fatalf("deciding twice: %d %v", code, o)
	}
	if auditCount(t, "admin.food.order.refund_request") != 1 || auditCount(t, "admin.approval.approve") != 1 {
		t.Fatalf("audits missing")
	}

	// ₹800 is refunded; ₹300 more is above everyone's ₹1,000 except the Owner's
	if code, o := ask(lead, 30000, "platform"); code != 200 {
		t.Fatalf("the lead asks: %d %v", code, o)
	}
	id = pending(ops)[0].(map[string]any)["id"].(string)
	if code, o := decide(lead, id, "approve"); code != 403 || errCode(o) != "own_request" {
		t.Fatalf("approving your own request: %d %v", code, o)
	}
	if code, o := decide(ops, id, "approve"); code != 403 || errCode(o) != "over_limit" {
		t.Fatalf("approving above your own limit: %d %v", code, o)
	}
	if code, o := decide(w.owner, id, "reject"); code != 200 || o["status"] != "rejected" {
		t.Fatalf("reject: %d %v", code, o)
	}
	if l := w.ledger(big); l["customer/refund"] != 80000 {
		t.Fatalf("a rejected request moved money: %v", l)
	}

	// cancel by the requester; an expired request cannot be approved
	if code, o := ask(lead, 30000, "platform"); code != 200 {
		t.Fatalf("ask again: %d %v", code, o)
	}
	id = pending(lead)[0].(map[string]any)["id"].(string)
	if code, o := decide(lead, id, "cancel"); code != 200 || o["status"] != "cancelled" {
		t.Fatalf("cancel: %d %v", code, o)
	}
	if code, o := ask(lead, 30000, "platform"); code != 200 {
		t.Fatalf("ask a third time: %d %v", code, o)
	}
	id = pending(lead)[0].(map[string]any)["id"].(string)
	w.exec(`UPDATE approval_requests SET expires_at = now() - interval '1 minute' WHERE public_id = $1`, id)
	if code, o := decide(w.owner, id, "approve"); code != 409 || errCode(o) != "approval_expired" {
		t.Fatalf("approving an expired request: %d %v", code, o)
	}
	if len(pending(w.owner)) != 0 {
		t.Fatalf("an expired request still waits")
	}
	done := w.owner.must("GET", "/v1/admin/approvals?status=done", nil)["items"].([]any)
	if len(done) != 4 || done[0].(map[string]any)["status"] != "expired" {
		t.Fatalf("history: %v", done)
	}
	// the expired one no longer blocks a new request, and the Owner can approve it
	if code, o := ask(lead, 30000, "restaurant"); code != 200 {
		t.Fatalf("ask after expiry: %d %v", code, o)
	}
	id = pending(w.owner)[0].(map[string]any)["id"].(string)
	if code, o := decide(w.owner, id, "approve"); code != 200 {
		t.Fatalf("the Owner approves: %d %v", code, o)
	}
	if l := w.ledger(big); l["customer/refund"] != 110000 || l["restaurant/refund_deduction"] != -30000 {
		t.Fatalf("final ledger: %v", l)
	}
}

func TestFoodContactReveal(t *testing.T) {
	w, client := newFoodWorld(t)
	lead := w.staff(client, "Lena", "+919876500075", "support_lead")
	support := w.staff(client, "Sara", "+919876500071", "support")
	orderID, _ := w.placeAndPay("reveal-0001")
	reveal := func(c *tc, who, reason string) (int, map[string]any) {
		return c.do("POST", "/v1/admin/food/orders/"+orderID+"/reveal", map[string]any{"who": who, "reason": reason})
	}
	// screens stay masked for the lead
	d := lead.must("GET", "/v1/admin/food/orders/"+orderID, nil)["order"].(map[string]any)
	masked := d["customer"].(map[string]any)["phone"].(string)
	if !strings.Contains(masked, "*") && !strings.Contains(masked, "•") && !strings.Contains(masked, "x") && !strings.Contains(masked, "X") {
		t.Fatalf("the customer's phone is not masked on the order: %q", masked)
	}
	if code, _ := reveal(support, "customer", "customer asked for a call back"); code != 403 {
		t.Fatalf("a support agent opened a number: %d", code)
	}
	if code, _ := reveal(w.customer, "customer", "it is my own number"); code != 403 {
		t.Fatalf("a customer on the staff endpoint: %d", code)
	}
	for name, bad := range map[string][2]string{"no reason": {"customer", ""}, "odd who": {"restaurant", "need to call"}} {
		if code, o := reveal(lead, bad[0], bad[1]); code != 400 {
			t.Fatalf("%s: %d %v", name, code, o)
		}
	}
	if code, o := reveal(lead, "rider", "rider is not moving"); code != 409 || errCode(o) != "no_rider" {
		t.Fatalf("rider before one is assigned: %d %v", code, o)
	}
	code, out := reveal(lead, "customer", "customer asked for a call back")
	if code != 200 || out["phone"] == masked || !strings.HasPrefix(out["phone"].(string), "+91") {
		t.Fatalf("reveal: %d %v", code, out)
	}
	if n := auditCount(t, "admin.pii.reveal"); n != 1 {
		t.Fatalf("reveal audits: %d", n)
	}
	var detail string
	if err := testApp.db.QueryRow(`SELECT detail::text FROM audit_log WHERE action = 'admin.pii.reveal'`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detail, out["phone"].(string)) || !strings.Contains(detail, "call back") {
		t.Fatalf("reveal audit: %s", detail)
	}
}

func TestStaffFreshCodeForHighRisk(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	asha := client("asha")
	ashaID := asha.login("+919876500097", foodLat, foodLng, "Asha")
	makeStaff(t, asha, ashaID, "support")
	setRole := func(role string) (int, map[string]any) {
		return owner.do("POST", "/v1/admin/users/"+ashaID, map[string]any{"action": "set_role", "role": role, "reason": "team change"})
	}
	// two-step login off: nothing extra is asked
	if code, o := setRole("support_lead"); code != 200 {
		t.Fatalf("role change without two-step login: %d %v", code, o)
	}
	if code, o := owner.do("POST", "/v1/admin/fresh", map[string]any{"code": "123456"}); code != 409 || errCode(o) != "totp_off" {
		t.Fatalf("fresh code while two-step login is off: %d %v", code, o)
	}

	testApp.cfg.AdminSecretKey = "fresh-admin-secret-key-0123456789abcdef"
	owner.must("POST", "/v1/admin/pin/lock", map[string]any{})
	secret, backup := enroll(t, owner)
	stale := func() {
		t.Helper()
		if _, err := testApp.db.Exec(`UPDATE sessions SET admin_fresh_until = now() - interval '1 second'`); err != nil {
			t.Fatal(err)
		}
	}
	stale()
	// the panel is open, ordinary work goes on, but high-risk actions ask for a new code
	owner.must("GET", "/v1/admin/overview", nil)
	if code, o := setRole("support"); code != 403 || errCode(o) != "fresh_code_required" {
		t.Fatalf("role change with a stale code: %d %v", code, o)
	}
	if code, o := invite(owner, map[string]any{"role": "support", "phone": "+919876500098", "reason": "new teammate"}); code != 403 || errCode(o) != "fresh_code_required" {
		t.Fatalf("invite with a stale code: %d %v", code, o)
	}
	if code, o := owner.do("POST", "/v1/admin/fresh", map[string]any{"code": "000000"}); code != 400 {
		t.Fatalf("wrong fresh code: %d %v", code, o)
	}
	if code, o := owner.do("POST", "/v1/admin/fresh", map[string]any{}); code != 400 {
		t.Fatalf("empty fresh code: %d %v", code, o)
	}
	owner.must("POST", "/v1/admin/fresh", map[string]any{"code": codeNow(t, secret, 1)})
	if code, o := setRole("support"); code != 200 {
		t.Fatalf("role change after a fresh code: %d %v", code, o)
	}
	// the same code cannot be typed again; a backup code works once
	stale()
	if code, _ := owner.do("POST", "/v1/admin/fresh", map[string]any{"code": codeNow(t, secret, 1)}); code != 400 {
		t.Fatalf("a used code was accepted again: %d", code)
	}
	owner.must("POST", "/v1/admin/fresh", map[string]any{"backupCode": backup[0]})
	if code, o := setRole("operations"); code != 200 {
		t.Fatalf("role change after a backup code: %d %v", code, o)
	}
	// unlocking with a code counts as fresh; five wrong fresh codes lock the panel
	owner.must("POST", "/v1/admin/pin/lock", map[string]any{})
	testApp.rl = newLimiter()
	if code, o := unlock(owner, map[string]any{"backupCode": backup[1]}); code != 200 {
		t.Fatalf("unlock: %d %v", code, o)
	}
	if code, o := setRole("finance"); code != 200 {
		t.Fatalf("role change right after unlock: %d %v", code, o)
	}
	for i := 0; i < pinMaxFails-1; i++ {
		if code, _ := owner.do("POST", "/v1/admin/fresh", map[string]any{"code": "000000"}); code != 400 {
			t.Fatalf("wrong code %d: %d", i, code)
		}
	}
	if code, o := owner.do("POST", "/v1/admin/fresh", map[string]any{"code": "000000"}); code != 429 || errCode(o) != "pin_locked" {
		t.Fatalf("fifth wrong code: %d %v", code, o)
	}
	if code, _ := owner.do("GET", "/v1/admin/overview", nil); code != 423 {
		t.Fatalf("the panel stayed open after five wrong codes: %d", code)
	}
}
