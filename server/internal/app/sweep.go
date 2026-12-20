package app

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// ---------- requests that nobody took in time ----------
//
// A bike, food or rent request stays up for 30 minutes (rent: the "need it within" time the person
// picked). When a neighbor accepts it, it stays at least 15 more minutes so the poster can confirm.
// If nobody is confirmed by then, the server closes it: it disappears for everyone, the offers on it
// are removed, and the poster keeps it in their history (with "Post again"). Expired requests are
// deleted for good after 90 days, so the tables stay small.

const (
	requestWindow   = 30 * time.Minute
	offerGrace      = 15 * time.Minute
	expiredKeepDays = 90
)

// rentNeed: "I need it within…" for rent requests; the request lasts that long.
var rentNeed = map[string]time.Duration{"30 min": 30 * time.Minute, "1 hour": time.Hour, "2 hours": 2 * time.Hour, "3 hours": 3 * time.Hour}

// isRequest is true for the kinds that expire when nobody takes them.
func isRequest(kind string) bool { return kind == "bike" || kind == "food" || kind == "rent" }

// requestTTL is how long a new request stays up.
func requestTTL(kind, need string) time.Duration {
	if kind == "rent" {
		if d, ok := rentNeed[need]; ok {
			return d
		}
	}
	return requestWindow
}

func interval(d time.Duration) string { return fmt.Sprintf("%d seconds", int(d.Seconds())) }

// sweeper closes expired requests every 30 seconds and clears old ones once an hour.
func (a *App) sweeper(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	lastPurge := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if n, err := a.expireRequests(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("request sweep failed", "err", err)
		} else if n > 0 {
			slog.Info("requests expired", "n", n)
		}
		if err := a.closeOldRides(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("ride sweep failed", "err", err)
		}
		if err := a.reofferJobs(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("job re-offer failed", "err", err)
		}
		if err := a.expireStoreBags(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("store bag sweep failed", "err", err)
		}
		a.sweepFoodOrders(ctx)
		a.sweepReels(ctx)
		if time.Since(lastPurge) > time.Hour {
			lastPurge = time.Now()
			if _, err := a.db.ExecContext(ctx, `WITH s AS (DELETE FROM sessions WHERE expires_at < now() OR revoked_at < now() - interval '7 days') DELETE FROM login_tickets WHERE expires_at < now()`); err != nil && ctx.Err() == nil {
				slog.Warn("session purge failed", "err", err)
			}
			a.purgePushDevices(ctx)
			a.purgeRiderTrack(ctx)
			if _, err := a.db.ExecContext(ctx, `DELETE FROM posts WHERE id IN (SELECT id FROM posts WHERE expired_at < now() - $1::interval LIMIT 2000)`,
				fmt.Sprintf("%d days", expiredKeepDays)); err != nil && ctx.Err() == nil {
				slog.Warn("expired purge failed", "err", err)
			}
		}
	}
}

// expireRequests closes requests whose time ran out. Safe to run on several servers at once.
func (a *App) expireRequests(ctx context.Context) (int, error) {
	tx, err := a.begin(ctx, "sweep")
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		UPDATE posts SET status = 'closed', expired_at = now(), updated_at = now()
		WHERE id IN (SELECT id FROM posts WHERE status = 'open' AND kind IN ('bike', 'food', 'rent') AND expires_at <= now()
		             ORDER BY expires_at LIMIT 500 FOR UPDATE SKIP LOCKED)
		RETURNING id, public_id, user_id`)
	if err != nil {
		return 0, err
	}
	type gone struct {
		id    int64
		pub   string
		users []int64
	}
	var list []*gone
	byID := map[int64]*gone{}
	for rows.Next() {
		g := &gone{}
		var owner int64
		if err := rows.Scan(&g.id, &g.pub, &owner); err != nil {
			rows.Close()
			return 0, err
		}
		g.users = []int64{owner}
		list, byID[g.id] = append(list, g), g
	}
	rows.Close()
	if len(list) == 0 {
		return 0, tx.Commit()
	}
	ids := make([]int64, len(list))
	for i, g := range list {
		ids[i] = g.id
	}
	// the offers on them aren't needed any more; tell those neighbors it's gone
	rows, err = tx.QueryContext(ctx, `DELETE FROM offers WHERE post_id = ANY($1) RETURNING post_id, user_id`, pq.Array(ids))
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var pid, uid int64
		if rows.Scan(&pid, &uid) == nil {
			byID[pid].users = append(byID[pid].users, uid)
		}
	}
	rows.Close()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	for _, g := range list {
		a.publish(ctx, event{Type: "changed", Post: g.pub, Users: g.users})
	}
	return len(list), nil
}

// POST /v1/posts/{id}/repost: post an expired request again, as a fresh one.
func (a *App) repost(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	pub := chi.URLParam(r, "id")
	if !publicIDRe.MatchString(pub) {
		return errNotFound
	}
	var id, owner int64
	var kind, need string
	var expiredAt sql.NullTime
	err := a.db.QueryRowContext(ctx, `SELECT id, user_id, kind, COALESCE(extra->>'need', ''), expired_at FROM posts WHERE public_id = $1`, pub).Scan(&id, &owner, &kind, &need, &expiredAt)
	if err == sql.ErrNoRows || (err == nil && owner != u.ID) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	var seg bool
	_ = a.db.QueryRowContext(ctx, `SELECT extra ? 'seg' FROM posts WHERE id = $1`, id).Scan(&seg)
	if seg {
		return badRequest("Search again in Segmented ride to book this journey.")
	}
	if !isRequest(kind) || !expiredAt.Valid {
		return badRequest("Only a request that nobody took can be posted again.")
	}
	var open int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE user_id = $1 AND kind = $2 AND status = 'open' AND expires_at > now()`, u.ID, kind).Scan(&open); err != nil {
		return err
	}
	if open >= MaxOpenPerKind {
		return conflict("limit", fmt.Sprintf("You already have %d open requests here. Remove one first.", MaxOpenPerKind))
	}
	if !a.rl.allow(fmt.Sprintf("post:%d", u.ID), 1, 7.5) {
		return errRate
	}
	np := newPublicID('p')
	var nid int64
	err = a.db.QueryRowContext(ctx, `
		INSERT INTO posts (public_id, user_id, kind, loc, area, title, details, price, extra, drop_info, expires_at)
		SELECT $2, user_id, kind, loc, area, title, details, price, extra, drop_info, now() + $3::interval FROM posts WHERE id = $1
		RETURNING id`, id, np, interval(requestTTL(kind, need))).Scan(&nid)
	if err != nil {
		return err
	}
	a.changed(context.WithoutCancel(ctx), nid, np, true)
	return ok(w, map[string]any{"ok": true, "id": np, "kind": kind})
}

// ---------- careers: "tell me when you hire" ----------

func (a *App) careers(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	if r.Method == http.MethodPut {
		var in struct {
			Notify bool `json:"notify"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if _, err := a.db.ExecContext(ctx, `UPDATE users SET career_notify_at = CASE WHEN $2 THEN COALESCE(career_notify_at, now()) END WHERE id = $1`, u.ID, in.Notify); err != nil {
			return err
		}
	}
	var at sql.NullTime
	if err := a.db.QueryRowContext(ctx, `SELECT career_notify_at FROM users WHERE id = $1`, u.ID).Scan(&at); err != nil {
		return err
	}
	return ok(w, map[string]any{"notify": at.Valid, "since": msOpt(at)})
}
