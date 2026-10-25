package app

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neighbor-app/server/internal/config"
)

// fakeFCM is Google's token endpoint and the FCM send API.
type fakeFCM struct {
	mu   sync.Mutex
	msgs []map[string]any // the "message" objects
	srv  *httptest.Server
}

func newFakeFCM(t *testing.T) *fakeFCM {
	f := &fakeFCM{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || strings.Count(r.Form.Get("assertion"), ".") != 2 {
				http.Error(w, `{"error":"invalid_grant"}`, 400)
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"at-1","expires_in":3600}`))
		case r.URL.Path == "/v1/projects/neighbor-test/messages:send":
			if r.Header.Get("Authorization") != "Bearer at-1" {
				http.Error(w, "{}", 401)
				return
			}
			var in struct {
				Message map[string]any `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if strings.HasPrefix(in.Message["token"].(string), "dead") {
				w.WriteHeader(404)
				_, _ = w.Write([]byte(`{"error":{"status":"NOT_FOUND","details":[{"errorCode":"UNREGISTERED"}]}}`))
				return
			}
			f.mu.Lock()
			f.msgs = append(f.msgs, in.Message)
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{"name":"projects/neighbor-test/messages/1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeFCM) take() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.msgs
	f.msgs = nil
	return m
}

// fakeBrowser is a browser's push subscription: its push service (a TLS test server) and its keys.
type fakeBrowser struct {
	mu   sync.Mutex
	priv *ecdh.PrivateKey
	auth []byte
	got  []map[string]any // decrypted payloads
	errs []string
	srv  *httptest.Server
}

func newFakeBrowser(t *testing.T) *fakeBrowser {
	b := &fakeBrowser{auth: make([]byte, 16)}
	b.priv, _ = ecdh.P256().GenerateKey(rand.Reader)
	_, _ = rand.Read(b.auth)
	b.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			w.WriteHeader(http.StatusGone)
			return
		}
		body, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		defer b.mu.Unlock()
		if r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || r.Header.Get("TTL") == "" {
			b.errs = append(b.errs, "headers: "+r.Header.Get("Authorization"))
			w.WriteHeader(400)
			return
		}
		if err := checkVAPID(r.Header.Get("Authorization"), "https://"+r.Host); err != "" {
			b.errs = append(b.errs, err)
			w.WriteHeader(403)
			return
		}
		plain, err := decryptWebPush(body, b.priv, b.auth)
		if err != nil {
			b.errs = append(b.errs, err.Error())
			w.WriteHeader(400)
			return
		}
		var m map[string]any
		_ = json.Unmarshal(plain, &m)
		b.got = append(b.got, m)
		w.WriteHeader(201)
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *fakeBrowser) take() ([]map[string]any, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	g, e := b.got, b.errs
	b.got, b.errs = nil, nil
	return g, e
}

func (b *fakeBrowser) sub(path string) map[string]any {
	return map[string]any{"kind": "web", "token": b.srv.URL + path,
		"p256dh": base64.RawURLEncoding.EncodeToString(b.priv.PublicKey().Bytes()),
		"auth":   base64.RawURLEncoding.EncodeToString(b.auth)}
}

// checkVAPID verifies the JWT's audience and ES256 signature against the key in "k=".
func checkVAPID(h, aud string) string {
	parts := strings.Split(strings.TrimPrefix(h, "vapid "), ", ")
	if len(parts) != 2 {
		return "vapid header"
	}
	jwt, k := strings.TrimPrefix(parts[0], "t="), strings.TrimPrefix(parts[1], "k=")
	seg := strings.Split(jwt, ".")
	pub, err := base64.RawURLEncoding.DecodeString(k)
	if err != nil || len(seg) != 3 {
		return "vapid parts"
	}
	claims, _ := base64.RawURLEncoding.DecodeString(seg[1])
	var c struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	_ = json.Unmarshal(claims, &c)
	if c.Aud != aud || c.Exp < time.Now().Unix() || !strings.HasPrefix(c.Sub, "mailto:") {
		return "vapid claims " + string(claims)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(seg[2])
	if !verifyES256(pub, []byte(seg[0]+"."+seg[1]), sig) {
		return "vapid signature"
	}
	return ""
}

// decryptWebPush is the browser's side of RFC 8291.
func decryptWebPush(body []byte, ua *ecdh.PrivateKey, auth []byte) ([]byte, error) {
	if len(body) < 21+65+17 {
		return nil, io.ErrUnexpectedEOF
	}
	salt, idlen := body[:16], int(body[20])
	if binary.BigEndian.Uint32(body[16:20]) != 4096 || idlen != 65 {
		return nil, io.ErrUnexpectedEOF
	}
	asPub, ct := body[21:21+idlen], body[21+idlen:]
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		return nil, err
	}
	shared, err := ua.ECDH(as)
	if err != nil {
		return nil, err
	}
	prkKey, _ := hkdf.Extract(sha256.New, shared, auth)
	ikm, _ := hkdf.Expand(sha256.New, prkKey, "WebPush: info\x00"+string(ua.PublicKey().Bytes())+string(asPub), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	blk, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(blk)
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, err
	}
	if len(plain) == 0 || plain[len(plain)-1] != 2 {
		return nil, io.ErrUnexpectedEOF
	}
	return plain[:len(plain)-1], nil
}

func testServiceAccount(t *testing.T, tokenURI string) *config.FCMAccount {
	t.Helper()
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	raw, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "neighbor-test", "private_key_id": "x",
		"private_key": pemKey, "client_email": "fcm@neighbor-test.iam.gserviceaccount.com", "token_uri": tokenURI})
	acc, err := config.ParseFCMAccount(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	return acc
}

