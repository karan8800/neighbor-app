package app

import (
	"context"
	"math"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

func (a *App) adminOverview(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	rows, err := a.db.QueryContext(ctx, `SELECT id FROM posts ORDER BY created_at DESC LIMIT 500`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	out, err := a.buildPosts(ctx, u, ids, true)
	if err != nil {
		return err
	}

	var nUsers, nOpen, nConfirmed, nDone, nSale, nConv int
	err = a.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM users),
		(SELECT COUNT(*) FROM posts WHERE status = 'open' AND expires_at > now() AND kind <> 'sell' AND NOT hidden),
		(SELECT COUNT(*) FROM posts WHERE status = 'accepted'),
		(SELECT COUNT(*) FROM posts WHERE status = 'done'),
		(SELECT COUNT(*) FROM posts WHERE status = 'open' AND kind = 'sell' AND NOT hidden),
		(SELECT COUNT(*) FROM (SELECT DISTINCT post_id, helper_id FROM messages) t)`).
		Scan(&nUsers, &nOpen, &nConfirmed, &nDone, &nSale, &nConv)
	if err != nil {
		return err
	}
	stats := map[string]int{"users": nUsers, "open": nOpen, "confirmed": nConfirmed, "done": nDone, "forSale": nSale, "conversations": nConv}

	users := []map[string]any{}
	rows, err = a.db.QueryContext(ctx, `SELECT u.public_id, u.name, u.area, u.upi, u.role, u.paused, COALESCE(u.phone, '✉ ' || u.email, ''),
		(SELECT COUNT(*) FROM posts WHERE user_id = u.id) FROM users u ORDER BY u.created_at DESC LIMIT 1000`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var pub, name, area, upi, role, phone string
		var paused bool
		var n int
		if err := rows.Scan(&pub, &name, &area, &upi, &role, &paused, &phone, &n); err != nil {
			rows.Close()
			return err
		}
		users = append(users, map[string]any{"id": pub, "nick": name, "area": area, "upi": upi, "isAdmin": role == "admin", "paused": paused, "phone": maskPhone(phone), "posts": n})
	}
	rows.Close()

	ledger := []map[string]any{}
	rows, err = a.db.QueryContext(ctx, `SELECT u.public_id, u.name, u.upi, u.dues_claimed, u.dues_verified,
		COALESCE(SUM(p.amount) FILTER (WHERE p.method IN ('upi', 'razorpay')), 0), COALESCE(SUM(p.amount) FILTER (WHERE p.method = 'cash'), 0), COALESCE(SUM(p.fee), 0)
		FROM payments p JOIN users u ON u.id = p.payee_id WHERE p.state = 'confirmed' GROUP BY u.id ORDER BY 8 DESC LIMIT 500`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var pub, name, upi string
		var claimed, verified, online, cash, fees int
		if err := rows.Scan(&pub, &name, &upi, &claimed, &verified, &online, &cash, &fees); err != nil {
			rows.Close()
			return err
		}
		ledger = append(ledger, map[string]any{"id": pub, "nick": name, "upi": upi, "claimed": claimed, "verified": verified, "online": online, "cash": cash, "fees": fees})
	}
	rows.Close()

	// every order that carries an app fee, newest first: who earned it and whether they paid the fee
	fees := []map[string]any{}
	rows, err = a.db.QueryContext(ctx, `SELECT po.public_id, po.kind, po.title, COALESCE(po.extra->>'toName', ''), u.public_id, p.amount, p.fee, p.fee_ref,
		p.fee_paid_at IS NOT NULL, EXTRACT(EPOCH FROM COALESCE(p.fee_paid_at, p.confirmed_at, p.updated_at))*1000
		FROM payments p JOIN posts po ON po.id = p.post_id JOIN users u ON u.id = p.payee_id
		WHERE p.state = 'confirmed' AND p.fee > 0 ORDER BY COALESCE(p.fee_paid_at, p.confirmed_at) DESC LIMIT 300`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var post, kind, title, toName, payee, ref string
		var amount, fee int
		var paid bool
		var at float64
		if err := rows.Scan(&post, &kind, &title, &toName, &payee, &amount, &fee, &ref, &paid, &at); err != nil {
			rows.Close()
			return err
		}
		if kind == "bike" && toName != "" {
			title = "Ride to " + toName
		}
		fees = append(fees, map[string]any{"post": post, "kind": kind, "title": title, "by": payee, "amount": amount, "fee": fee, "ref": ref, "paid": paid, "at": int64(at)})
	}
	rows.Close()
	out["fees"] = fees
	var careerN int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE career_notify_at IS NOT NULL`).Scan(&careerN); err != nil {
		return err
	}
	out["careerInterest"] = careerN

	a.invalidateConfig()
	cfg, err := a.config(ctx)
	if err != nil {
		return err
	}
	admins, err := a.adminPublicIDs(ctx)
	if err != nil {
		return err
	}
	out["stats"], out["users"], out["ledger"], out["admins"] = stats, users, ledger, admins
	out["config"] = map[string]any{"adminName": cfg.AdminName, "notice": cfg.Notice, "fee": cfg.FeePct, "adminUpi": cfg.AdminUPI, "feeNow": cfg.feePctNow()}
	return ok(w, out)
}

