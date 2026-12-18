package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/lib/pq"
)

// Realtime: every write publishes a small event with Postgres NOTIFY. Each API instance LISTENs
// and forwards it over WebSocket only to the users it concerns (the people in the deal and
// neighbors within 3 km). Clients then refetch their feed. Works across many instances with no
// extra broker; swap for Redis pub/sub if event volume ever outgrows Postgres.

const notifyChannel = "neighbor_events"

type event struct {
	Type  string    `json:"type"`            // changed | message
	Post  string    `json:"post,omitempty"`  // post public id
	Users []int64   `json:"users,omitempty"` // internal user ids to notify; empty with Near = nobody else
	Msg   *msgJSON  `json:"msg,omitempty"`
	Hid   string    `json:"hid,omitempty"`
	Food  string    `json:"food,omitempty"` // food order public id, for type "food" (refetch it) and "food_loc"
	Loc   []float64 `json:"loc,omitempty"`  // the rider's position [lat, lng], for type "food_loc"
}

type Hub struct {
	a     *App
	mu    sync.RWMutex
	conns map[int64]map[*wsConn]struct{}
}

type wsConn struct {
	c      *websocket.Conn
	send   chan []byte
	sess   string        // session token hash
	kicked chan struct{} // closed when this session was ended by a login elsewhere
	once   sync.Once
}

func newHub(a *App) *Hub { return &Hub{a: a, conns: map[int64]map[*wsConn]struct{}{}} }

// publish sends an event to every instance (including this one) through Postgres.
func (a *App) publish(ctx context.Context, ev event) {
	if len(ev.Users) > 2000 {
		ev.Users = ev.Users[:2000]
	}
	b, _ := json.Marshal(ev)
	if len(b) > 7000 { // NOTIFY payload limit is 8000 bytes
		ev.Msg = nil
		b, _ = json.Marshal(ev)
	}
	if _, err := a.db.ExecContext(ctx, `SELECT pg_notify($1, $2)`, notifyChannel, string(b)); err != nil {
		slog.Warn("publish failed", "err", err)
	}
}

