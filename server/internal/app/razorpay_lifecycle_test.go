package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func onlineDeal(t *testing.T, kind string) (*fakeRazorpay, *tc, *tc, *tc, string, string, string) {
	t.Helper()
	_, client := setup(t)
	rz := newFakeRazorpay(t)
	testApp.cfg.RazorpayKeyID, testApp.cfg.RazorpayKeySecret, testApp.cfg.RazorpayWebhookSecret, testApp.cfg.RazorpayAPI = "rzp_test_key", "rzp_test_secret", "whsec_test", rz.srv.URL
	payer, first, second := client("payer"), client("first"), client("second")
	payer.login("+919876510401", 28.42, 77.33, "Asha")
	firstID := first.login("+919876510402", 28.421, 77.331, "Ravi")
	secondID := second.login("+919876510403", 28.421, 77.331, "Meena")
	if _, err := testApp.db.Exec(`UPDATE users SET rzp_account = 'acc_' || public_id, rzp_status = 'activated'`); err != nil {
		t.Fatal(err)
	}
	pid := payer.must("POST", "/v1/posts", map[string]any{"kind": kind, "title": "Test deal", "price": 100, "dur": "3 hours", "toName": "Market", "toLat": 28.43, "toLng": 77.34, "when": "Now"})["id"].(string)
	first.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 100})
	second.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 100})
	payer.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": firstID})
	return rz, payer, first, second, pid, firstID, secondID
}

func (f *fakeRazorpay) payment(id, order, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.payments[id] = map[string]any{"id": id, "order_id": order, "amount": 10000, "status": status}
}

func verifyPayment(c *tc, order, payment string) (int, map[string]any) {
	return c.do("POST", "/v1/rzp/verify", map[string]any{"orderId": order, "paymentId": payment, "signature": hmacHex("rzp_test_secret", order+"|"+payment)})
}

func capturedHook(t *testing.T, c *tc, order, payment string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"event": "payment.captured", "payload": map[string]any{"payment": map[string]any{"entity": map[string]any{"id": payment, "order_id": order, "status": "captured", "amount": 10000}}}})
	req, _ := http.NewRequest("POST", c.srv.URL+"/hooks/razorpay", bytes.NewReader(body))
	req.Header.Set("X-Razorpay-Signature", hmacHex("whsec_test", string(body)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("webhook: %d %s", res.StatusCode, raw)
	}
}

func TestOnlineCheckoutBoundToDeal(t *testing.T) {
	for _, sameHelper := range []bool{false, true} {
		t.Run(fmt.Sprint("sameHelper=", sameHelper), func(t *testing.T) {
			rz, payer, _, _, pid, firstID, secondID := onlineDeal(t, "rent")
			start := payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil)
			oldOrder := start["orderId"].(string)
			payer.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "reopen"})
			helper := secondID
			if sameHelper {
				helper = firstID
			}
			payer.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": helper})
			newStart := payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil)
			if newStart["orderId"] == oldOrder {
				t.Fatal("reused checkout from an earlier deal")
			}
			res, err := http.Get(payer.srv.URL + start["url"].(string))
			if err != nil {
				t.Fatal(err)
			}
			page, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != 409 || strings.Contains(string(page), "new Razorpay") {
				t.Fatalf("obsolete checkout still opens: %d", res.StatusCode)
			}
			rz.payment("pay_Obsolete", oldOrder, "authorized")
			if code, out := verifyPayment(payer, oldOrder, "pay_Obsolete"); code != 409 || errCode(out) != "checkout_changed" {
				t.Fatalf("obsolete authorized payment: %d %v", code, out)
			}
			if len(rz.captured) != 0 {
				t.Fatal("captured payment for an obsolete deal")
			}
			// An already-open provider checkout can still capture; retain it for support, never the new deal.
			rz.payment("pay_Obsolete", oldOrder, "captured")
			if code, out := verifyPayment(payer, oldOrder, "pay_Obsolete"); code != 409 || errCode(out) != "payment_review" {
				t.Fatalf("captured obsolete payment should need review: %d %v", code, out)
			}
			capturedHook(t, payer, oldOrder, "pay_Obsolete")
			var reviews, payments int
			if err := testApp.db.QueryRow(`SELECT count(*) FROM rzp_payment_reviews WHERE payment_id = 'pay_Obsolete'`).Scan(&reviews); err != nil || reviews != 1 {
				t.Fatalf("captured payment not durably recorded once: %d %v", reviews, err)
			}
			if err := testApp.db.QueryRow(`SELECT count(*) FROM payments`).Scan(&payments); err != nil || payments != 0 {
				t.Fatalf("obsolete payment became current ledger: %d %v", payments, err)
			}
			p := findPost(payer.must("GET", "/v1/feed", nil), pid)
			if p["status"] != "accepted" {
				t.Fatalf("new deal completed by obsolete payment: %v", p)
			}
			if code, out := payer.do("POST", "/v1/posts/"+pid+"/pay/online", nil); code != 409 || errCode(out) != "payment_review" {
				t.Fatalf("online repayment allowed before reconciliation: %d %v", code, out)
			}
			if code, out := payer.do("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payer", "method": "cash"}); code != 409 || errCode(out) != "payment_review" {
				t.Fatalf("cash repayment allowed before reconciliation: %d %v", code, out)
			}
			if code, out := payer.do("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "reopen"}); code != 409 || errCode(out) != "payment_review" {
				t.Fatalf("reopening allowed before reconciliation: %d %v", code, out)
			}
		})
	}
}

