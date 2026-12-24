package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Creator attribution and payouts for verified customer reels and dish/restaurant share links.
// Commissions are carved out of NeighborDoor's own commission (never from the restaurant's food price),
// posted to food_ledger on delivery, and unlocked from `pending_restaurant_payout` to `eligible` only
// after finance marks that restaurant's delivered orders paid out.

var refCodeRe = regexp.MustCompile(`^[a-z2-7]{8,16}$`)

const refCodeAlphabet = "abcdefghijklmnopqrstuvwxyz234567"

func newRefCode() string {
	var buf [10]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic(err)
	}
	out := make([]byte, len(buf))
	for i, b := range buf {
		out[i] = refCodeAlphabet[int(b)%len(refCodeAlphabet)]
	}
	return string(out)
}

func (a *App) ensureRefCode(ctx context.Context, userID int64) (string, error) {
	var code sql.NullString
	if err := a.db.QueryRowContext(ctx, `SELECT ref_code FROM users WHERE id = $1`, userID).Scan(&code); err != nil {
		return "", err
	}
	if code.Valid && code.String != "" {
		return code.String, nil
	}
	for i := 0; i < 5; i++ {
		cand := newRefCode()
		if _, err := a.db.ExecContext(ctx, `UPDATE users SET ref_code = $2 WHERE id = $1 AND ref_code IS NULL`, userID, cand); err != nil {
			continue
		}
		if err := a.db.QueryRowContext(ctx, `SELECT ref_code FROM users WHERE id = $1`, userID).Scan(&code); err != nil {
			return "", err
		}
		if code.Valid && code.String != "" {
			return code.String, nil
		}
	}
	return "", errors.New("could not assign referral code")
}

// resolveOrderAttributionTx checks an optional sourceReelId or shareRef inside the order transaction.
// Invalid, self-referred, restaurant-promo, or staff-referred links silently drop attribution so a
// customer's checkout is never blocked by a stale or disallowed referral link.
func resolveOrderAttributionTx(ctx context.Context, tx *sql.Tx, buyerID, restID int64, sourceReelID, shareRef, shareKind string) (reelID, shareUserID sql.NullInt64, kind string, err error) {
	if s := strings.TrimSpace(sourceReelID); s != "" {
		var rid, authorID int64
		err = tx.QueryRowContext(ctx, `SELECT x.id, x.user_id FROM reels x
			WHERE x.public_id = $1 AND x.status = 'live' AND x.source = 'customer' AND x.restaurant_id = $2
			  AND x.user_id <> $3
			  AND NOT EXISTS (SELECT 1 FROM restaurant_staff rs WHERE rs.restaurant_id = $2 AND rs.user_id = x.user_id)`,
			s, restID, buyerID).Scan(&rid, &authorID)
		if errors.Is(err, sql.ErrNoRows) {
			return reelID, shareUserID, "", nil
		}
		if err != nil {
			return reelID, shareUserID, "", err
		}
		return sql.NullInt64{Int64: rid, Valid: true}, shareUserID, "reel", nil
	}
	ref := strings.ToLower(strings.TrimSpace(shareRef))
	sk := strings.ToLower(strings.TrimSpace(shareKind))
	if ref != "" && refCodeRe.MatchString(ref) && (sk == "dish" || sk == "restaurant") {
		var uid int64
		err = tx.QueryRowContext(ctx, `SELECT u.id FROM users u
			WHERE u.ref_code = $1 AND u.id <> $2 AND NOT u.paused
			  AND NOT EXISTS (SELECT 1 FROM restaurant_staff rs WHERE rs.restaurant_id = $3 AND rs.user_id = u.id)`,
			ref, buyerID, restID).Scan(&uid)
		if errors.Is(err, sql.ErrNoRows) {
			return reelID, shareUserID, "", nil
		}
		if err != nil {
			return reelID, shareUserID, "", err
		}
		return reelID, sql.NullInt64{Int64: uid, Valid: true}, sk, nil
	}
	return reelID, shareUserID, "", nil
}

