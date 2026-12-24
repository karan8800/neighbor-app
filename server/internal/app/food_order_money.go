package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/neighbor-app/server/internal/food/pricing"
)

// Money for food orders (docs/designs/food-delivery-v1.md §7).
//
//   - The amount is always the server's: the Razorpay order is created for the order's own to_pay_paise.
//   - A payment counts only after the signature check and a re-fetch from Razorpay (rule 10), and finishing
//     it is idempotent: the app's callback and the webhook may both arrive, in any order, any number of times.
//   - A refund is decided inside the order's transaction as a `pending` row and sent to Razorpay afterwards,
//     with the row's id as the idempotency key. A crash between the two cannot lose or repeat a refund.
//   - Every paid order ends with ledger rows that sum to zero (settleFoodOrderTx checks it before commit).

// ---------- checkout ----------

// foodPayOn: food orders need the Razorpay keys and the webhook secret. Without the webhook a payment whose
// answer never reaches the app would be found only by the sweep.
func (a *App) foodPayOn() bool { return a.rzpOn() && a.cfg.RazorpayWebhookSecret != "" }

// foodTestPayOn reports whether the server-only test payment simulator is enabled (never alongside Razorpay).
func (a *App) foodTestPayOn() bool { return a.cfg.FoodTestPay && !a.rzpOn() }

// foodTestPayAllowed reports whether userID is explicitly allowlisted for FOOD_TEST_PAY.
func (a *App) foodTestPayAllowed(ctx context.Context, userID int64) (bool, error) {
	if !a.foodTestPayOn() {
		return false, nil
	}
	var phone, email string
	if err := a.db.QueryRowContext(ctx, `SELECT COALESCE(phone, ''), COALESCE(email, '') FROM users WHERE id = $1`, userID).Scan(&phone, &email); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if phone != "" && slices.Contains(a.cfg.FoodTestPayPhones, phone) {
		return true, nil
	}
	if email != "" && slices.Contains(a.cfg.FoodTestPayEmails, strings.ToLower(email)) {
		return true, nil
	}
	return false, nil
}

type foodPayment struct {
	ID           int64
	RzpOrderID   string
	RzpPaymentID sql.NullString
	AmountPaise  int64
	GatewayPaise int64
	Method       string
	Status       string
}

