package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Customer care. A customer chats with support from Help → Chat with support; each issue is a ticket
// (T-100001). Staff with the support_desk permission answer in the /crm page. Messages and ticket
// history are append-only; a customer's phone is shown to an agent only while they asked for a call.

const (
	supportBodyMax  = 1000
	supportReopen   = 7 * 24 * time.Hour // writing again within a week reopens a resolved ticket
	supportListMax  = 100
	supportTopicDef = "other"
)

var (
	supportTopics     = set("payment", "order", "ride", "account", "safety", "other")
	supportPriorities = set("normal", "high", "urgent")
)

// supportStartPriority: safety issues jump the queue from the first message.
func supportStartPriority(topic string) string {
	if topic == "safety" {
		return "urgent"
	}
	return "normal"
}

type ticket struct {
	ID, Number, UserID                     int64
	Topic, Status, PostPub                 string
	AssigneeID                             sql.NullInt64
	AssigneePub, AssigneeName              string
	CallRequestedAt, CallDoneAt            sql.NullTime
	LastCustomerAt, LastAgentAt, ResolveAt sql.NullTime
	CreatedAt, UpdatedAt                   time.Time
	Priority, EscalatedByName              string
	EscalatedAt                            sql.NullTime
}

func (t *ticket) ref() string       { return fmt.Sprintf("T-%d", t.Number) }
func (t *ticket) callPending() bool { return t.CallRequestedAt.Valid && !t.CallDoneAt.Valid }

func parseTicketRef(s string) (int64, bool) {
	s = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(s)), "T-")
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}

func nullMs(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.UnixMilli()
}

const (
	ticketSel = `t.id, t.number, t.user_id, t.topic, t.status, COALESCE(p.public_id,''), t.assignee_id, COALESCE(ag.public_id,''), COALESCE(ag.name,''),
	t.call_requested_at, t.call_done_at, t.last_customer_at, t.last_agent_at, t.resolved_at, t.created_at, t.updated_at,
	t.priority, t.escalated_at, COALESCE(es.name,'')`
	ticketFrom = ` FROM support_tickets t LEFT JOIN posts p ON p.id = t.post_id LEFT JOIN users ag ON ag.id = t.assignee_id
	LEFT JOIN users es ON es.id = t.escalated_by`
	ticketCols = ticketSel + ticketFrom
)

type rowScanner interface{ Scan(...any) error }

func scanTicket(sc rowScanner, extra ...any) (*ticket, error) {
	t := &ticket{}
	dst := []any{&t.ID, &t.Number, &t.UserID, &t.Topic, &t.Status, &t.PostPub, &t.AssigneeID, &t.AssigneePub, &t.AssigneeName,
		&t.CallRequestedAt, &t.CallDoneAt, &t.LastCustomerAt, &t.LastAgentAt, &t.ResolveAt, &t.CreatedAt, &t.UpdatedAt,
		&t.Priority, &t.EscalatedAt, &t.EscalatedByName}
	err := sc.Scan(append(dst, extra...)...)
	return t, err
}

type queryer interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

// customerJSON is what the customer sees: no assignee, no internal state.
func (t *ticket) customerJSON() map[string]any {
	return map[string]any{"id": t.ref(), "topic": t.Topic, "status": t.Status, "post": t.PostPub,
		"callRequested": t.callPending(), "createdAt": t.CreatedAt.UnixMilli(), "updatedAt": t.UpdatedAt.UnixMilli()}
}

func (t *ticket) agentJSON() map[string]any {
	m := t.customerJSON()
	m["callRequestedAt"], m["callDoneAt"] = nullMs(t.CallRequestedAt), nullMs(t.CallDoneAt)
	m["lastCustomerAt"], m["lastAgentAt"], m["resolvedAt"] = nullMs(t.LastCustomerAt), nullMs(t.LastAgentAt), nullMs(t.ResolveAt)
	m["priority"], m["escalated"], m["escalatedAt"], m["escalatedBy"] = t.Priority, t.EscalatedAt.Valid, nullMs(t.EscalatedAt), t.EscalatedByName
	m["assignee"] = nil
	if t.AssigneeID.Valid {
		m["assignee"] = map[string]any{"id": t.AssigneePub, "nick": t.AssigneeName}
	}
	return m
}