// creatorForOrderTx returns who earned the creator share on a delivered order, the ledger kind,
// the commission source label, and the optional reel DB id.
func creatorForOrderTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow) (creatorID *int64, ledgerKind, source string, reelID *int64, err error) {
	if o.SourceReelID.Valid {
		var uid int64
		err = tx.QueryRowContext(ctx, `SELECT x.user_id FROM reels x
			WHERE x.id = $1 AND x.source = 'customer' AND x.user_id <> $2`, o.SourceReelID.Int64, o.CustomerID).Scan(&uid)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", "", nil, nil
		}
		if err != nil {
			return nil, "", "", nil, err
		}
		rid := o.SourceReelID.Int64
		return &uid, "reel_share", "reel", &rid, nil
	}
	if o.SourceShareUserID.Valid && o.SourceShareUserID.Int64 != o.CustomerID {
		uid := o.SourceShareUserID.Int64
		switch o.SourceShareKind {
		case "dish":
			return &uid, "share_commission", "share_dish", nil, nil
		case "restaurant":
			return &uid, "share_commission", "share_restaurant", nil, nil
		}
	}
	return nil, "", "", nil, nil
}

// GET /v1/food/me/commissions?after=: the signed-in user's share link code and Commission Earned history.
func (a *App) foodMyCommissions(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("fcomm:"+me.PublicID, 30, 60) {
		return errRate
	}
	ctx := r.Context()
	refCode, err := a.ensureRefCode(ctx, me.ID)
	if err != nil {
		return err
	}
	var pending, eligible, paid int64
	if err := a.db.QueryRowContext(ctx, `SELECT
			COALESCE(sum(amount_paise) FILTER (WHERE status = 'pending_restaurant_payout'), 0),
			COALESCE(sum(amount_paise) FILTER (WHERE status = 'eligible'), 0),
			COALESCE(sum(amount_paise) FILTER (WHERE status = 'paid'), 0)
		FROM creator_commissions WHERE creator_id = $1`, me.ID).Scan(&pending, &eligible, &paid); err != nil {
		return err
	}
	var after int64
	if s := r.URL.Query().Get("after"); s != "" {
		n, convErr := strconv.ParseInt(s, 10, 64)
		if convErr != nil || n < 1 {
			return badRequest("Invalid page link.")
		}
		after = n
	}
	const page = 30
	rows, err := a.db.QueryContext(ctx, `SELECT c.id, o.number, r.name, c.source, c.amount_paise, c.status,
			c.restaurant_paid_out_at, c.paid_at, c.created_at
		FROM creator_commissions c
		JOIN food_orders o ON o.id = c.order_id
		JOIN restaurants r ON r.id = c.restaurant_id
		WHERE c.creator_id = $1 AND ($2 = 0 OR c.id < $2)
		ORDER BY c.id DESC LIMIT $3`, me.ID, after, page+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	next := ""
	for rows.Next() {
		var id, orderNo, amount int64
		var restName, source, status string
		var restPaid, paidAt sql.NullTime
		var createdAt time.Time
		if err := rows.Scan(&id, &orderNo, &restName, &source, &amount, &status, &restPaid, &paidAt, &createdAt); err != nil {
			return err
		}
		if len(items) == page {
			next = items[len(items)-1]["id"].(string)
			break
		}
		items = append(items, map[string]any{
			"id": strconv.FormatInt(id, 10), "orderRef": fmt.Sprintf("ND-%d", orderNo),
			"restaurantName": restName, "source": source, "amountPaise": amount, "status": status,
			"restaurantPaidOutAt": nullTime(restPaid), "paidAt": nullTime(paidAt),
			"createdAt": createdAt.UTC().Format(time.RFC3339),
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{
		"refCode": refCode, "pendingPaise": pending, "eligiblePaise": eligible, "paidPaise": paid,
		"items": items, "next": next,
	})
}

// POST /v1/admin/food/restaurants/{id}/payout {reason}: records that delivered unpaid orders for this
// restaurant have been paid out, unlocking linked creator commissions from pending_restaurant_payout to eligible.
func (a *App) adminRestaurantPayout(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_restaurants")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	restPID := chi.URLParam(r, "id")
	var restID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM restaurants WHERE public_id = $1 FOR UPDATE`, restPID).Scan(&restID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE food_orders SET restaurant_paid_out_at = now(), updated_at = now()
		WHERE restaurant_id = $1 AND status = 'delivered' AND restaurant_paid_out_at IS NULL`, restID)
	if err != nil {
		return err
	}
	ordersMarked, _ := res.RowsAffected()
	var unlocked int64
	var unlockedPaise int64
	if err := tx.QueryRowContext(ctx, `WITH upd AS (
		UPDATE creator_commissions c
		SET status = 'eligible', restaurant_paid_out_at = now(), updated_at = now()
		FROM food_orders o
		WHERE c.order_id = o.id AND o.restaurant_id = $1 AND o.restaurant_paid_out_at IS NOT NULL
		  AND c.status = 'pending_restaurant_payout'
		RETURNING c.amount_paise
	) SELECT count(*), COALESCE(sum(amount_paise), 0) FROM upd`, restID).Scan(&unlocked, &unlockedPaise); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.restaurant.payout", restPID, map[string]any{
		"ordersMarked": ordersMarked, "commissionsUnlocked": unlocked, "unlockedPaise": unlockedPaise, "reason": reason,
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"ordersMarked": ordersMarked, "commissionsUnlocked": unlocked, "unlockedPaise": unlockedPaise})
}

