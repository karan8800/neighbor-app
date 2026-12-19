package app

import (
	"net/http"
	"testing"
	"time"
)

// Staff two-step login: PIN, then a code from an authenticator app.

func TestTOTPMatchesRFC6238(t *testing.T) {
	secret := []byte("12345678901234567890") // the RFC's SHA-1 test key
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"} {
		if got := totpAt(secret, at/totpStepSeconds); got != want {
			t.Fatalf("code at %d = %s, want %s", at, got, want)
		}
	}
}

// codeNow is what the staff member's app shows, `ahead` steps from now.
func codeNow(t *testing.T, base32Secret string, ahead int64) string {
	t.Helper()
	secret, err := totpBase32.DecodeString(base32Secret)
	if err != nil {
		t.Fatal(err)
	}
	return totpAt(secret, time.Now().Unix()/totpStepSeconds+ahead)
}

func unlock(c *tc, extra map[string]any) (int, map[string]any) {
	body := map[string]any{"pin": testPin}
	for k, v := range extra {
		body[k] = v
	}
	return c.do("POST", "/v1/admin/pin/unlock", body)
}

// enroll takes a locked staff session through PIN → setup → confirm and returns the secret and backup codes.
func enroll(t *testing.T, c *tc) (secret string, backup []any) {
	t.Helper()
	if code, out := unlock(c, nil); code != 200 || out["unlocked"] != false || out["totp"] != "enroll" {
		t.Fatalf("PIN before setup: %d %v", code, out)
	}
	secret = c.must("POST", "/v1/admin/totp/setup", map[string]any{})["secret"].(string)
	out := c.must("POST", "/v1/admin/totp/confirm", map[string]any{"code": codeNow(t, secret, -1)})
	return secret, out["backupCodes"].([]any)
}

