package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type adminPage struct {
	Limit, Offset int
	Query         string
}

func readAdminPage(r *http.Request) (adminPage, error) {
	p := adminPage{Limit: 25, Query: strings.TrimSpace(r.URL.Query().Get("q"))}
	if len([]rune(p.Query)) > 100 {
		return p, badRequest("Search must be 100 characters or fewer.")
	}
	for key, dst := range map[string]*int{"limit": &p.Limit, "offset": &p.Offset} {
		if v := r.URL.Query().Get(key); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 1000000000 {
				return p, badRequest("Invalid page.")
			}
			*dst = n
		}
	}
	if p.Limit < 1 || p.Limit > 100 {
		return p, badRequest("Page size must be between 1 and 100.")
	}
	return p, nil
}
func (p adminPage) result(items any, total int) map[string]any {
	return map[string]any{"items": items, "total": total, "limit": p.Limit, "offset": p.Offset}
}
func adminFilter(raw string, values ...string) (string, error) {
	if raw == "" || raw == "all" {
		return "", nil
	}
	for _, s := range values {
		if raw == s {
			return s, nil
		}
	}
	return "", badRequest("Unknown filter.")
}
func maskPhone(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return ""
	}
	if len(r) < 8 {
		return strings.Repeat("•", len(r))
	}
	return string(r[:3]) + strings.Repeat("•", len(r)-7) + string(r[len(r)-4:])
}
func (a *App) adminOverview(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var users, open, accepted, done, sale, conversations, career int
	err := a.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM users),
 (SELECT count(*) FROM posts WHERE status='open' AND expires_at>now() AND NOT hidden AND kind<>'sell'),
 (SELECT count(*) FROM posts WHERE status='accepted'),(SELECT count(*) FROM posts WHERE status='done'),
 (SELECT count(*) FROM posts WHERE status='open' AND kind='sell' AND NOT hidden AND expires_at>now()),
 (SELECT count(*) FROM (SELECT DISTINCT post_id,helper_id FROM messages) t),
 (SELECT count(*) FROM users WHERE career_notify_at IS NOT NULL)`).Scan(&users, &open, &accepted, &done, &sale, &conversations, &career)
	if err != nil {
		return err
	}
	out := map[string]any{"stats": map[string]int{"users": users, "open": open, "confirmed": accepted, "done": done, "forSale": sale, "conversations": conversations}, "careerInterest": career}
	rows, err := a.db.QueryContext(ctx, `SELECT kind,status,count(*) FROM posts WHERE status<>'open' OR (NOT hidden AND expires_at>now()) GROUP BY kind,status`)
	if err != nil {
		return err
	}
	byKind := map[string]map[string]int{}
	for rows.Next() {
		var kind, status string
		var n int
		if err = rows.Scan(&kind, &status, &n); err != nil {
			rows.Close()
			return err
		}
		if byKind[kind] == nil {
			byKind[kind] = map[string]int{}
		}
		byKind[kind][status] = n
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	out["byKind"] = byKind
	if a.hasAdminPermission(currentUser(r), "view_finance") {
		financial, e := a.adminFinancial(ctx)
		if e != nil {
			return e
		}
		out["financial"] = financial
	}
	cfg, err := a.config(ctx)
	if err != nil {
		return err
	}
	out["config"] = map[string]any{"adminName": cfg.AdminName, "notice": cfg.Notice, "fee": cfg.FeePct, "adminUpi": cfg.AdminUPI, "feeNow": cfg.feePctNow()}
	out["access"] = a.adminAccessData(currentUser(r))
	return ok(w, out)
}

const adminUserCols = `u.id,u.public_id,u.name,u.area,COALESCE(u.phone,''),COALESCE(u.email,''),u.upi,u.role,u.admin_scope,u.paused,u.google_sub IS NOT NULL,u.created_at,(SELECT count(*) FROM posts WHERE user_id=u.id)`

func (a *App) scanAdminProfile(r *http.Request, sc interface{ Scan(...any) error }) (int64, map[string]any, error) {
	var u user
	var created time.Time
	var n int
	err := sc.Scan(&u.ID, &u.PublicID, &u.Name, &u.Area, &u.Phone, &u.Email, &u.UPI, &u.Role, &u.AdminScope, &u.Paused, &u.Google, &created, &n)
	if err != nil {
		return 0, nil, err
	}
	role := a.adminRole(&u)
	if !u.isAdmin() {
		role = "user"
	}
	phone, email, upi := u.Phone, u.Email, u.UPI
	if !a.hasAdminPermission(currentUser(r), "view_contacts") {
		phone, email = maskPhone(phone), maskEmail(email)
		upi = ""
	}
	return u.ID, map[string]any{"id": u.PublicID, "nick": u.Name, "area": u.Area, "phone": phone, "email": email, "upi": upi, "role": role, "isAdmin": u.isAdmin(), "paused": u.Paused, "posts": n, "createdAt": created.UnixMilli()}, nil
}

func (a *App) adminUsers(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_users"); err != nil {
		return err
	}
	p, err := readAdminPage(r)
	if err != nil {
		return err
	}
	role, err := adminFilter(r.URL.Query().Get("role"), "admin", "user")
	if err != nil {
		return err
	}
	status, err := adminFilter(r.URL.Query().Get("status"), "active", "paused")
	if err != nil {
		return err
	}
	contacts := a.hasAdminPermission(currentUser(r), "view_contacts")
	where := ` FROM users u WHERE ($1='' OR strpos(lower(u.public_id||' '||u.name||' '||u.area),lower($1))>0 OR ($4 AND strpos(lower(COALESCE(u.phone,'')||' '||COALESCE(u.email,'')),lower($1))>0)) AND ($2='' OR u.role=$2) AND ($3='' OR u.paused=($3='paused'))`
	args := []any{p.Query, role, status, contacts}
	var total int
	if err = a.db.QueryRowContext(r.Context(), `SELECT count(*)`+where, args...).Scan(&total); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT `+adminUserCols+where+` ORDER BY u.created_at DESC,u.id DESC LIMIT $5 OFFSET $6`, append(args, p.Limit, p.Offset)...)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	for rows.Next() {
		_, item, e := a.scanAdminProfile(r, rows)
		if e != nil {
			rows.Close()
			return e
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if contacts {
		if err = a.auditAdminRead(r, "admin.contacts.list", "", len(items)); err != nil {
			return err
		}
	}
	return ok(w, p.result(items, total))
}

func (a *App) adminUser(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_users"); err != nil {
		return err
	}
	p, err := readAdminPage(r)
	if err != nil {
		return err
	}
	id, profile, err := a.scanAdminProfile(r, a.db.QueryRowContext(r.Context(), `SELECT `+adminUserCols+` FROM users u WHERE u.public_id=$1`, chi.URLParam(r, "id")))
	if err == sql.ErrNoRows {
		return errNotFound
	}
	if err != nil {
		return err
	}
	var total, offers int
	if err = a.db.QueryRowContext(r.Context(), `SELECT (SELECT count(*) FROM posts WHERE user_id=$1 OR helper_id=$1),(SELECT count(*) FROM offers WHERE user_id=$1)`, id).Scan(&total, &offers); err != nil {
		return err
	}
	out, err := a.adminPostsQuery(r, `SELECT id FROM posts WHERE user_id=$1 OR helper_id=$1 ORDER BY created_at DESC,id DESC LIMIT $2 OFFSET $3`, id, p.Limit, p.Offset)
	if err != nil {
		return err
	}
	out["profile"], out["total"], out["limit"], out["offset"], out["offers"] = profile, total, p.Limit, p.Offset, offers
	if a.hasAdminPermission(currentUser(r), "view_finance") {
		e, er := a.earnings(r.Context(), id)
		if er != nil {
			return er
		}
		out["earnings"] = e
	}
	if a.hasAdminPermission(currentUser(r), "view_contacts") {
		if err = a.auditAdminRead(r, "admin.contacts.view", chi.URLParam(r, "id"), 1); err != nil {
			return err
		}
	}
	return ok(w, out)
}

