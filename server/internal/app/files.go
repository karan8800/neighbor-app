package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// ---------- files: photos, PDFs (bills) and voice notes ----------
//
// Files are stored in PostgreSQL by default (UPLOAD_STORE=db) so they survive redeploys on hosts
// whose disk is wiped, or on local disk (UPLOAD_STORE=disk). The type is decided by sniffing the
// bytes, never by trusting the browser. Who may open a file is decided per request in getUpload.

type fileRule struct {
	max   int
	label string
}

var fileRules = map[string]fileRule{
	"photo": {4 << 20, "That photo is too big. Pick one under 4 MB."},
	"pdf":   {5 << 20, "That PDF is too big. Pick one under 5 MB."},
	"voice": {2 << 20, "That voice note is too long. Keep it under 2 minutes."},
}

const (
	uploadDailyBytes = 60 << 20 // per person per day; stops one account filling the storage
	voiceMaxSec      = 120
)

var allowedImages = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"}

// sniffFile returns the stored MIME type for the bytes, or "" if they don't match the kind.
func sniffFile(kind string, data []byte) string {
	switch kind {
	case "photo":
		if m := http.DetectContentType(data); allowedImages[m] != "" {
			return m
		}
	case "pdf":
		if bytes.HasPrefix(data, []byte("%PDF-")) {
			return "application/pdf"
		}
	case "voice":
		switch {
		case len(data) > 4 && bytes.Equal(data[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}):
			return "audio/webm"
		case len(data) > 12 && string(data[4:8]) == "ftyp":
			return "audio/mp4"
		case bytes.HasPrefix(data, []byte("OggS")):
			return "audio/ogg"
		}
	}
	return ""
}

// fileKindOf maps a stored MIME type to what the website shows: img, pdf or voice.
func fileKindOf(mime string) string {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return "img"
	case mime == "application/pdf":
		return "pdf"
	case strings.HasPrefix(mime, "audio/"):
		return "voice"
	}
	return ""
}

// cleanFileName keeps a short, safe display name for a document.
func cleanFileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == '"' || r == '<' || r == '>' || r < ' ' {
			return '_'
		}
		return r
	}, filepath.Base(strings.TrimSpace(s)))
	s = clean(strings.TrimSuffix(s, filepath.Ext(s)), 50)
	if s == "" || s == "." || s == "_" {
		s = "document"
	}
	return s + ".pdf"
}

