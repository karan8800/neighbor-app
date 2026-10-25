package app

import "testing"

func TestLoginPin(t *testing.T) {
	_, client := setup(t)
	mm := &memMail{last: map[string]string{}}
	c := client("c")
	start := func(cl *tc, phone string) map[string]any {
		out := cl.must("POST", "/v1/auth/otp", map[string]string{"phone": phone})
		return cl.must("POST", "/v1/auth/verify", map[string]string{"phone": phone, "code": out["devCode"].(string)})
	}
	pin := func(cl *tc, step map[string]any, p string) (int, map[string]any) {
		return cl.do("POST", "/v1/auth/pin", map[string]any{"ticket": step["ticket"], "pin": p})
	}

	// a new account must create a PIN before it is logged in; easy PINs are refused
	s := start(c, "+919876500301")
	if s["step"] != "set_pin" || s["newUser"] != true {
		t.Fatalf("new account: %v", s)
	}
	if code, _ := c.do("GET", "/v1/me", nil); code != 401 {
		t.Fatal("the phone code alone must not log in")
	}
	for _, weak := range []string{"1234", "1111", "12", "abcd", "987654"} {
		if code, _ := pin(c, s, weak); code != 400 {
			t.Fatalf("weak PIN %q accepted", weak)
		}
	}
	if code, out := pin(c, s, testPin); code != 200 || out["newUser"] != true {
		t.Fatalf("set PIN: %d %v", code, out)
	}
	if me := c.must("GET", "/v1/me", nil); me["pinSet"] != true {
		t.Fatalf("me: %v", me)
	}
	c.must("POST", "/v1/auth/logout", nil)

	// next time the PIN is asked; a used ticket can't be reused
	s = start(c, "+919876500301")
	if s["step"] != "pin" || s["newUser"] != false || s["canEmail"] != false {
		t.Fatalf("returning account: %v", s)
	}
	for i := 1; i <= 4; i++ {
		if code, out := pin(c, s, "5555"); code != 400 || errCode(out) != "pin_wrong" {
			t.Fatalf("wrong PIN %d: %d %v", i, code, out)
		}
	}
	if code, out := pin(c, s, "5555"); code != 429 || errCode(out) != "pin_locked" {
		t.Fatalf("5th wrong PIN should lock: %d %v", code, out)
	}
	// locked: even the right PIN waits, on a new ticket too
	s = start(c, "+919876500301")
	if s["lockedFor"] == nil {
		t.Fatalf("lock not reported: %v", s)
	}
	if code, out := pin(c, s, testPin); code != 429 || errCode(out) != "pin_locked" {
		t.Fatalf("locked account opened: %d %v", code, out)
	}
	// no email on the account: Forgot PIN can't help, support can
	if code, out := c.do("POST", "/v1/auth/pin/forgot", map[string]any{"ticket": s["ticket"]}); code != 400 || errCode(out) != "no_email" {
		t.Fatalf("forgot without email: %d %v", code, out)
	}

	// with an email and a mail service: a code resets the PIN
	testApp.mail = mm
	if _, err := testApp.db.Exec(`UPDATE users SET email = 'asha.k@gmail.com' WHERE phone = '+919876500301'`); err != nil {
		t.Fatal(err)
	}
	s = start(c, "+919876500301")
	if s["canEmail"] != true || s["email"] != "a****k@gmail.com" {
		t.Fatalf("email reset not offered: %v", s)
	}
	c.must("POST", "/v1/auth/pin/forgot", map[string]any{"ticket": s["ticket"]})
	if code, out := c.do("POST", "/v1/auth/pin/forgot", map[string]any{"ticket": s["ticket"]}); code != 429 || errCode(out) != "code_wait" {
		t.Fatalf("resend gap: %d %v", code, out)
	}
	if code, _ := c.do("POST", "/v1/auth/pin/forgot/verify", map[string]any{"ticket": s["ticket"], "code": "000000"}); code != 400 {
		t.Fatal("wrong email code accepted")
	}
	// the emailed code alone doesn't log in, and doesn't let the old PIN bypass the lock
	if code, _ := c.do("GET", "/v1/me", nil); code != 401 {
		t.Fatal("logged in before the new PIN")
	}
	out := c.must("POST", "/v1/auth/pin/forgot/verify", map[string]any{"ticket": s["ticket"], "code": mm.last["asha.k@gmail.com"]})
	if out["step"] != "set_pin" {
		t.Fatalf("after code: %v", out)
	}
	if code, out := pin(c, s, "7391"); code != 200 {
		t.Fatalf("new PIN after reset: %d %v", code, out)
	}
	c.must("POST", "/v1/auth/logout", nil)
	if code, _ := pin(c, start(c, "+919876500301"), testPin); code != 400 {
		t.Fatal("old PIN still works")
	}

	// change PIN while logged in needs the current one
	d := client("d")
	d.login("+919876500302", 28.42, 77.33, "Dev")
	if code, _ := d.do("PUT", "/v1/me/pin", map[string]any{"current": "0000", "pin": "6142"}); code != 400 {
		t.Fatal("changed PIN without the current one")
	}
	d.must("PUT", "/v1/me/pin", map[string]any{"current": testPin, "pin": "6142"})
	d.must("POST", "/v1/auth/logout", nil)
	if code, out := pin(d, start(d, "+919876500302"), "6142"); code != 200 {
		t.Fatalf("changed PIN: %d %v", code, out)
	}

	// expired ticket
	s = start(d, "+919876500302")
	if _, err := testApp.db.Exec(`UPDATE login_tickets SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if code, out := pin(d, s, "6142"); code != 401 || errCode(out) != "login_expired" {
		t.Fatalf("expired ticket: %d %v", code, out)
	}

	// admin: the panel opens right after the PIN login, and the admin can reset someone's PIN
	admin := client("admin")
	admin.login("+919999900001", 28.42, 77.33, "Boss")
	if st := admin.must("GET", "/v1/admin/pin", nil); st["unlocked"] != true {
		t.Fatalf("admin should be unlocked after a PIN login: %v", st)
	}
	dev := d.must("GET", "/v1/me", nil)["id"].(string)
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	admin.must("POST", "/v1/admin/users/"+dev, map[string]any{"reason": "Test account moderation", "action": "reset_pin"})
	if s := start(d, "+919876500302"); s["step"] != "set_pin" {
		t.Fatalf("after admin reset the person creates a new PIN: %v", s)
	}
}