func (a *App) adminPostsQuery(r *http.Request, query string, args ...any) (map[string]any, error) {
	rows, err := a.db.QueryContext(r.Context(), query, args...)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out, err := a.buildPosts(r.Context(), currentUser(r), ids, true)
	if err != nil {
		return nil, err
	}
	// Payment references and private delivery instructions are not needed by read-only support.
	if a.adminRole(currentUser(r)) == "support" {
		if posts, ok := out["posts"].([]postJSON); ok {
			for i := range posts {
				posts[i].Drop = nil
				posts[i].MyDrop = nil
				posts[i].Pay = nil
			}
			out["posts"] = posts
		}
	}
	return out, nil
}

func (a *App) adminPosts(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	p, err := readAdminPage(r)
	if err != nil {
		return err
	}
	kind, err := adminFilter(r.URL.Query().Get("kind"), "bike", "food", "dish", "rent", "sell")
	if err != nil {
		return err
	}
	status, err := adminFilter(r.URL.Query().Get("status"), "open", "accepted", "done", "closed", "expired")
	if err != nil {
		return err
	}
	where := ` FROM posts p JOIN users u ON u.id=p.user_id LEFT JOIN users h ON h.id=p.helper_id WHERE ($1='' OR strpos(lower(p.public_id||' '||p.title||' '||p.area||' '||p.details||' '||u.name||' '||COALESCE(h.name,'')||' '||COALESCE(p.extra->>'toName','')),lower($1))>0) AND ($2='' OR p.kind=$2) AND ($3='' OR (CASE WHEN $3='expired' THEN p.status='open' AND p.expires_at<=now() WHEN $3='open' THEN p.status='open' AND p.expires_at>now() ELSE p.status=$3 END))`
	var total int
	args := []any{p.Query, kind, status}
	if err = a.db.QueryRowContext(r.Context(), `SELECT count(*)`+where, args...).Scan(&total); err != nil {
		return err
	}
	out, err := a.adminPostsQuery(r, `SELECT p.id`+where+` ORDER BY p.created_at DESC,p.id DESC LIMIT $4 OFFSET $5`, append(args, p.Limit, p.Offset)...)
	if err != nil {
		return err
	}
	out["total"], out["limit"], out["offset"] = total, p.Limit, p.Offset
	return ok(w, out)
}

