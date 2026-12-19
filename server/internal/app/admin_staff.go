package app

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Staff accounts (docs/designs/food-delivery-v1.md §9.5, plan 4b part 2).
//
//   - Staff join by invitation only. The Owner invites one verified phone number or Google email for one role;
//     the invited person logs in with exactly that identity and types the invite code. There is no sign-up page
//     and no way to turn an arbitrary account into staff from the panel.
//   - High-risk actions (anything that changes who is staff, approving money above a limit) need a code from the
//     authenticator app typed in the last few minutes, on top of the unlocked panel. This applies only while
//     two-step login is switched on (ADMIN_SECRET_KEY).

const (
	freshCodeFor    = 5 * time.Minute
	inviteFor       = 72 * time.Hour
	inviteMaxFails  = 5
	inviteCodeChars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

var (
	errInviteOnly = conflict("invite_only", "Staff join by invitation. Send an invite from Team.")
	errFreshCode  = errf(http.StatusForbidden, "fresh_code_required", "Enter a new code from your authenticator app to do this.")
	inviteEmailRe = regexp.MustCompile(`^[^@\s]{1,64}@[^@\s]{1,180}\.[^@\s]{2,}$`)
)

// requireFreshTx lets a high-risk action through only when this session typed an authenticator code a moment ago.
func (a *App) requireFreshTx(r *http.Request, tx *sql.Tx) error {
	if !a.totpOn() {
		return nil
	}
	var fresh bool
	if err := tx.QueryRowContext(r.Context(), `SELECT EXISTS (SELECT 1 FROM sessions WHERE token_hash = $1 AND user_id = $2
		AND revoked_at IS NULL AND expires_at > now() AND admin_fresh_until > now())`, currentSession(r).TokenHash, currentUser(r).ID).Scan(&fresh); err != nil {
		return err
	}
	if !fresh {
		return errFreshCode
	}
	return nil
}

// POST /v1/admin/fresh {code | backupCode}: type a new authenticator code before a high-risk action.
// Wrong codes count like wrong PINs: five in a row lock the panel for 15 minutes.
func (a *App) adminFresh(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code       string `json:"code"`
		BackupCode string `json:"backupCode"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !a.totpOn() {
		return conflict("totp_off", "Two-step login is not switched on for this server.")
	}
	if in.Code == "" && in.BackupCode == "" {
		return badRequest("Enter the 6-digit code from your authenticator app.")
	}
	u, s, ctx := currentUser(r), currentSession(r), r.Context()
	if !a.rl.allow(fmt.Sprintf("totp:%d", u.ID), 10, 2) {
		return errRate
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.lockAdminPINSession(r, tx); err != nil {
		return err
	}
	var fails int
	if err := tx.QueryRowContext(ctx, `SELECT admin_pin_fails FROM users WHERE id = $1`, u.ID).Scan(&fails); err != nil {
		return err
	}
	good, err := a.secondFactorTx(ctx, tx, u.ID, in.Code, in.BackupCode)
	if err != nil {
		return err
	}
	if !good {
		fails++
		if fails >= pinMaxFails { // lock the panel everywhere, as a wrong PIN would
			if _, err := tx.ExecContext(ctx, `UPDATE users SET admin_pin_fails = 0, admin_pin_locked_until = $2 WHERE id = $1`, u.ID, time.Now().Add(pinLockFor)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE sessions SET admin_unlocked_until = NULL, admin_fresh_until = NULL WHERE user_id = $1`, u.ID); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			return errf(http.StatusTooManyRequests, "pin_locked", "Too many tries. Wait 15 minutes before trying again.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET admin_pin_fails = $2 WHERE id = $1`, u.ID, fails); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return badRequest("That code is wrong. Use the newest 6-digit code from your authenticator app.")
	}
	until := time.Now().Add(freshCodeFor)
	if _, err := tx.ExecContext(ctx, `UPDATE users SET admin_pin_fails = 0 WHERE id = $1`, u.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET admin_fresh_until = $2 WHERE token_hash = $1 AND user_id = $3`, s.TokenHash, until, u.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"freshUntil": until.UTC().Format(time.RFC3339)})
}

func newInviteCode() string {
	var sb strings.Builder
	for i := 0; i < 8; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(inviteCodeChars))))
		if err != nil {
			panic(err)
		}
		sb.WriteByte(inviteCodeChars[n.Int64()])
	}
	return sb.String()
}

// inviteIdentity reads the one phone number or email an invite is for.
func inviteIdentity(phone, email string) (p, e any, shown string, err error) {
	phone, email = strings.TrimSpace(phone), strings.ToLower(strings.TrimSpace(email))
	switch {
	case (phone == "") == (email == ""):
		return nil, nil, "", badRequest("Enter the phone number or the Google email this person logs in with, not both.")
	case phone != "":
		n, valid := normPhone(phone)
		if !valid {
			return nil, nil, "", badRequest("Enter a valid phone number.")
		}
		return n, nil, n, nil
	default:
		if !inviteEmailRe.MatchString(email) {
			return nil, nil, "", badRequest("Enter a valid email address.")
		}
		return nil, email, email, nil
	}
}

// POST /v1/admin/staff/invites {role, phone | email, reason} → {id, code, expiresAt}. The code is shown once.
func (a *App) adminInviteCreate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Role   string `json:"role"`
		UserID string `json:"userId"`
		Phone  string `json:"phone"`
		Email  string `json:"email"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !staffRoles[in.Role] {
		return badRequest("Choose support, support lead, operations or finance.")
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if in.UserID != "" { // an existing account: its own verified phone number, or else its Google email, is invited
		if in.Phone != "" || in.Email != "" {
			return badRequest("Choose the account, or type a phone number or email, not both.")
		}
		if err := a.requireAdminPermission(r, "manage_staff"); err != nil {
			return err
		}
		var userPhone, userEmail string
		err := a.db.QueryRowContext(ctx, `SELECT COALESCE(phone, ''), CASE WHEN google_sub IS NOT NULL THEN COALESCE(email, '') ELSE '' END
			FROM users WHERE public_id = $1`, in.UserID).Scan(&userPhone, &userEmail)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if userPhone == "" && userEmail == "" {
			return conflict("no_identity", "This account has no verified phone number or Google email to invite.")
		}
		if in.Phone = userPhone; userPhone == "" {
			in.Email = userEmail
		}
	}
	phone, email, shown, err := inviteIdentity(in.Phone, in.Email)
	if err != nil {
		return err
	}
	if !a.rl.allow("invite:"+me.PublicID, 10, 1) {
		return errRate
	}
	if containsIdentity(a.cfg.OwnerPhones, shown) || containsIdentity(a.cfg.OwnerEmails, shown) {
		return badRequest("That is the Owner's own login.")
	}
	tx, err := a.adminFoodTx(r, "manage_staff")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireFreshTx(r, tx); err != nil {
		return err
	}
	var already bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE role = 'admin'
		AND (phone = $1 OR (google_sub IS NOT NULL AND lower(email) = $2)))`, phone, email).Scan(&already); err != nil {
		return err
	}
	if already {
		return conflict("already_staff", "This person is already staff. Change their role instead.")
	}
	// an older invite for the same person is closed, so only the newest code works
	if _, err := tx.ExecContext(ctx, `UPDATE admin_invites SET revoked_at = now() WHERE accepted_at IS NULL AND revoked_at IS NULL
		AND (phone = $1 OR lower(email) = $2)`, phone, email); err != nil {
		return err
	}
	id, code, expires := newPublicID('i'), newInviteCode(), time.Now().Add(inviteFor)
	if _, err := tx.ExecContext(ctx, `INSERT INTO admin_invites (public_id, role, phone, email, code_hash, invited_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, in.Role, phone, email, hashSecret(code), me.ID, expires); err != nil {
		return err
	}
	// the audit names the person and the role, never the code
	if err := a.auditTx(r, tx, "admin.staff.invite", id, map[string]any{"reason": reason, "role": in.Role, "for": shown}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"id": id, "role": in.Role, "for": shown, "code": code[:4] + "-" + code[4:], "expiresAt": expires.UTC().Format(time.RFC3339)})
}