func maskPhone(p string) string {
	if len(p) < 8 {
		return p
	}
	return p[:3] + strings.Repeat("•", len(p)-7) + p[len(p)-4:]
}

func (a *App) adminUser(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var id int64
	var pub string
	if err := a.db.QueryRowContext(ctx, `SELECT id, public_id FROM users WHERE public_id = $1`, chi.URLParam(r, "id")).Scan(&id, &pub); err != nil {
		return errNotFound
	}
	rows, err := a.db.QueryContext(ctx, `(SELECT id FROM posts WHERE user_id = $1 ORDER BY created_at DESC LIMIT 50)
		UNION (SELECT id FROM posts WHERE helper_id = $1 ORDER BY created_at DESC LIMIT 50)`, id)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var pid int64
		if err := rows.Scan(&pid); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, pid)
	}
	rows.Close()
	out, err := a.buildPosts(ctx, currentUser(r), ids, true)
	if err != nil {
		return err
	}
	var offers int
	_ = a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM offers WHERE user_id = $1`, id).Scan(&offers)
	e, err := a.earnings(ctx, id)
	if err != nil {
		return err
	}
	out["user"], out["offers"], out["earnings"] = pub, offers, e
	return ok(w, out)
}

func (a *App) adminPostAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action  string `json:"action"` // hide | unhide | close | cancel | edit | delete
		Title   string `json:"title"`
		Details string `json:"details"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	switch in.Action {
	case "hide", "unhide":
		_, err = tx.ExecContext(ctx, `UPDATE posts SET hidden = $2, updated_at = now() WHERE id = $1`, p.ID, in.Action == "hide")
	case "close":
		if p.Status != "open" && p.Status != "accepted" {
			return conflict("state", "This request is already finished.")
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET status = 'closed', updated_at = now() WHERE id = $1`, p.ID)
	case "cancel":
		if p.Status != "accepted" {
			return conflict("state", "There's no deal to cancel.")
		}
		if err := a.blockIfPaid(ctx, tx, p.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM payments WHERE post_id = $1`, p.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET status = 'open', helper_id = NULL, deal_at = NULL, updated_at = now() WHERE id = $1`, p.ID)
	case "edit":
		title, details := clean(in.Title, 80), clean(in.Details, 300)
		if p.Kind != "bike" && title == "" {
			return badRequest("Title can't be empty.")
		}
		if p.Kind == "bike" {
			title = p.Title
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET title = $2, details = $3, admin_edited = TRUE, updated_at = now() WHERE id = $1`, p.ID, title, details)
	case "delete":
		_, err = tx.ExecContext(ctx, `DELETE FROM posts WHERE id = $1`, p.ID)
	default:
		return badRequest("Unknown action.")
	}
	if err != nil {
		return err
	}
	users := a.interested(ctx, p.ID, true) // before commit, while the post still exists
	if err := tx.Commit(); err != nil {
		return err
	}
	a.audit(r, "admin.post."+in.Action, p.PublicID, nil)
	a.publish(context.WithoutCancel(ctx), event{Type: "changed", Post: p.PublicID, Users: users})
	return ok(w, nil)
}