func (a *App) adminPostDetail(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	p, err := loadPost(r.Context(), a.db, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	out, err := a.adminPostsQuery(r, `SELECT id FROM posts WHERE id=$1`, p.ID)
	if err != nil {
		return err
	}
	var pending bool
	err = a.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM rzp_payment_reviews WHERE post_id=$1 AND resolved_at IS NULL)`, p.ID).Scan(&pending)
	if err != nil {
		return err
	}
	out["paymentReview"] = pending
	return ok(w, out)
}

func (a *App) adminFinancial(ctx context.Context) (map[string]int64, error) {
	var online, cash, fees, verified, pending int64
	err := a.db.QueryRowContext(ctx, `SELECT COALESCE(sum(amount) FILTER(WHERE state='confirmed' AND method IN ('upi','razorpay')),0),COALESCE(sum(amount) FILTER(WHERE state='confirmed' AND method='cash'),0),COALESCE(sum(fee) FILTER(WHERE state='confirmed'),0),count(*) FILTER(WHERE state='paid') + (SELECT count(*) FROM rzp_payment_reviews WHERE resolved_at IS NULL) FROM payments`).Scan(&online, &cash, &fees, &pending)
	if err != nil {
		return nil, err
	}
	err = a.db.QueryRowContext(ctx, `SELECT COALESCE(sum(LEAST(u.dues_verified,f.fees)),0) FROM users u JOIN (SELECT payee_id,sum(fee) fees FROM payments WHERE state='confirmed' GROUP BY payee_id) f ON f.payee_id=u.id`).Scan(&verified)
	return map[string]int64{"online": online, "cash": cash, "fees": fees, "verified": verified, "outstanding": max(int64(0), fees-verified), "pending": pending}, err
}

func (a *App) adminFinance(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_finance"); err != nil {
		return err
	}
	p, err := readAdminPage(r)
	if err != nil {
		return err
	}
	var total int
	if err = a.db.QueryRowContext(r.Context(), `SELECT count(DISTINCT payee_id) FROM payments WHERE state='confirmed'`).Scan(&total); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT u.public_id,u.name,u.upi,u.dues_claimed,u.dues_verified,COALESCE(sum(p.amount) FILTER(WHERE p.method IN ('upi','razorpay')),0),COALESCE(sum(p.amount) FILTER(WHERE p.method='cash'),0),COALESCE(sum(p.fee),0) FROM payments p JOIN users u ON u.id=p.payee_id WHERE p.state='confirmed' GROUP BY u.id ORDER BY sum(p.fee) DESC,u.id DESC LIMIT $1 OFFSET $2`, p.Limit, p.Offset)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	for rows.Next() {
		var id, nick, upi string
		var claimed, verified, online, cash, fees int64
		if err = rows.Scan(&id, &nick, &upi, &claimed, &verified, &online, &cash, &fees); err != nil {
			rows.Close()
			return err
		}
		items = append(items, map[string]any{"id": id, "nick": nick, "upi": upi, "claimed": claimed, "verified": verified, "online": online, "cash": cash, "fees": fees})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	out := p.result(items, total)
	out["financial"], err = a.adminFinancial(r.Context())
	if err != nil {
		return err
	}
	if err = a.auditAdminRead(r, "admin.finance.view", "", len(items)); err != nil {
		return err
	}
	return ok(w, out)
}

