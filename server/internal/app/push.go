package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
)

// ---------- Push notifications ----------
//
// Android phones get pop-ups through Firebase Cloud Messaging (FCM); websites through Web Push.
// A change writes rows to push_outbox (chat messages do it with a database trigger, other events
// with enqueuePush). Every API instance is told through Postgres NOTIFY, and one of them claims the
// device deliveries with bounded leases. Provider acceptance followed by a lost response can
// cause a retry, so delivery is at-least-once. Session snapshots isolate private queued messages.

const (
	pushChannel       = "neighbor_push"
	pushMaxDevices    = 5         // per person; the oldest is dropped
	pushMaxAge        = time.Hour // older notifications aren't worth sending any more
	pushBatch         = 8
	pushLease         = 2 * time.Minute
	pushAttemptLimit  = 8
	pushTitleMax      = 60
	pushBodyMax       = 300
	pushBroadcastMax  = 200 // admin announcement text
	pushBroadcastHour = 6   // admin announcements per hour
)

type pushNote struct {
	Kind  string // chat | deal | news
	Title string
	Body  string
	Tag   string
	Data  map[string]string
}

type pushDevice struct {
	ID          int64
	UserID      int64
	Kind        string
	Token       string
	P256dh      string
	Auth        string
	SessionHash string
}

type pushState struct {
	kick    chan struct{}
	sending sync.Mutex
	client  *http.Client
	// webHostOK decides which Web Push services the server may call (tests allow the local fake).
	webHostOK func(host string) bool
	fcm       struct {
		sync.Mutex
		token string
		until time.Time
	}
	vapid struct {
		sync.Mutex
		keys *vapidKeys
	}
}

func newPushState() *pushState {
	return &pushState{
		kick:      make(chan struct{}, 1),
		client:    &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		webHostOK: knownPushService,
	}
}

// knownPushService: browsers' push services. The server only ever posts to these, so a made-up
// "endpoint" can't make it call anything else.
func knownPushService(host string) bool {
	host = strings.ToLower(host)
	for _, s := range []string{"fcm.googleapis.com", "updates.push.services.mozilla.com", "web.push.apple.com"} {
		if host == s {
			return true
		}
	}
	for _, s := range []string{".push.services.mozilla.com", ".notify.windows.com", ".push.apple.com"} {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}

func (a *App) kickPush() {
	select {
	case a.push.kick <- struct{}{}:
	default:
	}
}

// enqueuePush queues a notification for these people (only those with a registered device).
// It never fails the action that caused it: problems are logged.
func (a *App) enqueuePush(ctx context.Context, users []int64, n pushNote) {
	if len(users) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		err = a.enqueuePushTx(ctx, tx, users, n)
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		slog.Warn("push enqueue failed", "err", err)
		return
	}
	a.kickPush()
}