func TestOnlineCaptureDoesNotOverwriteCash(t *testing.T) {
	rz, payer, payee, _, pid, _, _ := onlineDeal(t, "rent")
	start := payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil)
	order := start["orderId"].(string)
	payee.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "cash"})
	rz.payment("pay_Duplicate", order, "captured")
	capturedHook(t, payer, order, "pay_Duplicate")
	capturedHook(t, payer, order, "pay_Duplicate")
	var method string
	var reviews int
	if err := testApp.db.QueryRow(`SELECT method FROM payments`).Scan(&method); err != nil || method != "cash" {
		t.Fatalf("existing ledger replaced: %s %v", method, err)
	}
	if err := testApp.db.QueryRow(`SELECT count(*) FROM rzp_payment_reviews`).Scan(&reviews); err != nil || reviews != 1 {
		t.Fatalf("duplicate capture not recorded: %d %v", reviews, err)
	}
}

func TestOnlineConcurrentStartsReuseOneOrder(t *testing.T) {
	rz, payer, _, _, pid, _, _ := onlineDeal(t, "rent")
	var wg sync.WaitGroup
	results := make(chan string, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, out := payer.do("POST", "/v1/posts/"+pid+"/pay/online", nil)
			if code != 200 {
				t.Errorf("start: %d %v", code, out)
			}
			results <- fmt.Sprint(out["orderId"])
		}()
	}
	wg.Wait()
	close(results)
	var first string
	for order := range results {
		if first != "" && order != first {
			t.Fatalf("concurrent starts differ: %s vs %s", first, order)
		}
		first = order
	}
	if len(rz.orders) != 1 {
		t.Fatalf("created %d provider orders", len(rz.orders))
	}
}

func TestOnlineRidePaymentKeepsRideActive(t *testing.T) {
	rz, payer, _, _, pid, payeeID, _ := onlineDeal(t, "bike")
	start := payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil)
	order := start["orderId"].(string)
	rz.payment("pay_BikeFare", order, "authorized")
	if code, out := verifyPayment(payer, order, "pay_BikeFare"); code != 200 {
		t.Fatalf("pay ride: %d %v", code, out)
	}
	p := findPost(payer.must("GET", "/v1/feed", nil), pid)
	if p["status"] != "accepted" || p["pay"].(map[string]any)["state"] != "confirmed" {
		t.Fatalf("paying finished the ride: %v", p)
	}
	payer.must("POST", "/v1/posts/"+pid+"/messages", map[string]any{"with": payeeID, "body": "See you at pickup"})
	payer.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "done"})
	if p := findPost(payer.must("GET", "/v1/feed", nil), pid); p["status"] != "done" {
		t.Fatalf("explicit ride completion failed: %v", p)
	}
}

func TestLegacyCheckoutRequiresNewOrder(t *testing.T) {
	rz, payer, _, _, pid, _, _ := onlineDeal(t, "rent")
	start := payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil)
	oldOrder := start["orderId"].(string)
	if _, err := testApp.db.Exec(`UPDATE rzp_orders SET deal_at = NULL WHERE order_id = $1`, oldOrder); err != nil {
		t.Fatal(err)
	}
	if fresh := payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil); fresh["orderId"] == oldOrder {
		t.Fatal("reused legacy checkout with unknown deal")
	}
	rz.payment("pay_Legacy", oldOrder, "authorized")
	if code, out := verifyPayment(payer, oldOrder, "pay_Legacy"); code != 409 || errCode(out) != "checkout_changed" || len(rz.captured) != 0 {
		t.Fatalf("legacy checkout was captured: %d %v", code, out)
	}
}