// POST /v1/admin/food/commissions/{id}/paid {reason}: marks an eligible creator commission as paid.
func (a *App) adminMarkCommissionPaid(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	commID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || commID < 1 {
		return errNotFound
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_restaurants")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	var amount int64
	if err := tx.QueryRowContext(ctx, `SELECT status, amount_paise FROM creator_commissions WHERE id = $1 FOR UPDATE`, commID).Scan(&status, &amount); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	if status != "eligible" {
		return conflict("not_eligible", "This commission cannot be paid until the restaurant payout is completed.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE creator_commissions SET status = 'paid', paid_at = now(), paid_by = $2, updated_at = now() WHERE id = $1`,
		commID, currentUser(r).ID); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.commission.paid", strconv.FormatInt(commID, 10), map[string]any{"amountPaise": amount, "reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"id": strconv.FormatInt(commID, 10), "status": "paid"})
}

// GET /f/d/{dishId}?ref=... and GET /f/r/{restId}?ref=...: safe public preview pages for shared food links.
func (a *App) foodShareDishPage(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Content-Type", "text/html; charset=utf-8")
	var name, restName, portion string
	var price int64
	err := a.db.QueryRowContext(r.Context(), `SELECT i.name, r.name, i.portion, i.price_paise
		FROM menu_items i JOIN restaurants r ON r.id = i.restaurant_id
		WHERE i.public_id = $1 AND i.archived_at IS NULL AND r.status = 'live' AND r.archived_at IS NULL`,
		chi.URLParam(r, "id")).Scan(&name, &restName, &portion, &price)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, foodShareHTML("Dish not found", "<h1>Dish not found</h1><p>This dish is no longer available on NeighborDoor.</p>"))
		return
	}
	sub := restName
	if portion != "" {
		sub += " · " + portion
	}
	body := fmt.Sprintf(`<h1>%s</h1><p>%s</p><p class="price">%s</p><p class="muted">Open the NeighborDoor app to order this dish.</p>`,
		html.EscapeString(name), html.EscapeString(sub), html.EscapeString(paiseText(price)))
	fmt.Fprint(w, foodShareHTML(name+" · NeighborDoor", body))
}

func (a *App) foodShareRestaurantPage(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Content-Type", "text/html; charset=utf-8")
	var name, address, bestFor string
	err := a.db.QueryRowContext(r.Context(), `SELECT name, address, COALESCE(best_for, '')
		FROM restaurants WHERE public_id = $1 AND status = 'live' AND archived_at IS NULL`,
		chi.URLParam(r, "id")).Scan(&name, &address, &bestFor)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, foodShareHTML("Restaurant not found", "<h1>Restaurant not found</h1><p>This restaurant is no longer on NeighborDoor.</p>"))
		return
	}
	sub := address
	if bestFor != "" {
		sub = "Best for " + bestFor
	}
	body := fmt.Sprintf(`<h1>%s</h1><p>%s</p><p class="muted">Open the NeighborDoor app to browse the menu and order.</p>`,
		html.EscapeString(name), html.EscapeString(sub))
	fmt.Fprint(w, foodShareHTML(name+" · NeighborDoor", body))
}

func foodShareHTML(title, body string) string {
	return fmt.Sprintf(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex"><title>%s</title><style>
:root{--bg:#f7f6f2;--ink:#161616;--muted:#6b6b6b;--accent:#1147c5}
@media (prefers-color-scheme:dark){:root{--bg:#101216;--ink:#f1f1ee;--muted:#a3a6ad;--accent:#7fa2ff}}
body{margin:0;background:var(--bg);color:var(--ink);font:17px/1.5 system-ui,sans-serif;display:grid;place-items:center;min-height:100vh}
main{max-width:420px;padding:32px 20px;text-align:center}h1{font-size:1.6rem;margin:0 0 8px}.price{font-size:1.4rem;font-weight:800;color:var(--accent)}.muted{color:var(--muted);font-size:.9rem}
</style></head><body><main>%s</main></body></html>`, html.EscapeString(title), body)
}
