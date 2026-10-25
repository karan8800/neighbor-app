package app

import (
	"database/sql"
	"net/http"
	"time"
)

// Reconciliation is explicit: this queue never pretends to issue a provider refund.
func (a *App) adminPaymentReviews(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_finance"); err != nil {
		return err
	}
	p, err := readAdminPage(r)
	if err != nil {
		return err
	}
	var total int
	if err = a.db.QueryRowContext(r.Context(), `SELECT count(*) FROM rzp_payment_reviews WHERE resolved_at IS NULL`).Scan(&total); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT v.payment_id,v.order_id,v.post_public_id,COALESCE(p.public_id,''),COALESCE(e.public_id,''),v.amount,v.reason,v.created_at,v.resolved_at,v.resolution_note FROM rzp_payment_reviews v LEFT JOIN users p ON p.id=v.payer_id LEFT JOIN users e ON e.id=v.payee_id WHERE v.resolved_at IS NULL ORDER BY v.created_at DESC,v.payment_id DESC LIMIT $1 OFFSET $2`, p.Limit, p.Offset)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	for rows.Next() {
		var payment, order, post, payer, payee, reason, note string
		var amount int64
		var at time.Time
		var resolved sql.NullTime
		if err = rows.Scan(&payment, &order, &post, &payer, &payee, &amount, &reason, &at, &resolved, &note); err != nil {
			rows.Close()
			return err
		}
		items = append(items, map[string]any{"paymentId": payment, "orderId": order, "post": post, "payer": payer, "payee": payee, "amount": amount, "reason": reason, "at": at.UnixMilli(), "resolved": resolved.Valid, "resolutionNote": note})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if err = a.auditAdminRead(r, "admin.reconciliation.view", "", len(items)); err != nil {
		return err
	}
	return ok(w, p.result(items, total))
}