// GET /v1/admin/staff/invites: the newest invites and what became of them.
func (a *App) adminInvites(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_staff"); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT i.public_id, i.role, COALESCE(i.phone, i.email), i.expires_at, i.created_at, inv.name,
			CASE WHEN i.accepted_at IS NOT NULL THEN 'accepted' WHEN i.revoked_at IS NOT NULL THEN 'revoked'
			     WHEN i.expires_at <= now() THEN 'expired' ELSE 'open' END,
			COALESCE(acc.public_id, ''), COALESCE(acc.name, '')
		FROM admin_invites i JOIN users inv ON inv.id = i.invited_by LEFT JOIN users acc ON acc.id = i.accepted_by
		ORDER BY i.id DESC LIMIT 100`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, role, who, by, status, accID, accName string
		var expires, created time.Time
		if err := rows.Scan(&id, &role, &who, &expires, &created, &by, &status, &accID, &accName); err != nil {
			return err
		}
		m := map[string]any{"id": id, "role": role, "for": who, "status": status, "invitedBy": by,
			"expiresAt": expires.UTC().Format(time.RFC3339), "createdAt": created.UTC().Format(time.RFC3339)}
		if accID != "" {
			m["acceptedBy"] = map[string]any{"id": accID, "name": accName}
		}
		items = append(items, m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

// POST /v1/admin/staff/invites/{id}/revoke {reason}
func (a *App) adminInviteRevoke(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	tx, err := a.adminFoodTx(r, "manage_staff")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(r.Context(), `UPDATE admin_invites SET revoked_at = now() WHERE public_id = $1
		AND accepted_at IS NULL AND revoked_at IS NULL`, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return conflict("invite_closed", "This invite is not open any more.")
	}
	if err := a.auditTx(r, tx, "admin.staff.invite_revoked", chi.URLParam(r, "id"), map[string]any{"reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, nil)
}

// POST /v1/staff/invite/accept {code}: the invited person, logged in with the invited phone number or Google
// email, becomes staff with the invite's role. The answer is the same whether no invite exists or the code is
// wrong, so the endpoint does not tell strangers who was invited.
func (a *App) staffInviteAccept(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	code := normRecovery(in.Code)
	if len(code) != 8 {
		return badRequest("Enter the 8-character invite code.")
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow(fmt.Sprintf("invite-accept:%d", me.ID), 5, 1) || !a.rl.allow("invite-accept-ip:"+a.clientIP(r), 20, 5) {
		return errRate
	}
	wrong := badRequest("That invite code is not right for this account. Log in with the phone number or Google email that was invited.")
	tx, err := a.begin(ctx, "staff_invite")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	u := &user{ID: me.ID}
	if err := tx.QueryRowContext(ctx, `SELECT public_id, role, COALESCE(phone, ''), COALESCE(email, ''), google_sub IS NOT NULL, paused, pin_hash <> ''
		FROM users WHERE id = $1 FOR UPDATE`, me.ID).Scan(&u.PublicID, &u.Role, &u.Phone, &u.Email, &u.Google, &u.Paused, &u.PinSet); err != nil {
		return err
	}
	if u.Paused {
		return errForbidden
	}
	if u.isAdmin() {
		return conflict("already_staff", "You are already staff.")
	}
	googleEmail := ""
	if u.Google { // an email counts only when Google verified it
		googleEmail = strings.ToLower(u.Email)
	}
	var inviteID int64
	var invitePID, role, hash string
	var fails int
	err = tx.QueryRowContext(ctx, `SELECT id, public_id, role, code_hash, fails FROM admin_invites
		WHERE accepted_at IS NULL AND revoked_at IS NULL AND expires_at > now()
		  AND (($1::text <> '' AND phone = $1::text) OR ($2::text <> '' AND lower(email) = $2::text))
		ORDER BY id DESC LIMIT 1 FOR UPDATE`, u.Phone, googleEmail).Scan(&inviteID, &invitePID, &role, &hash, &fails)
	if errors.Is(err, sql.ErrNoRows) {
		return wrong
	}
	if err != nil {
		return err
	}
	if !checkSecret(hash, code) {
		fails++
		if _, err := tx.ExecContext(ctx, `UPDATE admin_invites SET fails = $2::int, revoked_at = CASE WHEN $2::int >= $3::int THEN now() END WHERE id = $1`,
			inviteID, fails, inviteMaxFails); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return wrong
	}
	if !u.PinSet {
		return conflict("pin_needed", "Create your account PIN first, then accept the invite.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET role = 'admin', admin_scope = $2, admin_access_revoked = FALSE, updated_at = now() WHERE id = $1`, u.ID, role); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE admin_invites SET accepted_at = now(), accepted_by = $2 WHERE id = $1`, inviteID, u.ID); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.staff.invite_accepted", u.PublicID, map[string]any{"invite": invitePID, "role": role}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.invalidateConfig()
	return ok(w, map[string]any{"role": role})
}
