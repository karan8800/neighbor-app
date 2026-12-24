package app

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

// Reels: short food videos (docs/designs/food-delivery-v1.md §9; migration 0036).
//
// How a reel travels
//
//  1. POST /v1/food/reels: the app says how big and how long its video is. The server checks the limits, writes a
//     row (status `uploading`) and answers with a presigned link that allows exactly that upload: one object,
//     that size, that type, for a few minutes.
//  2. The phone uploads straight to the bucket. Video bytes never pass through this server.
//  3. POST /v1/food/reels/{id}/uploaded: the server asks the bucket what really arrived (size, type, the first
//     bytes of the file) and moves the reel to `review`. A file that is not what was promised is removed.
//  4. Staff look at every reel (food_reels_admin.go). Only `live` reels are in the public feed.
//
// The bucket is private. Every video link the server hands out is presigned and short-lived, so a reel that was
// taken down stops playing when its links run out, and the bucket keys never leave the server.
//
// Limits are small on purpose: a reel is a 20 to 30 second clip that the phone compresses before uploading.
const (
	reelMaxBytes   = 40 << 20 // 40 MB
	reelMinMs      = 3_000
	reelMaxMs      = 30_000
	reelCaptionMax = 300
	reelWaitingMax = 3 // reels one person (or restaurant) may have uploading or in review at once
	reelType       = "video/mp4"

	reelUploadFor = 10 * time.Minute // life of an upload link
	reelViewFor   = 3 * time.Hour    // life of a video link in the feed
	reelStaleFor  = 2 * time.Hour    // an upload that has not arrived by then is cleaned up
	reelKeepFor   = 30 * 24 * time.Hour

	reelPage    = 10
	reelPageMax = 20
)

var (
	errReelsOff    = errf(http.StatusServiceUnavailable, "reels_off", "Reels are not open yet.")
	errStorageDown = errf(http.StatusServiceUnavailable, "storage_down", "We couldn't check your video just now. Please try again in a moment.")
)

func (a *App) reelsOn() bool { return a.reels.on() }

// reelRow is a reel with what its cards show: who made it and, if it is still on the menu, the dish.
type reelRow struct {
	ID                      int64
	PublicID, Caption       string
	Status, Reason, Key     string
	Source                  string
	SourceOrderID           sql.NullInt64
	Bytes                   int64
	DurationMs              int
	CreatedAt               time.Time
	PublishedAt             sql.NullTime
	AuthorID, AuthorNick    string
	ItemID, ItemName, Photo string
	ItemPaise               int64
	ItemVeg, Orderable      bool
	RestID, RestName        string
}

const reelSelect = `SELECT x.id, x.public_id, x.caption, x.status, x.status_reason, x.object_key, x.source, x.source_order_id, x.bytes, x.duration_ms, x.created_at,
	       x.published_at, u.public_id, COALESCE(u.name, ''), COALESCE(i.public_id, ''), COALESCE(i.name, ''), COALESCE(i.photos[1], ''),
	       COALESCE(i.price_paise, 0), COALESCE(i.is_veg, false), COALESCE(r.is_open AND i.available, false),
	       COALESCE(r.public_id, ''), COALESCE(r.name, '')
	FROM reels x
	JOIN users u ON u.id = x.user_id
	LEFT JOIN menu_items i ON i.id = x.item_id AND i.archived_at IS NULL
	LEFT JOIN restaurants r ON r.id = x.restaurant_id AND r.status = 'live' AND r.archived_at IS NULL `

func scanReel(s rowScanner) (*reelRow, error) {
	x := &reelRow{}
	err := s.Scan(&x.ID, &x.PublicID, &x.Caption, &x.Status, &x.Reason, &x.Key, &x.Source, &x.SourceOrderID, &x.Bytes, &x.DurationMs, &x.CreatedAt, &x.PublishedAt,
		&x.AuthorID, &x.AuthorNick, &x.ItemID, &x.ItemName, &x.Photo, &x.ItemPaise, &x.ItemVeg, &x.Orderable, &x.RestID, &x.RestName)
	return x, err
}