// enqueuePushTx makes non-chat events atomic with their business change. PostgreSQL sends
// NOTIFY only after commit; a rollback leaves neither an alert nor a delivery behind.
func (a *App) enqueuePushTx(ctx context.Context, tx *sql.Tx, users []int64, n pushNote) error {
	if len(users) == 0 {
		return nil
	}
	data, err := json.Marshal(n.Data)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO push_outbox (user_id, kind, title, body, tag, data)
		SELECT DISTINCT d.user_id, $2, $3, $4, $5, $6::jsonb FROM push_devices d
		JOIN sessions s ON s.token_hash = d.session_hash AND s.user_id = d.user_id
		WHERE d.user_id = ANY($1) AND s.revoked_at IS NULL AND s.expires_at > now()`,
		pq.Array(users), n.Kind, clean(n.Title, pushTitleMax), clean(n.Body, pushBodyMax), clean(n.Tag, 120), string(data))
	if err != nil {
		return err
	}
	if k, err := res.RowsAffected(); err != nil {
		return err
	} else if k > 0 {
		_, err = tx.ExecContext(ctx, `SELECT pg_notify($1, '')`, pushChannel)
		return err
	}
	return nil
}

// pusher sends queued notifications whenever told to, and once a minute in case a signal was missed.
func (a *App) pusher(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		a.sendPushes(ctx)
		select {
		case <-ctx.Done():
			return
		case <-a.push.kick:
		case <-t.C:
		}
	}
}

// sendPushes keeps every unacknowledged attempt durable. A batch fits within the parallelism
// limit, so no claimed job waits in memory for its lease to expire.
func (a *App) sendPushes(ctx context.Context) int {
	if !a.push.sending.TryLock() {
		return 0
	}
	defer a.push.sending.Unlock()
	sent := 0
	for ctx.Err() == nil {
		jobs, err := a.claimPushes(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("push claim failed", "err", err)
			}
			return sent
		}
		if len(jobs) == 0 {
			return sent
		}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, j := range jobs {
			wg.Add(1)
			go func(j queuedPush) {
				defer wg.Done()
				attemptCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
				defer cancel()
				var live bool
				err := a.db.QueryRowContext(attemptCtx, `SELECT EXISTS (
					SELECT 1 FROM push_devices d JOIN sessions s ON s.token_hash = d.session_hash
					WHERE d.id = $1 AND d.user_id = $2 AND d.session_hash = $3
					AND s.user_id = d.user_id AND s.revoked_at IS NULL AND s.expires_at > now())`,
					j.device.ID, j.device.UserID, j.device.SessionHash).Scan(&live)
				ok, gone := false, false
				retryAfter := time.Duration(0)
				if err == nil && live {
					ok, gone, retryAfter = a.deliverPush(attemptCtx, j.device, j.pushNote)
				}
				finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer finishCancel()
				if err := a.finishPush(finishCtx, j, ok || gone || (err == nil && !live), gone, retryAfter); err != nil {
					slog.Warn("push acknowledgement failed", "delivery", j.id, "err", err)
				}
				if ok {
					mu.Lock()
					sent++
					mu.Unlock()
				}
			}(j)
		}
		wg.Wait()
	}
	return sent
}

type queuedPush struct {
	pushNote
	id      int64
	attempt int
	device  pushDevice
}

func (a *App) claimPushes(ctx context.Context) ([]queuedPush, error) {
	_, err := a.db.ExecContext(ctx, `DELETE FROM push_deliveries q USING push_outbox o
		WHERE q.outbox_id = o.id AND (o.created_at <= now() - interval '1 hour'
		OR NOT EXISTS (SELECT 1 FROM push_devices d JOIN sessions s ON s.token_hash = d.session_hash
		WHERE d.id = q.device_id AND d.user_id = o.user_id AND d.session_hash = q.session_hash
		AND s.user_id = d.user_id AND s.revoked_at IS NULL AND s.expires_at > now()))`)
	if err != nil {
		return nil, err
	}
	_, err = a.db.ExecContext(ctx, `DELETE FROM push_outbox o WHERE NOT EXISTS
		(SELECT 1 FROM push_deliveries q WHERE q.outbox_id = o.id)`)
	if err != nil {
		return nil, err
	}
	rows, err := a.db.QueryContext(ctx, `WITH claimed AS (
		UPDATE push_deliveries q SET attempts = q.attempts + 1, lease_until = now() + $2 * interval '1 second'
		WHERE q.id IN (SELECT id FROM push_deliveries WHERE next_attempt_at <= now()
		AND (lease_until IS NULL OR lease_until <= now()) AND attempts < $3
		ORDER BY next_attempt_at, id LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING q.*)
		SELECT q.id, q.attempts, d.id, d.user_id, d.kind, d.token, d.p256dh, d.auth, q.session_hash,
		o.kind, o.title, o.body, o.tag, o.data, u.public_id
		FROM claimed q JOIN push_outbox o ON o.id = q.outbox_id
		JOIN push_devices d ON d.id = q.device_id JOIN users u ON u.id = o.user_id`,
		pushBatch, int(pushLease.Seconds()), pushAttemptLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []queuedPush
	for rows.Next() {
		var q queuedPush
		var data []byte
		var recipient string
		if err := rows.Scan(&q.id, &q.attempt, &q.device.ID, &q.device.UserID, &q.device.Kind,
			&q.device.Token, &q.device.P256dh, &q.device.Auth, &q.device.SessionHash,
			&q.Kind, &q.Title, &q.Body, &q.Tag, &data, &recipient); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &q.Data); err != nil {
			return nil, err
		}
		if q.Data == nil {
			q.Data = map[string]string{}
		}
		q.Data["recipient"] = recipient
		out = append(out, q)
	}
	return out, rows.Err()
}

func pushRetryDelay(attempt int, deliveryID int64) time.Duration {
	base := min(60<<min(max(attempt-1, 0), 4), 15*60)
	return time.Duration(base+int(deliveryID%17)) * time.Second
}

func (a *App) finishPush(ctx context.Context, q queuedPush, complete, gone bool, retryAfter time.Duration) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current int
	if err := tx.QueryRowContext(ctx, `SELECT attempts FROM push_deliveries WHERE id = $1 FOR UPDATE`, q.id).Scan(&current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if current != q.attempt {
		return nil
	}
	if complete {
		_, err = tx.ExecContext(ctx, `DELETE FROM push_deliveries WHERE id = $1`, q.id)
	} else {
		delay := min(max(pushRetryDelay(q.attempt, q.id), retryAfter), pushMaxAge)
		_, err = tx.ExecContext(ctx, `UPDATE push_deliveries SET lease_until = NULL,
			next_attempt_at = now() + $2 * interval '1 second' WHERE id = $1`, q.id, int(delay.Seconds()))
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Release the delivery lock before the device's cascading delete: several failed alerts
	// for one device must not lock each other's delivery rows in opposite order.
	if gone {
		_, err = a.db.ExecContext(ctx, `DELETE FROM push_devices WHERE id = $1 AND session_hash = $2 AND token = $3`, q.device.ID, q.device.SessionHash, q.device.Token)
	}
	return err
}

// deliverPush sends one notification to one device. gone=true means the device unsubscribed.
func (a *App) deliverPush(ctx context.Context, d pushDevice, n pushNote) (ok, gone bool, retryAfter time.Duration) {
	var err error
	switch d.Kind {
	case "fcm":
		if a.cfg.FCM == nil {
			return false, false, 0
		}
		gone, err = a.sendFCM(ctx, d.Token, n)
	case "web":
		gone, err = a.sendWebPush(ctx, d, n)
	default:
		return false, true, 0
	}
	if err != nil {
		slog.Warn("push failed", "kind", d.Kind, "err", err)
		var provider *pushProviderError
		if errors.As(err, &provider) {
			retryAfter = provider.retryAfter
		}
		return false, gone, retryAfter
	}
	return !gone, gone, 0
}

// ---------- endpoints ----------

var fcmTokenRe = regexp.MustCompile(`^[A-Za-z0-9_:.\-]+$`)

// GET /v1/push/config: what this server can do. webKey is the Web Push (VAPID) public key.
func (a *App) pushConfig(w http.ResponseWriter, r *http.Request) error {
	keys, err := a.vapidKeys(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"android": a.cfg.FCM != nil, "webKey": keys.publicB64})
}

// PUT /v1/push/device {kind: fcm, token} | {kind: web, token: endpoint, p256dh, auth}:
// this phone or browser wants notifications for the logged-in person.
func (a *App) putPushDevice(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Kind    string `json:"kind"`
		Token   string `json:"token"`
		P256dh  string `json:"p256dh"`
		Auth    string `json:"auth"`
		Replace bool   `json:"replace"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u, s := r.Context(), currentUser(r), currentSession(r)
	if s == nil {
		return errUnauthorized
	}
	if !a.rl.allow(fmt.Sprintf("pushdev:%d", u.ID), 6, 12) {
		return errRate
	}
	switch in.Kind {
	case "fcm":
		if a.cfg.FCM == nil {
			return errf(http.StatusServiceUnavailable, "push_unavailable", "Phone notifications are being set up. Please try again later.")
		}
		if len(in.Token) < 20 || len(in.Token) > 4096 || !fcmTokenRe.MatchString(in.Token) {
			return badRequest("This phone couldn't be registered for notifications.")
		}
		in.P256dh, in.Auth = "", ""
	case "web":
		e, err := url.Parse(in.Token)
		if err != nil || e.Scheme != "https" || e.User != nil || len(in.Token) > 1000 || !a.push.webHostOK(e.Host) {
			return badRequest("This browser's notification service isn't supported.")
		}
		k, err1 := base64.RawURLEncoding.DecodeString(strings.TrimRight(in.P256dh, "="))
		au, err2 := base64.RawURLEncoding.DecodeString(strings.TrimRight(in.Auth, "="))
		if err1 != nil || err2 != nil || len(k) != 65 || k[0] != 4 || len(au) != 16 {
			return badRequest("This browser's notification keys aren't valid.")
		}
	default:
		return badRequest("Unknown device type.")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT revoked_at IS NULL AND expires_at > now() FROM sessions
		WHERE token_hash = $1 AND user_id = $2 FOR UPDATE`, s.TokenHash, u.ID).Scan(&active); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errUnauthorized
		}
		return err
	}
	if !active {
		return errUnauthorized
	}
	var deviceID int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO push_devices (user_id, session_hash, kind, token, p256dh, auth) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (token) DO UPDATE SET user_id = $1, session_hash = $2, kind = $3, p256dh = $5, auth = $6, seen_at = now()
		RETURNING id`, u.ID, s.TokenHash, in.Kind, in.Token, in.P256dh, in.Auth).Scan(&deviceID); err != nil {
		return err
	}
	// Move pending work to a refreshed token for this same login. Different sessions never
	// inherit a previous account/login's messages. Keep the attempt budget and backoff.
	if in.Kind == "fcm" && in.Replace {
		if _, err := tx.ExecContext(ctx, `INSERT INTO push_deliveries
			(outbox_id, device_id, session_hash, attempts, next_attempt_at)
			SELECT q.outbox_id, $2, $1, max(q.attempts), max(q.next_attempt_at)
			FROM push_deliveries q JOIN push_devices d ON d.id = q.device_id
			WHERE d.session_hash = $1 AND q.session_hash = $1 AND d.kind = 'fcm' AND d.id <> $2
			GROUP BY q.outbox_id ON CONFLICT DO NOTHING`, s.TokenHash, deviceID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM push_devices WHERE session_hash = $1
			AND kind = 'fcm' AND id <> $2`, s.TokenHash, deviceID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM push_devices WHERE user_id = $1 AND id NOT IN
			(SELECT id FROM push_devices WHERE user_id = $1 ORDER BY seen_at DESC, id DESC LIMIT $2)`, u.ID, pushMaxDevices); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"on": true})
}