func loadFoodPayment(ctx context.Context, q rowQueryer, orderID int64) (*foodPayment, error) {
	var p foodPayment
	err := q.QueryRowContext(ctx, `SELECT id, rzp_order_id, rzp_payment_id, amount_paise, gateway_paise, method, status FROM food_payments WHERE order_id = $1`,
		orderID).Scan(&p.ID, &p.RzpOrderID, &p.RzpPaymentID, &p.AmountPaise, &p.GatewayPaise, &p.Method, &p.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

// foodOrderWithCheckout returns the order with what the app's Razorpay checkout needs. The Razorpay order is
// created outside any database transaction (it is a slow outside call) and stored once: the order's id is the
// idempotency key, and food_payments allows one row per order.
func (a *App) foodOrderWithCheckout(ctx context.Context, o *foodOrderRow) (map[string]any, error) {
	items, err := loadFoodOrderItems(ctx, a.db, o.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"order": o.customerJSON(items)}
	if o.Status != "pending_payment" || !a.serviceOn(ctx, "food") {
		return out, nil // nothing to pay, or food is switched off: a payment now would only be refunded
	}
	useTestPay := !a.foodPayOn()
	if useTestPay {
		allowed, err := a.foodTestPayAllowed(ctx, o.CustomerID)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, errPayOff
		}
	}
	p, err := loadFoodPayment(ctx, a.db, o.ID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		if useTestPay {
			id := "test_order_" + o.PublicID
			if _, err := a.db.ExecContext(ctx, `INSERT INTO food_payments (order_id, rzp_order_id, amount_paise, method) VALUES ($1, $2, $3, 'test')
				ON CONFLICT (order_id) DO NOTHING`, o.ID, id, o.Bill.ToPay); err != nil {
				return nil, err
			}
		} else {
			created, err := a.rzp(ctx, http.MethodPost, "/v1/orders", map[string]any{"amount": o.Bill.ToPay, "currency": "INR",
				"receipt": o.PublicID, "notes": map[string]string{"kind": "food", "ref": o.ref()}}, "food-"+o.PublicID)
			if err != nil {
				return nil, err
			}
			id := jstr(created, "id")
			if !rzpID.MatchString(id) || jnum(created, "amount") != o.Bill.ToPay {
				return nil, errf(http.StatusBadGateway, "rzp_failed", "Razorpay had a problem. Try again in a moment.")
			}
			if _, err := a.db.ExecContext(ctx, `INSERT INTO food_payments (order_id, rzp_order_id, amount_paise) VALUES ($1, $2, $3)
				ON CONFLICT (order_id) DO NOTHING`, o.ID, id, o.Bill.ToPay); err != nil {
				return nil, err
			}
		}
		if p, err = loadFoodPayment(ctx, a.db, o.ID); err != nil || p == nil {
			return nil, errors.Join(err, errors.New("food payment row missing after insert"))
		}
	}
	keyID := a.cfg.RazorpayKeyID
	if p.Method == "test" {
		keyID = "test"
	}
	out["checkout"] = map[string]any{"keyId": keyID, "rzpOrderId": p.RzpOrderID, "amountPaise": p.AmountPaise, "currency": "INR",
		"payUrl": a.foodPayURL(o)}
	return out, nil
}

// POST /v1/food/orders/{id}/pay {paymentId, signature}: the checkout's signed answer.
func (a *App) foodVerifyPayment(w http.ResponseWriter, r *http.Request) error {
	if !a.rzpOn() {
		return errPayOff
	}
	me := currentUser(r)
	if !a.rl.allow("fpay:"+me.PublicID, 20, 10) {
		return errRate
	}
	var in struct {
		PaymentID string `json:"paymentId"`
		Signature string `json:"signature"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	o, err := loadFoodOrder(r.Context(), a.db, false, `o.public_id = $1 AND o.customer_id = $2`, chi.URLParam(r, "id"), me.ID)
	if err != nil {
		return err
	}
	if o, err = a.confirmFoodPayment(r.Context(), o, in.PaymentID, in.Signature); err != nil {
		return err
	}
	items, err := loadFoodOrderItems(r.Context(), a.db, o.ID)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"order": o.customerJSON(items)})
}

// foodWebhookPayment is the webhook's path for a captured payment that belongs to a food order. It reports
// whether the Razorpay order was a food order at all.
func (a *App) foodWebhookPayment(ctx context.Context, rzpOrderID, paymentID string) (bool, error) {
	var known bool
	if err := a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM food_payments WHERE rzp_order_id = $1)`, rzpOrderID).Scan(&known); err != nil || !known {
		return false, err
	}
	err := a.finishFoodPayment(context.WithoutCancel(ctx), rzpOrderID, paymentID)
	a.kickFoodRefunds()
	return true, err
}

var errFoodCheckoutGone = conflict("checkout_gone", "This order can no longer be paid for. Nothing was charged. Please order again.")

// finishFoodPayment records a payment for a food order after asking Razorpay itself what happened. It is safe
// to call any number of times for the same payment.
//
//   - Order still waiting and still makeable → the payment is captured and the order becomes `placed`.
//   - Order expired, cancelled, or the restaurant can no longer make it → an authorized payment is left alone
//     (Razorpay releases it); a captured one is recorded and refunded in full.
func (a *App) finishFoodPayment(ctx context.Context, rzpOrderID, paymentID string) error {
	pay, err := a.rzp(ctx, http.MethodGet, "/v1/payments/"+url.PathEscape(paymentID), nil, "")
	if err != nil {
		return err
	}
	if jstr(pay, "order_id") != rzpOrderID {
		return badRequest("That payment belongs to another order.")
	}
	status := jstr(pay, "status")
	if status != "captured" && status != "authorized" {
		return badRequest("The payment didn't go through. Nothing was charged.")
	}
	tx, err := a.begin(ctx, "razorpay")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := loadFoodOrder(ctx, tx, true, `o.id = (SELECT order_id FROM food_payments WHERE rzp_order_id = $1)`, rzpOrderID)
	if err != nil {
		return err
	}
	p, err := loadFoodPayment(ctx, tx, o.ID)
	if err != nil || p == nil {
		return errors.Join(err, errNotFound)
	}
	if p.Method == "test" {
		return badRequest("That payment belongs to another order.")
	}
	if p.Status == "captured" {
		if p.RzpPaymentID.String != paymentID {
			// Razorpay allows one successful payment per order, so this should not happen. Never guess with money.
			slog.Error("food order paid twice", "order", o.PublicID, "recorded", p.RzpPaymentID.String, "second", paymentID)
		}
		return nil // already recorded: the callback and the webhook both arrived
	}
	if jnum(pay, "amount") != p.AmountPaise || p.AmountPaise != o.Bill.ToPay {
		return badRequest("The amount paid doesn't match the order.")
	}
	makeable, err := foodOrderMakeable(ctx, tx, o)
	if err != nil {
		return err
	}
	if status == "authorized" {
		if !makeable {
			return errFoodCheckoutGone
		}
		// The order row stays locked through the capture, so a cancel or the expiry sweep cannot race it.
		captured, err := a.rzp(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(paymentID)+"/capture",
			map[string]any{"amount": p.AmountPaise, "currency": "INR"}, "")
		if err != nil {
			// The account may capture automatically, or an earlier capture call may have worked although its
			// answer was lost. Ask again before giving up: if the money is captured, the order must go on.
			again, ferr := a.rzp(ctx, http.MethodGet, "/v1/payments/"+url.PathEscape(paymentID), nil, "")
			if ferr != nil || jstr(again, "status") != "captured" {
				return errf(http.StatusBadGateway, "capture_pending", "We couldn't confirm the payment yet. If money was taken, your order will appear in a few minutes or the money comes back automatically.")
			}
			captured = again
		}
		if jstr(captured, "status") != "captured" || jstr(captured, "order_id") != rzpOrderID || jnum(captured, "amount") != p.AmountPaise {
			return errf(http.StatusBadGateway, "capture_pending", "We couldn't confirm the payment yet. Please check the order before paying again.")
		}
		pay = captured
	}
	gateway := jnum(pay, "fee") // Razorpay's fee including its GST, in paise
	if gateway < 0 || gateway > p.AmountPaise {
		gateway = 0
	}
	if err := a.recordCapturedFoodPaymentTx(ctx, tx, o, p, paymentID, gateway, clean(jstr(pay, "method"), 20), makeable); err != nil {
		return err
	}
	return tx.Commit()
}

// recordCapturedFoodPaymentTx writes the captured payment, ledger row, and order transition shared by
// real Razorpay captures and allowlisted FOOD_TEST_PAY simulations.
func (a *App) recordCapturedFoodPaymentTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, p *foodPayment, paymentID string, gateway int64, method string, makeable bool) error {
	if _, err := tx.ExecContext(ctx, `UPDATE food_payments SET status = 'captured', rzp_payment_id = $2, gateway_paise = $3, method = $4, captured_at = now()
		WHERE id = $1`, p.ID, paymentID, gateway, method); err != nil {
		return err
	}
	if err := ledgerTx(ctx, tx, o.ID, "customer", "payment", -p.AmountPaise, o.CustomerID, nil, paymentID); err != nil {
		return err
	}
	if makeable {
		settings, err := loadFoodSettings(ctx, tx, false)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET status = 'placed', placed_at = now(), accept_by = now() + make_interval(mins => $2), updated_at = now()
			WHERE id = $1`, o.ID, settings.AcceptMinutes); err != nil {
			return err
		}
		staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
		if err != nil {
			return err
		}
		body := "Open NeighborDoor to accept it."
		if _, bag, err := orderDeal(ctx, tx, o.ID); err != nil {
			return err
		} else if bag != "" {
			body = "It is the packed bag of " + bag + ". Open NeighborDoor to accept it."
		}
		return a.enqueuePushTx(ctx, tx, staff, foodNote(o, "New order "+o.ref(), body))
	}
	// Money arrived for an order that can no longer be made: give all of it back.
	if !foodOrderFinal[o.Status] {
		if err := a.closeFoodOrderTx(ctx, tx, o, "cancelled", "system", "The restaurant could not take this order.", settleRefundAll, nil); err != nil {
			return err
		}
	} else if err := a.settleFoodOrderTx(ctx, tx, o, settleRefundAll, nil); err != nil {
		return err
	}
	return a.enqueuePushTx(ctx, tx, []int64{o.CustomerID}, foodNote(o, "Order "+o.ref()+" not placed", "Your payment is being refunded in full."))
}

// foodOrderMakeable reports whether a still-unpaid order can go to the kitchen right now: the restaurant is
// live and open, every dish is still available, and food ordering is neither paused nor switched off.
func foodOrderMakeable(ctx context.Context, tx *sql.Tx, o *foodOrderRow) (bool, error) {
	if o.Status != "pending_payment" {
		return false, nil
	}
	var okNow bool
	err := tx.QueryRowContext(ctx, `SELECT r.status = 'live' AND r.is_open AND r.archived_at IS NULL
			AND NOT (SELECT orders_paused FROM food_settings WHERE id = 1)
			AND COALESCE((SELECT enabled FROM services WHERE key = 'food'), false)
			AND CASE WHEN o.deal_id IS NULL
				THEN NOT EXISTS (SELECT 1 FROM food_order_items x JOIN menu_items i ON i.id = x.item_id
					WHERE x.order_id = o.id AND (NOT i.available OR i.archived_at IS NOT NULL))
				-- a deal's food is already cooked: the menu does not matter, only that the deal still runs
				ELSE EXISTS (SELECT 1 FROM deals d WHERE d.id = o.deal_id AND d.ended_at IS NULL AND d.fresh_until > now()) END
		FROM restaurants r JOIN food_orders o ON o.restaurant_id = r.id WHERE r.id = $1 AND o.id = $2`, o.RestaurantID, o.ID).Scan(&okNow)
	return okNow, err
}

// ---------- ledger and settlement ----------

// ledgerTx posts one ledger row. The unique index makes each (order, party, kind, ref) post once, so a
// code path that runs twice cannot pay twice.
func ledgerTx(ctx context.Context, tx *sql.Tx, orderID int64, party, kind string, amount int64, partyRef any, actor *int64, ref string) error {
	if amount == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO food_ledger (order_id, party, kind, amount_paise, party_ref, actor_id, ref)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (order_id, party, kind, ref) DO NOTHING`, orderID, party, kind, amount, partyRef, actor, ref)
	return err
}