func TestPushNotifications(t *testing.T) {
	_, client := setup(t)
	a := testApp
	fcm := newFakeFCM(t)
	a.cfg.FCM = testServiceAccount(t, fcm.srv.URL+"/token")
	a.cfg.FCMAPI = fcm.srv.URL
	a.cfg.PushContact = "mailto:test@example.com"
	br := newFakeBrowser(t)
	bu, _ := url.Parse(br.srv.URL)
	cl := br.srv.Client()
	cl.Timeout = 5 * time.Second
	a.push.client = cl
	a.push.webHostOK = func(h string) bool { return h == bu.Host }
	flush := func() int { return a.sendPushes(context.Background()) }

	asha, ravi := client("asha"), client("ravi")
	ashaID := asha.login("+919876511001", 12.9121, 77.6446, "Asha")
	raviID := ravi.login("+919876511002", 12.9150, 77.6400, "Ravi")

	cfg := asha.must("GET", "/v1/push/config", nil)
	if cfg["android"] != true || len(cfg["webKey"].(string)) != 87 {
		t.Fatalf("push config: %v", cfg)
	}
	// Asha uses the Android app, Ravi the website
	asha.must("PUT", "/v1/push/device", map[string]any{"kind": "fcm", "token": "tokAsha-0123456789abcdefghij"})
	ravi.must("PUT", "/v1/push/device", br.sub("/sub/ravi"))

	// bad devices are refused: unknown push service, broken keys, junk token
	if code, _ := ravi.do("PUT", "/v1/push/device", map[string]any{"kind": "web", "token": "https://evil.example.com/x",
		"p256dh": br.sub("")["p256dh"], "auth": br.sub("")["auth"]}); code != 400 {
		t.Fatalf("unknown push host accepted: %d", code)
	}
	if code, _ := ravi.do("PUT", "/v1/push/device", map[string]any{"kind": "web", "token": br.srv.URL + "/x", "p256dh": "AAAA", "auth": "AAAA"}); code != 400 {
		t.Fatalf("bad keys accepted: %d", code)
	}
	if code, _ := asha.do("PUT", "/v1/push/device", map[string]any{"kind": "fcm", "token": "bad token!"}); code != 400 {
		t.Fatalf("bad fcm token accepted: %d", code)
	}

	// a new offer notifies the poster's phone
	pid := asha.must("POST", "/v1/posts", map[string]any{"kind": "food", "title": "Dal rice", "details": "", "price": 150, "plates": 2,
		"until": "Tonight", "drop": map[string]any{"landmark": "Block B", "lat": 12.91225, "lng": 77.64470}})["id"].(string)
	ravi.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 130, "eta": 45})
	ravi.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 120, "eta": 45}) // a change: no second pop-up
	if n := flush(); n != 1 {
		t.Fatalf("offer: sent %d", n)
	}
	m := fcm.take()
	if len(m) != 1 || m[0]["token"] != "tokAsha-0123456789abcdefghij" {
		t.Fatalf("offer push: %v", m)
	}
	notif, data := m[0]["notification"].(map[string]any), m[0]["data"].(map[string]any)
	if !strings.Contains(notif["title"].(string), "Dal rice") || !strings.Contains(notif["body"].(string), "Ravi") ||
		data["type"] != "chat" || data["post"] != pid || data["with"] != raviID {
		t.Fatalf("offer push content: %v", m[0])
	}
	if an := m[0]["android"].(map[string]any)["notification"].(map[string]any); an["channel_id"] != fcmChannel {
		t.Fatalf("android channel: %v", an)
	}

	// choosing Ravi pops up in his browser, encrypted for that browser only
	asha.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": raviID})
	flush()
	got, errs := br.take()
	if len(errs) > 0 || len(got) != 1 || !strings.Contains(got[0]["title"].(string), "chosen") {
		t.Fatalf("choose push: %v %v", got, errs)
	}

	// chat both ways; Ravi's cooking step reaches Asha
	ravi.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"body": "Starting now"})
	asha.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"with": raviID, "body": "Thanks!"})
	ravi.must("POST", "/v1/posts/"+pid+"/track", map[string]any{"stage": "cooking", "note": "", "eta": 20})
	flush()
	m = fcm.take()
	if len(m) != 2 {
		t.Fatalf("expected chat + cooking pushes, got %v", m)
	}
	titles := m[0]["notification"].(map[string]any)["title"].(string) + "|" + m[1]["notification"].(map[string]any)["title"].(string)
	bodies := m[0]["notification"].(map[string]any)["body"].(string) + "|" + m[1]["notification"].(map[string]any)["body"].(string)
	if !strings.Contains(titles, "Ravi") || !strings.Contains(titles, "Cooking") || !strings.Contains(bodies, "Starting now") {
		t.Fatalf("chat/cooking pushes: %v", m)
	}
	got, _ = br.take()
	if len(got) != 1 || got[0]["title"] != "Asha" || got[0]["body"] != "Thanks!" || got[0]["data"].(map[string]any)["with"] != raviID {
		t.Fatalf("chat push to browser: %v", got)
	}

	// admin announcement reaches everyone with notifications on
	admin := client("admin")
	admin.login("+919999900001", 12.92, 77.64, "Karan")
	if code, _ := asha.do("POST", "/v1/admin/push", map[string]any{"title": "Hi", "body": "x"}); code != 403 {
		t.Fatalf("non-admin broadcast: %d", code)
	}
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	if out := admin.must("POST", "/v1/admin/push", map[string]any{"reason": "Test announcement", "title": "Diwali offer", "body": "No app fee this week!"}); out["people"].(float64) != 2 {
		t.Fatalf("broadcast people: %v", out)
	}
	flush()
	if m := fcm.take(); len(m) != 1 || m[0]["data"].(map[string]any)["type"] != "news" {
		t.Fatalf("broadcast to phone: %v", m)
	}
	if got, _ := br.take(); len(got) != 1 || got[0]["title"] != "Diwali offer" {
		t.Fatalf("broadcast to browser: %v", got)
	}

	// logging in on another device silences the old one; logging out removes the phone
	ravi2 := client("ravi2")
	ravi2.login("+919876511002", 12.9150, 77.6400, "Ravi")
	asha.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"with": raviID, "body": "Are you there?"})
	flush()
	if got, _ := br.take(); len(got) != 0 {
		t.Fatalf("old browser still notified after a login elsewhere: %v", got)
	}
	asha.must("POST", "/v1/auth/logout", map[string]any{})
	ravi2.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"body": "Yes!"})
	flush()
	if m := fcm.take(); len(m) != 0 {
		t.Fatalf("logged-out phone notified: %v", m)
	}

	// dead devices are forgotten
	ravi2.must("PUT", "/v1/push/device", map[string]any{"kind": "fcm", "token": "dead-0123456789abcdefghijkl"})
	asha2 := client("asha2")
	asha2.login("+919876511001", 12.9121, 77.6446, "Asha")
	asha2.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"with": raviID, "body": "ok"})
	flush()
	var left int
	_ = a.db.QueryRow(`SELECT count(*) FROM push_devices WHERE token LIKE 'dead%'`).Scan(&left)
	if left != 0 {
		t.Fatal("unregistered phone kept")
	}
	_ = ashaID
}

