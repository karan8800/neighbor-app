package app

import (
	"context"
	"github.com/go-chi/chi/v5"
	"net/http"
)

func (a *App) adminPostAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action  string `json:"action"` // hide | unhide | close | cancel | edit | delete
		Title   string `json:"title"`
		Details string `json:"details"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	switch in.Action {
	case "hide", "unhide":
		_, err = tx.ExecContext(ctx, `UPDATE posts SET hidden = $2, updated_at = now() WHERE id = $1`, p.ID, in.Action == "hide")
	case "close":
		if p.Status != "open" && p.Status != "accepted" {
			return conflict("state", "This request is already finished.")
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET status = 'closed', updated_at = now() WHERE id = $1`, p.ID)
	case "cancel":
		if p.Status != "accepted" {
			return conflict("state", "There's no deal to cancel.")
		}
		if err := a.blockIfPaid(ctx, tx, p.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM payments WHERE post_id = $1`, p.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET status = 'open', helper_id = NULL, deal_at = NULL, updated_at = now() WHERE id = $1`, p.ID)
	case "edit":
		title, details := clean(in.Title, 80), clean(in.Details, 300)
		if p.Kind != "bike" && title == "" {
			return badRequest("Title can't be empty.")
		}
		if p.Kind == "bike" {
			title = p.Title
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET title = $2, details = $3, admin_edited = TRUE, updated_at = now() WHERE id = $1`, p.ID, title, details)
	case "delete":
		_, err = tx.ExecContext(ctx, `DELETE FROM posts WHERE id = $1`, p.ID)
	default:
		return badRequest("Unknown action.")
	}
	if err != nil {
		return err
	}
	users := a.interested(ctx, p.ID, true) // before commit, while the post still exists
	if err := tx.Commit(); err != nil {
		return err
	}
	a.audit(r, "admin.post."+in.Action, p.PublicID, nil)
	a.publish(context.WithoutCancel(ctx), event{Type: "changed", Post: p.PublicID, Users: users})
	return ok(w, nil)
}
