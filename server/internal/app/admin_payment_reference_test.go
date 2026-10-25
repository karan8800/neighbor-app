package app

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestAdminPaymentReferencesMatchRecordedPayment(t *testing.T) {
	for _, test := range []struct {
		name         string
		method       string
		newerAttempt bool
		mismatch     string
		paymentID    string
		wantRefs     bool
	}{
		{name: "cash after abandoned checkout", method: "cash"},
		{name: "upi after abandoned checkout", method: "upi"},
		{name: "matching online payment", method: "razorpay", wantRefs: true},
		{name: "older checkout settles after newer attempt", method: "razorpay", newerAttempt: true, wantRefs: true},
		{name: "different payer", method: "razorpay", mismatch: "payer"},
		{name: "different payee", method: "razorpay", mismatch: "payee"},
		{name: "different payment reference", method: "razorpay", mismatch: "reference"},
		{name: "canonical reference is truncated", method: "razorpay", paymentID: "pay_" + strings.Repeat("L", 36), wantRefs: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			seller, buyer, _, dish := homeFoodRetryFixture(t, 3)
			testApp.cfg.OwnerPhones = []string{"+919999900001"}
			owner := newAdminActionClient(t, buyer)
			post := buyer.must("POST", "/v1/posts/"+dish+"/order", foodRetryRequest("payment-reference-order"))["id"].(string)
			const orderID = "order_recordedReference"
			paymentID := test.paymentID
			if paymentID == "" {
				paymentID = "pay_recordedReference"
			}
			if _, err := testApp.db.Exec(`INSERT INTO rzp_orders(order_id,post_id,payer_id,payee_id,amount,commission,transfer,deal_at,created_at)
				SELECT $1,id,user_id,helper_id,price,0,price,deal_at,now()-interval '8 hours' FROM posts WHERE public_id=$2`, orderID, post); err != nil {
				t.Fatal(err)
			}
			if test.newerAttempt {
				if _, err := testApp.db.Exec(`INSERT INTO rzp_orders(order_id,post_id,payer_id,payee_id,amount,commission,transfer,deal_at)
					SELECT 'order_newerReference',id,user_id,helper_id,price,0,price,deal_at FROM posts WHERE public_id=$1`, post); err != nil {
					t.Fatal(err)
				}
			}
			if test.method == "razorpay" {
				if err := testApp.finishOnline(context.Background(), orderID, paymentID); err != nil {
					t.Fatal(err)
				}
			} else {
				seller.must("POST", "/v1/posts/"+post+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": test.method})
			}
			switch test.mismatch {
			case "payer", "payee":
				if _, err := testApp.db.Exec(`UPDATE rzp_orders SET
					payer_id=CASE WHEN $2='payer' THEN u.id ELSE payer_id END,
					payee_id=CASE WHEN $2='payee' THEN u.id ELSE payee_id END
					FROM users u WHERE order_id=$1 AND u.phone='+919876500163'`, orderID, test.mismatch); err != nil {
					t.Fatal(err)
				}
			case "reference":
				if _, err := testApp.db.Exec(`UPDATE payments SET ref='anotherPayment' WHERE post_id=(SELECT id FROM posts WHERE public_id=$1)`, post); err != nil {
					t.Fatal(err)
				}
			}

			page := owner.must("GET", "/v1/admin/payments?q="+url.QueryEscape(post), nil)
			items := page["items"].([]any)
			if page["total"] != float64(1) || len(items) != 1 {
				t.Fatalf("expected one recorded payment: %v", page)
			}
			row := items[0].(map[string]any)
			if row["method"] != test.method || row["state"] != "confirmed" {
				t.Fatalf("recorded payment changed: %v", row)
			}
			wantOrder, wantPayment := "", ""
			if test.wantRefs {
				wantOrder, wantPayment = orderID, paymentID
			}
			if row["onlineOrderId"] != wantOrder || row["onlinePaymentId"] != wantPayment {
				t.Errorf("provider references = %q / %q, want %q / %q", row["onlineOrderId"], row["onlinePaymentId"], wantOrder, wantPayment)
			}
			for _, query := range []string{orderID, paymentID, "order_newerReference"} {
				wantTotal := float64(0)
				if test.wantRefs && query != "order_newerReference" {
					wantTotal = 1
				}
				found := owner.must("GET", "/v1/admin/payments?q="+url.QueryEscape(query), nil)
				if found["total"] != wantTotal || len(found["items"].([]any)) != int(wantTotal) {
					t.Errorf("search %q returned %v payment(s), want %v", query, found["total"], wantTotal)
				}
			}
		})
	}
}
