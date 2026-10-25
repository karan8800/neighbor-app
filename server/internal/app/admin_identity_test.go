package app

import (
	"testing"

	"github.com/neighbor-app/server/internal/config"
)

// Legacy admins have operational access only until an owner explicitly grants a scope.
func TestAdminIdentityLegacyStaffCannotGrantAdmin(t *testing.T) {
	_, client := setup(t)
	staff, customer := client("staff"), client("customer")
	staff.login("+919999900001", 12.91, 77.64, "Operator")
	id := customer.login("+919876555001", 12.91, 77.64, "Customer")
	code, out := staff.do("POST", "/v1/admin/users/"+id, map[string]any{"action": "make_admin"})
	if code != 403 {
		t.Fatalf("legacy staff granted admin access: %d %v", code, out)
	}
}

func TestAdminIdentityPanelPINDoesNotReplaceLoginPIN(t *testing.T) {
	_, client := setup(t)
	admin := client("admin")
	id := admin.login("+919999900001", 12.91, 77.64, "Operator")
	admin.must("PUT", "/v1/admin/pin", map[string]any{"pin": "7392"})
	var loginHash string
	if err := testApp.db.QueryRow(`SELECT pin_hash FROM users WHERE public_id=$1`, id).Scan(&loginHash); err != nil {
		t.Fatal(err)
	}
	if !checkSecret(loginHash, testPin) || checkSecret(loginHash, "7392") {
		t.Fatal("admin panel PIN changed the account login PIN")
	}
}

func TestAdminIdentityMissingPINDoesNotBypassLock(t *testing.T) {
	_, client := setup(t)
	admin := client("admin")
	id := admin.login("+919999900001", 12.91, 77.64, "Operator")
	admin.must("POST", "/v1/admin/pin/lock", nil)
	if _, err := testApp.db.Exec(`UPDATE users SET pin_hash='' WHERE public_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	code, out := admin.do("GET", "/v1/admin/overview", nil)
	if code != 423 {
		t.Fatalf("missing PIN bypassed admin lock: %d %v", code, out)
	}
}

func TestAdminIdentityPermissionMatrix(t *testing.T) {
	a := &App{cfg: config.Config{OwnerPhones: []string{"+919999900099"}, OwnerEmails: []string{"owner@example.com"}}}
	for _, tc := range []struct {
		name    string
		u       *user
		role    string
		allowed []string
		denied  []string
	}{
		{"anonymous", nil, "user", nil, ownerPermissions},
		{"customer", &user{Role: "user", Phone: "+919999900099"}, "user", nil, ownerPermissions},
		{"legacy", &user{Role: "admin"}, "operations", []string{"view_users", "view_orders", "manage_orders", "manage_users"}, []string{"view_contacts", "manage_staff", "manage_finance", "manage_settings", "view_audit"}},
		{"support", &user{Role: "admin", AdminScope: "support"}, "support", []string{"view_users", "view_orders"}, []string{"manage_users", "manage_orders", "view_contacts", "view_finance"}},
		{"finance", &user{Role: "admin", AdminScope: "finance"}, "finance", []string{"view_finance", "manage_finance"}, []string{"view_contacts", "view_users", "manage_staff", "manage_orders"}},
		{"invalid", &user{Role: "admin", AdminScope: "root"}, "user", nil, ownerPermissions},
		{"phone owner", &user{Role: "admin", Phone: "+919999900099"}, "owner", ownerPermissions, []string{"invented_permission"}},
		{"verified email owner", &user{Role: "admin", Email: "OWNER@example.com", Google: true}, "owner", ownerPermissions, nil},
		{"unverified email", &user{Role: "admin", Email: "owner@example.com"}, "operations", nil, []string{"view_contacts", "manage_staff"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if role := a.adminRole(tc.u); role != tc.role {
				t.Fatalf("role=%s want %s", role, tc.role)
			}
			for _, permission := range tc.allowed {
				if !a.hasAdminPermission(tc.u, permission) {
					t.Errorf("denied %s", permission)
				}
			}
			for _, permission := range tc.denied {
				if a.hasAdminPermission(tc.u, permission) {
					t.Errorf("allowed %s", permission)
				}
			}
		})
	}
}

func TestAdminIdentityResetRevokesSessionsAndLoginTickets(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900099"}
	owner, victim := client("owner"), client("customer")
	owner.login("+919999900099", 12.91, 77.64, "OwnerRealName")
	id := victim.login("+919876555009", 12.91, 77.64, "Customer")
	otp := victim.must("POST", "/v1/auth/otp", map[string]any{"phone": "+919876555009"})
	ticket := victim.must("POST", "/v1/auth/verify", map[string]any{"phone": "+919876555009", "code": otp["devCode"]})
	pendingOTP := victim.must("POST", "/v1/auth/otp", map[string]any{"phone": "+919876555009"})
	owner.must("POST", "/v1/admin/users/"+id, map[string]any{"action": "reset_pin", "reason": "Customer confirmed account recovery"})
	if code, out := victim.do("GET", "/v1/me", nil); code != 401 {
		t.Fatalf("old session survived reset: %d %v", code, out)
	}
	if code, out := victim.do("POST", "/v1/auth/pin", map[string]any{"ticket": ticket["ticket"], "pin": testPin}); code != 401 {
		t.Fatalf("old login ticket survived reset: %d %v", code, out)
	}
	if code, out := victim.do("POST", "/v1/auth/verify", map[string]any{"phone": "+919876555009", "code": pendingOTP["devCode"]}); code != 400 {
		t.Fatalf("old pending OTP survived reset: %d %v", code, out)
	}
	var audits int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action='admin.user.reset_pin' AND target=$1 AND detail->>'reason'='Customer confirmed account recovery'`, id).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("reset audit missing: %d %v", audits, err)
	}
	if me := owner.must("GET", "/v1/me", nil); me["nick"] != "OwnerRealName" {
		t.Fatalf("owner identity overwritten: %v", me)
	}
}