func TestPaymentReviewBlocksFoodAndRideCancellation(t *testing.T) {
	_, client := setup(t)
	buyer, helper := client("buyer"), client("helper")
	home := geoPt{28.4231, 77.3381}
	buyer.login("+919876501701", home.Lat, home.Lng, "Asha")
	helper.login("+919876501702", home.Lat, home.Lng, "Ravi")
	dish := helper.must("POST", "/v1/posts", map[string]any{"kind": "dish", "title": "Test meal", "items": []map[string]any{{"name": "Rice", "price": 100, "qty": 2}}, "photos": []string{helper.uploadPNG()}, "cookedAgo": 0, "avail": "2 hours", "veg": "veg", "pickup": true})["id"].(string)
	food := buyer.must("POST", "/v1/posts/"+dish+"/order", map[string]any{"items": []map[string]int{{"i": 0, "qty": 1}}, "mode": "pickup", "requestId": "review-cancel-order-test"})["id"].(string)
	destination := pt(roundGeo(offset(home, 5, 0)), "Metro")
	trip := helper.must("POST", "/v1/trips", map[string]any{"to": destination, "inMin": 10, "detourKm": 3})["id"].(string)
	ride := buyer.must("POST", "/v1/rides/book", map[string]any{"to": destination, "inMin": 0, "flex": 30, "trips": []string{trip}})["legs"].([]any)[0].(string)
	helper.must("POST", "/v1/posts/"+ride+"/respond", map[string]any{"accept": true})
	for _, item := range []struct{ id, path string }{{food, "cancel-order"}, {ride, "cancel-ride"}} {
		// A captured obsolete checkout creates this durable record without a current payment ledger.
		if _, err := testApp.db.Exec(`INSERT INTO rzp_payment_reviews (payment_id, order_id, post_id, post_public_id, payer_id, payee_id, amount, reason)
			SELECT $2, $3, id, public_id, user_id, helper_id, price, 'legacy_checkout' FROM posts WHERE public_id = $1`, item.id, "pay_"+item.id, "order_"+item.id); err != nil {
			t.Fatal(err)
		}
		for _, actor := range []*tc{buyer, helper} {
			if code, out := actor.do("POST", "/v1/posts/"+item.id+"/"+item.path, nil); code != 409 || errCode(out) != "payment_review" {
				t.Fatalf("cancelled before reconciliation: %d %v", code, out)
			}
		}
		if p := findPost(buyer.must("GET", "/v1/feed", nil), item.id); p["status"] != "accepted" {
			t.Fatalf("pending review changed booking status: %v", p)
		}
	}
	listing := findPost(buyer.must("GET", "/v1/feed", nil), dish)
	if listing["items"].([]any)[0].(map[string]any)["left"].(float64) != 1 {
		t.Fatal("blocked cancellation restored food stock")
	}
	if code, _ := helper.do("DELETE", "/v1/trips/"+trip, nil); code != 409 {
		t.Fatal("blocked ride cancellation released its seat")
	}
	if _, err := testApp.db.Exec(`UPDATE rzp_payment_reviews SET resolved_at = now(), resolution_note = 'test reconciliation'`); err != nil {
		t.Fatal(err)
	}
	buyer.must("POST", "/v1/posts/"+food+"/cancel-order", nil)
	buyer.must("POST", "/v1/posts/"+ride+"/cancel-ride", nil)
}

func TestWebhookRequiresMatchingCapturedProviderPayment(t *testing.T) {
	rz, payer, _, _, pid, _, _ := onlineDeal(t, "rent")
	order := payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil)["orderId"].(string)
	for _, tc := range []struct {
		name, status, providerOrder string
		amount                      int
	}{
		{"authorized", "authorized", order, 10000},
		{"wrong_order", "captured", "order_Other", 10000},
		{"wrong_amount", "captured", order, 9900},
		{"fetch_failure", "", order, 10000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payment := "pay_" + strings.ReplaceAll(tc.name, "_", "")
			if tc.status != "" {
				rz.mu.Lock()
				rz.payments[payment] = map[string]any{"id": payment, "order_id": tc.providerOrder, "amount": tc.amount, "status": tc.status}
				rz.mu.Unlock()
			}
			body, _ := json.Marshal(map[string]any{"event": "payment.captured", "payload": map[string]any{"payment": map[string]any{"entity": map[string]any{"id": payment, "order_id": order, "status": "captured", "amount": 10000}}}})
			req, _ := http.NewRequest("POST", payer.srv.URL+"/hooks/razorpay", bytes.NewReader(body))
			req.Header.Set("X-Razorpay-Signature", hmacHex("whsec_test", string(body)))
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode < 400 {
				t.Fatalf("unverified webhook accepted: %d", res.StatusCode)
			}
			var n int
			if err := testApp.db.QueryRow(`SELECT (SELECT count(*) FROM payments) + (SELECT count(*) FROM rzp_payment_reviews)`).Scan(&n); err != nil || n != 0 {
				t.Fatalf("unverified webhook mutated payment records: %d %v", n, err)
			}
		})
	}
}

func TestPaymentTransactionsUseSingleConnection(t *testing.T) {
	_, payer, payee, _, pid, _, _ := onlineDeal(t, "rent")
	testApp.db.SetMaxOpenConns(1)
	payer.c.Timeout = 5 * time.Second
	payee.c.Timeout = 5 * time.Second
	// Both paths read current fee settings while holding a transaction. A second pool
	// checkout here would deadlock with one connection (or a saturated larger pool).
	payer.must("POST", "/v1/posts/"+pid+"/pay/online", nil)
	payee.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "upi"})
}
