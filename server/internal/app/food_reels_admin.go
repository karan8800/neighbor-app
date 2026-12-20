package app

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

// Staff review of reels. Every reel is looked at by a person before it is public, and a live reel can be taken
// down. Both need `manage_reels`, a reason where the author is told no, and an audit row in the same transaction.

const reelStaffViewFor = 15 * time.Minute // life of a video link on a staff screen

var reelAdminStatuses = map[string]bool{"review": true, "live": true, "rejected": true, "removed": true}

// GET /v1/admin/food/reels?status=review&after=&limit=  — the review queue (oldest first) or another state.
func (a *App) adminReels(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_reels"); err != nil {
		return err
	}
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "review"
	}
	if !reelAdminStatuses[status] {
		return badRequest("Choose which reels to show: review, live, rejected or removed.")
	}
	limit, after, err := reelPageParams(r)
	if err != nil {
		return err
	}
	// the queue is worked oldest first; every other list is read newest first
	where := `WHERE x.status = $1 AND ($2 = '' OR x.id < (SELECT id FROM reels WHERE public_id = $2)) ORDER BY x.id DESC`
	if status == "review" {
		where = `WHERE x.status = $1 AND ($2 = '' OR x.id > (SELECT id FROM reels WHERE public_id = $2)) ORDER BY x.id`
	}
	items, next, err := a.listReels(r.Context(), reelStaffViewFor, limit, where, status, after)
	if err != nil {
		return err
	}
	var waiting int
	if err := a.db.QueryRowContext(r.Context(), `SELECT count(*) FROM reels WHERE status = 'review'`).Scan(&waiting); err != nil {
		return err
	}
	return ok(w, map[string]any{"enabled": a.reelsOn(), "items": items, "next": next, "waiting": waiting})
}

// POST /v1/admin/food/reels/{id}  {action: approve | reject | remove, reason}
func (a *App) adminReelAction(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_reels"); err != nil {
		return err
	}
	var in struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	// from: the state the reel must be in; to: where it goes
	var from, to string
	switch in.Action {
	case "approve":
		from, to = "review", "live"
	case "reject":
		from, to = "review", "rejected"
	case "remove":
		from, to = "live", "removed"
	default:
		return badRequest("Choose approve, reject or remove.")
	}
	reason := ""
	if in.Action != "approve" || in.Reason != "" { // the author reads the reason for a no
		var err error
		if reason, err = adminReason(in.Reason); err != nil {
			return err
		}
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_reels")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, authorID int64
	var status string
	var uploadOver bool
	err = tx.QueryRowContext(ctx, `SELECT id, user_id, status, created_at < now() - make_interval(secs => $2) FROM reels WHERE public_id = $1 FOR UPDATE`,
		chi.URLParam(r, "id"), (reelUploadFor+time.Minute).Seconds()).Scan(&id, &authorID, &status, &uploadOver)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	} else if err != nil {
		return err
	}
	if status != from {
		return conflict("wrong_step", "This reel is "+status+" now, so that can't be done. Refresh the list.")
	}
	if in.Action == "approve" && !uploadOver {
		// While the author's upload link still works the file could be swapped after staff watched it.
		return conflict("too_soon", "This reel was uploaded a moment ago. Approve it in a few minutes.")
	}
	note := pushNote{Kind: "news", Tag: "reel", Data: map[string]string{"type": "reel", "reel": chi.URLParam(r, "id")}}
	switch in.Action {
	case "approve":
		_, err = tx.ExecContext(ctx, `UPDATE reels SET status = 'live', status_reason = '', reviewed_by = $2, reviewed_at = now(), published_at = now(),
			updated_at = now() WHERE id = $1`, id, currentUser(r).ID)
		note.Title, note.Body = "Your reel is live", "People near you can watch it now."
	case "reject":
		_, err = tx.ExecContext(ctx, `UPDATE reels SET status = 'rejected', status_reason = $3, reviewed_by = $2, reviewed_at = now(),
			purge_after = now() + make_interval(secs => $4), updated_at = now() WHERE id = $1`, id, currentUser(r).ID, reason, reelKeepFor.Seconds())
		note.Title, note.Body = "Your reel was not approved", reason
	case "remove":
		_, err = tx.ExecContext(ctx, `UPDATE reels SET status = 'removed', status_reason = $3, reviewed_by = $2, reviewed_at = now(), removed_at = now(),
			purge_after = now() + make_interval(secs => $4), updated_at = now() WHERE id = $1`, id, currentUser(r).ID, reason, reelKeepFor.Seconds())
		note.Title, note.Body = "Your reel was taken down", reason
	}
	if err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.reel."+in.Action, chi.URLParam(r, "id"), map[string]any{"from": from, "to": to, "reason": reason}); err != nil {
		return err
	}
	if err := a.enqueuePushTx(ctx, tx, []int64{authorID}, note); err != nil {
		return err
	}
	x, err := a.loadReel(ctx, tx, `WHERE x.id = $1`, id)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, a.reelJSON(x, reelStaffViewFor))
}