// POST /v1/uploads?kind=photo|pdf|voice[&name=bill.pdf][&dur=12]   body: the raw file
func (a *App) upload(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	q := r.URL.Query()
	kind := q.Get("kind")
	if kind == "" {
		kind = "photo"
	}
	rule, okKind := fileRules[kind]
	if !okKind {
		return badRequest("Pick a photo, a PDF or a voice note.")
	}
	if !a.rl.allow(fmt.Sprintf("upload:%d", u.ID), 16, 30) {
		return errRate
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, int64(rule.max)+1))
	if err != nil {
		return badRequest("Upload failed. Check your connection and try again.")
	}
	if len(data) == 0 {
		return badRequest("That file is empty.")
	}
	if len(data) > rule.max {
		return errf(http.StatusRequestEntityTooLarge, "toolarge", rule.label)
	}
	mime := sniffFile(kind, data)
	if mime == "" {
		switch kind {
		case "pdf":
			return badRequest("That isn't a PDF file.")
		case "voice":
			return badRequest("That voice note couldn't be read. Record it again.")
		}
		return badRequest("Please choose a photo (JPG, PNG or WebP).")
	}
	name, dur := "", 0
	if kind == "pdf" {
		name = cleanFileName(q.Get("name"))
	}
	if kind == "voice" {
		dur, _ = strconv.Atoi(q.Get("dur"))
		dur = max(1, min(voiceMaxSec, dur))
	}
	var today int64
	if err := a.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes), 0) FROM uploads WHERE user_id = $1 AND created_at > now() - interval '1 day'`, u.ID).Scan(&today); err != nil {
		return err
	}
	if today+int64(len(data)) > uploadDailyBytes {
		return errf(http.StatusTooManyRequests, "quota", "You've uploaded a lot today. Try again tomorrow.")
	}

	id := randToken(20)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO uploads (id, user_id, mime, size_bytes, name, dur_s) VALUES ($1, $2, $3, $4, $5, $6)`,
		id, u.ID, mime, len(data), name, dur); err != nil {
		return err
	}
	if a.cfg.UploadStore == "db" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO upload_data (id, data) VALUES ($1, $2)`, id, data); err != nil {
			return err
		}
	} else if err := os.WriteFile(filepath.Join(a.cfg.UploadDir, id), data, 0o640); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(filepath.Join(a.cfg.UploadDir, id))
		return err
	}
	return ok(w, map[string]any{"ok": true, "id": id, "k": fileKindOf(mime), "n": name, "s": len(data), "d": dur})
}

// getUpload serves a file to the people allowed to see it:
//   - the uploader, or an explicitly authorized Owner with a live panel unlock;
//   - anyone, for listing photos (home food, marketplace) which are marked public;
//   - both people in an order, for cooking-step photos;
//   - both people in a chat, for files sent in it;
//   - for a marketplace bill: the seller, the buyer, and neighbors who sent a request or messaged.
func (a *App) getUpload(w http.ResponseWriter, r *http.Request) error {
	u := currentUser(r)
	id := chi.URLParam(r, "id")
	if !uploadIDRe.MatchString(id) {
		return errNotFound
	}
	ctx := r.Context()
	if u == nil { // a short-lived link made by POST /uploads/{id}/link (to open a PDF in another app)
		u = a.userFromFileLink(ctx, id, r.URL.Query().Get("k"))
	}
	if u == nil {
		return errUnauthorized
	}
	mime, name, at, allowed, public, err := a.uploadAccess(ctx, id, u)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if !allowed {
		// Bearer file links never carry admin authority. Privileged reads require
		// the authenticated Owner's current session and a durable audit receipt.
		if currentUser(r) != u {
			return errNotFound
		}
		if err := a.authorizeAdminFileRead(r, id); err != nil {
			return err
		}
	}
	if !public {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	return a.serveUpload(w, r, id, mime, name, at)
}

// uploadAccess checks ordinary uploader/participant/public access only. Both
// signed-link creation and redemption use it without any privileged bypass.
func (a *App) uploadAccess(ctx context.Context, id string, u *user) (mime, name string, at time.Time, allowed, public bool, err error) {
	err = a.queryRow(ctx, `
		SELECT up.mime, up.name, up.created_at, up.public, (up.user_id = $2 OR up.public
			OR EXISTS (SELECT 1 FROM track_updates t JOIN posts p ON p.id = t.post_id WHERE t.photo = up.id AND (p.user_id = $2 OR p.helper_id = $2))
			OR EXISTS (SELECT 1 FROM messages m JOIN posts p ON p.id = m.post_id WHERE m.att = up.id AND (p.user_id = $2 OR m.helper_id = $2))
			OR EXISTS (SELECT 1 FROM posts p WHERE p.kind = 'sell' AND p.extra ? 'bill' AND p.extra->>'bill' = up.id AND NOT p.hidden
				AND (p.user_id = $2 OR p.helper_id = $2
					OR EXISTS (SELECT 1 FROM offers o WHERE o.post_id = p.id AND o.user_id = $2)
					OR EXISTS (SELECT 1 FROM messages m2 WHERE m2.post_id = p.id AND m2.helper_id = $2)))
			OR EXISTS (SELECT 1 FROM order_photos ph JOIN food_orders fo ON fo.id = ph.order_id WHERE ph.upload_id = up.id AND (fo.customer_id = $2
				OR EXISTS (SELECT 1 FROM restaurant_staff rs WHERE rs.restaurant_id = fo.restaurant_id AND rs.user_id = $2)
				OR EXISTS (SELECT 1 FROM delivery_tasks dt WHERE dt.order_id = fo.id AND dt.rider_id = $2
					AND dt.status IN ('assigned', 'at_restaurant', 'picked_up', 'at_door')))))
		FROM uploads up WHERE up.id = $1`, id, u.ID).Scan(&mime, &name, &at, &public, &allowed)
	return
}

func (a *App) authorizeAdminFileRead(r *http.Request, id string) error {
	u, session := currentUser(r), currentSession(r)
	if u == nil || u.Paused || session == nil || !session.AdminUnlocked || !a.hasAdminPermission(u, "view_private_files") {
		return errNotFound
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "view_private_files"); err != nil {
		var denied *apiError
		if errors.As(err, &denied) {
			return errNotFound
		}
		return err
	}
	if err := a.auditTx(r, tx, "admin.file.view", id, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func (a *App) serveUpload(w http.ResponseWriter, r *http.Request, id, mime, name string, at time.Time) error {
	ctx := r.Context()
	var body io.ReadSeeker
	var data []byte
	switch err := a.queryRow(ctx, `SELECT data FROM upload_data WHERE id = $1`, id).Scan(&data); {
	case err == nil:
		body = bytes.NewReader(data)
	case err == sql.ErrNoRows: // stored on disk (UPLOAD_STORE=disk, or uploaded before files moved into the database)
		f, ferr := os.Open(filepath.Join(a.cfg.UploadDir, id))
		if ferr != nil {
			return errNotFound
		}
		defer f.Close()
		body = f
	default:
		return err
	}
	hd := w.Header()
	hd.Set("Content-Type", mime)
	if hd.Get("Cache-Control") == "" {
		hd.Set("Cache-Control", "private, max-age=604800, immutable")
	}
	// a file is never a web page: no scripts, no plugins, even if someone opens it directly
	hd.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	if mime == "application/pdf" {
		if name == "" {
			name = "document.pdf"
		}
		hd.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiName(name), url.PathEscape(name)))
	} else {
		hd.Set("Content-Disposition", "inline")
	}
	http.ServeContent(w, r, "", at, body) // handles Range requests, which phones need to play audio
	return nil
}

func asciiName(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r > 126 || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, s)
}

// fileInfo is what a chat message or listing knows about an attached file.
type attJSON struct {
	ID string `json:"id"`
	K  string `json:"k"`           // img | pdf | voice
	N  string `json:"n,omitempty"` // document name
	S  int    `json:"s"`           // size in bytes
	D  int    `json:"d,omitempty"` // voice length in seconds
}

// ownFile loads a file the user uploaded; kinds limits what is accepted (img, pdf, voice).
func (a *App) ownFile(ctx context.Context, uid int64, id string, kinds ...string) (*attJSON, error) {
	if !uploadIDRe.MatchString(id) {
		return nil, badRequest("That file isn't available. Attach it again.")
	}
	var f attJSON
	var mime string
	err := a.db.QueryRowContext(ctx, `SELECT id, mime, name, size_bytes, dur_s FROM uploads WHERE id = $1 AND user_id = $2`, id, uid).Scan(&f.ID, &mime, &f.N, &f.S, &f.D)
	if err == sql.ErrNoRows {
		return nil, badRequest("That file isn't available. Attach it again.")
	}
	if err != nil {
		return nil, err
	}
	f.K = fileKindOf(mime)
	for _, k := range kinds {
		if k == f.K {
			return &f, nil
		}
	}
	return nil, badRequest("That type of file can't be used here.")
}

// ownPhotos checks that every id is a photo the user uploaded.
func (a *App) ownPhotos(ctx context.Context, uid int64, ids []string) error {
	for _, id := range ids {
		if !uploadIDRe.MatchString(id) {
			return badRequest("Add the photos again.")
		}
	}
	var mine int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM uploads WHERE id = ANY($1) AND user_id = $2 AND mime LIKE 'image/%'`, pq.Array(ids), uid).Scan(&mine); err != nil {
		return err
	}
	if len(uniq(ids)) != len(ids) || mine != len(ids) {
		return badRequest("Use photos you uploaded yourself.")
	}
	return nil
}