func TestWebPushRFC8291Vector(t *testing.T) {
	// RFC 8291, Appendix A
	d := func(s string) []byte { b, _ := base64.RawURLEncoding.DecodeString(s); return b }
	as, err := ecdh.P256().NewPrivateKey(d("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := encryptWebPush([]byte("When I grow up, I want to be a watermelon"),
		d("BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		d("BTBZMqHH6r4Tts7J_aSIgg"), d("DGv6ra1nlYgDCS1FRnbzlw"), as)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := base64.RawURLEncoding.EncodeToString(out); got != want {
		t.Fatalf("RFC 8291 vector mismatch:\n got %s\nwant %s", got, want)
	}
}

func TestEtaText(t *testing.T) {
	for in, want := range map[int]string{20: "20 min", 60: "1 hour", 90: "1 h 30 min", 120: "2 hours"} {
		if got := etaText(in); got != want {
			t.Fatalf("etaText(%d) = %q, want %q", in, got, want)
		}
	}
}

func verifyES256(pub, msg, sig []byte) bool {
	x, y := elliptic.Unmarshal(elliptic.P256(), pub) //nolint:staticcheck // fine for a test
	if x == nil || len(sig) != 64 {
		return false
	}
	sum := sha256.Sum256(msg)
	return ecdsa.Verify(&ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
}
