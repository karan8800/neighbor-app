package app

import "testing"

// With PHONE_SIGNUP=false (no SMS provider yet), phone login keeps working for accounts that already
// have a PIN, but nobody can create an account, or claim one without a PIN, by typing a number.
func TestPhoneSignupClosedKeepsExistingPhoneLogins(t *testing.T) {
	_, client := setup(t)
	existing := client("existing")
	existing.login("+919876560001", 12.91, 77.64, "Asha")
	if _, err := testApp.db.Exec(`INSERT INTO users (public_id, phone, name) VALUES ('u_nopin000001', '+919876560003', 'NoPin')`); err != nil {
		t.Fatal(err)
	}
	testApp.cfg.PhoneSignupClosed = true
	t.Cleanup(func() { testApp.cfg.PhoneSignupClosed = false })

	if cfg := client("anon").must("GET", "/v1/auth/config", nil); cfg["phoneSignup"] != false || cfg["phone"] != true {
		t.Fatalf("auth config: %v", cfg)
	}

	// a new number: no code is made, and the message points to Google
	stranger := client("stranger")
	code, out := stranger.do("POST", "/v1/auth/otp", map[string]string{"phone": "+919876560002"})
	if code != 403 || errCode(out) != "phone_signup_closed" || out["devCode"] != nil {
		t.Fatalf("new number: %d %v", code, out)
	}
	var codes int
	testApp.db.QueryRow(`SELECT count(*) FROM otp_codes WHERE phone = '+919876560002'`).Scan(&codes)
	if codes != 0 {
		t.Fatal("a code was created for a new number")
	}
	// an account without a PIN can't be claimed by whoever types its number
	if code, out := stranger.do("POST", "/v1/auth/otp", map[string]string{"phone": "+919876560003"}); code != 403 || errCode(out) != "phone_signup_closed" {
		t.Fatalf("account without a PIN: %d %v", code, out)
	}
	// verify can't be used to create an account either (a code left from before the switch)
	testApp.cfg.PhoneSignupClosed = false
	pending := stranger.must("POST", "/v1/auth/otp", map[string]string{"phone": "+919876560004"})["devCode"].(string)
	testApp.cfg.PhoneSignupClosed = true
	if code, out := stranger.do("POST", "/v1/auth/verify", map[string]string{"phone": "+919876560004", "code": pending}); code != 403 || errCode(out) != "phone_signup_closed" {
		t.Fatalf("verify for a new number: %d %v", code, out)
	}
	var users int
	testApp.db.QueryRow(`SELECT count(*) FROM users WHERE phone IN ('+919876560002', '+919876560004')`).Scan(&users)
	if users != 0 {
		t.Fatal("an account was created by phone")
	}

	// the existing account still logs in with its number and PIN
	again := client("again")
	otp := again.must("POST", "/v1/auth/otp", map[string]string{"phone": "+919876560001"})
	step := again.must("POST", "/v1/auth/verify", map[string]string{"phone": "+919876560001", "code": otp["devCode"].(string)})
	if step["step"] != "pin" {
		t.Fatalf("existing account step: %v", step)
	}
	again.pin(step)
	if me := again.must("GET", "/v1/me", nil); me["nick"] != "Asha" {
		t.Fatalf("existing account login: %v", me)
	}

	// the owner's number always works (to recover access)
	testApp.cfg.OwnerPhones = []string{"+919999900077"}
	t.Cleanup(func() { testApp.cfg.OwnerPhones = nil })
	if code, out := client("owner").do("POST", "/v1/auth/otp", map[string]string{"phone": "+919999900077"}); code != 200 {
		t.Fatalf("owner number: %d %v", code, out)
	}
}

func TestPhoneSignupOpenByDefault(t *testing.T) {
	_, client := setup(t)
	if cfg := client("anon").must("GET", "/v1/auth/config", nil); cfg["phoneSignup"] != true {
		t.Fatalf("auth config: %v", cfg)
	}
	client("new").login("+919876560011", 12.91, 77.64, "Ravi") // still creates an account
}
