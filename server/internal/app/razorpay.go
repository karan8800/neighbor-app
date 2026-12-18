package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// ---------- Online payments: Razorpay Route ----------
//
// 1. Whoever receives money (seller, cook, rider, lender) adds a payout account once: their name as
//    on PAN, PAN, and a UPI ID or bank account. The server creates a Razorpay "linked account".
// 2. The payer taps "Pay online": the server creates a Razorpay order for the agreed price with a
//    transfer of (price - commission) to the payee's linked account. The commission stays with NeighborDoor.
// 3. The payer pays on Razorpay's checkout (UPI, card, netbanking) on the /pay page. Razorpay's
//    signed answer (checked here with the key secret) or the webhook (checked with the webhook
//    secret) marks the payment confirmed. Rides remain active until explicitly completed. Amounts come
//    from the server, never from the phone.

var (
	panRe  = regexp.MustCompile(`^[A-Z]{3}P[A-Z][0-9]{4}[A-Z]$`) // individual PAN (4th letter P)
	ifscRe = regexp.MustCompile(`^[A-Z]{4}0[A-Z0-9]{6}$`)
	acctRe = regexp.MustCompile(`^[0-9]{5,20}$`)
	rzpID  = regexp.MustCompile(`^[A-Za-z0-9_]{6,40}$`)
)

const payLinkTTL = 30 * time.Minute

func (a *App) rzpOn() bool { return a.cfg.RazorpayKeyID != "" && a.cfg.RazorpayKeySecret != "" }

var errRzpOff = errf(http.StatusServiceUnavailable, "rzp_off", "Online payment isn't available yet. Pay by UPI or cash.")

// rzp calls the Razorpay API. A non-2xx answer becomes an error with Razorpay's description.
func (a *App) rzp(ctx context.Context, method, path string, body any, idem string) (map[string]any, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, a.cfg.RazorpayAPI+path, rd)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(a.cfg.RazorpayKeyID, a.cfg.RazorpayKeySecret)
	req.Header.Set("Content-Type", "application/json")
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errf(http.StatusBadGateway, "rzp_down", "Couldn't reach Razorpay. Try again in a moment.")
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if res.StatusCode >= 300 {
		desc := ""
		if e, ok := out["error"].(map[string]any); ok {
			desc, _ = e["description"].(string)
		}
		slog.Warn("razorpay error", "path", path, "status", res.StatusCode, "desc", desc)
		if res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusConflict || res.StatusCode == http.StatusUnprocessableEntity {
			if desc == "" {
				desc = "Razorpay didn't accept these details. Check them and try again."
			}
			return nil, badRequest("Razorpay: " + desc)
		}
		return nil, errf(http.StatusBadGateway, "rzp_failed", "Razorpay had a problem. Try again in a moment.")
	}
	return out, nil
}