func (a *App) supportMessages(ctx context.Context, q queryer, ticketID int64, agent bool) ([]map[string]any, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.id, m.from_agent, m.internal, m.body, m.created_at, COALESCE(u.public_id,''), COALESCE(u.name,'')
		FROM support_messages m LEFT JOIN users u ON u.id = m.sender_id
		WHERE m.ticket_id = $1 AND ($2 OR NOT m.internal) ORDER BY m.id LIMIT 500`, ticketID, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var fromAgent, internal bool
		var body, pub, name string
		var at time.Time
		if err := rows.Scan(&id, &fromAgent, &internal, &body, &at, &pub, &name); err != nil {
			return nil, err
		}
		m := map[string]any{"id": id, "fromAgent": fromAgent, "body": body, "at": at.UnixMilli()}
		switch {
		case agent:
			m["internal"], m["by"] = internal, map[string]any{"id": pub, "nick": name}
		case fromAgent: // customers see the team, with the agent's first name only
			m["name"] = "NeighborDoor Care"
			if fn := firstName(name); fn != "" {
				m["name"] = fn + " · NeighborDoor Care"
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---------- customer ----------

func (a *App) supportThread(ctx context.Context, q queryer, uid int64) (map[string]any, error) {
	t, err := scanTicket(q.QueryRowContext(ctx, `SELECT `+ticketCols+` WHERE t.user_id = $1 ORDER BY (t.status <> 'resolved') DESC, t.id DESC LIMIT 1`, uid))
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]any{"ticket": nil, "messages": []any{}}, nil
	}
	if err != nil {
		return nil, err
	}
	msgs, err := a.supportMessages(ctx, q, t.ID, false)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ticket": t.customerJSON(), "messages": msgs}, nil
}

func (a *App) getSupport(w http.ResponseWriter, r *http.Request) error {
	out, err := a.supportThread(r.Context(), a.db, currentUser(r).ID)
	if err != nil {
		return err
	}
	return ok(w, out)
}

// activeTicketTx returns the customer's open/waiting ticket, reopening one resolved within a week,
// or nil. The caller holds the customer's row lock, so two first messages can't make two tickets.
func (a *App) activeTicketTx(ctx context.Context, tx *sql.Tx, uid int64, reopen bool) (*ticket, error) {
	t, err := scanTicket(tx.QueryRowContext(ctx, `SELECT `+ticketCols+` WHERE t.user_id = $1 ORDER BY (t.status <> 'resolved') DESC, t.id DESC LIMIT 1 FOR UPDATE OF t`, uid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if t.Status != "resolved" {
		return t, nil
	}
	if !reopen || !t.ResolveAt.Valid || time.Since(t.ResolveAt.Time) > supportReopen {
		return nil, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET status='open', resolved_at=NULL, updated_at=now() WHERE id=$1`, t.ID); err != nil {
		return nil, err
	}
	t.Status = "open"
	return t, nil
}