// markUsed keeps files that are attached to something; public ones become viewable by neighbors.
func markUsed(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, uid int64, ids []string, public bool) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := q.ExecContext(ctx, `UPDATE uploads SET used = TRUE, public = (public OR $3) WHERE id = ANY($1) AND user_id = $2`, pq.Array(ids), uid, public)
	return err
}

// attLabel is the chat-list preview for a message that carries a file.
func attLabel(mime string, dur int, body string) string {
	icon, word := "📎", "File"
	switch fileKindOf(mime) {
	case "img":
		icon, word = "📷", "Photo"
	case "pdf":
		icon, word = "📄", "PDF"
	case "voice":
		icon, word = "🎤", fmt.Sprintf("Voice message (%d:%02d)", dur/60, dur%60)
	}
	if body != "" {
		return icon + " " + body
	}
	return icon + " " + word
}

// janitor deletes files that were uploaded but never attached (abandoned forms), once an hour.
func (a *App) janitor(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n, err := a.cleanUploads(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Warn("upload cleanup failed", "err", err)
		} else if n > 0 {
			slog.Info("upload cleanup", "deleted", n)
		}
		t.Reset(time.Hour)
	}
}

func (a *App) cleanUploads(ctx context.Context) (int, error) {
	rows, err := a.db.QueryContext(ctx, `
		DELETE FROM uploads WHERE id IN (
			SELECT id FROM uploads up WHERE NOT used AND created_at < now() - interval '1 day'
			  AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.att = up.id)
			LIMIT 500)
		RETURNING id`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			_ = os.Remove(filepath.Join(a.cfg.UploadDir, id))
			n++
		}
	}
	return n, rows.Err()
}