// json is the card every screen shows. The video link is empty while there is nothing to play.
func (a *App) reelJSON(x *reelRow, viewFor time.Duration) map[string]any {
	m := map[string]any{"id": x.PublicID, "caption": x.Caption, "status": x.Status, "reason": x.Reason, "source": x.Source,
		"verifiedOrder": x.SourceOrderID.Valid, "durationMs": x.DurationMs,
		"createdAt": ms(x.CreatedAt), "publishedAt": ms(x.PublishedAt.Time), "videoUrl": "", "item": nil,
		"restaurant": nil,
		"author":     map[string]any{"id": x.AuthorID, "nick": x.AuthorNick}}
	if a.reelsOn() && (x.Status == "review" || x.Status == "live" || x.Status == "rejected") {
		m["videoUrl"] = a.reels.presign(http.MethodGet, x.Key, viewFor, nil)
	}
	if x.RestID != "" {
		m["restaurant"] = map[string]any{"id": x.RestID, "name": x.RestName}
	}
	if x.ItemID != "" && x.RestID != "" { // the dish is still on the menu of a live restaurant
		m["item"] = map[string]any{"id": x.ItemID, "name": x.ItemName, "pricePaise": x.ItemPaise, "isVeg": x.ItemVeg, "photo": x.Photo,
			"orderable": x.Orderable, "restaurant": map[string]any{"id": x.RestID, "name": x.RestName}}
	}
	return m
}

// listReels runs a reel query and returns the cards plus the cursor of the next page ("" on the last page).
func (a *App) listReels(ctx context.Context, viewFor time.Duration, limit int, where string, args ...any) ([]map[string]any, string, error) {
	rows, err := a.db.QueryContext(ctx, reelSelect+where+` LIMIT `+strconv.Itoa(limit+1), args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	items, next := []map[string]any{}, ""
	for rows.Next() {
		x, err := scanReel(rows)
		if err != nil {
			return nil, "", err
		}
		if len(items) == limit { // one row more than the page: there is a next page, after the last card
			return items, next, rows.Err()
		}
		items = append(items, a.reelJSON(x, viewFor))
		next = x.PublicID
	}
	return items, "", rows.Err()
}

func reelPageParams(r *http.Request) (limit int, after string, err error) {
	limit, after = reelPage, r.URL.Query().Get("after")
	if s := r.URL.Query().Get("limit"); s != "" {
		n, convErr := strconv.Atoi(s)
		if convErr != nil || n < 1 || n > reelPageMax {
			return 0, "", badRequest("That page size is not allowed.")
		}
		limit = n
	}
	if len(after) > 40 {
		return 0, "", badRequest("That page link is not valid.")
	}
	return limit, after, nil
}

// GET /v1/food/reels?after=&limit=  — the public feed, newest first.
func (a *App) foodReels(w http.ResponseWriter, r *http.Request) error {
	if !a.rl.allow("reels:"+currentUser(r).PublicID, 60, 120) {
		return errRate
	}
	limit, after, err := reelPageParams(r)
	if err != nil {
		return err
	}
	out := map[string]any{"enabled": a.reelsOn(), "items": []map[string]any{}, "next": "",
		"limits": map[string]any{"maxBytes": reelMaxBytes, "minMs": reelMinMs, "maxMs": reelMaxMs, "captionMax": reelCaptionMax, "contentType": reelType}}
	if !a.reelsOn() {
		return ok(w, out)
	}
	out["items"], out["next"], err = a.listReels(r.Context(), reelViewFor, limit,
		`WHERE x.status = 'live' AND ($1 = '' OR x.id < (SELECT id FROM reels WHERE public_id = $1)) ORDER BY x.id DESC`, after)
	if err != nil {
		return err
	}
	return ok(w, out)
}

// GET /v1/food/reels/mine?after=&limit=  — the author's own reels in every state except removed.
func (a *App) foodMyReels(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("reels:"+me.PublicID, 60, 120) {
		return errRate
	}
	limit, after, err := reelPageParams(r)
	if err != nil {
		return err
	}
	items, next, err := a.listReels(r.Context(), reelViewFor, limit,
		`WHERE x.user_id = $1 AND x.status <> 'removed' AND ($2 = '' OR x.id < (SELECT id FROM reels WHERE public_id = $2)) ORDER BY x.id DESC`, me.ID, after)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"enabled": a.reelsOn(), "items": items, "next": next})
}

