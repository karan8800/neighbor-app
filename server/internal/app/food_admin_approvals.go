package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// Two-person approval and contact reveal for food orders (docs/designs/food-delivery-v1.md §9.5).
//
//   - A refund above a staff member's own limit is asked for, not done: the request waits for a second person
//     with `approve_refunds` whose own limit covers it (anything above ₹1,000 on an order therefore reaches the
//     Owner). The approver's checks are the ordinary refund checks, run again at approval time, so a request can
//     never do more than the approver could do alone. Nobody approves their own request or an order they are in.
//   - Phone numbers stay masked on screens. Staff with `reveal_contacts` can ask for one number, with a reason;
//     each reveal is audited and rate-limited.

const approvalFor = 24 * time.Hour

// foodOrderOwnTx reports whether this staff member is part of the order (customer, restaurant team or rider).
func foodOrderOwnTx(ctx context.Context, q rowQueryer, o *foodOrderRow, t *deliveryTask, userID int64) (bool, error) {
	var own bool
	if err := q.QueryRowContext(ctx, `SELECT $2::bigint = $3::bigint OR EXISTS (SELECT 1 FROM restaurant_staff s WHERE s.restaurant_id = $1 AND s.user_id = $2::bigint)`,
		o.RestaurantID, userID, o.CustomerID).Scan(&own); err != nil {
		return false, err
	}
	return own || (t != nil && t.RiderID.Valid && t.RiderID.Int64 == userID), nil
}

// refundApproverIDs are the staff who can decide a refund request, without the person asking.
func refundApproverIDs(ctx context.Context, q queryer, except int64) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM users WHERE role = 'admin' AND admin_scope IN ('operations', 'support_lead')
		AND NOT paused AND id <> $1 ORDER BY id LIMIT 50`, except)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// refundRequestTx records a refund that is above the asking staff member's own limit. The order row is locked.
func (a *App) refundRequestTx(r *http.Request, tx *sql.Tx, o *foodOrderRow, amount int64, bearer, reason string, detail map[string]any,
	push func([]int64, pushNote)) error {
	ctx, me := r.Context(), currentUser(r)
	if bearer != "platform" && bearer != "restaurant" {
		return badRequest("Choose who bears this refund: NeighborDoor or the restaurant.")
	}
	if amount <= 0 {
		return badRequest("Enter the amount to refund.")
	}
	if !foodOrderFinal[o.Status] {
		return conflict("wrong_step", "This order is still going. Cancel it instead.")
	}
	p, err := loadFoodPayment(ctx, tx, o.ID)
	if err != nil {
		return err
	}
	if left := foodRefundable(o, p != nil && p.Status == "captured"); amount > left {
		return conflict("over_paid", "Only "+paiseText(left)+" of this order is left to refund.")
	}
	var staffSoFar int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount_paise), 0) FROM food_refunds WHERE order_id = $1 AND reason LIKE 'staff\_%'`, o.ID).Scan(&staffSoFar); err != nil {
		return err
	}
	if staffSoFar+amount <= a.staffRefundLimit(me) && (bearer == "platform" || a.hasAdminPermission(me, "manage_orders")) {
		return conflict("no_approval_needed", "You can do this refund yourself.")
	}
	// a request nobody decided in time is closed, so it no longer blocks a new one
	if _, err := tx.ExecContext(ctx, `UPDATE approval_requests SET status = 'expired', decided_at = now() WHERE order_id = $1 AND status = 'pending' AND expires_at <= now()`, o.ID); err != nil {
		return err
	}
	id := newPublicID('q')
	if _, err := tx.ExecContext(ctx, `INSERT INTO approval_requests (public_id, kind, order_id, amount_paise, bearer, reason, requested_by, expires_at)
		VALUES ($1, 'food_refund', $2, $3, $4, $5, $6, $7)`, id, o.ID, amount, bearer, reason, me.ID, time.Now().Add(approvalFor)); err != nil {
		var pe *pq.Error
		if errors.As(err, &pe) && pe.Code == "23505" {
			return conflict("approval_waiting", "A refund request is already waiting for this order.")
		}
		return err
	}
	detail["approval"], detail["amountPaise"], detail["bearer"] = id, amount, bearer
	approvers, err := refundApproverIDs(ctx, tx, me.ID)
	if err != nil {
		return err
	}
	push(approvers, pushNote{Kind: "deal", Title: "Refund needs approval", Body: paiseText(amount) + " on order " + o.ref() + ".",
		Tag: "approval-" + id, Data: map[string]string{"approval": id}})
	return nil
}

