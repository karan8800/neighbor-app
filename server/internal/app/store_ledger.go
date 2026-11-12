package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// NeighborDoor's ledger with shops and captains (store_ledger, append-only). + means NeighborDoor owes the party,
// − the party owes NeighborDoor. Shops and captains read their own; finance staff read everyone's and record
// settlements (a payment either way, with a reference), audited.

type storeLedgerRow struct {
	Kind, Order, Note string
	Amount            int
	At                time.Time
}

func (a *App) ledgerOf(ctx context.Context, party string, id int64, limit int) (int, []map[string]any, error) {
	var balance int
	if err := a.db.QueryRowContext(ctx, `SELECT COALESCE(sum(amount), 0) FROM store_ledger WHERE party = $1 AND party_id = $2`, party, id).Scan(&balance); err != nil {
		return 0, nil, err
	}
	rows, err := a.db.QueryContext(ctx, `SELECT l.kind, COALESCE('ND-' || o.number, ''), l.note, l.amount, l.created_at
		FROM store_ledger l LEFT JOIN store_orders o ON o.id = l.order_id WHERE l.party = $1 AND l.party_id = $2 ORDER BY l.id DESC LIMIT $3`, party, id, limit)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var l storeLedgerRow
		if err := rows.Scan(&l.Kind, &l.Order, &l.Note, &l.Amount, &l.At); err != nil {
			return 0, nil, err
		}
		out = append(out, map[string]any{"kind": l.Kind, "order": l.Order, "note": l.Note, "amount": l.Amount, "at": l.At.UnixMilli()})
	}
	return balance, out, rows.Err()
}

// shopLedger: GET /v1/me/shop/ledger — what NeighborDoor owes the shop for store bags, and the rows.
func (a *App) shopLedger(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	s, err := a.myShop(ctx, a.db, me.ID)
	if err != nil {
		return err
	}
	if s == nil {
		return conflict("no_shop", "Open your shop first.")
	}
	bal, rows, err := a.ledgerOf(ctx, "shop", s.ID, 100)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"balance": bal, "items": rows})
}

// captainLedger: GET /v1/me/captain/ledger — earnings and cash held, as one balance.
func (a *App) captainLedger(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	if _, err := a.approvedCaptain(ctx, a.db, me); err != nil {
		return err
	}
	bal, rows, err := a.ledgerOf(ctx, "captain", me.ID, 100)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"balance": bal, "items": rows})
}

var captainRefRe = regexp.MustCompile(`(?i)^\s*CPT\s*-?\s*(\d{4,7})\s*$`)

// ledgerParty resolves a shop code (G-1001) or a captain number (CPT-1001) to the ledger party.
func ledgerParty(ctx context.Context, q queryer, raw string) (party string, id int64, label, name string, err error) {
	if m := captainRefRe.FindStringSubmatch(raw); m != nil {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		err = q.QueryRowContext(ctx, `SELECT c.user_id, u.name FROM captains c JOIN users u ON u.id = c.user_id WHERE c.number = $1`, n).Scan(&id, &name)
		label = fmt.Sprintf("CPT-%d", n)
		party = "captain"
	} else if code, no, _ := parseShopCode(raw); code != "" {
		err = q.QueryRowContext(ctx, `SELECT id, name FROM shops WHERE shop_no = $1 AND shop_type || '-' || shop_no = $2`, no, code).Scan(&id, &name)
		label, party = code, "shop"
	} else {
		return "", 0, "", "", errf(http.StatusNotFound, "no_party", "Enter a shop code like G-1001 or a captain number like CPT-1001.")
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, "", "", errf(http.StatusNotFound, "no_party", fmt.Sprintf("Nobody has the code %s.", label))
	}
	return party, id, label, name, err
}