// interested returns the users to tell about a change to a post: the poster, helper, people who
// offered or chatted, and (for open posts) users whose current nearby area is within 3 km.
func (a *App) interested(ctx context.Context, postID int64, includeNear bool) []int64 {
	q := `
		SELECT user_id FROM posts WHERE id = $1
		UNION SELECT helper_id FROM posts WHERE id = $1 AND helper_id IS NOT NULL
		UNION SELECT user_id FROM offers WHERE post_id = $1
		UNION SELECT DISTINCT helper_id FROM messages WHERE post_id = $1
		UNION SELECT u.id FROM posts p JOIN users u ON u.public_id = p.extra->>'invite' WHERE p.id = $1 AND p.extra ? 'invite'`
	if includeNear {
		// Keep each spatial lookup indexable instead of wrapping its point in a
		// CASE/COALESCE. Old/absent sessions fall back to the saved profile area.
		q += ` UNION (SELECT s.user_id FROM sessions s, posts p WHERE p.id=$1
			AND s.revoked_at IS NULL AND s.expires_at>now() AND s.nearby_loc IS NOT NULL
			AND (s.nearby_mode='manual' OR s.nearby_observed_at>=now()-interval '30 minutes')
			AND ST_DWithin(s.nearby_loc,p.loc,3000,false) LIMIT 750)
			UNION (SELECT u.id FROM users u, posts p WHERE p.id=$1 AND u.loc IS NOT NULL AND ST_DWithin(u.loc,p.loc,3000,false)
			AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.user_id=u.id AND s.revoked_at IS NULL AND s.expires_at>now()
			  AND s.nearby_loc IS NOT NULL AND (s.nearby_mode='manual' OR s.nearby_observed_at>=now()-interval '30 minutes')) LIMIT 750)`
	}
	rows, err := a.db.QueryContext(ctx, q, postID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func (a *App) changed(ctx context.Context, postID int64, publicID string, near bool) {
	a.publish(ctx, event{Type: "changed", Post: publicID, Users: a.interested(ctx, postID, near)})
}

func (h *Hub) listen(ctx context.Context) {
	for ctx.Err() == nil {
		l := pq.NewListener(h.a.cfg.DatabaseURL, time.Second, 30*time.Second, func(ev pq.ListenerEventType, err error) {
			if err != nil {
				slog.Warn("listener", "event", ev, "err", err)
			}
		})
		err := l.Listen(notifyChannel)
		if err == nil {
			err = l.Listen(pushChannel)
		}
		if err != nil {
			slog.Error("listen failed", "err", err)
			l.Close()
			time.Sleep(2 * time.Second)
			continue
		}
		slog.Info("realtime listener started")
	loop:
		for {
			select {
			case <-ctx.Done():
				l.Close()
				return
			case n := <-l.Notify:
				if n == nil { // reconnected; clients refetch on their own timer
					h.a.kickPush()
					continue
				}
				if n.Channel == pushChannel {
					h.a.kickPush()
					continue
				}
				var ev event
				if json.Unmarshal([]byte(n.Extra), &ev) == nil {
					h.deliver(ev)
				}
			case <-time.After(90 * time.Second):
				if err := l.Ping(); err != nil {
					slog.Warn("listener ping failed", "err", err)
					l.Close()
					break loop
				}
			}
		}
	}
}

func (h *Hub) deliver(ev event) {
	users := ev.Users
	ev.Users = nil
	h.mu.RLock()
	defer h.mu.RUnlock()
	if ev.Type == "kick" { // a new login: end this user's other live connections
		for _, uid := range users {
			for c := range h.conns[uid] {
				if c.sess != ev.Hid {
					c.once.Do(func() { close(c.kicked) })
				}
			}
		}
		return
	}
	b, _ := json.Marshal(ev)
	for _, uid := range users {
		for c := range h.conns[uid] {
			select {
			case c.send <- b:
			default: // slow client: drop; it refetches on reconnect
			}
		}
	}
}

func (h *Hub) add(uid int64, c *wsConn) {
	h.mu.Lock()
	if h.conns[uid] == nil {
		h.conns[uid] = map[*wsConn]struct{}{}
	}
	h.conns[uid][c] = struct{}{}
	h.mu.Unlock()
}

func (h *Hub) remove(uid int64, c *wsConn) {
	h.mu.Lock()
	delete(h.conns[uid], c)
	if len(h.conns[uid]) == 0 {
		delete(h.conns, uid)
	}
	h.mu.Unlock()
}

func (a *App) serveWS(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if !a.originAllowed(r, r.Header.Get("Origin")) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // origin checked above
	if err != nil {
		return
	}
	c.SetReadLimit(1024)
	conn := &wsConn{c: c, send: make(chan []byte, 32), sess: currentSession(r).TokenHash, kicked: make(chan struct{})}
	a.hub.add(u.ID, conn)
	defer a.hub.remove(u.ID, conn)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() { // reader: we only expect pings/close
		defer cancel()
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			c.Close(websocket.StatusNormalClosure, "")
			return
		case <-conn.kicked:
			wctx, wc := context.WithTimeout(ctx, 3*time.Second)
			_ = c.Write(wctx, websocket.MessageText, []byte(`{"type":"signed_out"}`))
			wc()
			c.Close(websocket.StatusPolicyViolation, "logged in on another device")
			return
		case b := <-conn.send:
			wctx, wc := context.WithTimeout(ctx, 10*time.Second)
			err := c.Write(wctx, websocket.MessageText, b)
			wc()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, pc := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(pctx)
			pc()
			if err != nil {
				return
			}
		}
	}
}

// Hijack lets WebSocket upgrades pass through the request-logging wrapper.
func (s *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := s.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, errors.New("hijack not supported")
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (a *App) audit(r *http.Request, action, target string, detail map[string]any) {
	var actor any
	if u := currentUser(r); u != nil {
		actor = u.ID
	}
	if detail == nil {
		detail = map[string]any{}
	}
	b, _ := json.Marshal(detail)
	if _, err := a.db.ExecContext(context.WithoutCancel(r.Context()), `INSERT INTO audit_log (actor_id, action, target, detail) VALUES ($1, $2, $3, $4)`, actor, action, target, string(b)); err != nil {
		slog.Warn("audit failed", "err", err)
	}
}
