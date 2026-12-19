package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

func (a *App) adminUserAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string  `json:"action"`
		Amount int     `json:"amount"`
		Reason string  `json:"reason"`
		Scope  string  `json:"scope"`
		Role   string  `json:"role"`
		Nick   *string `json:"nick"`
		Area   *string `json:"area"`
		Phone  *string `json:"phone"`
		Email  *string `json:"email"`
		UPI    *string `json:"upi"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	permission := "manage_users"
	switch in.Action {
	case "pause", "unpause", "edit", "edit_profile":
	case "dues_confirm":
		permission = "manage_finance"
	case "reset_pin", "reset_2fa", "make_admin", "remove_admin", "set_role":
		permission = "manage_staff"
	default:
		return badRequest("Unknown action.")
	}
	if err := a.requireAdminPermission(r, permission); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	if in.Phone != nil || in.Email != nil || in.UPI != nil {
		return badRequest("Contact and payout changes need the customer's own verified account flow.")
	}
	ctx, me := r.Context(), currentUser(r)
	tx, err := a.begin(ctx, "admin")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, permission); err != nil {
		return err
	}
	if permission == "manage_staff" {
		if err := a.requireFreshTx(r, tx); err != nil {
			return err
		}
	}
	target := &user{}
	var verified int
	if err := tx.QueryRowContext(ctx, `SELECT id, public_id, role, admin_scope, COALESCE(phone,''), COALESCE(email,''), google_sub IS NOT NULL,
		name, area, paused, dues_verified FROM users WHERE public_id=$1 FOR UPDATE`, chi.URLParam(r, "id")).
		Scan(&target.ID, &target.PublicID, &target.Role, &target.AdminScope, &target.Phone, &target.Email, &target.Google,
			&target.Name, &target.Area, &target.Paused, &verified); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	if target.isAdmin() && a.adminRole(me) != "owner" && in.Action != "dues_confirm" {
		return errForbidden
	}
	if a.isOwnerIdentity(target) && (in.Action == "pause" || in.Action == "reset_pin" || in.Action == "reset_2fa" || in.Action == "set_role" || in.Action == "make_admin" || in.Action == "remove_admin") {
		return badRequest("Owner access is managed by the verified owner configuration. Use the account's own PIN recovery for this owner.")
	}
	before, after := map[string]any{}, map[string]any{}
	revoke, changedRole := false, false
	switch in.Action {
	case "pause", "unpause":
		if target.isAdmin() {
			return badRequest("Remove staff access before pausing this account.")
		}
		paused := in.Action == "pause"
		before["paused"], after["paused"] = target.Paused, paused
		_, err = tx.ExecContext(ctx, `UPDATE users SET paused=$2, updated_at=now() WHERE id=$1`, target.ID, paused)
	case "edit", "edit_profile":
		name, area := target.Name, target.Area
		if in.Nick == nil && in.Area == nil {
			return badRequest("Choose a name or area to correct.")
		}
		if in.Nick != nil {
			name = clean(*in.Nick, 30)
			if name == "" || utf8.RuneCountInString(strings.TrimSpace(*in.Nick)) > 30 {
				return badRequest("Use a name with 1 to 30 characters.")
			}
			if !target.isAdmin() && strings.Contains(strings.ToLower(name), "admin") {
				return badRequest("Use the customer's own name, without an admin title.")
			}
		}
		if in.Area != nil {
			area = clean(*in.Area, 60)
			if area == "" || utf8.RuneCountInString(strings.TrimSpace(*in.Area)) > 60 {
				return badRequest("Use an area with 1 to 60 characters. Location changes are made by the customer.")
			}
		}
		before["nick"], before["area"] = target.Name, target.Area
		after["nick"], after["area"] = name, area
		_, err = tx.ExecContext(ctx, `UPDATE users SET name=$2, area=$3, updated_at=now() WHERE id=$1`, target.ID, name, area)
	case "dues_confirm":
		var fees int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(fee),0) FROM payments WHERE payee_id=$1 AND state='confirmed'`, target.ID).Scan(&fees); err != nil {
			return err
		}
		if in.Amount < verified || in.Amount > fees {
			return badRequest("Confirmed commission must stay between the previously confirmed total and the total owed.")
		}
		before["verified"], after["verified"] = verified, in.Amount
		_, err = tx.ExecContext(ctx, `UPDATE users SET dues_verified=$2, updated_at=now() WHERE id=$1`, target.ID, in.Amount)
	case "reset_pin":
		if target.ID == me.ID {
			return badRequest("Use your account's Change PIN or Forgot PIN option.")
		}
		_, err = tx.ExecContext(ctx, `UPDATE users SET pin_hash='', recovery_hash='', pin_fails=0, pin_locked_until=NULL, updated_at=now() WHERE id=$1`, target.ID)
		after["requiresNewLoginPIN"] = true
		revoke = true
	case "reset_2fa": // a staff member lost their phone: they set up the authenticator again after their PIN
		if target.ID == me.ID {
			return badRequest("Use Replace authenticator in your own admin settings.")
		}
		if !target.isAdmin() {
			return badRequest("Only staff have two-step login.")
		}
		err = clearTOTPTx(ctx, tx, target.ID)
		after["requiresNewAuthenticator"] = true
	case "make_admin", "remove_admin", "set_role":
		if target.ID == me.ID {
			return badRequest("You can't change your own staff access.")
		}
		scope := in.Scope
		if in.Role != "" {
			if scope != "" && scope != in.Role {
				return badRequest("Choose one staff role.")
			}
			scope = in.Role
		}
		if in.Action == "make_admin" {
			scope = "operations"
		} else if in.Action == "remove_admin" {
			scope = "user"
		}
		if scope != "user" && !staffRoles[scope] {
			return badRequest("Choose customer, support, support lead, operations or finance access.")
		}
		// Staff join by invitation only: this action changes or ends the access of someone who already is staff.
		if !target.isAdmin() && scope != "user" {
			return errInviteOnly
		}
		role, storedScope := "admin", scope
		if scope == "user" {
			role, storedScope = "user", "operations"
		}
		before["role"], after["role"] = a.adminRole(target), scope
		changedRole = target.Role != role || target.AdminScope != storedScope
		_, err = tx.ExecContext(ctx, `UPDATE users SET role=$2, admin_scope=$3, admin_access_revoked=$4,
			paused=CASE WHEN $2='admin' THEN FALSE ELSE paused END, updated_at=now() WHERE id=$1`, target.ID, role, storedScope, role == "user")
		revoke = changedRole
		if err == nil && role == "user" { // staff who leave take no authenticator with them
			err = clearTOTPTx(ctx, tx, target.ID)
		}
	}
	if err != nil {
		return err
	}
	if revoke {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET revoked_at=COALESCE(revoked_at,now()), admin_unlocked_until=NULL WHERE user_id=$1`, target.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM login_tickets WHERE user_id=$1`, target.ID); err != nil {
			return err
		}
		if target.Phone != "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM otp_codes WHERE phone=$1`, target.Phone); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM push_devices WHERE user_id=$1`, target.ID); err != nil {
			return err
		}
	}
	if err := a.auditTx(r, tx, "admin.user."+in.Action, target.PublicID, map[string]any{"reason": reason, "before": before, "after": after}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if changedRole {
		a.invalidateConfig()
	}
	if revoke {
		a.publish(context.WithoutCancel(ctx), event{Type: "kick", Users: []int64{target.ID}})
	} else {
		a.publish(context.WithoutCancel(ctx), event{Type: "changed", Users: []int64{target.ID}})
	}
	return ok(w, nil)
}