func TestAdminIdentityStaffRemovalSurvivesAllowlistLogin(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900099"}
	owner, staff := client("owner"), client("staff")
	ownerID := owner.login("+919999900099", 12.91, 77.64, "Owner")
	id := staff.login("+919999900001", 12.91, 77.64, "Staff")
	for _, action := range []string{"pause", "reset_pin", "remove_admin"} {
		if code, out := staff.do("POST", "/v1/admin/users/"+ownerID, map[string]any{"action": action, "reason": "Attempt to change owner"}); code != 403 {
			t.Fatalf("staff changed owner via %s: %d %v", action, code, out)
		}
	}
	owner.must("POST", "/v1/admin/users/"+id, map[string]any{"action": "set_role", "role": "user", "reason": "Staff access has ended"})
	if code, out := staff.do("GET", "/v1/me", nil); code != 401 {
		t.Fatalf("staff session remained live: %d %v", code, out)
	}
	otp := staff.must("POST", "/v1/auth/otp", map[string]any{"phone": "+919999900001"})
	staff.pin(staff.must("POST", "/v1/auth/verify", map[string]any{"phone": "+919999900001", "code": otp["devCode"]}))
	if me := staff.must("GET", "/v1/me", nil); me["isAdmin"] != false {
		t.Fatalf("allowlist restored removed staff: %v", me)
	}
}

func TestAdminIdentityProfileCorrectionsRequireReasonAndAudit(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900099"}
	owner, customer := client("owner"), client("customer")
	owner.login("+919999900099", 12.91, 77.64, "Owner")
	id := customer.login("+919876555008", 12.91, 77.64, "WrongName")
	for _, body := range []map[string]any{
		{"action": "edit", "nick": "Right Name"},
		{"action": "edit", "phone": "+919876555007", "reason": "Unsafe contact substitution"},
		{"action": "edit", "email": "elsewhere@example.com", "reason": "Unsafe contact substitution"},
		{"action": "edit", "upi": "attacker@bank", "reason": "Unsafe payout substitution"},
	} {
		if code, out := owner.do("POST", "/v1/admin/users/"+id, body); code != 400 {
			t.Fatalf("unsafe profile edit accepted: %d %v", code, out)
		}
	}
	owner.must("POST", "/v1/admin/users/"+id, map[string]any{"action": "edit", "nick": "Right Name", "reason": "Customer requested spelling correction"})
	var name, before, after string
	if err := testApp.db.QueryRow(`SELECT name FROM users WHERE public_id=$1`, id).Scan(&name); err != nil || name != "Right Name" {
		t.Fatalf("correction missing: %s %v", name, err)
	}
	if err := testApp.db.QueryRow(`SELECT detail->'before'->>'nick', detail->'after'->>'nick' FROM audit_log WHERE action='admin.user.edit' AND target=$1`, id).Scan(&before, &after); err != nil || before != "WrongName" || after != "Right Name" {
		t.Fatalf("audit incorrect: %s/%s %v", before, after, err)
	}
}

