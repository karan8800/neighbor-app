package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// The payment page of a food order. The customer app opens it in the phone's browser, like the page for
// deals (razorpay.go): the Razorpay checkout needs a web page, and this keeps a payment SDK out of the app.
//
//   - The link carries a signed key (order, customer, expiry). It is a different key from a deal's link:
//     the signed text starts with "food:", so neither page accepts the other's key.
//   - The page can only start the checkout for the server's own amount, and its answer is confirmed by
//     confirmFoodPayment, the same code path as the app's own answer. The webhook covers a closed browser.
//   - The browser is told only the order's status: the page may be open on a shared screen.

func foodPaySubject(orderPublicID string) string { return "food:" + orderPublicID }

// foodPayURL is the payment page link for an order of this customer, good for payLinkTTL.
func (a *App) foodPayURL(o *foodOrderRow) string {
	exp := time.Now().Add(payLinkTTL).Unix()
	k := fmt.Sprintf("%d.%d.%s", o.CustomerID, exp, a.paySig(foodPaySubject(o.PublicID), o.CustomerID, exp))
	return "/pay/food/" + o.PublicID + "?k=" + url.QueryEscape(k)
}

// confirmFoodPayment checks the checkout's signed answer for this order and records the payment.
func (a *App) confirmFoodPayment(ctx context.Context, o *foodOrderRow, paymentID, signature string) (*foodOrderRow, error) {
	if !rzpID.MatchString(paymentID) {
		return nil, badRequest("That payment doesn't look right.")
	}
	p, err := loadFoodPayment(ctx, a.db, o.ID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, badRequest("This order has no payment to confirm.")
	}
	m := hmac.New(sha256.New, []byte(a.cfg.RazorpayKeySecret))
	m.Write([]byte(p.RzpOrderID + "|" + paymentID))
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(m.Sum(nil))), []byte(strings.ToLower(signature))) != 1 {
		return nil, badRequest("We couldn't confirm this payment. If money was taken, it will show in the app in a few minutes.")
	}
	// A signed answer reached us: finish recording it even if the app or the browser closes now.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := a.finishFoodPayment(ctx, p.RzpOrderID, paymentID); err != nil {
		return nil, err
	}
	a.kickFoodRefunds()
	return loadFoodOrder(ctx, a.db, false, `o.id = $1`, o.ID)
}

// POST /v1/food/pay/verify {orderId, paymentId, signature, k}: the payment page's answer. No login: the
// link's key says whose order it is.
func (a *App) foodPayVerify(w http.ResponseWriter, r *http.Request) error {
	if !a.rzpOn() {
		return errPayOff
	}
	var in struct {
		OrderID   string `json:"orderId"`
		PaymentID string `json:"paymentId"`
		Signature string `json:"signature"`
		K         string `json:"k"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	uid, okKey := a.payKeyUser(foodPaySubject(in.OrderID), in.K)
	if !okKey {
		return errf(http.StatusForbidden, "link_expired", "This payment link has expired. Go back to the NeighborDoor app and try again.")
	}
	if !a.rl.allow(fmt.Sprintf("fpayv:%d", uid), 20, 10) {
		return errRate
	}
	o, err := loadFoodOrder(r.Context(), a.db, false, `o.public_id = $1 AND o.customer_id = $2`, in.OrderID, uid)
	if err != nil {
		return err
	}
	o, err = a.confirmFoodPayment(r.Context(), o, in.PaymentID, in.Signature)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"status": o.Status})
}

// POST /v1/food/pay/test-complete {orderId, k}: simulates payment on /pay/food/{id} when FOOD_TEST_PAY=true
// (never active alongside Razorpay keys, and locked to FOOD_TEST_PAY_PHONES / FOOD_TEST_PAY_EMAILS).
func (a *App) foodPayTestComplete(w http.ResponseWriter, r *http.Request) error {
	if !a.foodTestPayOn() {
		return errPayOff
	}
	var in struct {
		OrderID string `json:"orderId"`
		K       string `json:"k"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	uid, okKey := a.payKeyUser(foodPaySubject(in.OrderID), in.K)
	if !okKey {
		return errf(http.StatusForbidden, "link_expired", "This payment link has expired. Go back to the NeighborDoor app and try again.")
	}
	if !a.rl.allow(fmt.Sprintf("fpayt:%d", uid), 20, 10) {
		return errRate
	}
	ctx := r.Context()
	allowed, err := a.foodTestPayAllowed(ctx, uid)
	if err != nil {
		return err
	}
	if !allowed {
		return errf(http.StatusForbidden, "test_pay_off", "Test payment isn't enabled for this account.")
	}
	tx, err := a.begin(ctx, "test_pay")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := loadFoodOrder(ctx, tx, true, `o.public_id = $1 AND o.customer_id = $2`, in.OrderID, uid)
	if err != nil {
		return err
	}
	p, err := loadFoodPayment(ctx, tx, o.ID)
	if err != nil {
		return err
	}
	if p == nil || p.Method != "test" || !strings.HasPrefix(p.RzpOrderID, "test_order_") {
		return badRequest("This order cannot be paid in test mode.")
	}
	if p.Status == "captured" {
		return ok(w, map[string]any{"status": o.Status})
	}
	if p.AmountPaise != o.Bill.ToPay {
		return badRequest("The amount paid doesn't match the order.")
	}
	makeable, err := foodOrderMakeable(ctx, tx, o)
	if err != nil {
		return err
	}
	if err := a.recordCapturedFoodPaymentTx(ctx, tx, o, p, "test_pay_"+o.PublicID, 0, "test", makeable); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.foodChanged(ctx, o.ID)
	a.kickFoodRefunds()
	o, err = loadFoodOrder(ctx, a.db, false, `o.id = $1`, o.ID)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"status": o.Status})
}