func TestStaffTwoStepLogin(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	user := client("user")
	user.login("+919876500081", foodLat, foodLng, "Plain")

	// without the server key nothing changes: PIN only
	if st := owner.must("GET", "/v1/admin/pin", nil); st["totp"] != "off" || st["unlocked"] != true {
		t.Fatalf("status without a key: %v", st)
	}
	if code, out := owner.do("POST", "/v1/admin/totp/setup", map[string]any{}); code != 409 || errCode(out) != "totp_off" {
		t.Fatalf("setup without a key: %d %v", code, out)
	}

	testApp.cfg.AdminSecretKey = "test-admin-secret-key-0123456789abcdef"
	owner.must("POST", "/v1/admin/pin/lock", map[string]any{})
	if st := owner.must("GET", "/v1/admin/pin", nil); st["totp"] != "enroll" || st["unlocked"] != false {
		t.Fatalf("status before setup: %v", st)
	}
	if code, _ := user.do("POST", "/v1/admin/totp/setup", map[string]any{}); code != 403 {
		t.Fatalf("a customer set up staff login: %d", code)
	}
	if code, _ := owner.do("POST", "/v1/admin/totp/setup", map[string]any{}); code != http.StatusLocked {
		t.Fatalf("setup before the PIN: %d", code)
	}

	// the PIN alone opens only the setup, never the panel
	if code, out := unlock(owner, nil); code != 200 || out["unlocked"] != false {
		t.Fatalf("PIN before setup: %d %v", code, out)
	}
	if code, _ := owner.do("GET", "/v1/admin/overview", nil); code != http.StatusLocked {
		t.Fatalf("the panel opened without the second step: %d", code)
	}
	if code, out := owner.do("POST", "/v1/admin/totp/confirm", map[string]any{"code": "123456"}); code != 409 || errCode(out) != "totp_no_setup" {
		t.Fatalf("confirm before setup: %d %v", code, out)
	}
	set := owner.must("POST", "/v1/admin/totp/setup", map[string]any{})
	secret := set["secret"].(string)
	if len(secret) != 32 || set["uri"] == "" {
		t.Fatalf("setup: %v", set)
	}
	var stored []byte
	if err := testApp.db.QueryRow(`SELECT secret_enc FROM admin_totp`).Scan(&stored); err != nil || len(stored) < 40 {
		t.Fatalf("stored secret: %d bytes, %v", len(stored), err)
	}
	if raw, _ := totpBase32.DecodeString(secret); string(stored) == string(raw) || len(stored) == len(raw) {
		t.Fatalf("the secret is stored in plain text")
	}
	bad := "000000"
	if bad == codeNow(t, secret, 0) || bad == codeNow(t, secret, -1) || bad == codeNow(t, secret, 1) {
		bad = "999999"
	}
	if code, _ := owner.do("POST", "/v1/admin/totp/confirm", map[string]any{"code": bad}); code != 400 {
		t.Fatalf("wrong first code: %d", code)
	}
	before := auditCount(t, "admin.totp_enrolled")
	done := owner.must("POST", "/v1/admin/totp/confirm", map[string]any{"code": codeNow(t, secret, -1)})
	backup := done["backupCodes"].([]any)
	if len(backup) != totpBackupCodes || done["unlocked"] != true || auditCount(t, "admin.totp_enrolled") != before+1 {
		t.Fatalf("confirm: %v", done)
	}
	owner.must("GET", "/v1/admin/overview", nil)
	if st := owner.must("GET", "/v1/admin/pin", nil); st["totp"] != "on" {
		t.Fatalf("status after setup: %v", st)
	}

	// from now on: PIN and a fresh code
	owner.must("POST", "/v1/admin/pin/lock", map[string]any{})
	if code, out := unlock(owner, nil); code != 400 || errCode(out) != "totp_required" {
		t.Fatalf("PIN only: %d %v", code, out)
	}
	if code, _ := owner.do("GET", "/v1/admin/overview", nil); code != http.StatusLocked {
		t.Fatalf("the PIN alone opened the panel: %d", code)
	}
	if code, _ := unlock(owner, map[string]any{"code": codeNow(t, secret, -1)}); code != 400 {
		t.Fatalf("a used code was accepted again: %d", code)
	}
	var fails int
	if err := testApp.db.QueryRow(`SELECT admin_pin_fails FROM users WHERE phone = $1`, ownerPhone).Scan(&fails); err != nil || fails != 1 {
		t.Fatalf("a wrong code must count as a failed try: %d %v", fails, err)
	}
	if code, out := unlock(owner, map[string]any{"code": codeNow(t, secret, 0)}); code != 200 || out["unlocked"] != true {
		t.Fatalf("PIN and code: %d %v", code, out)
	}
	owner.must("GET", "/v1/admin/overview", nil)

	// a second staff member: backup codes, the Owner's reset, and what must not work
	staff := client("staff")
	staffID := staff.login("+919876500082", foodLat, foodLng, "Sara")
	if _, err := testApp.db.Exec(`UPDATE users SET role = 'admin', admin_scope = 'support' WHERE public_id = $1`, staffID); err != nil {
		t.Fatal(err)
	}
	staffSecret, staffBackup := enroll(t, staff)
	staff.must("POST", "/v1/admin/pin/lock", map[string]any{})
	if code, _ := unlock(staff, map[string]any{"backupCode": backup[0]}); code != 400 {
		t.Fatalf("another person's backup code worked: %d", code)
	}
	if code, out := unlock(staff, map[string]any{"backupCode": staffBackup[0]}); code != 200 {
		t.Fatalf("backup code: %d %v", code, out)
	}
	staff.must("POST", "/v1/admin/pin/lock", map[string]any{})
	if code, _ := unlock(staff, map[string]any{"backupCode": staffBackup[0]}); code != 400 {
		t.Fatalf("a backup code worked twice: %d", code)
	}
	// a secret copied from another account's row is useless
	if _, err := testApp.db.Exec(`UPDATE admin_totp SET secret_enc = (SELECT secret_enc FROM admin_totp t JOIN users u ON u.id = t.user_id WHERE u.phone = $1)
		WHERE user_id = (SELECT id FROM users WHERE public_id = $2)`, ownerPhone, staffID); err != nil {
		t.Fatal(err)
	}
	if st := staff.must("GET", "/v1/admin/pin", nil); st["totp"] != "enroll" {
		t.Fatalf("a transplanted secret was accepted: %v", st)
	}

	// support staff cannot reset anyone; the Owner can reset staff but not through this door themself
	ownerID := owner.must("GET", "/v1/me", nil)["id"].(string)
	staffSecret, _ = enrollAgain(t, staff)
	if code, _ := staff.do("POST", "/v1/admin/users/"+ownerID, map[string]any{"action": "reset_2fa", "reason": "let me in"}); code != 403 {
		t.Fatalf("support reset the Owner's second step: %d", code)
	}
	if code, _ := owner.do("POST", "/v1/admin/users/"+ownerID, map[string]any{"action": "reset_2fa", "reason": "testing myself"}); code != 400 {
		t.Fatalf("Owner reset their own through the staff door: %d", code)
	}
	owner.must("POST", "/v1/admin/users/"+staffID, map[string]any{"action": "reset_2fa", "reason": "Sara lost her phone"})
	if code, _ := staff.do("GET", "/v1/crm/me", nil); code != http.StatusLocked {
		t.Fatalf("a reset must lock the staff member's sessions: %d", code)
	}
	if st := staff.must("GET", "/v1/admin/pin", nil); st["totp"] != "enroll" {
		t.Fatalf("after the Owner's reset: %v", st)
	}
	_ = staffSecret

	// moving to a new phone: unlocked, with a fresh code
	if code, _ := owner.do("POST", "/v1/admin/totp/reset", map[string]any{"code": bad}); code != 400 {
		t.Fatalf("reset with a wrong code: %d", code)
	}
	owner.must("POST", "/v1/admin/totp/reset", map[string]any{"code": codeNow(t, secret, 1)})
	if code, _ := owner.do("GET", "/v1/admin/overview", nil); code != http.StatusLocked {
		t.Fatalf("the panel stayed open after the reset: %d", code)
	}
	if st := owner.must("GET", "/v1/admin/pin", nil); st["totp"] != "enroll" {
		t.Fatalf("after the Owner's own reset: %v", st)
	}
}