// The endings of an order, as the pricing package names them. The first two are the ones plan 2 knew.
const (
	settleRefundAll      = pricing.EndRefundAll
	settleCustomerCancel = pricing.EndCustomerCancel
)

// settleFoodOrderTx writes the final money rows of a closed order: who gets what, and what goes back to the
// customer. It runs once per order (settled_at) and does nothing for an order that was never paid. The split
// itself is pricing.Close; this function only turns it into ledger rows and a refund.
func (a *App) settleFoodOrderTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, ending pricing.Ending, actor *int64) error {
	if o.SettledAt.Valid {
		return nil
	}
	p, err := loadFoodPayment(ctx, tx, o.ID)
	if err != nil {
		return err
	}
	if p == nil || p.Status != "captured" {
		return nil // nothing was paid; if money arrives later, finishFoodPayment refunds it
	}
	settings, err := o.pricingSettings()
	if err != nil {
		return err
	}
	items, err := loadFoodOrderItems(ctx, tx, o.ID)
	if err != nil {
		return err
	}
	lines, _ := splitLines(items) // a dish taken off the bill was refunded then and is nobody's money now
	closing := pricing.Closing{Ending: ending, GatewayPaise: p.GatewayPaise}
	if kind, _, err := orderDeal(ctx, tx, o.ID); err != nil {
		return err
	} else if kind == "cancelled" {
		closing.Resale = true // the first order paid the restaurant for this food
	}
	var rider any
	t, err := loadDeliveryTask(ctx, tx, false, o.ID)
	if err != nil {
		return err
	}
	if t != nil && t.RiderID.Valid { // a rider holds the order as it ends
		closing.RiderAssigned, closing.WaitBonus, rider = true, t.WaitBonusPaise, t.RiderID.Int64
	}
	creatorID, creatorLedgerKind, creatorSource, creatorReelID, err := creatorForOrderTx(ctx, tx, o)
	if err != nil {
		return err
	}
	closing.FromReel = creatorID != nil
	sp := pricing.Close(o.Bill, lines, closing, settings)
	if sp.Rider != 0 && rider == nil {
		return fmt.Errorf("order %s: rider pay without a rider", o.PublicID)
	}
	var creatorRef any
	if creatorID != nil {
		creatorRef = *creatorID
	}
	if creatorLedgerKind == "" {
		creatorLedgerKind = "reel_share"
	}
	type row struct {
		party, kind string
		amount      int64
		ref         any
	}
	riderKind := "delivery_fee"
	rows := []row{
		{"restaurant", "food", sp.Restaurant, o.RestaurantID},
		{"rider", "tip", sp.RiderTip, rider},
		{"rider", "wait_bonus", sp.RiderBonus, rider},
		{"tax", "gst", sp.Tax, nil},
		{"creator", creatorLedgerKind, sp.Creator, creatorRef},
		{"gateway", "fee", sp.Gateway, nil},
	}
	reason := o.Status
	switch ending {
	case pricing.EndRefundAll, pricing.EndRestaurantCancel:
		// NeighborDoor earns nothing here: its rows are the costs it bears, each under its own name.
		riderKind = "cancel_pay"
		rows = append(rows, row{"platform", "gateway_cost", -sp.Gateway, nil}, row{"platform", "rider_cost", -sp.Rider, nil})
	case pricing.EndCustomerCancel:
		riderKind, reason = "cancel_pay", "customer_cancel"
		rows = append(rows, row{"platform", "earning", sp.Platform, nil})
	case pricing.EndRefused:
		rows = append(rows, row{"platform", "refused_cost", sp.Platform, nil})
	case pricing.EndNoRider:
		reason = "no_rider"
		rows = append(rows, row{"platform", "no_rider_cost", sp.Platform, nil})
	case pricing.EndPlatformCancel:
		riderKind, reason = "cancel_pay", "staff_cancel"
		rows = append(rows, row{"platform", "staff_cancel_cost", sp.Platform, nil})
	case pricing.EndFailed, pricing.EndFailedRider:
		rows = append(rows, row{"platform", "failed_cost", sp.Platform, nil})
	default:
		rows = append(rows, row{"platform", "earning", sp.Platform, nil})
	}
	rows = append(rows, row{"rider", riderKind, sp.Rider - sp.RiderTip - sp.RiderBonus, rider})
	for _, x := range rows {
		if err := ledgerTx(ctx, tx, o.ID, x.party, x.kind, x.amount, x.ref, actor, ""); err != nil {
			return err
		}
	}
	if creatorID != nil && sp.Creator > 0 && creatorSource != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO creator_commissions (order_id, creator_id, restaurant_id, reel_id, source, amount_paise, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'pending_restaurant_payout') ON CONFLICT (order_id) DO NOTHING`,
			o.ID, *creatorID, o.RestaurantID, creatorReelID, creatorSource, sp.Creator); err != nil {
			return err
		}
	}
	if sp.Refund > 0 {
		refundID := newPublicID('f')
		if _, err := tx.ExecContext(ctx, `INSERT INTO food_refunds (public_id, order_id, payment_id, amount_paise, reason, decided_by)
			VALUES ($1, $2, $3, $4, $5, $6)`, refundID, o.ID, p.ID, sp.Refund, reason, actor); err != nil {
			return err
		}
		if err := ledgerTx(ctx, tx, o.ID, "customer", "refund", sp.Refund, o.CustomerID, actor, refundID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET refunded_paise = refunded_paise + $2, settled_at = now(), updated_at = now() WHERE id = $1`,
		o.ID, sp.Refund); err != nil {
		return err
	}
	o.RefundedPaise += sp.Refund
	o.SettledAt = sql.NullTime{Time: time.Now(), Valid: true}
	// The books must balance before this transaction may commit.
	var sum int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount_paise), 0) FROM food_ledger WHERE order_id = $1`, o.ID).Scan(&sum); err != nil {
		return err
	}
	if sum != 0 {
		return fmt.Errorf("order %s: ledger is off by %d paise", o.PublicID, sum)
	}
	return nil
}

// ---------- sending refunds ----------

const (
	foodRefundMaxTries = 12
	foodRefundBatch    = 20
)

// kickFoodRefunds sends pending refunds now instead of waiting for the next sweep. Best effort.
func (a *App) kickFoodRefunds() {
	a.refundWG.Add(1)
	go func() {
		defer a.refundWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if _, err := a.sendFoodRefunds(ctx); err != nil {
			slog.Warn("food refunds", "err", err)
		}
	}()
}

// processTestFoodRefunds closes pending refunds for FOOD_TEST_PAY orders without calling Razorpay.
func (a *App) processTestFoodRefunds(ctx context.Context) (int, error) {
	res, err := a.db.ExecContext(ctx, `UPDATE food_refunds f
		SET status = 'processed', last_error = 'Test payment refund (no real money).', updated_at = now()
		FROM food_payments p
		WHERE f.payment_id = p.id AND f.status = 'pending' AND f.next_try_at <= now() AND p.method = 'test'`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// sendFoodRefunds sends every due pending refund to Razorpay. Each refund is first claimed in its own short
// transaction (which also schedules the retry), so two servers never send the same row at the same moment,
// and the row's public id is the idempotency key in case one answer is lost.
func (a *App) sendFoodRefunds(ctx context.Context) (int, error) {
	sent, err := a.processTestFoodRefunds(ctx)
	if err != nil {
		return 0, err
	}
	if !a.rzpOn() {
		return sent, nil
	}
	for i := 0; i < foodRefundBatch; i++ {
		var id, amount int64
		var publicID, paymentID, orderRef string
		var tries int
		err := a.db.QueryRowContext(ctx, `UPDATE food_refunds f SET tries = tries + 1, updated_at = now(),
				next_try_at = now() + make_interval(secs => LEAST(3600, 30 * power(2, tries)))
			FROM food_payments p, food_orders o
			WHERE f.id = (SELECT fr.id FROM food_refunds fr JOIN food_payments fp ON fp.id = fr.payment_id
				WHERE fr.status = 'pending' AND fr.next_try_at <= now() AND fp.method <> 'test'
				ORDER BY fr.next_try_at LIMIT 1 FOR UPDATE OF fr SKIP LOCKED)
			  AND p.id = f.payment_id AND o.id = f.order_id
			RETURNING f.id, f.public_id, f.amount_paise, f.tries, p.rzp_payment_id, 'ND-' || o.number`).
			Scan(&id, &publicID, &amount, &tries, &paymentID, &orderRef)
		if errors.Is(err, sql.ErrNoRows) {
			return sent, nil
		}
		if err != nil {
			return sent, err
		}
		// From the second try on, an earlier request may have reached Razorpay although we never saw its answer
		// (a timeout, or our own update failing). We do not rely on Razorpay de-duplicating by header: look for a
		// refund carrying this row's id as its receipt and adopt it, so the same refund is never paid twice.
		var res map[string]any
		if tries > 1 {
			res, err = a.findFoodRefund(ctx, paymentID, publicID)
		}
		if err == nil && res == nil {
			res, err = a.rzp(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(paymentID)+"/refund",
				map[string]any{"amount": amount, "speed": "normal", "receipt": publicID, "notes": map[string]string{"order": orderRef}}, publicID)
		}
		if err != nil {
			next := "pending"
			if tries >= foodRefundMaxTries {
				next = "failed" // staff see it in the refunds queue (admin panel, plan 4)
				slog.Error("food refund gave up", "refund", publicID, "order", orderRef, "err", err)
			}
			if _, uerr := a.db.ExecContext(ctx, `UPDATE food_refunds SET status = $2, last_error = $3, updated_at = now() WHERE id = $1 AND status = 'pending'`,
				id, next, clean(err.Error(), 300)); uerr != nil {
				return sent, uerr
			}
			continue
		}
		status := "started"
		if jstr(res, "status") == "processed" {
			status = "processed"
		}
		if _, err := a.db.ExecContext(ctx, `UPDATE food_refunds SET status = $2, rzp_refund_id = NULLIF($3, ''), last_error = '', updated_at = now() WHERE id = $1`,
			id, status, jstr(res, "id")); err != nil {
			return sent, err
		}
		sent++
	}
	return sent, nil
}

// findFoodRefund returns the refund Razorpay already holds for this refund row (matched by receipt), or nil.
func (a *App) findFoodRefund(ctx context.Context, paymentID, receipt string) (map[string]any, error) {
	list, err := a.rzp(ctx, http.MethodGet, "/v1/payments/"+url.PathEscape(paymentID)+"/refunds?count=100", nil, "")
	if err != nil {
		return nil, err
	}
	items, _ := list["items"].([]any)
	for _, it := range items {
		if r, _ := it.(map[string]any); jstr(r, "receipt") == receipt {
			return r, nil
		}
	}
	return nil, nil
}
