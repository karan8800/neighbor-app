package app

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeRazorpay answers the few Razorpay API calls the server makes.
type fakeRazorpay struct {
	mu       sync.Mutex
	srv      *httptest.Server
	accounts []map[string]any
	orders   map[string]map[string]any
	payments map[string]map[string]any
	captured []string
	// refunds the server asked for. Like the real API, the fake does NOT de-duplicate by Idempotency-Key.
	refunds          []map[string]any
	failRefunds      bool // answer 502 and refund nothing
	loseRefundAnswer bool // refund, but answer 502 (a lost answer)
	down             bool // every call answers 502
}

func newFakeRazorpay(t *testing.T) *fakeRazorpay {
	f := &fakeRazorpay{orders: map[string]map[string]any{}, payments: map[string]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if u, p, ok := r.BasicAuth(); !ok || u != "rzp_test_key" || p != "rzp_test_secret" {
			w.WriteHeader(401)
			return
		}
		if f.down {
			w.WriteHeader(502)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		out := map[string]any{}
		switch {
		case r.Method == "POST" && r.URL.Path == "/v2/accounts":
			if body["legal_info"].(map[string]any)["pan"] == "AAAPZ9999Z" { // Razorpay rejects this one
				w.WriteHeader(400)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"description": "PAN is already linked"}})
				return
			}
			f.accounts = append(f.accounts, body)
			out = map[string]any{"id": "acc_Test" + strings.Repeat("A", len(f.accounts)), "status": "created",
				"product_config": map[string]any{"activation_status": "activated"}}
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v2/accounts/"):
			out = map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/v2/accounts/"), "status": "activated"}
		case r.Method == "POST" && r.URL.Path == "/v1/orders":
			id := "order_Test" + strings.Repeat("B", len(f.orders)+1)
			body["id"] = id
			f.orders[id] = body
			out = body
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/orders/") && strings.HasSuffix(r.URL.Path, "/payments"):
			orderID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/orders/"), "/payments")
			items := []any{}
			for _, p := range f.payments {
				if p["order_id"] == orderID {
					items = append(items, p)
				}
			}
			out = map[string]any{"items": items}
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/payments/") && strings.HasSuffix(r.URL.Path, "/refunds"):
			payID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/payments/"), "/refunds")
			items := []any{}
			for _, rf := range f.refunds {
				if rf["payment_id"] == payID {
					items = append(items, rf)
				}
			}
			out = map[string]any{"items": items}
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/payments/"):
			p, ok := f.payments[strings.TrimPrefix(r.URL.Path, "/v1/payments/")]
			if !ok {
				w.WriteHeader(400)
				return
			}
			out = p
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/capture"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/payments/"), "/capture")
			f.payments[id]["status"] = "captured"
			f.captured = append(f.captured, id)
			out = f.payments[id]
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/refund"):
			if f.failRefunds {
				w.WriteHeader(502)
				return
			}
			out = map[string]any{"id": "rfnd_Test" + strings.Repeat("R", len(f.refunds)+1), "status": "processed", "amount": body["amount"], "receipt": body["receipt"],
				"payment_id": strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/payments/"), "/refund")}
			f.refunds = append(f.refunds, out)
			if f.loseRefundAnswer {
				w.WriteHeader(502)
				return
			}
		default:
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func hmacHex(secret, msg string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}

func TestRazorpayRoute(t *testing.T) {
	srv, client := setup(t)
	rz := newFakeRazorpay(t)
	payer, payee, other := client("payer"), client("payee"), client("other")
	payer.login("+919876500401", 28.42, 77.33, "Asha")
	payeeID := payee.login("+919876500402", 28.421, 77.331, "Ravi")
	other.login("+919876500403", 28.42, 77.33, "Meena")

	// a rent deal: Asha borrows a helmet from Ravi for ₹100
	pid := payer.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "price": 100, "dur": "3 hours"})["id"].(string)
	payee.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 100})
	payer.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": payeeID})

	// without keys the feature is off
	if code, out := payer.do("POST", "/v1/posts/"+pid+"/pay/online", nil); code != 503 || errCode(out) != "rzp_off" {
		t.Fatalf("razorpay off: %d %v", code, out)
	}
	testApp.cfg.RazorpayKeyID, testApp.cfg.RazorpayKeySecret, testApp.cfg.RazorpayWebhookSecret, testApp.cfg.RazorpayAPI = "rzp_test_key", "rzp_test_secret", "whsec_test", rz.srv.URL

	// the payee hasn't added a payout account yet
	if code, out := payer.do("POST", "/v1/posts/"+pid+"/pay/online", nil); code != 409 || errCode(out) != "payee_offline" {
		t.Fatalf("payee offline: %d %v", code, out)
	}
	if st := payee.must("GET", "/v1/me/payout", nil); st["enabled"] != true || st["status"] != "none" {
		t.Fatalf("payout status: %v", st)
	}
	for _, bad := range []map[string]any{
		{"name": "Ravi Kumar", "pan": "ABCDE1234F", "method": "upi", "vpa": "ravi@okaxis"}, // company PAN (4th letter isn't P)
		{"name": "Ravi Kumar", "pan": "ABCPE1234F", "method": "upi", "vpa": "not a upi"},
		{"name": "Ravi Kumar", "pan": "ABCPE1234F", "method": "bank", "account": "12", "ifsc": "HDFC0001234"},
		{"name": "Ravi Kumar", "pan": "AAAPZ9999Z", "method": "upi", "vpa": "ravi@okaxis"}, // Razorpay says no
	} {
		if code, out := payee.do("PUT", "/v1/me/payout", bad); code != 400 {
			t.Fatalf("bad payout accepted: %v -> %d %v", bad, code, out)
		}
	}
	st := payee.must("PUT", "/v1/me/payout", map[string]any{"name": "Ravi Kumar", "pan": "abcpe1234f", "method": "upi", "vpa": "Ravi.K@okaxis"})
	if st["ready"] != true || st["dest"] != "UPI ra****@okaxis" {
		t.Fatalf("payout: %v", st)
	}
	acc := rz.accounts[len(rz.accounts)-1]
	settle := acc["settlement_accounts"].([]any)[0].(map[string]any)
	if acc["business_type"] != "individual" || acc["legal_info"].(map[string]any)["pan"] != "ABCPE1234F" || settle["method"] != "upi" || settle["upi"].(map[string]any)["vpa"] != "ravi.k@okaxis" {
		t.Fatalf("linked account request: %v", acc)
	}
	if code, _ := payee.do("PUT", "/v1/me/payout", map[string]any{"name": "Ravi Kumar", "pan": "ABCPE1234F", "method": "upi", "vpa": "r@okaxis"}); code != 409 {
		t.Fatal("payout account replaced without support")
	}
	feed := payer.must("GET", "/v1/feed", nil)
	if feed["config"].(map[string]any)["online"] != true || feed["people"].(map[string]any)[payeeID].(map[string]any)["payOnline"] != true {
		t.Fatalf("feed should say Ravi can be paid online")
	}

	// only the payer can start it; with no admin UPI there is no commission, so Ravi gets it all
	if code, _ := payee.do("POST", "/v1/posts/"+pid+"/pay/online", nil); code != 403 {
		t.Fatal("payee started a payment")
	}
	free := rz.orders[payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil)["orderId"].(string)]
	if tr := free["transfers"].([]any)[0].(map[string]any); tr["amount"].(float64) != 10000 {
		t.Fatalf("commission charged without an admin UPI: %v", free)
	}

	// once the admin saves a UPI ID the 5% commission applies, and the old fee-free order isn't reused
	if _, err := testApp.db.Exec(`UPDATE app_config SET admin_upi = 'karan@okaxis' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	start := payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil)
	orderID := start["orderId"].(string)
	order := rz.orders[orderID]
	tr := order["transfers"].([]any)[0].(map[string]any)
	if order["amount"].(float64) != 10000 || tr["amount"].(float64) != 9500 || tr["account"] != "acc_TestA" {
		t.Fatalf("order: %v", order)
	}
	if again := payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil); again["orderId"] != orderID {
		t.Fatal("a second tap should reuse the unpaid order")
	}

	// the checkout page opens with the signed link only
	link := start["url"].(string)
	res, err := http.Get(srv.URL + link)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(page), orderID) || !strings.Contains(string(page), "checkout.razorpay.com") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "checkout.razorpay.com") {
		t.Fatalf("pay page: %d", res.StatusCode)
	}
	if res, _ := http.Get(srv.URL + "/pay/" + orderID + "?k=1.9999999999.00"); res.StatusCode != 403 {
		t.Fatal("pay page opened with a forged key")
	}

	// a forged signature is refused; a real one (with the key secret) completes the order
	rz.payments["pay_TestCC"] = map[string]any{"id": "pay_TestCC", "order_id": orderID, "amount": 10000, "status": "authorized"}
	verify := func(sig string) (int, map[string]any) {
		return other.do("POST", "/v1/rzp/verify", map[string]any{"orderId": orderID, "paymentId": "pay_TestCC", "signature": sig})
	}
	if code, _ := verify(hmacHex("wrong", orderID+"|pay_TestCC")); code != 400 {
		t.Fatal("forged signature accepted")
	}
	if code, out := verify(hmacHex("rzp_test_secret", orderID+"|pay_TestCC")); code != 200 {
		t.Fatalf("verify: %d %v", code, out)
	}
	if len(rz.captured) != 1 {
		t.Fatal("an authorized payment should be captured")
	}
	p := findPost(payer.must("GET", "/v1/feed", nil), pid)
	pay := p["pay"].(map[string]any)
	if p["status"] != "done" || pay["method"] != "razorpay" || pay["state"] != "confirmed" || pay["fee"].(float64) != 0 {
		t.Fatalf("after paying: %v %v", p["status"], pay)
	}
	if e := payee.must("GET", "/v1/feed", nil)["earnings"].(map[string]any); e["online"].(float64) != 100 || e["fees"].(float64) != 0 {
		t.Fatalf("earnings: %v", e)
	}
	if code, out := payer.do("POST", "/v1/posts/"+pid+"/pay/online", nil); code != 409 || errCode(out) != "paydone" {
		t.Fatalf("paid twice: %d %v", code, out)
	}

	// the webhook for the same payment changes nothing (no second chat message); bad signatures are refused
	body := []byte(`{"event":"payment.captured","payload":{"payment":{"entity":{"id":"pay_TestCC","order_id":"` + orderID + `","status":"captured","amount":10000}}}}`)
	hook := func(sig string) int {
		req, _ := http.NewRequest("POST", srv.URL+"/hooks/razorpay", bytes.NewReader(body))
		req.Header.Set("X-Razorpay-Signature", sig)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if hook("00") != 401 || hook(hmacHex("whsec_test", string(body))) != 200 {
		t.Fatal("webhook signature check")
	}
	var n int
	if err := testApp.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE body LIKE '%online with Razorpay%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("expected one payment message, got %d (%v)", n, err)
	}
}
