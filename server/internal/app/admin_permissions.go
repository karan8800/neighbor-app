package app

import (
	"database/sql"
	"net/http"
	"strings"
)

var ownerPermissions = []string{
	"view_users", "view_orders", "manage_orders", "manage_users", "view_finance",
	"manage_finance", "manage_staff", "manage_settings", "view_audit", "view_contacts", "view_private_files", "support_desk", "support_senior",
	"manage_restaurants", "refund_orders", "approve_refunds", "reveal_contacts", "manage_reels",
}

// staffRoles are the roles a staff member can hold. The Owner is not one of them: Owner access comes only from
// the server's OWNER_PHONES / OWNER_EMAILS settings, so the panel can never create a second Owner.
var staffRoles = map[string]bool{"operations": true, "support": true, "support_lead": true, "finance": true}

// adminLevel orders staff from 0 (not staff) to 3 (the Owner).
func adminLevel(role string) int {
	switch role {
	case "owner":
		return 3
	case "operations", "support_lead", "finance":
		return 2
	case "support":
		return 1
	}
	return 0
}

func containsIdentity(values []string, value string) bool {
	if value == "" {
		return false
	}
	for _, candidate := range values {
		if strings.EqualFold(strings.TrimSpace(candidate), value) {
			return true
		}
	}
	return false
}

// Phone values can only be established through OTP verification. Email owner
// access additionally requires the verified Google identity, never a display field.
func (a *App) isOwnerIdentity(u *user) bool {
	return u != nil && (containsIdentity(a.cfg.OwnerPhones, u.Phone) || u.Google && containsIdentity(a.cfg.OwnerEmails, u.Email))
}

func (a *App) adminRole(u *user) string {
	if !u.isAdmin() {
		return "user"
	}
	if a.isOwnerIdentity(u) {
		return "owner"
	}
	switch u.AdminScope {
	case "support", "support_lead", "finance":
		return u.AdminScope
	case "", "operations":
		return "operations"
	default:
		return "user" // malformed/unknown scopes fail closed
	}
}

func (a *App) adminPermissions(u *user) []string {
	switch a.adminRole(u) {
	case "owner":
		return append([]string{}, ownerPermissions...)
	case "operations":
		return []string{"view_users", "view_orders", "manage_orders", "manage_users", "support_desk", "support_senior", "manage_restaurants", "refund_orders", "approve_refunds", "reveal_contacts", "manage_reels"}
	case "support_lead":
		return []string{"view_users", "view_orders", "support_desk", "support_senior", "refund_orders", "approve_refunds", "reveal_contacts"}
	case "support":
		return []string{"view_users", "view_orders", "support_desk", "refund_orders"}
	case "finance":
		return []string{"view_finance", "manage_finance"}
	default:
		return []string{}
	}
}

func (a *App) hasAdminPermission(u *user, permission string) bool {
	for _, granted := range a.adminPermissions(u) {
		if granted == permission {
			return true
		}
	}
	return false
}

func (a *App) requireAdminPermission(r *http.Request, permission string) error {
	if !a.hasAdminPermission(currentUser(r), permission) {
		return errForbidden
	}
	return nil
}

// Hold the actor row while applying privileged writes. Staff changes and session
// revocation cannot race a request that was authorized from an older snapshot.
func (a *App) requireAdminPermissionTx(r *http.Request, tx *sql.Tx, permission string) error {
	me, session := currentUser(r), currentSession(r)
	if me == nil || session == nil {
		return errUnauthorized
	}
	u := &user{ID: me.ID}
	if err := tx.QueryRowContext(r.Context(), `SELECT public_id, role, admin_scope, COALESCE(phone,''), COALESCE(email,''), google_sub IS NOT NULL
		FROM users WHERE id=$1 FOR UPDATE`, me.ID).Scan(&u.PublicID, &u.Role, &u.AdminScope, &u.Phone, &u.Email, &u.Google); err != nil {
		return err
	}
	if !a.hasAdminPermission(u, permission) {
		return errForbidden
	}
	// Callers may apply a stricter owner-only target rule after this check. Keep
	// those checks on the same freshly locked identity, not the middleware snapshot.
	me.Role, me.AdminScope, me.Phone, me.Email, me.Google = u.Role, u.AdminScope, u.Phone, u.Email, u.Google
	var active bool
	if err := tx.QueryRowContext(r.Context(), `SELECT EXISTS (SELECT 1 FROM sessions WHERE token_hash=$1 AND user_id=$2
		AND revoked_at IS NULL AND expires_at>now() AND admin_unlocked_until>now())`, session.TokenHash, me.ID).Scan(&active); err != nil {
		return err
	}
	if !active {
		return errf(http.StatusLocked, "admin_locked", "Unlock the admin panel with your PIN.")
	}
	return nil
}

func (a *App) adminAccess(w http.ResponseWriter, r *http.Request) error {
	u := currentUser(r)
	if !u.isAdmin() {
		return errForbidden
	}
	return ok(w, a.adminAccessData(u))
}

func (a *App) adminAccessData(u *user) map[string]any {
	return map[string]any{
		"role": a.adminRole(u), "level": adminLevel(a.adminRole(u)), "permissions": a.adminPermissions(u),
		"me":              map[string]any{"id": u.PublicID, "nick": u.Name},
		"ownerConfigured": len(a.cfg.OwnerPhones)+len(a.cfg.OwnerEmails) > 0,
	}
}
