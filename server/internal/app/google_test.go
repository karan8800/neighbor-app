package app

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeGoogle struct {
	key *rsa.PrivateKey
	srv *httptest.Server
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	f := &fakeGoogle{key: k}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := big.NewInt(int64(k.E)).Bytes()
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kid": "k1", "kty": "RSA", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(e)}}})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGoogle) token(claims map[string]any, kid string, key *rsa.PrivateKey) string {
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": kid, "typ": "JWT"})
	p, _ := json.Marshal(claims)
	in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	sum := sha256.Sum256([]byte(in))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestGoogleLoginAndOneDevice(t *testing.T) {
	_, client := setup(t)
	g := newFakeGoogle(t)
	testApp.cfg.GoogleClientID, testApp.cfg.GoogleCertsURL = "neighbor-test.apps.googleusercontent.com", g.srv.URL
	googleKeys = &googleKeySet{}
	claims := func(mod map[string]any) map[string]any {
		c := map[string]any{"iss": "https://accounts.google.com", "aud": testApp.cfg.GoogleClientID, "sub": "1001", "email": "Priya@Gmail.com",
			"email_verified": true, "given_name": "Priya", "name": "Priya Sharma", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
		for k, v := range mod {
			c[k] = v
		}
		return c
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	phone1, phone2 := client("phone1"), client("phone2")
	bad := map[string]string{
		"wrong audience": g.token(claims(map[string]any{"aud": "someone-else"}), "k1", g.key),
		"wrong issuer":   g.token(claims(map[string]any{"iss": "evil.example"}), "k1", g.key),
		"expired":        g.token(claims(map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}), "k1", g.key),
		"unverified":     g.token(claims(map[string]any{"email_verified": false}), "k1", g.key),
		"forged":         g.token(claims(nil), "k1", other),
		"unknown key":    g.token(claims(nil), "k9", g.key),
		"garbage":        "abc.def.ghi",
	}
	for name, tok := range bad {
		if code, _ := phone1.do("POST", "/v1/auth/google", map[string]any{"credential": tok}); code != 401 {
			t.Fatalf("%s token accepted (%d)", name, code)
		}
	}
	// first Google login creates the account with the Google name
	out := phone1.must("POST", "/v1/auth/google", map[string]any{"credential": g.token(claims(nil), "k1", g.key)})
	if out["step"] != "set_pin" {
		t.Fatalf("a new account should create its PIN first: %v", out)
	}
	if code, res := phone1.do("GET", "/v1/me", nil); code != 401 {
		t.Fatalf("Google alone must not log in: %d %v", code, res)
	}
	phone1.pin(out)
	if out["newUser"] != true {
		t.Fatal("expected a new account")
	}
	me := phone1.must("GET", "/v1/me", nil)
	if me["nick"] != "Priya" || me["email"] != "priya@gmail.com" || me["google"] != true || me["phone"] != "" {
		t.Fatalf("me: %v", me)
	}
	id := me["id"]
	phone1.must("PATCH", "/v1/me", map[string]any{"nick": "Priya", "area": "Sector 15", "lat": 28.42, "lng": 77.33})

	// the same Google account on a second device: same account, and the first device is logged out
	out = phone2.pin(phone2.must("POST", "/v1/auth/google", map[string]any{"credential": g.token(claims(nil), "k1", g.key)}))
	if out["newUser"] == true || phone2.must("GET", "/v1/me", nil)["id"] != id {
		t.Fatal("second login should open the same account")
	}
	code, res := phone1.do("GET", "/v1/feed", nil)
	if code != 401 || errCode(res) != "signed_out_elsewhere" {
		t.Fatalf("first device should be logged out: %d %v", code, res)
	}
	// and it can log in again (which logs out the second one)
	phone1.pin(phone1.must("POST", "/v1/auth/google", map[string]any{"credential": g.token(claims(nil), "k1", g.key)}))
	if code, res := phone2.do("GET", "/v1/me", nil); code != 401 || errCode(res) != "signed_out_elsewhere" {
		t.Fatal("second device should be logged out now")
	}

	// phone OTP logins follow the same one-device rule
	a, b := client("a"), client("b")
	a.login("+919876500201", 28.42, 77.33, "Ravi")
	b.login("+919876500201", 28.42, 77.33, "Ravi")
	if code, res := a.do("GET", "/v1/feed", nil); code != 401 || errCode(res) != "signed_out_elsewhere" {
		t.Fatalf("phone device A should be logged out: %d %v", code, res)
	}
	// a phone account can add Google; that Google account then opens the same account
	link := g.token(claims(map[string]any{"sub": "2002", "email": "ravi@gmail.com"}), "k1", g.key)
	b.must("POST", "/v1/auth/google", map[string]any{"credential": link, "link": true})
	c := client("c")
	c.pin(c.must("POST", "/v1/auth/google", map[string]any{"credential": g.token(claims(map[string]any{"sub": "2002", "email": "ravi@gmail.com"}), "k1", g.key)}))
	if c.must("GET", "/v1/me", nil)["phone"] != "+919876500201" {
		t.Fatal("linked Google login should open the phone account")
	}
	// a logged-in session cannot quietly swap the account's Google identity for another one (a stolen phone
	// would otherwise keep the account for good); linking the same one again is harmless
	swap := g.token(claims(map[string]any{"sub": "3003", "email": "thief@gmail.com"}), "k1", g.key)
	if code, res := c.do("POST", "/v1/auth/google", map[string]any{"credential": swap, "link": true}); code != 409 || errCode(res) != "google_linked" {
		t.Fatalf("a second Google account replaced the first: %d %v", code, res)
	}
	var sub, email string
	if err := testApp.db.QueryRow(`SELECT google_sub, email FROM users WHERE phone = '+919876500201'`).Scan(&sub, &email); err != nil || sub != "2002" || email != "ravi@gmail.com" {
		t.Fatalf("the Google identity changed: %q %q (%v)", sub, email, err)
	}
	c.must("POST", "/v1/auth/google", map[string]any{"credential": link, "link": true})
	// a Google account already used elsewhere can't be linked to another account
	d := client("d")
	d.login("+919876500202", 28.42, 77.33, "Dev")
	if code, res := d.do("POST", "/v1/auth/google", map[string]any{"credential": g.token(claims(nil), "k1", g.key), "link": true}); code != 409 || !strings.Contains(errCode(res), "taken") {
		t.Fatalf("linked a Google account owned by someone else: %d %v", code, res)
	}
	if cfg := d.must("GET", "/v1/auth/config", nil); cfg["googleClientId"] != testApp.cfg.GoogleClientID {
		t.Fatalf("config: %v", cfg)
	}
}