// adminLedger: GET /v1/admin/ledger — every shop and captain with a balance, largest first.
func (a *App) adminLedger(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_finance"); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT l.party, sum(l.amount),
			CASE WHEN l.party = 'shop' THEN (SELECT s.shop_type || '-' || s.shop_no FROM shops s WHERE s.id = l.party_id)
			     ELSE (SELECT 'CPT-' || c.number FROM captains c WHERE c.user_id = l.party_id) END,
			CASE WHEN l.party = 'shop' THEN (SELECT s.name FROM shops s WHERE s.id = l.party_id)
			     ELSE (SELECT u.name FROM users u WHERE u.id = l.party_id) END
		FROM store_ledger l GROUP BY l.party, l.party_id HAVING sum(l.amount) <> 0 ORDER BY abs(sum(l.amount)) DESC LIMIT 200`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var party string
		var bal int
		var code, name sql.NullString
		if err := rows.Scan(&party, &bal, &code, &name); err != nil {
			return err
		}
		items = append(items, map[string]any{"party": party, "code": code.String, "name": name.String, "balance": bal})
	}
	return ok(w, map[string]any{"items": items})
}

// adminLedgerParty: GET /v1/admin/ledger/{code} — one party's balance and rows.
func (a *App) adminLedgerParty(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_finance"); err != nil {
		return err
	}
	ctx := r.Context()
	party, id, label, name, err := ledgerParty(ctx, a.db, chi.URLParam(r, "code"))
	if err != nil {
		return err
	}
	bal, rows, err := a.ledgerOf(ctx, party, id, 200)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"party": party, "code": label, "name": name, "balance": bal, "items": rows})
}

// adminLedgerSettle: POST /v1/admin/ledger/{code} {direction: paid_to | received_from, amount, note, reason}.
// "paid_to" = NeighborDoor paid the party (−amount); "received_from" = the party paid NeighborDoor (+amount).
func (a *App) adminLedgerSettle(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_finance"); err != nil {
		return err
	}
	var in struct {
		Direction string `json:"direction"`
		Amount    int    `json:"amount"`
		Note      string `json:"note"`
		Reason    string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	note := clean(in.Note, 200)
	switch {
	case in.Direction != "paid_to" && in.Direction != "received_from":
		return badRequest("Say whether NeighborDoor paid them or received money from them.")
	case in.Amount < 1 || in.Amount > 1000000:
		return badRequest("Enter an amount between ₹1 and ₹10,00,000.")
	case len([]rune(note)) < 3:
		return badRequest("Add the payment reference (UPI ref, cash receipt…).")
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow(fmt.Sprintf("admin-ledger:%d", me.ID), 30, 60) {
		return errRate
	}
	tx, err := a.begin(ctx, "admin")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_finance"); err != nil {
		return err
	}
	party, id, label, _, err := ledgerParty(ctx, tx, chi.URLParam(r, "code"))
	if err != nil {
		return err
	}
	amount := in.Amount
	if in.Direction == "paid_to" {
		amount = -amount
	}
	// one settlement at a time per party, so two staff can't record the same payment twice unseen
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('ledger:' || $1 || ':' || $2::text))`, party, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO store_ledger (party, party_id, kind, amount, note, actor_id) VALUES ($1, $2, 'settlement', $3, $4, $5)`,
		party, id, amount, note, me.ID); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "ledger.settle", label, map[string]any{"reason": reason, "direction": in.Direction, "amount": in.Amount, "note": note}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	bal, rows, err := a.ledgerOf(ctx, party, id, 200)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"party": party, "code": label, "balance": bal, "items": rows})
}

// ---------- admin: store orders ----------

// adminJSON: the order for staff. NeighborDoor's money split (shops' share, margin, rider fee) only for finance.
func (o *storeOrderRow) adminJSON(ctx context.Context, a *App, finance bool) map[string]any {
	m := a.storeOrderCustomerJSON(ctx, o)
	delete(m, "otp")
	m["customer"] = map[string]any{"name": o.CustomerName}
	if finance {
		m["shopsShare"], m["margin"], m["riderFee"] = o.ShopsShare, o.Margin, o.RiderFee
	}
	return m
}

// adminStoreOrders: GET /v1/admin/store-orders?open=1 — newest first, with each order's bags. Operations and
// support see the orders (view_orders); finance sees them too, to mark UPI received, plus the money split.
func (a *App) adminStoreOrders(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	finance := a.hasAdminPermission(me, "view_finance")
	if !finance {
		if err := a.requireAdminPermission(r, "view_orders"); err != nil {
			return err
		}
	}
	ctx := r.Context()
	open := r.URL.Query().Get("open") == "1"
	rows, err := a.db.QueryContext(ctx, `SELECT id FROM store_orders WHERE ($1 = false OR closed_at IS NULL) ORDER BY id DESC LIMIT 100`, open)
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
	if err := rows.Err(); err != nil {
		return err
	}
	items := []map[string]any{}
	for _, id := range ids {
		o, err := a.loadStoreOrder(ctx, a.db, id, false)
		if err != nil {
			return err
		}
		m := o.adminJSON(ctx, a, finance)
		bags, err := a.jobBags(ctx, a.db, o.ID)
		if err != nil {
			return err
		}
		list := []map[string]any{}
		for _, b := range bags {
			list = append(list, map[string]any{"shop": b.ShopCode, "name": b.ShopName, "status": b.Status, "items": b.Items})
		}
		m["bags"] = list
		var job sql.NullString
		if err := a.db.QueryRowContext(ctx, `SELECT status FROM delivery_jobs WHERE order_id = $1`, o.ID).Scan(&job); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		m["job"] = job.String
		items = append(items, m)
	}
	return ok(w, map[string]any{"items": items})
}

// adminStoreOrderAction: POST /v1/admin/store-orders/{ref} {action: cancel | paid, reason}.
func (a *App) adminStoreOrderAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	perm := map[string]string{"cancel": "manage_orders", "paid": "manage_finance"}[in.Action]
	if perm == "" {
		return badRequest("Unknown action.")
	}
	if err := a.requireAdminPermission(r, perm); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "admin")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, perm); err != nil {
		return err
	}
	o, err := a.storeOrderByRef(ctx, tx, chi.URLParam(r, "ref"), true)
	if err != nil {
		return err
	}
	switch in.Action {
	case "cancel":
		var collected bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM store_bags WHERE order_id = $1 AND status = 'picked')`, o.ID).Scan(&collected); err != nil {
			return err
		}
		if !o.open() || o.Status == "picked" || collected {
			return conflict("too_late", "The captain already has this order, or it is finished. It can't be cancelled now.")
		}
		if o.PayState == "paid" {
			return conflict("paid", "This order is already paid, so it can't be cancelled here. Refund the customer first, then message Support.")
		}
		// the staff reason stays in the audit log; the customer gets a plain message
		if err := a.closeStoreOrder(ctx, tx, o, "admin", "NeighborDoor cancelled this order. You won't be charged."); err != nil {
			return err
		}
	case "paid":
		if o.PayMethod != "upi" || o.PayState == "paid" || o.Status == "cancelled" {
			return conflict("wrong_step", "Only an unpaid UPI order can be marked as paid.")
		}
		if o.Status == "placed" || o.Status == "packing" {
			// a shop can still drop items and lower the bill; take the money once the bill is final
			return conflict("bill_open", "Mark the UPI payment once every shop has packed. The bill can still change until then.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE store_orders SET payment_state = 'paid', paid_at = now(), updated_at = now() WHERE id = $1`, o.ID); err != nil {
			return err
		}
	}
	if err := a.auditTx(r, tx, "store_order."+in.Action, o.ref(), map[string]any{"reason": reason, "status": o.Status, "total": o.Total}); err != nil {
		return err
	}
	if o, err = a.loadStoreOrder(ctx, tx, o.ID, false); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.storeOrderChanged(ctx, o)
	return ok(w, o.adminJSON(ctx, a, a.hasAdminPermission(currentUser(r), "view_finance")))
}
