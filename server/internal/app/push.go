package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
// rows (FOR UPDATE SKIP LOCKED) and sends them, so nothing goes out twice. Only devices whose login
// session is still live get anything: after logout, or a login on another phone, they go quiet.

const (
	pushChannel       = "neighbor_push"
	pushMaxDevices    = 5         // per person; the oldest is dropped
	pushMaxAge        = time.Hour // older notifications aren't worth sending any more
	pushBatch         = 100
	pushParallel      = 8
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
	ID     int64
	UserID int64
	Kind   string
	Token  string
	P256dh string
	Auth   string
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
	data, _ := json.Marshal(n.Data)
	res, err := a.db.ExecContext(ctx, `
		INSERT INTO push_outbox (user_id, kind, title, body, tag, data)
		SELECT DISTINCT d.user_id, $2, $3, $4, $5, $6::jsonb FROM push_devices d WHERE d.user_id = ANY($1)`,
		pq.Array(users), n.Kind, clean(n.Title, pushTitleMax), clean(n.Body, pushBodyMax), clean(n.Tag, 120), string(data))
	if err != nil {
		slog.Warn("push enqueue failed", "err", err)
		return
	}
	if k, _ := res.RowsAffected(); k > 0 {
		a.kickPush()
		_, _ = a.db.ExecContext(ctx, `SELECT pg_notify($1, '')`, pushChannel) // other instances
	}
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

// sendPushes claims and sends everything in the outbox. It returns how many were delivered.
func (a *App) sendPushes(ctx context.Context) int {
	if !a.push.sending.TryLock() {
		return 0
	}
	defer a.push.sending.Unlock()
	sent := 0
	for ctx.Err() == nil {
		notes, users, err := a.claimPushes(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("push claim failed", "err", err)
			}
			return sent
		}
		if len(notes) == 0 {
			return sent
		}
		devices, err := a.liveDevices(ctx, users)
		if err != nil {
			slog.Warn("push devices failed", "err", err)
			return sent
		}
		type job struct {
			d pushDevice
			n pushNote
		}
		var jobs []job
		for _, n := range notes {
			for _, d := range devices[n.userID] {
				jobs = append(jobs, job{d, n.pushNote})
			}
		}
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, pushParallel)
		for _, j := range jobs {
			wg.Add(1)
			sem <- struct{}{}
			go func(j job) {
				defer wg.Done()
				defer func() { <-sem }()
				ok, gone := a.deliverPush(ctx, j.d, j.n)
				if gone {
					_, _ = a.db.ExecContext(context.WithoutCancel(ctx), `DELETE FROM push_devices WHERE id = $1`, j.d.ID)
				}
				if ok {
					mu.Lock()
					sent++
					mu.Unlock()
				}
			}(j)
		}
		wg.Wait()
		if len(notes) < pushBatch {
			return sent
		}
	}
	return sent
}

type queuedPush struct {
	pushNote
	userID int64
}

func (a *App) claimPushes(ctx context.Context) ([]queuedPush, []int64, error) {
	rows, err := a.db.QueryContext(ctx, `
		DELETE FROM push_outbox WHERE id IN (SELECT id FROM push_outbox ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING user_id, kind, title, body, tag, data, created_at`, pushBatch)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []queuedPush
	seen := map[int64]bool{}
	var users []int64
	for rows.Next() {
		var q queuedPush
		var data []byte
		var at time.Time
		if err := rows.Scan(&q.userID, &q.Kind, &q.Title, &q.Body, &q.Tag, &data, &at); err != nil {
			return nil, nil, err
		}
		if time.Since(at) > pushMaxAge {
			continue
		}
		_ = json.Unmarshal(data, &q.Data)
		out = append(out, q)
		if !seen[q.userID] {
			seen[q.userID] = true
			users = append(users, q.userID)
		}
	}
	return out, users, rows.Err()
}

func (a *App) liveDevices(ctx context.Context, users []int64) (map[int64][]pushDevice, error) {
	out := map[int64][]pushDevice{}
	if len(users) == 0 {
		return out, nil
	}
	rows, err := a.db.QueryContext(ctx, `
		SELECT d.id, d.user_id, d.kind, d.token, d.p256dh, d.auth FROM push_devices d
		JOIN sessions s ON s.token_hash = d.session_hash
		WHERE d.user_id = ANY($1) AND s.revoked_at IS NULL AND s.expires_at > now()`, pq.Array(users))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d pushDevice
		if err := rows.Scan(&d.ID, &d.UserID, &d.Kind, &d.Token, &d.P256dh, &d.Auth); err != nil {
			return nil, err
		}
		out[d.UserID] = append(out[d.UserID], d)
	}
	return out, rows.Err()
}

// deliverPush sends one notification to one device. gone=true means the device unsubscribed.
func (a *App) deliverPush(ctx context.Context, d pushDevice, n pushNote) (ok, gone bool) {
	var err error
	switch d.Kind {
	case "fcm":
		if a.cfg.FCM == nil {
			return false, false
		}
		gone, err = a.sendFCM(ctx, d.Token, n)
	case "web":
		gone, err = a.sendWebPush(ctx, d, n)
	default:
		return false, true
	}
	if err != nil {
		slog.Warn("push failed", "kind", d.Kind, "err", err)
		return false, gone
	}
	return !gone, gone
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
		Kind   string `json:"kind"`
		Token  string `json:"token"`
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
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
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO push_devices (user_id, session_hash, kind, token, p256dh, auth) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (token) DO UPDATE SET user_id = $1, session_hash = $2, kind = $3, p256dh = $5, auth = $6, seen_at = now()`,
		u.ID, s.TokenHash, in.Kind, in.Token, in.P256dh, in.Auth); err != nil {
		return err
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

// DELETE /v1/push/device {token}: stop notifications on this phone or browser.
func (a *App) deletePushDevice(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u := currentUser(r)
	if _, err := a.db.ExecContext(r.Context(), `DELETE FROM push_devices WHERE token = $1 AND user_id = $2`, in.Token, u.ID); err != nil {
		return err
	}
	return ok(w, map[string]any{"on": false})
}

// POST /v1/admin/push {title, body}: an announcement to everyone who has notifications on.
func (a *App) adminPush(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := readJSON(r, &in); err != nil {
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
	res, err := a.db.ExecContext(ctx, `
		INSERT INTO push_outbox (user_id, kind, title, body, tag, data)
		SELECT DISTINCT d.user_id, 'news', $1, $2, 'news', $3::jsonb FROM push_devices d
		JOIN sessions s ON s.token_hash = d.session_hash
		WHERE s.revoked_at IS NULL AND s.expires_at > now()`, title, body, string(data))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		a.kickPush()
		_, _ = a.db.ExecContext(ctx, `SELECT pg_notify($1, '')`, pushChannel)
	}
	a.audit(r, "push_broadcast", "", map[string]any{"title": title, "people": n})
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