func (a *App) adminUserAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"` // pause | unpause | dues_confirm | reset_pin | make_admin | remove_admin
		Amount int    `json:"amount"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, me := r.Context(), currentUser(r)
	var id int64
	var pub, role string
	if err := a.db.QueryRowContext(ctx, `SELECT id, public_id, role FROM users WHERE public_id = $1`, chi.URLParam(r, "id")).Scan(&id, &pub, &role); err != nil {
		return errNotFound
	}
	var err error
	switch in.Action {
	case "pause", "unpause":
		if role == "admin" {
			return badRequest("Admins can't be paused.")
		}
		// paused users keep their session: they can still browse and settle payments
		_, err = a.db.ExecContext(ctx, `UPDATE users SET paused = $2, updated_at = now() WHERE id = $1`, id, in.Action == "pause")
	case "dues_confirm":
		e, eerr := a.earnings(ctx, id)
		if eerr != nil {
			return eerr
		}
		if in.Amount < 0 || in.Amount > e.Fees {
			return badRequest("That amount is more than this person owes.")
		}
		_, err = a.db.ExecContext(ctx, `UPDATE users SET dues_verified = $2 WHERE id = $1`, id, in.Amount)
	case "reset_pin": // the person creates a new PIN at their next login
		_, err = a.db.ExecContext(ctx, `UPDATE users SET pin_hash = '', recovery_hash = '', pin_fails = 0, pin_locked_until = NULL, updated_at = now() WHERE id = $1`, id)
	case "make_admin":
		_, err = a.db.ExecContext(ctx, `UPDATE users SET role = 'admin', paused = FALSE, updated_at = now() WHERE id = $1`, id)
	case "remove_admin":
		if id == me.ID {
			return badRequest("You can't remove yourself as admin.")
		}
		_, err = a.db.ExecContext(ctx, `UPDATE users SET role = 'user', updated_at = now() WHERE id = $1`, id)
	default:
		return badRequest("Unknown action.")
	}
	if err != nil {
		return err
	}
	if strings.HasSuffix(in.Action, "_admin") {
		a.invalidateConfig()
	}
	a.audit(r, "admin.user."+in.Action, pub, map[string]any{"amount": in.Amount})
	return ok(w, nil)
}

func (a *App) adminConfig(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		AdminName string  `json:"adminName"`
		Notice    string  `json:"notice"`
		Fee       float64 `json:"fee"`
		AdminUPI  string  `json:"adminUpi"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	name, notice, upi := clean(in.AdminName, 30), clean(in.Notice, 200), strings.TrimSpace(in.AdminUPI)
	if name == "" {
		return badRequest("Admin name can't be empty.")
	}
	if math.IsNaN(in.Fee) || in.Fee < 0 || in.Fee > 20 {
		return badRequest("Commission must be between 0 and 20%.")
	}
	if upi != "" && !upiRe.MatchString(upi) {
		return badRequest("That UPI ID doesn't look right. It should look like name@bank.")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE app_config SET admin_name = $1, notice = $2, fee_pct = $3, admin_upi = $4, updated_at = now() WHERE id = 1`,
		name, notice, math.Round(in.Fee*10)/10, upi); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET name = $1 WHERE role = 'admin'`, name); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.invalidateConfig()
	a.audit(r, "admin.config", "", map[string]any{"fee": in.Fee, "upiSet": upi != ""})
	return ok(w, nil)
}