// GET /v1/admin/approvals?status=pending|done: approvers see every request, other staff their own.
func (a *App) adminApprovals(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "refund_orders"); err != nil {
		return err
	}
	me := currentUser(r)
	approver := a.hasAdminPermission(me, "approve_refunds")
	where := `q.status = 'pending' AND q.expires_at > now()`
	if r.URL.Query().Get("status") == "done" {
		where = `NOT (q.status = 'pending' AND q.expires_at > now())`
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT q.public_id, q.kind, o.public_id, o.number, q.amount_paise, q.bearer, q.reason,
			CASE WHEN q.status = 'pending' AND q.expires_at <= now() THEN 'expired' ELSE q.status END,
			req.id, req.public_id, req.name, COALESCE(dcd.name, ''), q.decision_note, q.created_at, q.expires_at, q.decided_at
		FROM approval_requests q JOIN food_orders o ON o.id = q.order_id JOIN users req ON req.id = q.requested_by
		LEFT JOIN users dcd ON dcd.id = q.decided_by
		WHERE `+where+` AND ($1 OR q.requested_by = $2) ORDER BY q.id DESC LIMIT 100`, approver, me.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, kind, orderID, bearer, reason, status, reqPID, reqName, decName, note string
		var number, amount, reqID int64
		var created, expires time.Time
		var decided sql.NullTime
		if err := rows.Scan(&id, &kind, &orderID, &number, &amount, &bearer, &reason, &status, &reqID, &reqPID, &reqName, &decName, &note,
			&created, &expires, &decided); err != nil {
			return err
		}
		items = append(items, map[string]any{"id": id, "kind": kind, "order": map[string]any{"id": orderID, "ref": fmt.Sprintf("ND-%d", number)},
			"amountPaise": amount, "bearer": bearer, "reason": reason, "status": status,
			"requestedBy": map[string]any{"id": reqPID, "name": reqName}, "decidedBy": decName, "decisionNote": note,
			"createdAt": created.UTC().Format(time.RFC3339), "expiresAt": expires.UTC().Format(time.RFC3339), "decidedAt": nullTime(decided),
			"mine": reqID == me.ID, "canDecide": status == "pending" && approver && reqID != me.ID})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

// POST /v1/admin/approvals/{id} {action: approve | reject | cancel, reason}
func (a *App) adminApprovalAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	permission := "approve_refunds"
	switch in.Action {
	case "approve", "reject":
	case "cancel":
		permission = "refund_orders"
	default:
		return badRequest("Unknown action.")
	}
	note, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow("adminfood:"+me.PublicID, 30, 30) {
		return errRate
	}
	tx, err := a.adminFoodTx(r, permission)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// lock order: staff row (above) → order → delivery task → request
	var orderID int64
	if err := tx.QueryRowContext(ctx, `SELECT order_id FROM approval_requests WHERE public_id = $1`, chi.URLParam(r, "id")).Scan(&orderID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	o, err := loadFoodOrder(ctx, tx, true, `o.id = $1`, orderID)
	if err != nil {
		return err
	}
	t, err := loadDeliveryTask(ctx, tx, true, o.ID)
	if err != nil {
		return err
	}
	var reqID, requestedBy, amount int64
	var reqPID, bearer, reason, status, requesterPID string
	var expires time.Time
	if err := tx.QueryRowContext(ctx, `SELECT q.id, q.public_id, q.requested_by, u.public_id, q.amount_paise, q.bearer, q.reason, q.status, q.expires_at
		FROM approval_requests q JOIN users u ON u.id = q.requested_by WHERE q.public_id = $1 FOR UPDATE OF q`, chi.URLParam(r, "id")).
		Scan(&reqID, &reqPID, &requestedBy, &requesterPID, &amount, &bearer, &reason, &status, &expires); err != nil {
		return err
	}
	if status != "pending" {
		return conflict("approval_closed", "This request was already decided.")
	}
	if !expires.After(time.Now()) {
		return conflict("approval_expired", "This request has expired. Ask again if it is still needed.")
	}
	mine := requestedBy == me.ID
	if in.Action == "cancel" && !mine {
		return errForbidden
	}
	if in.Action != "cancel" && mine {
		return errf(http.StatusForbidden, "own_request", "Someone else has to decide your request.")
	}
	detail := map[string]any{"reason": note, "ref": o.ref(), "order": o.PublicID, "requestedBy": requesterPID, "request": reason,
		"amountPaise": amount, "bearer": bearer}
	var notes []func() error
	push := func(users []int64, n pushNote) {
		notes = append(notes, func() error { return a.enqueuePushTx(ctx, tx, users, n) })
	}
	wasRefunded := o.RefundedPaise
	newStatus := map[string]string{"approve": "approved", "reject": "rejected", "cancel": "cancelled"}[in.Action]
	switch in.Action {
	case "approve":
		if err := a.requireFreshTx(r, tx); err != nil {
			return err
		}
		own, err := foodOrderOwnTx(ctx, tx, o, t, me.ID)
		if err != nil {
			return err
		}
		if own {
			return errOwnOrder
		}
		// the approver's own refund checks, limit included: a request never does more than its approver could
		if err := a.staffRefundTx(r, tx, o, amount, bearer, detail, push); err != nil {
			return err
		}
		push([]int64{requestedBy}, pushNote{Kind: "deal", Title: "Refund approved", Body: paiseText(amount) + " on order " + o.ref() + " is going back to the customer.",
			Tag: "approval-" + reqPID, Data: map[string]string{"approval": reqPID}})
	case "reject":
		push([]int64{requestedBy}, pushNote{Kind: "deal", Title: "Refund not approved", Body: "Order " + o.ref() + ": " + note,
			Tag: "approval-" + reqPID, Data: map[string]string{"approval": reqPID}})
	}
	if _, err := tx.ExecContext(ctx, `UPDATE approval_requests SET status = $2, decided_by = $3, decided_at = now(), decision_note = $4 WHERE id = $1`,
		reqID, newStatus, me.ID, note); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.approval."+in.Action, reqPID, detail); err != nil {
		return err
	}
	for _, send := range notes {
		if err := send(); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if o.RefundedPaise > wasRefunded {
		a.kickFoodRefunds()
		a.foodChanged(ctx, o.ID)
	}
	return ok(w, map[string]any{"id": reqPID, "status": newStatus})
}

// POST /v1/admin/food/orders/{id}/reveal {who: customer | rider, reason} → {phone}
func (a *App) adminFoodReveal(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Who    string `json:"who"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Who != "customer" && in.Who != "rider" {
		return badRequest("Choose whose number you need: customer or rider.")
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow("reveal:"+me.PublicID, 20, 1) {
		return errf(http.StatusTooManyRequests, "rate_limited", "You have opened many numbers in a short time. Wait a few minutes.")
	}
	tx, err := a.adminFoodTx(r, "reveal_contacts")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := loadFoodOrder(ctx, tx, false, `o.public_id = $1`, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	t, err := loadDeliveryTask(ctx, tx, false, o.ID)
	if err != nil {
		return err
	}
	own, err := foodOrderOwnTx(ctx, tx, o, t, me.ID)
	if err != nil {
		return err
	}
	if own {
		return errOwnOrder
	}
	userID := o.CustomerID
	if in.Who == "rider" {
		if t == nil || !t.RiderID.Valid {
			return conflict("no_rider", "No rider has this order.")
		}
		userID = t.RiderID.Int64
	}
	var pid, phone string
	if err := tx.QueryRowContext(ctx, `SELECT public_id, COALESCE(phone, '') FROM users WHERE id = $1`, userID).Scan(&pid, &phone); err != nil {
		return err
	}
	if phone == "" {
		return conflict("no_phone", "This account has no phone number.")
	}
	// the audit says whose number was opened and why, never the number itself
	if err := a.auditTx(r, tx, "admin.pii.reveal", pid, map[string]any{"reason": reason, "who": in.Who, "order": o.PublicID, "ref": o.ref()}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"who": in.Who, "phone": phone})
}