func (a *App) adminPayments(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_finance"); err != nil {
		return err
	}
	p, err := readAdminPage(r)
	if err != nil {
		return err
	}
	state, err := adminFilter(r.URL.Query().Get("state"), "paid", "confirmed", "notreceived")
	if err != nil {
		return err
	}
	// recordOnlinePayment stores the provider payment ID without pay_, capped at 30 characters.
	where := ` FROM payments p JOIN posts po ON po.id=p.post_id JOIN users payer ON payer.id=p.payer_id JOIN users payee ON payee.id=p.payee_id
		LEFT JOIN LATERAL (SELECT order_id,payment_id FROM rzp_orders ro
			WHERE p.method='razorpay' AND ro.post_id=p.post_id AND ro.payer_id=p.payer_id AND ro.payee_id=p.payee_id
			AND ro.status='paid' AND ro.payment_id<>'' AND p.ref=left(regexp_replace(ro.payment_id,'^pay_',''),30)
			ORDER BY ro.created_at DESC,ro.order_id DESC LIMIT 1) ro ON true
		WHERE ($1='' OR strpos(lower(po.public_id||' '||po.title||' '||payer.name||' '||payee.name||' '||p.ref||' '||COALESCE(ro.order_id,'')||' '||COALESCE(ro.payment_id,'')),lower($1))>0) AND ($2='' OR p.state=$2)`
	var total int
	if err = a.db.QueryRowContext(r.Context(), `SELECT count(*)`+where, p.Query, state).Scan(&total); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT po.public_id,po.title,po.kind,payer.public_id,payer.name,payee.public_id,payee.name,p.amount,p.fee,p.method,p.state,p.ref,p.fee_ref,p.fee_paid_at IS NOT NULL,p.updated_at,COALESCE(ro.order_id,''),COALESCE(ro.payment_id,''),EXISTS(SELECT 1 FROM rzp_payment_reviews rv WHERE rv.post_id=p.post_id AND rv.resolved_at IS NULL)`+where+` ORDER BY p.updated_at DESC,p.post_id DESC LIMIT $3 OFFSET $4`, p.Query, state, p.Limit, p.Offset)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	for rows.Next() {
		var post, title, kind, payer, payerName, payee, payeeName, method, state, ref, feeRef, orderID, paymentID string
		var amount, fee int64
		var feePaid, review bool
		var at time.Time
		if err = rows.Scan(&post, &title, &kind, &payer, &payerName, &payee, &payeeName, &amount, &fee, &method, &state, &ref, &feeRef, &feePaid, &at, &orderID, &paymentID, &review); err != nil {
			rows.Close()
			return err
		}
		items = append(items, map[string]any{"post": post, "title": title, "kind": kind, "payer": payer, "payerName": payerName, "payee": payee, "payeeName": payeeName, "amount": amount, "fee": fee, "method": method, "state": state, "ref": ref, "feeRef": feeRef, "feePaid": feePaid, "at": at.UnixMilli(), "onlineOrderId": orderID, "onlinePaymentId": paymentID, "review": review})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if err = a.auditAdminRead(r, "admin.payments.view", "", len(items)); err != nil {
		return err
	}
	return ok(w, p.result(items, total))
}

func (a *App) adminAudit(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_audit"); err != nil {
		return err
	}
	p, err := readAdminPage(r)
	if err != nil {
		return err
	}
	var total int
	where := ` FROM audit_log l LEFT JOIN users u ON u.id=l.actor_id WHERE (l.action LIKE 'admin.%' OR l.action LIKE 'crm.%' OR l.action='push_broadcast') AND ($1='' OR strpos(lower(l.action||' '||l.target||' '||COALESCE(u.name,'')),lower($1))>0)`
	if err = a.db.QueryRowContext(r.Context(), `SELECT count(*)`+where, p.Query).Scan(&total); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT l.id,COALESCE(u.public_id,''),COALESCE(u.name,'Removed account'),l.action,l.target,l.detail,l.ip,l.created_at`+where+` ORDER BY l.id DESC LIMIT $2 OFFSET $3`, p.Query, p.Limit, p.Offset)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	for rows.Next() {
		var id int64
		var actor, name, action, target, ip string
		var detail []byte
		var at time.Time
		if err = rows.Scan(&id, &actor, &name, &action, &target, &detail, &ip, &at); err != nil {
			rows.Close()
			return err
		}
		var d map[string]any
		if err = json.Unmarshal(detail, &d); err != nil {
			rows.Close()
			return err
		}
		items = append(items, map[string]any{"id": id, "actor": actor, "actorName": name, "action": action, "target": target, "detail": d, "ip": ip, "at": at.UnixMilli()})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	return ok(w, p.result(items, total))
}
