package app

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

func (a *App) adminPostAction(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_orders"); err != nil {
		return err
	}
	var in struct {
		Action  string `json:"action"` // hide | unhide | close | cancel | edit | archive
		Title   string `json:"title"`
		Details string `json:"details"`
		Reason  string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	if !a.rl.allow("admin-order:"+currentUser(r).PublicID, 20, 60) {
		return errRate
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "admin")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_orders"); err != nil {
		return err
	}
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	before := adminPostSnapshot(p)
	var restoredDish *postRow
	cancelled := false
	switch in.Action {
	case "hide", "unhide":
		_, err = tx.ExecContext(ctx, `UPDATE posts SET hidden = $2, updated_at = now() WHERE id = $1`, p.ID, in.Action == "hide")
	case "archive":
		if p.Status != "closed" && p.Status != "done" {
			return conflict("state", "Finish or safely cancel this request before archiving it.")
		}
		if pending, err := hasOnlinePaymentReview(ctx, tx, p.ID); err != nil {
			return err
		} else if pending {
			return errPaymentReview
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET hidden = TRUE, updated_at = now() WHERE id = $1`, p.ID)
	case "close", "cancel":
		if p.Status != "open" && p.Status != "accepted" {
			return conflict("state", "This request is already finished.")
		}
		if in.Action == "cancel" && p.Status != "accepted" {
			return conflict("state", "There's no confirmed deal to cancel. Use Close request instead.")
		}
		if err := requireUnpaidCancellation(ctx, tx, p.ID); err != nil {
			return err
		}
		// Multi-leg plans need an explicit choice by the people travelling; an admin
		// must not accidentally cancel one part of an ongoing journey.
		if p.Extra.Seg != nil && p.Extra.Seg.N > 1 {
			return conflict("ride_plan", "This journey has several legs. Ask the passenger or rider to cancel the affected leg in the app.")
		}
		if p.Extra.FromDish != "" {
			restoredDish, err = cancelFoodOrderTx(ctx, tx, p)
		} else {
			// Keep the helper, deal time, messages and payment attempts intact.
			// Closing an unpaid ride frees its seat through the normal seat query.
			_, err = tx.ExecContext(ctx, `UPDATE posts SET status = 'closed', updated_at = now() WHERE id = $1`, p.ID)
		}
		cancelled = p.Status == "accepted"
	case "edit":
		if p.Status != "open" && p.Status != "accepted" {
			return conflict("state", "Finished requests are kept as history and cannot be edited.")
		}
		if err := requireUnpaidCancellation(ctx, tx, p.ID); err != nil {
			return err
		}
		title, details := strings.TrimSpace(in.Title), strings.TrimSpace(in.Details)
		if utf8.RuneCountInString(title) > 80 || utf8.RuneCountInString(details) > 300 {
			return badRequest("Use up to 80 characters for the title and 300 for the details.")
		}
		title, details = clean(title, 80), clean(details, 300)
		if p.Kind != "bike" && title == "" {
			return badRequest("Title can't be empty.")
		}
		if p.Kind == "bike" || p.Extra.FromDish != "" {
			// Ride and ordered-food titles describe server-calculated journey/items.
			title = p.Title
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET title = $2, details = $3, search_key = $4, admin_edited = TRUE, updated_at = now() WHERE id = $1`, p.ID, title, details,
			postSearchKey(title, details, nil))
	case "delete":
		return conflict("archive_required", "Permanent deletion is disabled to protect order and payment history. Archive a finished request instead.")
	default:
		return badRequest("Unknown action.")
	}
	if err != nil {
		return err
	}
	after, err := loadPost(ctx, tx, p.PublicID, false)
	if err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.post."+in.Action, p.PublicID, map[string]any{
		"reason": reason, "before": before, "after": adminPostSnapshot(after),
	}); err != nil {
		return err
	}
	if cancelled {
		users := []int64{p.UserID}
		if p.HelperID.Valid {
			users = append(users, p.HelperID.Int64)
		}
		if err := a.enqueuePushTx(ctx, tx, users, pushNote{
			Kind: "deal", Title: "Request cancelled",
			Body: "NeighborDoor support cancelled this request. Open the app for its current status.",
			Tag:  "cancel-" + p.PublicID, Data: map[string]string{"type": "changed", "post": p.PublicID},
		}); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	bg := context.WithoutCancel(ctx)
	a.changed(bg, p.ID, p.PublicID, true)
	if restoredDish != nil {
		a.changed(bg, restoredDish.ID, restoredDish.PublicID, true)
	}
	return ok(w, nil)
}

func adminPostSnapshot(p *postRow) map[string]any {
	return map[string]any{
		"status": p.Status, "hidden": p.Hidden, "title": p.Title,
		"details": p.Details, "price": p.Price, "helper": p.HelperPub.String,
		"adminEdited": p.AdminEdited,
	}
}

// The locked post serializes cancellation with payment confirmation and online
// reconciliation. Even an unconfirmed payment claim needs resolution first.
func requireUnpaidCancellation(ctx context.Context, tx *sql.Tx, postID int64) error {
	if pending, err := hasOnlinePaymentReview(ctx, tx, postID); err != nil {
		return err
	} else if pending {
		return errPaymentReview
	}
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM payments WHERE post_id = $1`, postID).Scan(&state); err != nil && err != sql.ErrNoRows {
		return err
	}
	if state != "" && state != "notreceived" {
		return conflict("paid", "A payment is recorded on this request. Resolve the payment before changing or cancelling it.")
	}
	return nil
}