func (a *App) supportMessage(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Body  string `json:"body"`
		Topic string `json:"topic"`
		Post  string `json:"post"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	body := clean(in.Body, supportBodyMax)
	if body == "" {
		return badRequest("Write a message first.")
	}
	topic := in.Topic
	if topic == "" {
		topic = supportTopicDef
	}
	if !supportTopics[topic] {
		return badRequest("Pick what your question is about.")
	}
	if !a.rl.allow(fmt.Sprintf("support:%d", me.ID), 8, 10) {
		return errRate
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE`, me.ID); err != nil {
		return err
	}
	t, err := a.activeTicketTx(ctx, tx, me.ID, true)
	if err != nil {
		return err
	}
	if t == nil {
		var postID sql.NullInt64
		if in.Post != "" { // an order the customer is part of, so the agent sees it straight away
			err := tx.QueryRowContext(ctx, `SELECT id FROM posts WHERE public_id=$1 AND (user_id=$2 OR helper_id=$2)`, in.Post, me.ID).Scan(&postID)
			if errors.Is(err, sql.ErrNoRows) {
				return badRequest("That order isn't one of yours.")
			}
			if err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO support_tickets (user_id, topic, post_id, priority) VALUES ($1,$2,$3,$4)`, me.ID, topic, postID, supportStartPriority(topic)); err != nil {
			return err
		}
	} else if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET status='open', updated_at=now() WHERE id=$1 AND status='waiting'`, t.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `WITH t AS (UPDATE support_tickets SET last_customer_at=now(), updated_at=now()
			WHERE user_id=$1 AND status IN ('open','waiting') RETURNING id)
		INSERT INTO support_messages (ticket_id, sender_id, body) SELECT id, $1, $2 FROM t`, me.ID, body); err != nil {
		return err
	}
	out, err := a.supportThread(ctx, tx, me.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.supportChanged(ctx, me.ID)
	return ok(w, out)
}

// supportCall: the customer asks for a phone call back on their open ticket.
func (a *App) supportCall(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	if me.Phone == "" {
		return conflict("no_phone", "We can only call a verified phone number. Please chat with us here instead.")
	}
	if !a.rl.allow(fmt.Sprintf("support-call:%d", me.ID), 3, 0.2) {
		return errRate
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE`, me.ID); err != nil {
		return err
	}
	t, err := a.activeTicketTx(ctx, tx, me.ID, false)
	if err != nil {
		return err
	}
	if t == nil {
		return conflict("no_ticket", "Send us a message first, so we know what it's about.")
	}
	if !t.callPending() {
		if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET call_requested_at=now(), call_done_at=NULL, status='open', updated_at=now() WHERE id=$1`, t.ID); err != nil {
			return err
		}
	}
	out, err := a.supportThread(ctx, tx, me.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.supportChanged(ctx, me.ID)
	return ok(w, out)
}

// ---------- CRM (staff) ----------

func (a *App) requireSupportDesk(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.hasAdminPermission(currentUser(r), "support_desk") {
			h(func(http.ResponseWriter, *http.Request) error { return errForbidden })(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) crmMe(w http.ResponseWriter, r *http.Request) error {
	u := currentUser(r)
	return ok(w, map[string]any{"id": u.PublicID, "nick": u.Name, "role": a.adminRole(u), "permissions": a.adminPermissions(u)})
}

func (a *App) crmTickets(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	view := r.URL.Query().Get("view")
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > 60 {
		return badRequest("Search with fewer words.")
	}
	where, order := "TRUE", "t.updated_at DESC"
	args := []any{me.ID}
	// escalated first, then urgent → high → normal, then pending calls, then whoever has waited longest
	const urgency = "(t.escalated_at IS NOT NULL) DESC, CASE t.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 ELSE 2 END, " +
		"(t.call_requested_at IS NOT NULL AND t.call_done_at IS NULL) DESC, COALESCE(t.last_customer_at, t.created_at) ASC"
	switch view {
	case "", "open":
		view, where, order = "open", "t.status='open'", urgency
	case "escalated":
		where, order = "t.escalated_at IS NOT NULL AND t.status<>'resolved'", urgency
	case "waiting":
		where = "t.status='waiting'"
	case "resolved":
		where = "t.status='resolved'"
	case "mine":
		where = "t.assignee_id=$1 AND t.status<>'resolved'"
	case "calls":
		where, order = "t.call_requested_at IS NOT NULL AND t.call_done_at IS NULL", "t.call_requested_at ASC"
	case "all":
	default:
		return badRequest("Unknown filter.")
	}
	if q != "" { // ticket number, customer name or public id; never phone or email
		if n, okRef := parseTicketRef(q); okRef {
			args = append(args, n)
			where += " AND t.number = $2"
		} else {
			args = append(args, q)
			where += " AND (strpos(lower(c.name), lower($2)) > 0 OR c.public_id = $2)"
		}
	}
	rows, err := a.db.QueryContext(ctx, `SELECT `+ticketSel+`, c.public_id, c.name, c.area,
			COALESCE((SELECT left(m.body, 140) FROM support_messages m WHERE m.ticket_id=t.id ORDER BY m.id DESC LIMIT 1), '')`+
		ticketFrom+` JOIN users c ON c.id = t.user_id
		WHERE ($1::bigint IS NOT NULL) AND `+where+` ORDER BY `+order+fmt.Sprintf(" LIMIT %d", supportListMax), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var cPub, cName, cArea, last string
		t, err := scanTicket(rows, &cPub, &cName, &cArea, &last)
		if err != nil {
			return err
		}
		m := t.agentJSON()
		m["customer"] = map[string]any{"id": cPub, "nick": cName, "area": cArea}
		m["last"] = last
		items = append(items, m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	counts := map[string]int{}
	var open, waiting, calls, mine, escalated int
	if err := a.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE status='open'), count(*) FILTER (WHERE status='waiting'),
		count(*) FILTER (WHERE call_requested_at IS NOT NULL AND call_done_at IS NULL),
		count(*) FILTER (WHERE assignee_id=$1 AND status<>'resolved'),
		count(*) FILTER (WHERE escalated_at IS NOT NULL AND status<>'resolved')
		FROM support_tickets WHERE status<>'resolved' OR (call_requested_at IS NOT NULL AND call_done_at IS NULL)`, me.ID).
		Scan(&open, &waiting, &calls, &mine, &escalated); err != nil {
		return err
	}
	counts["open"], counts["waiting"], counts["calls"], counts["mine"], counts["escalated"] = open, waiting, calls, mine, escalated
	return ok(w, map[string]any{"view": view, "items": items, "counts": counts})
}

func (a *App) loadTicketByRef(ctx context.Context, q queryer, ref string, lock bool) (*ticket, error) {
	n, okRef := parseTicketRef(ref)
	if !okRef {
		return nil, errNotFound
	}
	suffix := ""
	if lock {
		suffix = " FOR UPDATE OF t"
	}
	t, err := scanTicket(q.QueryRowContext(ctx, `SELECT `+ticketCols+` WHERE t.number = $1`+suffix, n))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return t, err
}

func (a *App) crmTicket(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	t, err := a.loadTicketByRef(ctx, a.db, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	out, err := a.crmTicketData(ctx, a.db, t)
	if err != nil {
		return err
	}
	if err := a.auditTicketView(r, t); err != nil {
		return err
	}
	return ok(w, out)
}

// auditTicketView records that an agent opened a customer's ticket (with their IP), at most once per
// agent and ticket every 30 minutes, so the desk's refreshes don't flood the log.
func (a *App) auditTicketView(r *http.Request, t *ticket) error {
	me := currentUser(r)
	_, err := a.db.ExecContext(r.Context(), `INSERT INTO audit_log (actor_id, action, target, detail, ip)
		SELECT $1, 'crm.ticket.view', $2, jsonb_build_object('requestId', $3::text), $4
		WHERE NOT EXISTS (SELECT 1 FROM audit_log WHERE actor_id=$1 AND target=$2 AND action='crm.ticket.view'
			AND created_at > now() - interval '30 minutes')`, me.ID, t.ref(), requestID(r), a.clientIP(r))
	return err
}

// supportStaff lists everyone who works the care desk, so their desk updates live.
func (a *App) supportStaff(ctx context.Context) []int64 {
	rows, err := a.db.QueryContext(ctx, `SELECT id, public_id, role, admin_scope, COALESCE(phone,''), COALESCE(email,''), google_sub IS NOT NULL
		FROM users WHERE role='admin' LIMIT 500`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		u := &user{}
		if rows.Scan(&u.ID, &u.PublicID, &u.Role, &u.AdminScope, &u.Phone, &u.Email, &u.Google) == nil && a.hasAdminPermission(u, "support_desk") {
			ids = append(ids, u.ID)
		}
	}
	return ids
}

// supportChanged tells the customer's devices and every desk that a ticket changed.
func (a *App) supportChanged(ctx context.Context, customer int64) {
	a.publish(ctx, event{Type: "support", Users: append(a.supportStaff(ctx), customer)})
}

// crmTicketData is the agent's full view: the chat with notes, the ticket history, and the customer's
// recent orders, money and earlier tickets. Contacts stay masked (see crmPhone).
func (a *App) crmTicketData(ctx context.Context, q queryer, t *ticket) (map[string]any, error) {
	msgs, err := a.supportMessages(ctx, q, t.ID, true)
	if err != nil {
		return nil, err
	}
	var cPub, cName, cArea, phone string
	var paused, google bool
	var joined time.Time
	if err := q.QueryRowContext(ctx, `SELECT public_id, name, area, COALESCE(phone,''), paused, google_sub IS NOT NULL, created_at FROM users WHERE id=$1`, t.UserID).
		Scan(&cPub, &cName, &cArea, &phone, &paused, &google, &joined); err != nil {
		return nil, err
	}
	customer := map[string]any{"id": cPub, "nick": cName, "area": cArea, "phone": maskPhone(phone), "hasPhone": phone != "",
		"paused": paused, "google": google, "joinedAt": joined.UnixMilli()}

	events := []map[string]any{}
	rows, err := q.QueryContext(ctx, `SELECT e.from_status, e.to_status, e.call, COALESCE(ag.name,''), COALESCE(ac.name,''), e.actor_id = $2, e.created_at,
			COALESCE(e.priority,''), e.escalated
		FROM support_ticket_events e LEFT JOIN users ag ON ag.id = e.assignee_id LEFT JOIN users ac ON ac.id = e.actor_id
		WHERE e.ticket_id = $1 ORDER BY e.id DESC LIMIT 50`, t.ID, t.UserID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var from sql.NullString
		var to, call, assignee, actor string
		var byCustomer, escalated sql.NullBool
		var priority string
		var at time.Time
		if err := rows.Scan(&from, &to, &call, &assignee, &actor, &byCustomer, &at, &priority, &escalated); err != nil {
			rows.Close()
			return nil, err
		}
		if byCustomer.Bool {
			actor = "Customer"
		}
		ev := map[string]any{"from": from.String, "to": to, "call": call, "assignee": assignee, "by": actor, "at": at.UnixMilli(), "priority": priority, "escalated": nil}
		if escalated.Valid {
			ev["escalated"] = escalated.Bool
		}
		events = append(events, ev)
	}
	rows.Close()

	orders := []map[string]any{}
	rows, err = q.QueryContext(ctx, `SELECT p.public_id, p.kind, p.title, p.status, p.price, p.user_id = $1, COALESCE(o.name,''),
			COALESCE(pay.method,''), COALESCE(pay.state,''), COALESCE(pay.amount,0), p.created_at
		FROM posts p
		LEFT JOIN users o ON o.id = CASE WHEN p.user_id = $1 THEN p.helper_id ELSE p.user_id END
		LEFT JOIN payments pay ON pay.post_id = p.id
		WHERE p.user_id = $1 OR p.helper_id = $1 ORDER BY p.id DESC LIMIT 20`, t.UserID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, kind, title, status, other, method, state string
		var price, amount int
		var mine bool
		var at time.Time
		if err := rows.Scan(&id, &kind, &title, &status, &price, &mine, &other, &method, &state, &amount, &at); err != nil {
			rows.Close()
			return nil, err
		}
		role := "helper"
		if mine {
			role = "owner"
		}
		orders = append(orders, map[string]any{"id": id, "kind": kind, "title": title, "status": status, "price": price, "role": role,
			"with": firstName(other), "pay": map[string]any{"method": method, "state": state, "amount": amount}, "at": at.UnixMilli()})
	}
	rows.Close()

	money := []map[string]any{}
	rows, err = q.QueryContext(ctx, `SELECT l.entry, COALESCE(p.public_id,''), COALESCE(l.method,''), COALESCE(l.state,''), l.amount, COALESCE(l.fee,0), l.created_at
		FROM payment_ledger l LEFT JOIN posts p ON p.id = l.post_id
		WHERE l.user_id = $1 OR l.payer_id = $1 OR l.payee_id = $1 ORDER BY l.id DESC LIMIT 20`, t.UserID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var entry, post, method, state string
		var amount, fee int
		var at time.Time
		if err := rows.Scan(&entry, &post, &method, &state, &amount, &fee, &at); err != nil {
			rows.Close()
			return nil, err
		}
		money = append(money, map[string]any{"entry": entry, "post": post, "method": method, "state": state, "amount": amount, "fee": fee, "at": at.UnixMilli()})
	}
	rows.Close()

	others := []map[string]any{}
	rows, err = q.QueryContext(ctx, `SELECT number, topic, status, created_at FROM support_tickets WHERE user_id=$1 AND id<>$2 ORDER BY id DESC LIMIT 10`, t.UserID, t.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n int64
		var topic, status string
		var at time.Time
		if err := rows.Scan(&n, &topic, &status, &at); err != nil {
			rows.Close()
			return nil, err
		}
		others = append(others, map[string]any{"id": fmt.Sprintf("T-%d", n), "topic": topic, "status": status, "createdAt": at.UnixMilli()})
	}
	rows.Close()

	return map[string]any{"ticket": t.agentJSON(), "messages": msgs, "events": events, "customer": customer,
		"orders": orders, "money": money, "otherTickets": others}, nil
}

// crmWrite runs an agent change in one transaction: fresh permission + PIN check on the locked
// actor, the locked ticket, the change, and its audit row.
func (a *App) crmWrite(r *http.Request, fn func(ctx context.Context, tx *sql.Tx, t *ticket) error) (map[string]any, *ticket, error) {
	ctx := r.Context()
	if !a.rl.allow("crm:"+currentUser(r).PublicID, 30, 60) {
		return nil, nil, errRate
	}
	tx, err := a.begin(ctx, "crm")
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "support_desk"); err != nil {
		return nil, nil, err
	}
	t, err := a.loadTicketByRef(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return nil, nil, err
	}
	if err := fn(ctx, tx, t); err != nil {
		return nil, nil, err
	}
	if t, err = a.loadTicketByRef(ctx, tx, t.ref(), false); err != nil {
		return nil, nil, err
	}
	out, err := a.crmTicketData(ctx, tx, t)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	a.supportChanged(ctx, t.UserID)
	return out, t, nil
}

func (a *App) crmReply(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Body     string `json:"body"`
		Internal bool   `json:"internal"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	body := clean(in.Body, supportBodyMax)
	if body == "" {
		return badRequest("Write a message first.")
	}
	me := currentUser(r)
	out, _, err := a.crmWrite(r, func(ctx context.Context, tx *sql.Tx, t *ticket) error {
		if !in.Internal && t.Status == "resolved" {
			return conflict("resolved", "This ticket is resolved. Reopen it to reply.")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO support_messages (ticket_id, sender_id, from_agent, internal, body) VALUES ($1,$2,TRUE,$3,$4)`,
			t.ID, me.ID, in.Internal, body); err != nil {
			return err
		}
		action := "crm.note"
		if !in.Internal {
			action = "crm.reply"
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET status='waiting', last_agent_at=now(), updated_at=now(),
				assignee_id=COALESCE(assignee_id, $2) WHERE id=$1`, t.ID, me.ID); err != nil {
				return err
			}
			if err := a.enqueuePushTx(ctx, tx, []int64{t.UserID}, pushNote{Kind: "deal", Title: "💬 NeighborDoor Care replied",
				Body: body, Tag: "support-" + t.ref(), Data: map[string]string{"type": "support", "ticket": t.ref()}}); err != nil {
				return err
			}
		}
		return a.auditTx(r, tx, action, t.ref(), nil) // never copy the message into the audit
	})
	if err != nil {
		return err
	}
	return ok(w, out)
}

func (a *App) crmAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action   string `json:"action"`
		To       string `json:"to"`
		Priority string `json:"priority"`
		Reason   string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me := currentUser(r)
	out, _, err := a.crmWrite(r, func(ctx context.Context, tx *sql.Tx, t *ticket) error {
		detail := map[string]any{"from": t.Status}
		switch in.Action {
		case "assign_me":
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET assignee_id=$2, updated_at=now() WHERE id=$1`, t.ID, me.ID); err != nil {
				return err
			}
		case "assign":
			to := &user{}
			err := tx.QueryRowContext(ctx, `SELECT id, public_id, role, admin_scope, COALESCE(phone,''), COALESCE(email,''), google_sub IS NOT NULL
				FROM users WHERE public_id=$1`, in.To).Scan(&to.ID, &to.PublicID, &to.Role, &to.AdminScope, &to.Phone, &to.Email, &to.Google)
			if errors.Is(err, sql.ErrNoRows) || err == nil && !a.hasAdminPermission(to, "support_desk") {
				return badRequest("Pick a support team member.")
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET assignee_id=$2, updated_at=now() WHERE id=$1`, t.ID, to.ID); err != nil {
				return err
			}
			detail["to"] = to.PublicID
		case "unassign":
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET assignee_id=NULL, updated_at=now() WHERE id=$1`, t.ID); err != nil {
				return err
			}
		case "resolve":
			if t.Status == "resolved" {
				return conflict("resolved", "This ticket is already resolved.")
			}
			if t.EscalatedAt.Valid && !a.hasAdminPermission(me, "support_senior") {
				return errf(http.StatusForbidden, "senior_only", "A senior has to close an escalated ticket.")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET status='resolved', resolved_at=now(), updated_at=now(),
				call_done_at=CASE WHEN call_requested_at IS NOT NULL THEN COALESCE(call_done_at, now()) END WHERE id=$1`, t.ID); err != nil {
				return err
			}
			if err := a.enqueuePushTx(ctx, tx, []int64{t.UserID}, pushNote{Kind: "deal", Title: "✅ Ticket " + t.ref() + " resolved",
				Body: "Still need help? Reply in Help → Chat with support.", Tag: "support-" + t.ref(),
				Data: map[string]string{"type": "support", "ticket": t.ref()}}); err != nil {
				return err
			}
		case "reopen":
			if t.Status != "resolved" {
				return conflict("not_resolved", "This ticket is still open.")
			}
			var other int64
			err := tx.QueryRowContext(ctx, `SELECT number FROM support_tickets WHERE user_id=$1 AND status IN ('open','waiting')`, t.UserID).Scan(&other)
			if err == nil {
				return conflict("other_open", fmt.Sprintf("This customer already has an open ticket, T-%d.", other))
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			// The customer's Help screen works on their latest ticket, so only that one can be reopened.
			var newer int64
			err = tx.QueryRowContext(ctx, `SELECT number FROM support_tickets WHERE user_id=$1 AND id>$2 ORDER BY id DESC LIMIT 1`, t.UserID, t.ID).Scan(&newer)
			if err == nil {
				return conflict("newer_ticket", fmt.Sprintf("This customer has a newer ticket, T-%d. Reopen that one instead.", newer))
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET status='open', resolved_at=NULL, updated_at=now() WHERE id=$1`, t.ID); err != nil {
				return err
			}
		case "call_done":
			if !t.callPending() {
				return conflict("no_call", "The customer hasn't asked for a call.")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET call_done_at=now(), updated_at=now() WHERE id=$1`, t.ID); err != nil {
				return err
			}
		case "set_priority":
			if !supportPriorities[in.Priority] {
				return badRequest("Pick normal, high or urgent.")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET priority=$2, updated_at=now() WHERE id=$1`, t.ID, in.Priority); err != nil {
				return err
			}
			detail["priority"] = in.Priority
		case "escalate":
			reason, err := adminReason(in.Reason)
			if err != nil {
				return err
			}
			if t.Status == "resolved" {
				return conflict("resolved", "Reopen the ticket before escalating it.")
			}
			if t.EscalatedAt.Valid {
				return conflict("escalated", "This ticket is already with a senior.")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET escalated_at=now(), escalated_by=$2, updated_at=now(),
				priority=CASE WHEN priority='normal' THEN 'high' ELSE priority END WHERE id=$1`, t.ID, me.ID); err != nil {
				return err
			}
			// the reason stays with the ticket as a staff-only note, not in the audit
			if _, err := tx.ExecContext(ctx, `INSERT INTO support_messages (ticket_id, sender_id, from_agent, internal, body) VALUES ($1,$2,TRUE,TRUE,$3)`,
				t.ID, me.ID, "Escalated to a senior: "+reason); err != nil {
				return err
			}
		case "de_escalate":
			if !a.hasAdminPermission(me, "support_senior") {
				return errf(http.StatusForbidden, "senior_only", "Only a senior can clear an escalation.")
			}
			if !t.EscalatedAt.Valid {
				return conflict("not_escalated", "This ticket isn't escalated.")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET escalated_at=NULL, escalated_by=NULL, updated_at=now() WHERE id=$1`, t.ID); err != nil {
				return err
			}
		default:
			return badRequest("Unknown action.")
		}
		return a.auditTx(r, tx, "crm."+in.Action, t.ref(), detail)
	})
	if err != nil {
		return err
	}
	return ok(w, out)
}

// crmPhone shows the customer's number only while they are waiting for a call. Every view is audited.
func (a *App) crmPhone(w http.ResponseWriter, r *http.Request) error {
	var phone string
	_, _, err := a.crmWrite(r, func(ctx context.Context, tx *sql.Tx, t *ticket) error {
		if !t.callPending() {
			return errf(http.StatusForbidden, "call_not_requested", "The number shows only after the customer asks for a call.")
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(phone,'') FROM users WHERE id=$1`, t.UserID).Scan(&phone); err != nil {
			return err
		}
		if phone == "" {
			return conflict("no_phone", "This customer has no verified phone number.")
		}
		return a.auditTx(r, tx, "crm.phone.view", t.ref(), nil)
	})
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"phone": phone})
}