// DELETE /v1/push/device {token} or {all:true}: remove one token, or this login's devices.
func (a *App) deletePushDevice(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"`
		All   bool   `json:"all"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u, s := currentUser(r), currentSession(r)
	if s == nil {
		return errUnauthorized
	}
	if !in.All && in.Token == "" {
		return badRequest("Choose the device to turn off.")
	}
	if _, err := a.db.ExecContext(r.Context(), `DELETE FROM push_devices WHERE user_id = $2
		AND session_hash = $3 AND ($4 OR token = $1)`, in.Token, u.ID, s.TokenHash, in.All); err != nil {
		return err
	}
	return ok(w, map[string]any{"on": false})
}

// POST /v1/admin/push {title, body}: an announcement to everyone who has notifications on.
func (a *App) adminPush(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
		Title  string `json:"title"`
		Body   string `json:"body"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	title, body := clean(in.Title, pushTitleMax), clean(in.Body, pushBroadcastMax)
	if title == "" || body == "" {
		return badRequest("Write a title and a message.")
	}
	if !a.rl.allow(fmt.Sprintf("adminpush:%d", u.ID), pushBroadcastHour, pushBroadcastHour/60.0) {
		return errf(http.StatusTooManyRequests, "rate_limited", "That's a lot of announcements. Try again in a while.")
	}
	data, _ := json.Marshal(map[string]string{"type": "news"})
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_settings"); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO push_outbox (user_id, kind, title, body, tag, data)
		SELECT DISTINCT d.user_id, 'news', $1, $2, 'news', $3::jsonb FROM push_devices d
		JOIN sessions s ON s.token_hash = d.session_hash
		WHERE s.revoked_at IS NULL AND s.expires_at > now()`, title, body, string(data))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if err := a.auditTx(r, tx, "admin.push.broadcast", "", map[string]any{"title": title, "people": n, "reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if n > 0 {
		a.kickPush()
		_, _ = a.db.ExecContext(ctx, `SELECT pg_notify($1, '')`, pushChannel)
	}
	return ok(w, map[string]any{"people": n})
}

// forgetSessionDevices stops notifications for a session that logged out.
func (a *App) forgetSessionDevices(ctx context.Context, tokenHash string) {
	if _, err := a.db.ExecContext(ctx, `DELETE FROM push_devices WHERE session_hash = $1`, tokenHash); err != nil {
		slog.Warn("push device cleanup failed", "err", err)
	}
}

// purgePushDevices drops devices whose session is gone (purged, logged out or replaced) and stale outbox rows.
func (a *App) purgePushDevices(ctx context.Context) {
	if _, err := a.db.ExecContext(ctx, `
		WITH o AS (DELETE FROM push_outbox WHERE created_at < now() - interval '1 day')
		DELETE FROM push_devices d WHERE NOT EXISTS
			(SELECT 1 FROM sessions s WHERE s.token_hash = d.session_hash AND s.revoked_at IS NULL AND s.expires_at > now())`); err != nil && ctx.Err() == nil {
		slog.Warn("push purge failed", "err", err)
	}
}

// pushName is how a person appears in a notification.
func pushName(u *user) string {
	if n := strings.TrimSpace(u.Name); n != "" {
		return n
	}
	return "A neighbor"
}