// enrollAgain is enroll for a staff member whose earlier secret can no longer be read.
func enrollAgain(t *testing.T, c *tc) (string, []any) {
	t.Helper()
	testApp.rl = newLimiter() // this test makes more unlock tries in a second than a person makes in a minute
	return enroll(t, c)
}

// Changing ADMIN_SECRET_KEY is the break-glass: nobody's old secret works and everybody sets up again.
func TestStaffTwoStepKeyChange(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	testApp.cfg.AdminSecretKey = "first-admin-secret-key-0123456789abcdef"
	owner.must("POST", "/v1/admin/pin/lock", map[string]any{})
	secret, _ := enroll(t, owner)
	owner.must("POST", "/v1/admin/pin/lock", map[string]any{})
	testApp.cfg.AdminSecretKey = "second-admin-secret-key-0123456789abcdef"
	if code, out := unlock(owner, map[string]any{"code": codeNow(t, secret, 0)}); code != 200 || out["unlocked"] != false || out["totp"] != "enroll" {
		t.Fatalf("after the key changed: %d %v", code, out)
	}
	if code, _ := owner.do("GET", "/v1/admin/overview", nil); code != http.StatusLocked {
		t.Fatalf("the panel opened with the old secret: %d", code)
	}
	fresh := owner.must("POST", "/v1/admin/totp/setup", map[string]any{})["secret"].(string)
	if fresh == secret {
		t.Fatalf("the same secret was issued again")
	}
	owner.must("POST", "/v1/admin/totp/confirm", map[string]any{"code": codeNow(t, fresh, 0)})
	owner.must("GET", "/v1/admin/overview", nil)

	// logging in again on another device must not open the panel by itself
	phone2 := client("owner on another phone")
	phone2.login(ownerPhone, foodLat, foodLng, "Owner")
	if code, _ := phone2.do("GET", "/v1/admin/overview", nil); code != http.StatusLocked {
		t.Fatalf("a fresh login opened the panel without the second step: %d", code)
	}
	if code, out := unlock(phone2, nil); code != 400 || errCode(out) != "totp_required" {
		t.Fatalf("PIN only on the new device: %d %v", code, out)
	}
}