// ---------- short-lived file links (for opening a PDF in the phone's PDF viewer) ----------

const fileLinkTTL = 10 * time.Minute

func (a *App) fileLinkSig(id string, uid, exp int64) string {
	m := hmac.New(sha256.New, []byte(a.cfg.OTPPepper))
	fmt.Fprintf(m, "upl|%s|%d|%d", id, uid, exp)
	return hex.EncodeToString(m.Sum(nil))
}

// POST /v1/uploads/{id}/link: ordinary participant access to one file for 10
// minutes in an external viewer. Privileged Owner access stays authenticated.
func (a *App) fileLink(w http.ResponseWriter, r *http.Request) error {
	u, id := currentUser(r), chi.URLParam(r, "id")
	if !uploadIDRe.MatchString(id) {
		return errNotFound
	}
	if _, _, _, allowed, _, err := a.uploadAccess(r.Context(), id, u); err != nil || !allowed {
		return errNotFound
	}
	exp := time.Now().Add(fileLinkTTL).Unix()
	k := fmt.Sprintf("%d.%d.%s", u.ID, exp, a.fileLinkSig(id, u.ID, exp))
	return ok(w, map[string]any{"url": "/v1/uploads/" + id + "?k=" + url.QueryEscape(k), "expiresIn": int(fileLinkTTL.Seconds())})
}

func (a *App) userFromFileLink(ctx context.Context, id, k string) *user {
	parts := strings.Split(k, ".")
	if len(parts) != 3 {
		return nil
	}
	uid, err1 := strconv.ParseInt(parts[0], 10, 64)
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || time.Now().Unix() > exp || exp > time.Now().Add(fileLinkTTL+time.Minute).Unix() {
		return nil
	}
	if subtle.ConstantTimeCompare([]byte(parts[2]), []byte(a.fileLinkSig(id, uid, exp))) != 1 {
		return nil
	}
	u := &user{ID: uid}
	if err := a.db.QueryRowContext(ctx, `SELECT role FROM users WHERE id = $1`, uid).Scan(&u.Role); err != nil {
		return nil
	}
	return u
}
