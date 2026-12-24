package app

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestFoodTestPayFlow(t *testing.T) {
	w, client := newFoodWorld(t)
	prevTestPay, prevPhones, prevEmails := testApp.cfg.FoodTestPay, testApp.cfg.FoodTestPayPhones, testApp.cfg.FoodTestPayEmails
	prevKeyID, prevSecret, prevWebhook := testApp.cfg.RazorpayKeyID, testApp.cfg.RazorpayKeySecret, testApp.cfg.RazorpayWebhookSecret
	t.Cleanup(func() {
		testApp.refundWG.Wait()
		testApp.cfg.FoodTestPay, testApp.cfg.FoodTestPayPhones, testApp.cfg.FoodTestPayEmails = prevTestPay, prevPhones, prevEmails
		testApp.cfg.RazorpayKeyID, testApp.cfg.RazorpayKeySecret, testApp.cfg.RazorpayWebhookSecret = prevKeyID, prevSecret, prevWebhook
	})
	// Simulate Render running with FOOD_TEST_PAY=true and no Razorpay keys.
	testApp.cfg.RazorpayKeyID, testApp.cfg.RazorpayKeySecret, testApp.cfg.RazorpayWebhookSecret = "", "", ""
	testApp.cfg.FoodTestPay = true
	testApp.cfg.FoodTestPayPhones = []string{"+919876500062"}
	testApp.cfg.FoodTestPayEmails = []string{"qa@example.com"}

	stranger := client("stranger")
	stranger.login("+919876500099", foodLat, foodLng, "Riya")
	strangerAddr := stranger.must("POST", "/v1/food/addresses", map[string]any{
		"label": "home", "flat": "C-12", "area": "Sector 62", "lat": foodLat, "lng": foodLng,
	})["id"].(string)

	// Non-allowlisted user stays blocked.
	if code, out := stranger.do("POST", "/v1/food/orders", map[string]any{
		"restaurantId": w.rest, "addressId": strangerAddr, "idempotencyKey": "testpay-block-0001",
		"lines": []map[string]any{{"itemId": w.item, "qty": 1}},
	}); code != 503 || errCode(out) != "pay_off" {
		t.Fatalf("non-allowlisted user must stay blocked: %d %v", code, out)
	}

	// Allowlisted customer creates an order and receives the local /pay/food link.
	out := w.customer.must("POST", "/v1/food/orders", w.orderBody("testpay-ok-0001", 1))
	orderID := out["order"].(map[string]any)["id"].(string)
	payURL := out["checkout"].(map[string]any)["payUrl"].(string)
	if !strings.HasPrefix(payURL, "/pay/food/"+orderID+"?k=") {
		t.Fatalf("unexpected payUrl: %q", payURL)
	}
	u, err := url.Parse(payURL)
	if err != nil {
		t.Fatal(err)
	}
	k := u.Query().Get("k")

	// Payment page serves Test Pay without loading Razorpay checkout.js.
	code, body, _ := getPage(t, w.srvURL, payURL)
	if code != 200 || !strings.Contains(body, "Test Pay") || !strings.Contains(body, "no real money") || strings.Contains(body, "checkout.razorpay.com") {
		t.Fatalf("unexpected test pay page (%d): %s", code, body)
	}

	// Tampered key is refused.
	anon := client("anon")
	if code, _ := anon.do("POST", "/v1/food/pay/test-complete", map[string]any{"orderId": orderID, "k": k[:len(k)-2] + "00"}); code != 403 {
		t.Fatalf("tampered key must fail: %d", code)
	}

	// Valid completion places the order, writes method='test' + customer ledger row, and is idempotent.
	res := anon.must("POST", "/v1/food/pay/test-complete", map[string]any{"orderId": orderID, "k": k})
	if res["status"] != "placed" {
		t.Fatalf("expected placed, got %v", res)
	}
	res2 := anon.must("POST", "/v1/food/pay/test-complete", map[string]any{"orderId": orderID, "k": k})
	if res2["status"] != "placed" {
		t.Fatalf("retry must stay idempotent, got %v", res2)
	}

	var method, status, payID string
	if err := testApp.db.QueryRow(`SELECT p.method, p.status, p.rzp_payment_id FROM food_payments p JOIN food_orders o ON o.id = p.order_id WHERE o.public_id = $1`, orderID).
		Scan(&method, &status, &payID); err != nil {
		t.Fatal(err)
	}
	if method != "test" || status != "captured" || payID != "test_pay_"+orderID {
		t.Fatalf("unexpected food_payments row: method=%q status=%q payID=%q", method, status, payID)
	}

	// Cancelling a test-paid order resolves its refund locally without Razorpay and balances the ledger.
	w.customer.must("POST", "/v1/food/orders/"+orderID+"/cancel", map[string]any{"reason": "Testing refund"})
	if _, err := testApp.sendFoodRefunds(context.Background()); err != nil {
		t.Fatalf("sendFoodRefunds failed: %v", err)
	}
	var refundStatus string
	var ledgerSum int64
	if err := testApp.db.QueryRow(`SELECT r.status FROM food_refunds r JOIN food_orders o ON o.id = r.order_id WHERE o.public_id = $1`, orderID).Scan(&refundStatus); err != nil {
		t.Fatal(err)
	}
	if refundStatus != "processed" {
		t.Fatalf("expected processed test refund, got %q", refundStatus)
	}
	if err := testApp.db.QueryRow(`SELECT COALESCE(sum(l.amount_paise), 0) FROM food_ledger l JOIN food_orders o ON o.id = l.order_id WHERE o.public_id = $1`, orderID).Scan(&ledgerSum); err != nil {
		t.Fatal(err)
	}
	if ledgerSum != 0 {
		t.Fatalf("expected balanced ledger (0), got %d", ledgerSum)
	}

	// Removing the phone from the allowlist immediately disables test-pay completion on existing links.
	out2 := w.customer.must("POST", "/v1/food/orders", w.orderBody("testpay-ok-0002", 1))
	orderID2 := out2["order"].(map[string]any)["id"].(string)
	u2, _ := url.Parse(out2["checkout"].(map[string]any)["payUrl"].(string))
	testApp.cfg.FoodTestPayPhones = nil
	if code, out := anon.do("POST", "/v1/food/pay/test-complete", map[string]any{"orderId": orderID2, "k": u2.Query().Get("k")}); code != 403 || errCode(out) != "test_pay_off" {
		t.Fatalf("revoked allowlist must fail: %d %v", code, out)
	}
}