func (a *App) loadReel(ctx context.Context, q rowQueryer, where string, args ...any) (*reelRow, error) {
	x, err := scanReel(q.QueryRowContext(ctx, reelSelect+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return x, err
}

// POST /v1/food/reels  {orderId, bytes, durationMs, contentType, caption?, itemId?}
// Customer reels must come from one of the caller's own delivered orders (max 30 s, 1 active reel per order).
func (a *App) foodCreateReel(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if me.Paused {
		return errPaused
	}
	if !a.reelsOn() {
		return errReelsOff
	}
	if !a.rl.allow("reelnew:"+me.PublicID, a.reelBurst, 0.2) {
		return errRate
	}
	var in struct {
		OrderID     string `json:"orderId"`
		Bytes       int64  `json:"bytes"`
		DurationMs  int    `json:"durationMs"`
		ContentType string `json:"contentType"`
		Caption     string `json:"caption"`
		ItemID      string `json:"itemId"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.OrderID) == "" {
		return badRequest("Choose a delivered order to make a reel for.")
	}
	if strings.ToLower(strings.TrimSpace(in.ContentType)) != reelType {
		return badRequest("A reel must be an MP4 video.")
	}
	if in.Bytes < 1 || in.Bytes > reelMaxBytes {
		return badRequest("That video is too big. A reel can be up to 40 MB.")
	}
	if in.DurationMs < reelMinMs || in.DurationMs > reelMaxMs {
		return badRequest("A reel must be between 3 and 30 seconds long.")
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Caption)) > reelCaptionMax {
		return badRequest("That caption is too long. Keep it under 300 characters.")
	}
	caption := clean(in.Caption, reelCaptionMax)
	ctx := r.Context()
	tx, err := a.begin(ctx, "user")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The author's row is the lock for "how many are waiting", so two taps can't both take the last slot.
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, me.ID); err != nil {
		return err
	}
	var waiting int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM reels WHERE user_id = $1 AND status IN ('uploading', 'review')`, me.ID).Scan(&waiting); err != nil {
		return err
	}
	if waiting >= reelWaitingMax {
		return conflict("too_many_waiting", "You already have "+strconv.Itoa(reelWaitingMax)+" reels waiting. Post the next one after they are reviewed.")
	}
	var orderDBID, restID int64
	var orderStatus string
	err = tx.QueryRowContext(ctx, `SELECT id, restaurant_id, status FROM food_orders WHERE public_id = $1 AND customer_id = $2 FOR SHARE`,
		strings.TrimSpace(in.OrderID), me.ID).Scan(&orderDBID, &restID, &orderStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	} else if err != nil {
		return err
	}
	if orderStatus != "delivered" {
		return conflict("not_delivered", "You can make a reel only after your order is delivered.")
	}
	var already bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM reels WHERE source_order_id = $1 AND status <> 'removed')`, orderDBID).Scan(&already); err != nil {
		return err
	}
	if already {
		return conflict("already_exists", "You already made a reel for this order.")
	}
	var itemID sql.NullInt64
	if strings.TrimSpace(in.ItemID) != "" {
		err = tx.QueryRowContext(ctx, `SELECT oi.item_id FROM food_order_items oi
			JOIN menu_items i ON i.id = oi.item_id AND i.archived_at IS NULL
			WHERE oi.order_id = $1 AND NOT EXISTS (SELECT 1 FROM food_order_item_removals rm WHERE rm.order_item_id = oi.id) AND i.public_id = $2 LIMIT 1`, orderDBID, strings.TrimSpace(in.ItemID)).Scan(&itemID)
		if errors.Is(err, sql.ErrNoRows) {
			return badRequest("Choose a dish from this delivered order.")
		} else if err != nil {
			return err
		}
	} else {
		rows, err := tx.QueryContext(ctx, `SELECT oi.item_id FROM food_order_items oi
			JOIN menu_items i ON i.id = oi.item_id AND i.archived_at IS NULL
			WHERE oi.order_id = $1 AND NOT EXISTS (SELECT 1 FROM food_order_item_removals rm WHERE rm.order_item_id = oi.id) LIMIT 2`, orderDBID)
		if err != nil {
			return err
		}
		var found []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			found = append(found, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(found) == 1 {
			itemID = sql.NullInt64{Int64: found[0], Valid: true}
		} else if len(found) > 1 {
			return badRequest("Choose which dish from this order to show in your reel.")
		}
	}
	publicID := newPublicID('v')
	key := "reels/" + me.PublicID + "/" + publicID + ".mp4"
	if _, err := tx.ExecContext(ctx, `INSERT INTO reels (public_id, user_id, item_id, restaurant_id, caption, object_key, bytes, duration_ms, source, source_order_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'customer', $9)`,
		publicID, me.ID, itemID, restID, caption, key, in.Bytes, in.DurationMs, orderDBID); err != nil {
		return err
	}
	x, err := a.loadReel(ctx, tx, `WHERE x.public_id = $1`, publicID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	headers := map[string]string{"Content-Type": reelType, "Content-Length": strconv.FormatInt(in.Bytes, 10)}
	return ok(w, map[string]any{"reel": a.reelJSON(x, reelViewFor), "upload": map[string]any{"method": http.MethodPut,
		"url": a.reels.presign(http.MethodPut, key, reelUploadFor, headers), "headers": headers, "expiresInSec": int(reelUploadFor / time.Second)}})
}

// POST /v1/food/partner/restaurants/{id}/reels  {bytes, durationMs, contentType, caption?, itemId?}
// Restaurants promote their kitchen or a specific dish (max 30 s, moderated in /ops -> Reels, ₹0 creator commission).
func (a *App) partnerCreateReel(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.reelsOn() {
		return errReelsOff
	}
	if !a.rl.allow("preelnew:"+me.PublicID, a.reelBurst, 0.2) {
		return errRate
	}
	var in struct {
		Bytes       int64  `json:"bytes"`
		DurationMs  int    `json:"durationMs"`
		ContentType string `json:"contentType"`
		Caption     string `json:"caption"`
		ItemID      string `json:"itemId"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if strings.ToLower(strings.TrimSpace(in.ContentType)) != reelType {
		return badRequest("A reel must be an MP4 video.")
	}
	if in.Bytes < 1 || in.Bytes > reelMaxBytes {
		return badRequest("That video is too big. A reel can be up to 40 MB.")
	}
	if in.DurationMs < reelMinMs || in.DurationMs > reelMaxMs {
		return badRequest("A reel must be between 3 and 30 seconds long.")
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Caption)) > reelCaptionMax {
		return badRequest("That caption is too long. Keep it under 300 characters.")
	}
	caption := clean(in.Caption, reelCaptionMax)
	ctx := r.Context()
	tx, err := a.begin(ctx, "partner")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rest, err := restaurantForStaff(ctx, tx, me.ID, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	var waiting int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM reels WHERE restaurant_id = $1 AND source = 'restaurant' AND status IN ('uploading', 'review')`, rest.ID).Scan(&waiting); err != nil {
		return err
	}
	if waiting >= reelWaitingMax {
		return conflict("too_many_waiting", "You already have "+strconv.Itoa(reelWaitingMax)+" reels waiting for review.")
	}
	var itemID sql.NullInt64
	if strings.TrimSpace(in.ItemID) != "" {
		err = tx.QueryRowContext(ctx, `SELECT id FROM menu_items WHERE public_id = $1 AND restaurant_id = $2 AND archived_at IS NULL`,
			strings.TrimSpace(in.ItemID), rest.ID).Scan(&itemID)
		if errors.Is(err, sql.ErrNoRows) {
			return badRequest("Choose a dish from your menu.")
		} else if err != nil {
			return err
		}
	}
	publicID := newPublicID('v')
	key := "reels/rest-" + rest.PublicID + "/" + publicID + ".mp4"
	if _, err := tx.ExecContext(ctx, `INSERT INTO reels (public_id, user_id, item_id, restaurant_id, caption, object_key, bytes, duration_ms, source)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'restaurant')`,
		publicID, me.ID, itemID, rest.ID, caption, key, in.Bytes, in.DurationMs); err != nil {
		return err
	}
	x, err := a.loadReel(ctx, tx, `WHERE x.public_id = $1`, publicID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	headers := map[string]string{"Content-Type": reelType, "Content-Length": strconv.FormatInt(in.Bytes, 10)}
	return ok(w, map[string]any{"reel": a.reelJSON(x, reelViewFor), "upload": map[string]any{"method": http.MethodPut,
		"url": a.reels.presign(http.MethodPut, key, reelUploadFor, headers), "headers": headers, "expiresInSec": int(reelUploadFor / time.Second)}})
}

// POST /v1/food/partner/restaurants/{id}/reels/{reelId}/uploaded
func (a *App) partnerReelUploaded(w http.ResponseWriter, r *http.Request) error {
	rest, err := a.partnerRead(r)
	if err != nil {
		return err
	}
	if !a.reelsOn() {
		return errReelsOff
	}
	ctx := r.Context()
	const scoped = `WHERE x.public_id = $1 AND x.restaurant_id = $2 AND x.source = 'restaurant' AND x.status <> 'removed'`
	return a.finishReelUpload(w, ctx, scoped, chi.URLParam(r, "reelId"), rest.ID)
}

// DELETE /v1/food/partner/restaurants/{id}/reels/{reelId}
func (a *App) partnerDeleteReel(w http.ResponseWriter, r *http.Request) error {
	rest, err := a.partnerRead(r)
	if err != nil {
		return err
	}
	res, err := a.db.ExecContext(r.Context(), `UPDATE reels SET status = 'removed', removed_at = now(), purge_after = now(), updated_at = now()
		WHERE public_id = $1 AND restaurant_id = $2 AND source = 'restaurant' AND status <> 'removed'`, chi.URLParam(r, "reelId"), rest.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return ok(w, nil)
}

// isMP4 reports whether a file starts like an MP4: its first box is "ftyp".
func isMP4(head []byte) bool { return len(head) >= 8 && string(head[4:8]) == "ftyp" }

// POST /v1/food/reels/{id}/uploaded  — the app says its upload is done; the server checks what really arrived.
func (a *App) foodReelUploaded(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.reelsOn() {
		return errReelsOff
	}
	if !a.rl.allow("reelup:"+me.PublicID, 20, 10) {
		return errRate
	}
	const mine = `WHERE x.public_id = $1 AND x.user_id = $2 AND x.source = 'customer' AND x.status <> 'removed'`
	return a.finishReelUpload(w, r.Context(), mine, chi.URLParam(r, "id"), me.ID)
}

func (a *App) finishReelUpload(w http.ResponseWriter, ctx context.Context, scope, publicID string, ownerID int64) error {
	x, err := a.loadReel(ctx, a.db, scope, publicID, ownerID)
	if err != nil {
		return err
	}
	if x.Status != "uploading" { // a retry after the answer was lost
		return ok(w, a.reelJSON(x, reelViewFor))
	}
	// The bucket is asked outside any transaction: a slow answer must not hold a database row.
	size, kind, err := a.reels.stat(ctx, x.Key)
	if errors.Is(err, errObjectMissing) {
		return conflict("not_uploaded", "Your video has not arrived yet. Wait for the upload to finish and try again.")
	} else if err != nil {
		slog.Warn("reel check failed", "reel", x.PublicID, "err", err)
		return errStorageDown
	}
	var head []byte
	if size == x.Bytes && strings.HasPrefix(strings.ToLower(kind), reelType) {
		if head, err = a.reels.head(ctx, x.Key, 12); err != nil {
			slog.Warn("reel check failed", "reel", x.PublicID, "err", err)
			return errStorageDown
		}
	}
	if !isMP4(head) {
		if _, err := a.db.ExecContext(ctx, `UPDATE reels SET status = 'removed', status_reason = 'The file was not an MP4 video.', removed_at = now(),
			purge_after = now(), updated_at = now() WHERE id = $1 AND status = 'uploading'`, x.ID); err != nil {
			return err
		}
		return badRequest("That file is not an MP4 video. Please choose another video.")
	}
	if _, err := a.db.ExecContext(ctx, `UPDATE reels SET status = 'review', updated_at = now() WHERE id = $1 AND status = 'uploading'`, x.ID); err != nil {
		return err
	}
	if x, err = a.loadReel(ctx, a.db, scope, x.PublicID, ownerID); err != nil {
		return err
	}
	return ok(w, a.reelJSON(x, reelViewFor))
}

// DELETE /v1/food/reels/{id}  — the author removes their reel. The row stays (soft delete); the video is deleted
// from the bucket by the next sweep.
func (a *App) foodDeleteReel(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("reeldel:"+me.PublicID, 20, 10) {
		return errRate
	}
	res, err := a.db.ExecContext(r.Context(), `UPDATE reels SET status = 'removed', removed_at = now(), purge_after = now(), updated_at = now()
		WHERE public_id = $1 AND user_id = $2 AND status <> 'removed'`, chi.URLParam(r, "id"), me.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return ok(w, nil)
}

// sweepReels cleans up uploads that never arrived and deletes videos whose time in the bucket is over. It is
// safe on several servers at once: deleting an object twice is harmless, and a failed delete stays due.
func (a *App) sweepReels(ctx context.Context) {
	if !a.reelsOn() {
		return
	}
	if _, err := a.db.ExecContext(ctx, `UPDATE reels SET status = 'removed', status_reason = 'The upload did not finish.', removed_at = now(),
		purge_after = now(), updated_at = now() WHERE status = 'uploading' AND created_at < now() - make_interval(secs => $1)`, reelStaleFor.Seconds()); err != nil {
		if ctx.Err() == nil {
			slog.Warn("reel sweep failed", "step", "stale uploads", "err", err)
		}
		return
	}
	rows, err := a.db.QueryContext(ctx, `SELECT id, object_key FROM reels WHERE purge_after <= now() AND object_deleted_at IS NULL ORDER BY purge_after LIMIT 50`)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("reel sweep failed", "step", "due videos", "err", err)
		}
		return
	}
	type due struct {
		id  int64
		key string
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.key); err != nil {
			rows.Close()
			return
		}
		list = append(list, d)
	}
	rows.Close()
	for _, d := range list {
		if err := a.reels.remove(ctx, d.key); err != nil {
			if ctx.Err() == nil {
				slog.Warn("reel video not deleted, will retry", "reel", d.id, "err", err)
			}
			continue
		}
		if _, err := a.db.ExecContext(ctx, `UPDATE reels SET object_deleted_at = now() WHERE id = $1 AND object_deleted_at IS NULL`, d.id); err != nil && ctx.Err() == nil {
			slog.Warn("reel sweep failed", "step", "mark deleted", "err", err)
		}
	}
}