func jstr(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func jobj(m map[string]any, k string) map[string]any {
	o, _ := m[k].(map[string]any)
	return o
}
func jnum(m map[string]any, k string) int64 { f, _ := m[k].(float64); return int64(f) }

// ---------- payout account (the person who receives money) ----------

type payoutJSON struct {
	Enabled bool   `json:"enabled"` // the server takes online payments at all
	Ready   bool   `json:"ready"`   // money can be sent to this person
	Status  string `json:"status"`  // none | review | ready | problem
	Dest    string `json:"dest"`
	Name    string `json:"name"`
	Message string `json:"message"`
}

func rzpReady(account, status string) bool {
	return account != "" && (status == "activated" || status == "created")
}

func payoutView(enabled bool, account, status, dest, name string) payoutJSON {
	p := payoutJSON{Enabled: enabled, Dest: dest, Name: name}
	switch {
	case account == "":
		p.Status = "none"
	case status == "activated" || status == "created":
		p.Status, p.Ready = "ready", true
		p.Message = "Buyers can pay you online. Money reaches your account in Razorpay's normal settlement time (usually 1-2 working days)."
	case status == "requested" || status == "under_review" || status == "":
		p.Status, p.Message = "review", "Razorpay is checking your details. This usually takes a few minutes."
	default:
		p.Status, p.Message = "problem", "Razorpay couldn't verify these details ("+status+"). Write to support to fix them."
	}
	return p
}

// GET /v1/me/payout
func (a *App) getPayout(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	var account, status, dest, name string
	var checked sql.NullTime
	if err := a.db.QueryRowContext(ctx, `SELECT rzp_account, rzp_status, rzp_dest, rzp_name, rzp_checked_at FROM users WHERE id = $1`, u.ID).
		Scan(&account, &status, &dest, &name, &checked); err != nil {
		return err
	}
	// not active yet: ask Razorpay again (at most once a minute)
	if a.rzpOn() && account != "" && status != "activated" && (!checked.Valid || time.Since(checked.Time) > time.Minute) {
		if st, err := a.rzpAccountStatus(ctx, account); err == nil && st != "" {
			status = st
			_, _ = a.db.ExecContext(ctx, `UPDATE users SET rzp_status = $2, rzp_checked_at = now() WHERE id = $1`, u.ID, status)
		}
	}
	return ok(w, payoutView(a.rzpOn(), account, status, dest, name))
}

// rzpAccountStatus reads the Route product status of a linked account.
func (a *App) rzpAccountStatus(ctx context.Context, account string) (string, error) {
	acc, err := a.rzp(ctx, http.MethodGet, "/v2/accounts/"+url.PathEscape(account), nil, "")
	if err != nil {
		return "", err
	}
	if pc := jobj(acc, "product_config"); pc != nil && jstr(pc, "activation_status") != "" {
		return jstr(pc, "activation_status"), nil
	}
	return jstr(acc, "status"), nil
}

func maskVPA(v string) string {
	at := strings.IndexByte(v, '@')
	if at < 1 {
		return v
	}
	n := v[:at]
	if len(n) > 2 {
		n = n[:2] + strings.Repeat("*", min(len(n)-2, 6))
	}
	return n + v[at:]
}

// PUT /v1/me/payout {name, pan, method: upi|bank, vpa, account, ifsc}
func (a *App) setPayout(w http.ResponseWriter, r *http.Request) error {
	if !a.rzpOn() {
		return errRzpOff
	}
	var in struct {
		Name    string `json:"name"`
		PAN     string `json:"pan"`
		Method  string `json:"method"`
		VPA     string `json:"vpa"`
		Account string `json:"account"`
		IFSC    string `json:"ifsc"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	var existing string
	if err := a.db.QueryRowContext(ctx, `SELECT rzp_account FROM users WHERE id = $1`, u.ID).Scan(&existing); err != nil {
		return err
	}
	if existing != "" {
		return conflict("payout_set", "Your payout account is already added. To change it, write to support.")
	}
	name := clean(in.Name, 120)
	pan := strings.ToUpper(strings.ReplaceAll(in.PAN, " ", ""))
	if len([]rune(name)) < 4 {
		return badRequest("Enter your full name exactly as on your PAN card.")
	}
	if !panRe.MatchString(pan) {
		return badRequest("Enter your personal PAN (like ABCPE1234F).")
	}
	settle := map[string]any{"method": "", "currency": "INR"}
	var dest string
	switch in.Method {
	case "upi":
		vpa := strings.ToLower(strings.TrimSpace(in.VPA))
		if !upiRe.MatchString(vpa) {
			return badRequest("That UPI ID doesn't look right. It should look like name@bank.")
		}
		settle = map[string]any{"method": "upi", "upi": map[string]any{"vpa": vpa, "beneficiary_name": name, "currency": "INR", "is_default": true}}
		dest = "UPI " + maskVPA(vpa)
	case "bank":
		acct := strings.ReplaceAll(in.Account, " ", "")
		ifsc := strings.ToUpper(strings.ReplaceAll(in.IFSC, " ", ""))
		if !acctRe.MatchString(acct) {
			return badRequest("Enter your bank account number (digits only).")
		}
		if !ifscRe.MatchString(ifsc) {
			return badRequest("Enter the 11-character IFSC code of your branch (like HDFC0001234).")
		}
		settle = map[string]any{"method": "bank_account", "bank_account": map[string]any{"account_number": acct, "beneficiary_name": name, "code_type": "ifsc", "code": ifsc, "currency": "INR", "is_default": true}}
		dest = fmt.Sprintf("Bank ••%s (%s)", acct[len(acct)-2:], ifsc[:4])
	default:
		return badRequest("Pick UPI or bank account.")
	}
	body := map[string]any{
		"type":                "route",
		"tnc_accepted":        true,
		"reference_id":        fmt.Sprintf("nb_%s_%d", u.PublicID, time.Now().Unix()),
		"legal_business_name": name,
		"business_type":       "individual",
		"legal_info":          map[string]any{"pan": pan},
		"settlement_accounts": []any{settle},
		"notes":               map[string]any{"neighbor_user": u.PublicID},
	}
	if u.Email != "" {
		body["email"] = u.Email
	}
	if u.Phone != "" {
		body["phone"] = u.Phone
	}
	if !a.rl.allow(fmt.Sprintf("payout:%d", u.ID), 3, 0.2) { // Razorpay calls: a few per few minutes
		return errRate
	}
	acc, err := a.rzp(ctx, http.MethodPost, "/v2/accounts", body, randToken(16))
	if err != nil {
		return err
	}
	id := jstr(acc, "id")
	if !rzpID.MatchString(id) {
		return errf(http.StatusBadGateway, "rzp_failed", "Razorpay had a problem. Try again in a moment.")
	}
	status := jstr(acc, "status")
	if pc := jobj(acc, "product_config"); pc != nil && jstr(pc, "activation_status") != "" {
		status = jstr(pc, "activation_status")
	}
	if _, err := a.db.ExecContext(ctx, `UPDATE users SET rzp_account = $2, rzp_status = $3, rzp_dest = $4, rzp_name = $5, rzp_checked_at = now(), updated_at = now() WHERE id = $1`,
		u.ID, id, status, dest, name); err != nil {
		return err
	}
	a.audit(r, "payout.added", u.PublicID, map[string]any{"account": id, "status": status})
	return ok(w, payoutView(true, id, status, dest, name))
}

// ---------- paying an order online ----------

// POST /v1/posts/{id}/pay/online: the payer starts an online payment. Returns where to pay.
func (a *App) payOnline(w http.ResponseWriter, r *http.Request) error {
	if !a.rzpOn() {
		return errRzpOff
	}
	ctx, u := r.Context(), currentUser(r)
	if !a.rl.allow(fmt.Sprintf("payonline:%d", u.ID), 5, 6) {
		return errRate
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize checkout creation with deal changes and other payment methods.
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if !p.inDeal() || !p.DealAt.Valid {
		return conflict("nodeal", "Payment opens once the deal is confirmed.")
	}
	if u.ID != p.payerID() {
		return errf(http.StatusForbidden, "notpayer", "Only the person paying can pay online.")
	}
	if p.Price < 1 {
		return badRequest("There's nothing to pay for this one.")
	}
	var state string
	err = tx.QueryRowContext(ctx, `SELECT state FROM payments WHERE post_id = $1`, p.ID).Scan(&state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if state == "confirmed" {
		return conflict("paydone", "This payment is already confirmed.")
	}
	if state == "paid" {
		return conflict("payment_pending", "You already marked this paid. Ask the receiver to confirm or mark it not received before paying online.")
	}
	if review, err := hasOnlinePaymentReview(ctx, tx, p.ID); err != nil {
		return err
	} else if review {
		return errPaymentReview
	}
	var account, status string
	if err := tx.QueryRowContext(ctx, `SELECT rzp_account, rzp_status FROM users WHERE id = $1`, p.payeeID()).Scan(&account, &status); err != nil {
		return err
	}
	if !rzpReady(account, status) {
		return conflict("payee_offline", "This neighbor hasn't set up online payments yet. Pay by UPI or cash.")
	}
	// same fee rule as cash/UPI: no commission while the admin has no UPI ID saved
	cfg, err := readConfig(ctx, tx)
	if err != nil {
		return err
	}
	commission := int(math.Round(float64(p.Price) * cfg.feePctNow() / 100))
	commission = max(0, min(commission, p.Price-1))
	transfer := p.Price - commission
	// Reuse only this exact deal and fee; an old Route order still transfers to its original receiver.
	var orderID string
	err = tx.QueryRowContext(ctx, `SELECT order_id FROM rzp_orders WHERE post_id = $1 AND payer_id = $2 AND amount = $3
		AND payee_id = $4 AND deal_at = $5 AND commission = $6 AND status = 'created' AND created_at > now() - interval '6 hours' ORDER BY created_at DESC LIMIT 1`,
		p.ID, u.ID, p.Price, p.payeeID(), p.DealAt.Time, commission).Scan(&orderID)
	if errors.Is(err, sql.ErrNoRows) {
		order, oerr := a.rzp(ctx, http.MethodPost, "/v1/orders", map[string]any{
			"amount":   p.Price * 100,
			"currency": "INR",
			"receipt":  "nb_" + p.PublicID,
			"notes":    map[string]any{"post": p.PublicID, "kind": p.Kind},
			"transfers": []any{map[string]any{
				"account":              account,
				"amount":               transfer * 100,
				"currency":             "INR",
				"notes":                map[string]any{"post": p.PublicID, "item": clean(p.Title, 120)},
				"linked_account_notes": []string{"post", "item"},
				"on_hold":              false,
			}},
		}, "")
		if oerr != nil {
			return oerr
		}
		orderID = jstr(order, "id")
		if !rzpID.MatchString(orderID) {
			return errf(http.StatusBadGateway, "rzp_failed", "Razorpay had a problem. Try again in a moment.")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO rzp_orders (order_id, post_id, payer_id, payee_id, amount, commission, transfer, deal_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			orderID, p.ID, u.ID, p.payeeID(), p.Price, commission, transfer, p.DealAt.Time); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	exp := time.Now().Add(payLinkTTL).Unix()
	k := fmt.Sprintf("%d.%d.%s", u.ID, exp, a.paySig(orderID, u.ID, exp))
	return ok(w, map[string]any{"orderId": orderID, "amount": p.Price, "url": "/pay/" + orderID + "?k=" + url.QueryEscape(k)})
}

func (a *App) paySig(orderID string, uid, exp int64) string {
	m := hmac.New(sha256.New, []byte(a.cfg.OTPPepper))
	fmt.Fprintf(m, "pay|%s|%d|%d", orderID, uid, exp)
	return hex.EncodeToString(m.Sum(nil))
}

// payKeyUser checks the /pay link key and returns the payer's id.
func (a *App) payKeyUser(orderID, k string) (int64, bool) {
	parts := strings.Split(k, ".")
	if len(parts) != 3 {
		return 0, false
	}
	uid, e1 := strconv.ParseInt(parts[0], 10, 64)
	exp, e2 := strconv.ParseInt(parts[1], 10, 64)
	if e1 != nil || e2 != nil || time.Now().Unix() > exp {
		return 0, false
	}
	return uid, subtle.ConstantTimeCompare([]byte(parts[2]), []byte(a.paySig(orderID, uid, exp))) == 1
}

// GET /pay/{order}?k=...: Razorpay's checkout for one order (opened from the app in the browser,
// or from the website). Works without the login cookie thanks to the signed key.
func (a *App) payPage(w http.ResponseWriter, r *http.Request) {
	orderID, k := chi.URLParam(r, "order"), r.URL.Query().Get("k")
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' https://checkout.razorpay.com; "+
		"frame-src https://api.razorpay.com https://checkout.razorpay.com; connect-src 'self' https://*.razorpay.com; img-src 'self' data: https:; style-src 'self' 'unsafe-inline'")
	page := func(title, body string, status int) {
		hd.Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprintf(w, payHTML, html.EscapeString(title), body)
	}
	uid, okKey := a.payKeyUser(orderID, k)
	if !rzpID.MatchString(orderID) || !okKey || !a.rzpOn() {
		page("Link expired", `<h1>This payment link has expired</h1><p>Go back to NeighborDoor and tap “Pay online” again.</p>`, http.StatusForbidden)
		return
	}
	var amount, payer int64
	var status, title, name, email, phone, payeeName string
	err := a.db.QueryRowContext(r.Context(), `
		SELECT o.amount, o.payer_id, o.status, p.title, u.name, COALESCE(u.email, ''), COALESCE(u.phone, ''), pu.name
		FROM rzp_orders o JOIN posts p ON p.id = o.post_id JOIN users u ON u.id = o.payer_id JOIN users pu ON pu.id = o.payee_id
		WHERE o.order_id = $1`, orderID).Scan(&amount, &payer, &status, &title, &name, &email, &phone, &payeeName)
	if err != nil || payer != uid {
		page("Not found", `<h1>Payment not found</h1><p>Go back to NeighborDoor and try again.</p>`, http.StatusNotFound)
		return
	}
	if status == "review" {
		page("Payment needs review", `<h1>Payment needs review</h1><p>Money was captured for an earlier or already-paid deal. Please contact NeighborDoor support with your payment ID. Do not pay again until this is resolved.</p><a class="btn" href="/contact">Contact support</a>`, http.StatusConflict)
		return
	}
	if status == "paid" {
		page("Paid", `<h1>✅ Already paid</h1><p>This order is paid. You can go back to the NeighborDoor app.</p><a class="btn" href="/">Open NeighborDoor</a>`, http.StatusOK)
		return
	}
	// A signed link authenticates the payer, but cannot make an obsolete deal payable.
	tx, p, order, err := a.lockOnlineOrder(r.Context(), orderID)
	if err != nil {
		page("Unavailable", `<h1>Payment unavailable</h1><p>Go back to NeighborDoor and try again.</p>`, http.StatusServiceUnavailable)
		return
	}
	reason, err := onlineOrderReason(r.Context(), tx, p, order)
	_ = tx.Rollback()
	if err != nil {
		page("Unavailable", `<h1>Payment unavailable</h1><p>Go back to NeighborDoor and try again.</p>`, http.StatusServiceUnavailable)
		return
	}
	if reason != "" {
		page("Checkout changed", `<h1>This checkout is no longer available</h1><p>The deal or its payment has changed. Go back to NeighborDoor and check the current payment status.</p>`, http.StatusConflict)
		return
	}
	opts, _ := json.Marshal(map[string]any{
		"key": a.cfg.RazorpayKeyID, "order_id": orderID, "amount": amount * 100, "currency": "INR",
		"name": "NeighborDoor", "description": clean(title, 60) + " · to " + clean(payeeName, 30),
		"prefill": map[string]any{"name": name, "email": email, "contact": phone},
		"theme":   map[string]any{"color": "#1D7A4B"},
	})
	body := fmt.Sprintf(`<h1>Pay %s</h1><p>%s<br>to %s</p>
<button class="btn" id="pay">Pay %s</button>
<p class="muted" id="st">UPI, cards and netbanking, secured by Razorpay.</p>
<script src="https://checkout.razorpay.com/v1/checkout.js"></script>
<script>
(function(){
  var o = %s, st = document.getElementById("st"), btn = document.getElementById("pay");
  function done(t, ok){ st.innerHTML = t; btn.hidden = ok; if (ok) { var a = document.createElement("a"); a.className = "btn"; a.href = "/"; a.textContent = "Back to NeighborDoor"; st.after(a); } }
  o.handler = function(r){
    st.textContent = "Confirming your payment…";
    fetch("/v1/rzp/verify", {method: "POST", headers: {"Content-Type": "application/json", "X-Requested-With": "neighbor"},
      body: JSON.stringify({orderId: r.razorpay_order_id, paymentId: r.razorpay_payment_id, signature: r.razorpay_signature, k: %q})})
      .then(function(x){ return x.json().then(function(j){ return {ok: x.ok, j: j}; }); })
      .then(function(x){ x.ok ? done("✅ <b>Payment done.</b> You can go back to the NeighborDoor app now.", true) : done((x.j.error && x.j.error.message) || "We couldn't confirm the payment. If money was taken, it will show in the app in a few minutes.", false); })
      .catch(function(){ done("We couldn't confirm the payment right now. If money was taken, it will show in the app in a few minutes.", false); });
  };
  o.modal = { ondismiss: function(){ st.textContent = "Payment not finished. Tap the button to try again."; } };
  var rzp = new Razorpay(o);
  rzp.on("payment.failed", function(r){ st.textContent = "Payment failed: " + ((r.error && r.error.description) || "try another method") + ". Nothing was charged."; });
  btn.onclick = function(){ rzp.open(); };
  rzp.open();
})();
</script>`, rupees(int(amount)), html.EscapeString(title), html.EscapeString(payeeName), rupees(int(amount)), opts, k)
	page("Pay "+rupees(int(amount)), body, http.StatusOK)
}

const payHTML = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s · NeighborDoor</title><style>
:root{--bg:#f1f5f2;--ink:#13211b;--muted:#5a6a61;--accent:#1d7a4b}
@media (prefers-color-scheme:dark){:root{--bg:#0e1613;--ink:#e5eee9;--muted:#97a69e;--accent:#4dba84}}
body{margin:0;background:var(--bg);color:var(--ink);font:17px/1.5 system-ui,sans-serif;display:grid;place-items:center;min-height:100vh}
main{max-width:420px;padding:32px 20px;text-align:center}h1{font-size:1.6rem;margin:0 0 8px}.muted{color:var(--muted);font-size:.9rem}
.btn{display:inline-block;margin-top:18px;padding:14px 28px;border:0;border-radius:14px;background:var(--accent);color:#fff;font-weight:700;font-size:1.05rem;text-decoration:none;cursor:pointer}
</style></head><body><main>%s</main></body></html>`

// POST /v1/rzp/verify {orderId, paymentId, signature, k}: the checkout's signed answer.
func (a *App) verifyOnline(w http.ResponseWriter, r *http.Request) error {
	if !a.rzpOn() {
		return errRzpOff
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
	if !rzpID.MatchString(in.OrderID) || !rzpID.MatchString(in.PaymentID) {
		return badRequest("That payment doesn't look right.")
	}
	m := hmac.New(sha256.New, []byte(a.cfg.RazorpayKeySecret))
	m.Write([]byte(in.OrderID + "|" + in.PaymentID))
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(m.Sum(nil))), []byte(strings.ToLower(in.Signature))) != 1 {
		return badRequest("We couldn't confirm this payment. If money was taken, it will show in the app in a few minutes.")
	}
	// Once a signed callback reaches us, finish recording any capture even if the browser closes.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel()
	// double-check with Razorpay, and capture if it was only authorized
	pay, err := a.rzp(ctx, http.MethodGet, "/v1/payments/"+url.PathEscape(in.PaymentID), nil, "")
	if err != nil {
		return err
	}
	if jstr(pay, "order_id") != in.OrderID {
		return badRequest("That payment belongs to another order.")
	}
	tx, p, order, err := a.lockOnlineOrder(ctx, in.OrderID)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if jnum(pay, "amount") != int64(order.Amount)*100 {
		return badRequest("The amount paid doesn't match the order.")
	}
	switch jstr(pay, "status") {
	case "captured":
	case "authorized":
		// Keep the post locked through capture, so reopen, helper changes and cash confirmation
		// cannot race between the validity check and committing this payment.
		reason, err := onlineOrderReason(ctx, tx, p, order)
		if err != nil {
			return err
		}
		if reason != "" {
			return errCheckoutChanged
		}
		captured, err := a.rzp(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(in.PaymentID)+"/capture", map[string]any{"amount": order.Amount * 100, "currency": "INR"}, "")
		if err != nil {
			return err
		}
		if jstr(captured, "status") != "captured" || jstr(captured, "order_id") != in.OrderID || jnum(captured, "amount") != int64(order.Amount)*100 {
			return errf(http.StatusBadGateway, "capture_pending", "We couldn't confirm the capture yet. Please check the payment status before paying again.")
		}
	default:
		return badRequest("The payment didn't go through. Nothing was charged.")
	}
	review, err := recordOnlinePayment(ctx, tx, p, order, in.PaymentID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if review {
		return errPaymentReview
	}
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, false)
	return ok(w, map[string]any{"ok": true})
}

// POST /v1/rzp/webhook: Razorpay tells us a payment was captured (backup for when the page closed).
func (a *App) rzpWebhook(w http.ResponseWriter, r *http.Request) error {
	if !a.rzpOn() || a.cfg.RazorpayWebhookSecret == "" {
		return errNotFound
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return badRequest("bad body")
	}
	m := hmac.New(sha256.New, []byte(a.cfg.RazorpayWebhookSecret))
	m.Write(raw)
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(m.Sum(nil))), []byte(r.Header.Get("X-Razorpay-Signature"))) != 1 {
		return errf(http.StatusUnauthorized, "bad_signature", "bad signature")
	}
	var ev struct {
		Event   string `json:"event"`
		Payload struct {
			Payment struct {
				Entity struct {
					ID      string `json:"id"`
					OrderID string `json:"order_id"`
					Status  string `json:"status"`
					Amount  int64  `json:"amount"`
				} `json:"entity"`
			} `json:"payment"`
		} `json:"payload"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return badRequest("bad json")
	}
	p := ev.Payload.Payment.Entity
	if (ev.Event == "payment.captured" || ev.Event == "order.paid") && p.Status == "captured" && rzpID.MatchString(p.OrderID) && rzpID.MatchString(p.ID) {
		var amount int64
		err := a.db.QueryRowContext(r.Context(), `SELECT amount FROM rzp_orders WHERE order_id = $1`, p.OrderID).Scan(&amount)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err // ask Razorpay to retry database failures
		}
		if errors.Is(err, sql.ErrNoRows) {
			// Not a deal payment: it may belong to a food order (food_order_money.go re-fetches and checks it).
			if _, ferr := a.foodWebhookPayment(r.Context(), p.OrderID, p.ID); ferr != nil {
				var ae *apiError
				if !errors.As(ferr, &ae) || ae.Status >= 500 {
					return ferr // ask Razorpay to retry
				}
			}
		}
		if err == nil && p.Amount == amount*100 {
			pay, err := a.rzp(r.Context(), http.MethodGet, "/v1/payments/"+url.PathEscape(p.ID), nil, "")
			if err != nil {
				return err
			}
			if jstr(pay, "status") != "captured" || jstr(pay, "order_id") != p.OrderID || jnum(pay, "amount") != p.Amount {
				return badRequest("The payment details could not be confirmed.")
			}
			if err := a.finishOnline(context.WithoutCancel(r.Context()), p.OrderID, p.ID); err != nil && !errors.Is(err, errPaymentReview) {
				return err
			}
		}
	}
	return ok(w, map[string]any{"ok": true})
}

var (
	errCheckoutChanged = conflict("checkout_changed", "This checkout is no longer available because the deal or payment changed. Go back to NeighborDoor and check the payment status.")
	errPaymentReview   = conflict("payment_review", "Money was captured for an earlier or already-paid deal. Contact NeighborDoor support with your payment ID. Do not pay again until this is resolved.")
)

type onlineOrder struct {
	ID, Status, PaymentID string
	PostID, Payer, Payee  int64
	Amount                int
	DealAt                sql.NullTime
}

func hasOnlinePaymentReview(ctx context.Context, tx *sql.Tx, postID int64) (bool, error) {
	var pending bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM rzp_payment_reviews WHERE post_id = $1 AND resolved_at IS NULL)`, postID).Scan(&pending)
	return pending, err
}

