package app

import (
	"github.com/go-chi/chi/v5"
	"net/http"
	"strings"
)

func (a *App) adminUserAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"` // pause | unpause | dues_confirm | reset_pin | make_admin | remove_admin
		Amount int    `json:"amount"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, me := r.Context(), currentUser(r)
	var id int64
	var pub, role string
	if err := a.db.QueryRowContext(ctx, `SELECT id, public_id, role FROM users WHERE public_id = $1`, chi.URLParam(r, "id")).Scan(&id, &pub, &role); err != nil {
		return errNotFound
	}
	var err error
	switch in.Action {
	case "pause", "unpause":
		if role == "admin" {
			return badRequest("Admins can't be paused.")
		}
		// paused users keep their session: they can still browse and settle payments
		_, err = a.db.ExecContext(ctx, `UPDATE users SET paused = $2, updated_at = now() WHERE id = $1`, id, in.Action == "pause")
	case "dues_confirm":
		e, eerr := a.earnings(ctx, id)
		if eerr != nil {
			return eerr
		}
		if in.Amount < 0 || in.Amount > e.Fees {
			return badRequest("That amount is more than this person owes.")
		}
		_, err = a.db.ExecContext(ctx, `UPDATE users SET dues_verified = $2 WHERE id = $1`, id, in.Amount)
	case "reset_pin": // the person creates a new PIN at their next login
		_, err = a.db.ExecContext(ctx, `UPDATE users SET pin_hash = '', recovery_hash = '', pin_fails = 0, pin_locked_until = NULL, updated_at = now() WHERE id = $1`, id)
	case "make_admin":
		_, err = a.db.ExecContext(ctx, `UPDATE users SET role = 'admin', paused = FALSE, updated_at = now() WHERE id = $1`, id)
	case "remove_admin":
		if id == me.ID {
			return badRequest("You can't remove yourself as admin.")
		}
		_, err = a.db.ExecContext(ctx, `UPDATE users SET role = 'user', updated_at = now() WHERE id = $1`, id)
	default:
		return badRequest("Unknown action.")
	}
	if err != nil {
		return err
	}
	if strings.HasSuffix(in.Action, "_admin") {
		a.invalidateConfig()
	}
	a.audit(r, "admin.user."+in.Action, pub, map[string]any{"amount": in.Amount})
	return ok(w, nil)
}