func TestAdminIdentityDedicatedPINRecoveryAndNewLogin(t *testing.T) {
	_, client := setup(t)
	admin := client("admin")
	id := admin.login("+919999900001", 12.91, 77.64, "Operator")
	configured := admin.must("PUT", "/v1/admin/pin", map[string]any{"pin": "7392"})
	admin.login("+919999900001", 12.91, 77.64, "Operator")
	status := admin.must("GET", "/v1/admin/pin", nil)
	if status["dedicatedPinSet"] != true || status["unlocked"] != false {
		t.Fatalf("login PIN bypassed separate panel PIN: %v", status)
	}
	if code, out := admin.do("GET", "/v1/admin/overview", nil); code != 423 {
		t.Fatalf("dedicated PIN was not enforced: %d %v", code, out)
	}
	if code, out := admin.do("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin}); code != 400 {
		t.Fatalf("account PIN unlocked separate panel PIN: %d %v", code, out)
	}
	admin.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": "7392"})
	admin.must("POST", "/v1/admin/pin/lock", map[string]any{})
	admin.must("POST", "/v1/admin/pin/unlock", map[string]any{"recovery": configured["recoveryCode"]})
	status = admin.must("GET", "/v1/admin/pin", nil)
	if status["dedicatedPinSet"] != false || status["pinSet"] != true {
		t.Fatalf("recovery removed account PIN protection: %v", status)
	}
	var loginHash, recoveryHash string
	if err := testApp.db.QueryRow(`SELECT pin_hash, admin_recovery_hash FROM users WHERE public_id=$1`, id).Scan(&loginHash, &recoveryHash); err != nil {
		t.Fatal(err)
	}
	if !checkSecret(loginHash, testPin) || recoveryHash != "" {
		t.Fatal("admin recovery changed account PIN or left reusable recovery code")
	}
	if code, out := admin.do("POST", "/v1/admin/pin/unlock", map[string]any{"recovery": configured["recoveryCode"]}); code != 400 {
		t.Fatalf("recovery code was reusable: %d %v", code, out)
	}
}

func TestAdminIdentityClearingPanelPINRetainsLoginProtection(t *testing.T) {
	_, client := setup(t)
	admin := client("admin")
	id := admin.login("+919999900001", 12.91, 77.64, "Operator")
	admin.must("PUT", "/v1/admin/pin", map[string]any{"pin": "7392"})
	admin.must("DELETE", "/v1/admin/pin", map[string]any{"pin": "7392"})
	status := admin.must("GET", "/v1/admin/pin", nil)
	if status["pinSet"] != true || status["dedicatedPinSet"] != false || status["unlocked"] != false {
		t.Fatalf("clear removed admin protection: %v", status)
	}
	var loginHash string
	if err := testApp.db.QueryRow(`SELECT pin_hash FROM users WHERE public_id=$1`, id).Scan(&loginHash); err != nil || !checkSecret(loginHash, testPin) {
		t.Fatalf("account PIN changed on clear: %v", err)
	}
	admin.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
}

func TestAdminIdentityMutationRollsBackWhenAuditFails(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900099"}
	owner, customer := client("owner"), client("customer")
	owner.login("+919999900099", 12.91, 77.64, "Owner")
	id := customer.login("+919876555008", 12.91, 77.64, "Original")
	if _, err := testApp.db.Exec(`CREATE FUNCTION fail_admin_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test audit unavailable'; END $$;
		CREATE TRIGGER fail_admin_audit BEFORE INSERT ON audit_log FOR EACH ROW EXECUTE FUNCTION fail_admin_audit()`); err != nil {
		t.Fatal(err)
	}
	if code, out := owner.do("POST", "/v1/admin/users/"+id, map[string]any{"action": "edit", "nick": "Changed", "reason": "Customer asked for correction"}); code != 500 {
		t.Fatalf("unaudited mutation accepted: %d %v", code, out)
	}
	var name string
	if err := testApp.db.QueryRow(`SELECT name FROM users WHERE public_id=$1`, id).Scan(&name); err != nil || name != "Original" {
		t.Fatalf("failed audit left committed profile change: %s %v", name, err)
	}
}

func TestAdminIdentityWrongPINLocksPersistently(t *testing.T) {
	_, client := setup(t)
	admin := client("admin")
	id := admin.login("+919999900001", 12.91, 77.64, "Operator")
	admin.must("POST", "/v1/admin/pin/lock", map[string]any{})
	for i := 0; i < 5; i++ {
		code, out := admin.do("POST", "/v1/admin/pin/unlock", map[string]any{"pin": "1111"})
		want := 400
		if i == 4 {
			want = 429
		}
		if code != want {
			t.Fatalf("wrong PIN %d: %d %v", i+1, code, out)
		}
	}
	var locked bool
	if err := testApp.db.QueryRow(`SELECT admin_pin_locked_until>now() FROM users WHERE public_id=$1`, id).Scan(&locked); err != nil || !locked {
		t.Fatalf("admin PIN lock did not persist in database: %v", err)
	}
}