// All deal mutations lock posts first. Never lock an rzp_orders row before its post.
func (a *App) lockOnlineOrder(ctx context.Context, orderID string) (*sql.Tx, *postRow, *onlineOrder, error) {
	tx, err := a.begin(ctx, "razorpay")
	if err != nil {
		return nil, nil, nil, err
	}
	fail := func(err error) (*sql.Tx, *postRow, *onlineOrder, error) {
		_ = tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			err = errNotFound
		}
		return nil, nil, nil, err
	}
	o := &onlineOrder{ID: orderID}
	if err := tx.QueryRowContext(ctx, `SELECT post_id FROM rzp_orders WHERE order_id = $1`, orderID).Scan(&o.PostID); err != nil {
		return fail(err)
	}
	p, err := loadPostByID(ctx, tx, o.PostID)
	if err != nil {
		return fail(err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT payer_id, payee_id, amount, status, payment_id, deal_at FROM rzp_orders WHERE order_id = $1 FOR UPDATE`, orderID).
		Scan(&o.Payer, &o.Payee, &o.Amount, &o.Status, &o.PaymentID, &o.DealAt); err != nil {
		return fail(err)
	}
	return tx, p, o, nil
}

// Empty means this exact checkout can still settle the current deal. The caller holds its post lock.
func onlineOrderReason(ctx context.Context, tx *sql.Tx, p *postRow, o *onlineOrder) (string, error) {
	if o.Status != "created" {
		return "checkout_" + o.Status, nil
	}
	if !o.DealAt.Valid {
		return "legacy_checkout", nil
	}
	if !p.inDeal() || !p.DealAt.Valid || !p.DealAt.Time.Equal(o.DealAt.Time) || p.payerID() != o.Payer || p.payeeID() != o.Payee || p.Price != o.Amount {
		return "deal_changed", nil
	}
	var state string
	err := tx.QueryRowContext(ctx, `SELECT state FROM payments WHERE post_id = $1`, p.ID).Scan(&state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if state == "confirmed" || state == "paid" {
		return "payment_" + state, nil
	}
	if review, err := hasOnlinePaymentReview(ctx, tx, p.ID); err != nil {
		return "", err
	} else if review {
		return "pending_review", nil
	}
	return "", nil
}

// The caller must commit even when review=true: captured funds must never disappear on rollback.
func recordOnlinePayment(ctx context.Context, tx *sql.Tx, p *postRow, o *onlineOrder, paymentID string) (bool, error) {
	if o.Status == "paid" && o.PaymentID == paymentID {
		return false, nil // verify/webhook replay
	}
	reason, err := onlineOrderReason(ctx, tx, p, o)
	if err != nil {
		return false, err
	}
	if reason != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO rzp_payment_reviews (payment_id, order_id, post_id, post_public_id, payer_id, payee_id, amount, reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (payment_id) DO NOTHING`, paymentID, o.ID, p.ID, p.PublicID, o.Payer, o.Payee, o.Amount, reason); err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE rzp_orders SET status = 'review', payment_id = $2, paid_at = COALESCE(paid_at, now()) WHERE order_id = $1 AND status = 'created'`, o.ID, paymentID); err != nil {
			return false, err
		}
		slog.Warn("online payment needs reconciliation", "order", o.ID, "payment", paymentID, "reason", reason)
		return true, nil
	}
	ref := strings.TrimPrefix(paymentID, "pay_")
	if len(ref) > 30 {
		ref = ref[:30]
	}
	// the commission was kept by Razorpay Route, so there is no app fee left to pay (fee 0, fee paid)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO payments (post_id, payer_id, payee_id, method, state, amount, ref, fee, paid_at, confirmed_at, fee_paid_at, fee_ref)
		VALUES ($1, $2, $3, 'razorpay', 'confirmed', $4, $5, 0, now(), now(), now(), 'route')
		ON CONFLICT (post_id) DO UPDATE SET payer_id = $2, payee_id = $3, method = 'razorpay', state = 'confirmed', amount = $4, ref = $5, fee = 0,
		  paid_at = now(), confirmed_at = now(), fee_paid_at = now(), fee_ref = 'route', updated_at = now()`,
		p.ID, o.Payer, o.Payee, o.Amount, ref); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE rzp_orders SET status = 'paid', payment_id = $2, paid_at = now() WHERE order_id = $1`, o.ID, paymentID); err != nil {
		return false, err
	}
	if p.Status == "accepted" && p.Kind != "bike" {
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'done', done_at = now(), updated_at = now() WHERE id = $1`, p.ID); err != nil {
			return false, err
		}
	}
	if p.HelperID.Valid {
		message := fmt.Sprintf("✅ Paid %s online with Razorpay. Order completed. Thank you!", rupees(o.Amount))
		if p.Kind == "bike" {
			message = fmt.Sprintf("✅ Paid %s online with Razorpay. Payment recorded. Mark the ride done after reaching the destination.", rupees(o.Amount))
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4)`,
			p.ID, p.HelperID.Int64, o.Payer, message); err != nil {
			return false, err
		}
	}
	return false, nil
}

// finishOnline records a captured payment once, preserving obsolete/duplicate captures for support.
func (a *App) finishOnline(ctx context.Context, orderID, paymentID string) error {
	tx, p, order, err := a.lockOnlineOrder(ctx, orderID)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	review, err := recordOnlinePayment(ctx, tx, p, order, paymentID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if review {
		return errPaymentReview
	}
	a.changed(ctx, p.ID, p.PublicID, false)
	return nil
}