// GET /pay/food/{id}?k=...
func (a *App) foodPayPage(w http.ResponseWriter, r *http.Request) {
	id, k := chi.URLParam(r, "id"), r.URL.Query().Get("k")
	testMode := a.foodTestPayOn()
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Referrer-Policy", "no-referrer") // the link's key must not travel to Razorpay in a Referer header
	if testMode {
		hd.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'")
	} else {
		hd.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' https://checkout.razorpay.com; "+
			"frame-src https://api.razorpay.com https://checkout.razorpay.com; connect-src 'self' https://*.razorpay.com; img-src 'self' data: https:; style-src 'self' 'unsafe-inline'")
	}
	page := func(title, body string, status int) {
		hd.Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprintf(w, foodPayHTML, html.EscapeString(title), body)
	}
	gone := func() {
		page("Order closed", `<h1>This order can no longer be paid for</h1><p>Nothing was charged. Go back to the NeighborDoor app and order again.</p>`, http.StatusConflict)
	}
	uid, okKey := a.payKeyUser(foodPaySubject(id), k)
	if !okKey || (!a.rzpOn() && !testMode) {
		page("Link expired", `<h1>This payment link has expired</h1><p>Go back to the NeighborDoor app and tap “Proceed to pay” again.</p>`, http.StatusForbidden)
		return
	}
	ctx := r.Context()
	if testMode {
		allowed, err := a.foodTestPayAllowed(ctx, uid)
		if err != nil || !allowed {
			page("Link expired", `<h1>This payment link has expired</h1><p>Go back to the NeighborDoor app and tap “Proceed to pay” again.</p>`, http.StatusForbidden)
			return
		}
	}
	o, err := loadFoodOrder(ctx, a.db, false, `o.public_id = $1 AND o.customer_id = $2`, id, uid)
	if err != nil {
		page("Not found", `<h1>Order not found</h1><p>Go back to the NeighborDoor app and try again.</p>`, http.StatusNotFound)
		return
	}
	if o.Status != "pending_payment" {
		if o.PlacedAt.Valid {
			page("Paid", `<h1>Payment done</h1><p>Your order `+html.EscapeString(o.ref())+` is paid. You can go back to the NeighborDoor app now.</p>`, http.StatusOK)
			return
		}
		gone()
		return
	}
	out, err := a.foodOrderWithCheckout(ctx, o)
	if err != nil {
		var e *apiError
		if errors.As(err, &e) && e.Status == http.StatusConflict {
			gone()
			return
		}
		page("Unavailable", `<h1>Payment is not available right now</h1><p>Nothing was charged. Go back to the NeighborDoor app and try again in a moment.</p>`, http.StatusServiceUnavailable)
		return
	}
	checkout, _ := out["checkout"].(map[string]any)
	if checkout == nil { // food is switched off: a payment now would only be refunded
		gone()
		return
	}
	amount := paiseText(o.Bill.ToPay)
	verify, _ := json.Marshal(map[string]string{"orderId": o.PublicID, "k": k})
	if testMode {
		body := fmt.Sprintf(`<h1>Test Pay %s</h1><p>Order %s<br>%s</p>
<p class="warn">TESTING MODE — no real money is charged.</p>
<button class="btn" id="pay">Simulate payment (%s)</button>
<p class="muted" id="st">Tap above to send this test order to the restaurant and rider flow.</p>
<script>
(function(){
  var v = %s, st = document.getElementById("st"), btn = document.getElementById("pay");
  btn.onclick = function(){
    btn.disabled = true;
    st.textContent = "Confirming test payment…";
    fetch("/v1/food/pay/test-complete", {method: "POST", headers: {"Content-Type": "application/json", "X-Requested-With": "neighbor"},
      body: JSON.stringify({orderId: v.orderId, k: v.k})})
      .then(function(x){ return x.json().then(function(j){ return {ok: x.ok, j: j}; }); })
      .then(function(x){
        if (x.ok && x.j.status === "placed") { btn.hidden = true; st.textContent = "Test payment done. You can go back to the NeighborDoor app now."; }
        else if (x.ok) { btn.hidden = true; st.textContent = "This order could not be made any more. Go back to the NeighborDoor app."; }
        else { btn.disabled = false; st.textContent = (x.j.error && x.j.error.message) || "Could not finish test payment. Please try again."; }
      })
      .catch(function(){ btn.disabled = false; st.textContent = "Network error. Please try again."; });
  };
})();
</script>`, amount, html.EscapeString(o.ref()), html.EscapeString(o.RestaurantName), amount, verify)
		page("Test Pay "+amount, body, http.StatusOK)
		return
	}
	var name, email, phone string
	if err := a.db.QueryRowContext(ctx, `SELECT name, COALESCE(email, ''), COALESCE(phone, '') FROM users WHERE id = $1`, uid).Scan(&name, &email, &phone); err != nil {
		page("Unavailable", `<h1>Payment is not available right now</h1><p>Nothing was charged. Go back to the NeighborDoor app and try again in a moment.</p>`, http.StatusServiceUnavailable)
		return
	}
	opts, _ := json.Marshal(map[string]any{
		"key": checkout["keyId"], "order_id": checkout["rzpOrderId"], "amount": checkout["amountPaise"], "currency": "INR",
		"name": "NeighborDoor", "description": "Order " + o.ref() + " · " + clean(o.RestaurantName, 40),
		"prefill": map[string]any{"name": name, "email": email, "contact": phone},
		"theme":   map[string]any{"color": "#1147C5"},
	})
	body := fmt.Sprintf(`<h1>Pay %s</h1><p>Order %s<br>%s</p>
<button class="btn" id="pay">Pay %s</button>
<p class="muted" id="st">UPI, cards and netbanking, secured by Razorpay.</p>
<script src="https://checkout.razorpay.com/v1/checkout.js"></script>
<script>
(function(){
  var o = %s, v = %s, st = document.getElementById("st"), btn = document.getElementById("pay");
  function say(t, done){ st.textContent = t; btn.hidden = !!done; }
  o.handler = function(r){
    say("Confirming your payment…", true);
    fetch("/v1/food/pay/verify", {method: "POST", headers: {"Content-Type": "application/json", "X-Requested-With": "neighbor"},
      body: JSON.stringify({orderId: v.orderId, paymentId: r.razorpay_payment_id, signature: r.razorpay_signature, k: v.k})})
      .then(function(x){ return x.json().then(function(j){ return {ok: x.ok, j: j}; }); })
      .then(function(x){
        if (x.ok && x.j.status === "placed") say("Payment done. You can go back to the NeighborDoor app now.", true);
        else if (x.ok) say("This order could not be made any more. Your money is being returned in full. Go back to the NeighborDoor app.", true);
        else say((x.j.error && x.j.error.message) || "We couldn't confirm the payment. If money was taken, it will show in the app in a few minutes.", false);
      })
      .catch(function(){ say("We couldn't confirm the payment right now. If money was taken, it will show in the app in a few minutes.", true); });
  };
  o.modal = { ondismiss: function(){ say("Payment not finished. Tap the button to try again.", false); } };
  var rzp = new Razorpay(o);
  rzp.on("payment.failed", function(r){ say("Payment failed: " + ((r.error && r.error.description) || "try another method") + ". Nothing was charged.", false); });
  btn.onclick = function(){ rzp.open(); };
  rzp.open();
})();
</script>`, amount, html.EscapeString(o.ref()), html.EscapeString(o.RestaurantName), amount, opts, verify)
	page("Pay "+amount, body, http.StatusOK)
}

const foodPayHTML = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex"><title>%s · NeighborDoor</title><style>
:root{--bg:#f7f6f2;--ink:#161616;--muted:#6b6b6b;--accent:#1147c5;--on:#fff}
@media (prefers-color-scheme:dark){:root{--bg:#101216;--ink:#f1f1ee;--muted:#a3a6ad;--accent:#7fa2ff;--on:#0b1020}}
body{margin:0;background:var(--bg);color:var(--ink);font:17px/1.5 system-ui,sans-serif;display:grid;place-items:center;min-height:100vh}
main{max-width:420px;padding:32px 20px;text-align:center}h1{font-size:1.6rem;margin:0 0 8px}.muted{color:var(--muted);font-size:.9rem}.warn{background:#fff3cd;color:#664d03;border-radius:10px;padding:8px 12px;font-size:.9rem;font-weight:700}
.btn{display:inline-block;margin-top:18px;padding:14px 28px;border:0;border-radius:16px;background:var(--accent);color:var(--on);font-weight:700;font-size:1.05rem;text-decoration:none;cursor:pointer}.btn:disabled{opacity:.6;cursor:wait}
</style></head><body><main>%s</main></body></html>`
