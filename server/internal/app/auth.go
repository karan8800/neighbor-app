package app

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"strings"
	"time"
)

const (
	sessionCookie   = "nb_session"
	sessionTTL      = 30 * 24 * time.Hour
	otpTTL          = 5 * time.Minute
	otpMaxAttempts  = 5
	otpResendGap    = 30 * time.Second
	otpMaxPerHour   = 5
	adminUnlockIdle = 15 * time.Minute
	pinIterations   = 210000
)

type user struct {
	ID          int64
	PublicID    string
	Phone       string
	Name        string
	Area        string
	Lat, Lng    sql.NullFloat64
	UPI         string
	Role        string
	AdminScope  string
	Paused      bool
	PinSet      bool
	AdminPinSet bool
	Email       string
	Google      bool
	Nearby      nearbyState
	Mode        string // the current session's side of the app (customer, shop, …)
}

func (u *user) isAdmin() bool { return u != nil && u.Role == "admin" }

type session struct {
	TokenHash     string
	AdminUnlocked bool
	Mode          string // customer | shop | kitchen | captain: which side of the app this session is on
}

func currentUser(r *http.Request) *user { u, _ := r.Context().Value(keyUser).(*user); return u }
func currentSession(r *http.Request) *session {
	s, _ := r.Context().Value(keySession).(*session)
	return s
}
func sha(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }

func (a *App) otpHash(phone, code string) string {
	m := hmac.New(sha256.New, []byte(a.cfg.OTPPepper))
	m.Write([]byte(phone + ":" + code))
	return hex.EncodeToString(m.Sum(nil))
}

func randomDigits(n int) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		d, _ := rand.Int(rand.Reader, big.NewInt(10))
		sb.WriteByte(byte('0' + d.Int64()))
	}
	return sb.String()
}

// ---------- OTP login ----------

var errPhoneSignupClosed = errf(http.StatusForbidden, "phone_signup_closed",
	"New accounts are made with Google. Tap Continue with Google to sign up.")

// phoneLoginAllowed: while phone sign-up is closed (no real SMS yet), a number may log in only if it
// belongs to an account that already has a PIN (the PIN is then the real check), or to the owner or a
// configured admin. Nobody can create an account, or claim one without a PIN, by typing a number.
func (a *App) phoneLoginAllowed(ctx context.Context, q queryer, phone string) error {
	if !a.cfg.PhoneSignupClosed || containsIdentity(a.cfg.OwnerPhones, phone) {
		return nil
	}
	for _, p := range a.cfg.AdminPhones {
		if p == phone {
			return nil
		}
	}
	var hasPin bool
	err := q.QueryRowContext(ctx, `SELECT pin_hash <> '' FROM users WHERE phone = $1`, phone).Scan(&hasPin)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !hasPin {
		return errPhoneSignupClosed
	}
	return err
}

func (a *App) sendOTP(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Phone string `json:"phone"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	phone, valid := normPhone(in.Phone)
	if !valid {
		return badRequest("Enter a valid 10-digit Indian mobile number.")
	}
	if !a.rl.allow("otp-ip:"+a.clientIP(r), a.otpIPBurst, a.otpIPBurst) {
		return errRate
	}
	ctx := r.Context()
	if err := a.phoneLoginAllowed(ctx, a.db, phone); err != nil {
		return err
	}
	var lastSent, windowStart time.Time
	var sentCount int
	err := a.db.QueryRowContext(ctx, `SELECT last_sent_at, window_start, sent_count FROM otp_codes WHERE phone = $1`, phone).Scan(&lastSent, &windowStart, &sentCount)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	now := time.Now()
	if err == nil {
		if now.Sub(lastSent) < otpResendGap {
			return errf(http.StatusTooManyRequests, "otp_wait", fmt.Sprintf("Please wait %d seconds before asking for a new code.", int((otpResendGap-now.Sub(lastSent)).Seconds())+1))
		}
		if now.Sub(windowStart) < time.Hour && sentCount >= otpMaxPerHour {
			return errf(http.StatusTooManyRequests, "otp_limit", "Too many codes requested. Try again in an hour.")
		}
	}
	code := randomDigits(6)
	_, err = a.db.ExecContext(ctx, `
		INSERT INTO otp_codes (phone, code_hash, expires_at, attempts, sent_count, window_start, last_sent_at)
		VALUES ($1, $2, $3, 0, 1, now(), now())
		ON CONFLICT (phone) DO UPDATE SET code_hash = $2, expires_at = $3, attempts = 0, last_sent_at = now(),
		  sent_count = CASE WHEN otp_codes.window_start < now() - interval '1 hour' THEN 1 ELSE otp_codes.sent_count + 1 END,
		  window_start = CASE WHEN otp_codes.window_start < now() - interval '1 hour' THEN now() ELSE otp_codes.window_start END`,
		phone, a.otpHash(phone, code), now.Add(otpTTL))
	if err != nil {
		return err
	}
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := a.sms.SendOTP(sctx, phone, code); err != nil {
		return errf(http.StatusBadGateway, "sms_failed", "We couldn't send the SMS. Please try again.")
	}
	resp := map[string]any{"ok": true, "phone": phone}
	if a.cfg.DevMode {
		if a.cfg.DevShowAdminOTP || !a.isAdminPhone(ctx, phone) {
			resp["devCode"] = code
		} else {
			resp["devAdmin"] = true // admin codes stay in the server log only
		}
	}
	return ok(w, resp)
}

// isAdminPhone reports whether this number logs in as an admin (from ADMIN_PHONES or made admin later).
func (a *App) isAdminPhone(ctx context.Context, phone string) bool {
	if containsIdentity(a.cfg.OwnerPhones, phone) {
		return true
	}
	for _, p := range a.cfg.AdminPhones {
		if p == phone {
			return true
		}
	}
	var admin bool
	err := a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE phone = $1 AND role = 'admin')`, phone).Scan(&admin)
	return err != nil || admin // on a database error, treat as admin and keep the code hidden
}

func (a *App) verifyOTP(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Phone string `json:"phone"`
		Code  string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	phone, valid := normPhone(in.Phone)
	code := strings.TrimSpace(in.Code)
	if !valid || len(code) != 6 {
		return badRequest("Enter the 6-digit code.")
	}
	if !a.rl.allow("verify-ip:"+a.clientIP(r), a.verifyIPBurst, a.verifyIPBurst) {
		return errRate
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var hash string
	var expires time.Time
	var attempts int
	err = tx.QueryRowContext(ctx, `SELECT code_hash, expires_at, attempts FROM otp_codes WHERE phone = $1 FOR UPDATE`, phone).Scan(&hash, &expires, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return badRequest("Ask for a code first.")
	} else if err != nil {
		return err
	}
	if time.Now().After(expires) {
		return badRequest("This code has expired. Ask for a new one.")
	}
	if attempts >= otpMaxAttempts {
		return errf(http.StatusTooManyRequests, "otp_locked", "Too many wrong tries. Ask for a new code.")
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(a.otpHash(phone, code))) != 1 {
		if _, err := tx.ExecContext(ctx, `UPDATE otp_codes SET attempts = attempts + 1 WHERE phone = $1`, phone); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return badRequest("That code is wrong.")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM otp_codes WHERE phone = $1`, phone); err != nil {
		return err
	}
	if err := a.phoneLoginAllowed(ctx, tx, phone); err != nil {
		if err2 := tx.Commit(); err2 != nil { // the used code stays deleted
			return err2
		}
		return err
	}
	role := "user"
	owner := containsIdentity(a.cfg.OwnerPhones, phone)
	if owner {
		role = "admin"
	}
	for _, p := range a.cfg.AdminPhones {
		if p == phone {
			role = "admin"
		}
	}
	var uid int64
	var isNew bool
	err = tx.QueryRowContext(ctx, `
		INSERT INTO users (public_id, phone, role) VALUES ($1, $2, $3)
		ON CONFLICT (phone) DO UPDATE SET role = CASE WHEN $3 = 'admin' AND (NOT users.admin_access_revoked OR $4) THEN 'admin' ELSE users.role END, updated_at = now()
		RETURNING id, (xmax = 0)`, newPublicID('u'), phone, role, owner).Scan(&uid, &isNew)
	if err != nil {
		return err
	}
	out, err := a.loginStep(ctx, tx, uid, "otp", isNew) // next: the account PIN
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, out)
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) error {
	if s := currentSession(r); s != nil {
		if _, err := a.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash = $1`, s.TokenHash); err != nil {
			return err
		}
		a.forgetSessionDevices(r.Context(), s.TokenHash)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: a.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	return ok(w, nil)
}

// ---------- sessions ----------

func (a *App) loadSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := ""
		if c, err := r.Cookie(sessionCookie); err == nil {
			token = c.Value
		}
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			token = strings.TrimPrefix(auth, "Bearer ")
		}
		if token == "" || len(token) > 100 {
			next.ServeHTTP(w, r)
			return
		}
		th := sha(token)
		u := &user{}
		var unlocked, revoked sql.NullTime
		err := a.queryRow(r.Context(), `
			SELECT u.id, u.public_id, COALESCE(u.phone, ''), u.name, u.area, ST_Y(u.loc::geometry), ST_X(u.loc::geometry), u.upi, u.role, u.paused, u.pin_hash <> '', s.admin_unlocked_until,
			       COALESCE(u.email, ''), u.google_sub IS NOT NULL, s.revoked_at, u.admin_scope, u.admin_pin_hash <> '',
			       s.nearby_mode, s.nearby_revision, s.nearby_area, ST_Y(s.nearby_loc::geometry), ST_X(s.nearby_loc::geometry), s.nearby_observed_at, s.nearby_updated_at,
			       s.mode
			FROM sessions s JOIN users u ON u.id = s.user_id
			WHERE s.token_hash = $1 AND s.expires_at > now()`, th).
			Scan(&u.ID, &u.PublicID, &u.Phone, &u.Name, &u.Area, &u.Lat, &u.Lng, &u.UPI, &u.Role, &u.Paused, &u.PinSet, &unlocked, &u.Email, &u.Google, &revoked, &u.AdminScope, &u.AdminPinSet,
				&u.Nearby.Mode, &u.Nearby.Revision, &u.Nearby.Area, &u.Nearby.Lat, &u.Nearby.Lng, &u.Nearby.ObservedAt, &u.Nearby.UpdatedAt,
				&u.Mode)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]string{"code": "unavailable", "message": "Please try again in a moment."}})
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if revoked.Valid { // this device was logged out by a newer login elsewhere
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), keyRevoked, true)))
			return
		}
		s := &session{TokenHash: th, AdminUnlocked: unlocked.Valid && unlocked.Time.After(time.Now()), Mode: u.Mode}
		u.Nearby.Context = sha("nearby:" + th)
		ctx := context.WithValue(context.WithValue(r.Context(), keyUser, u), keySession, s)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *App) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		if u == nil {
			e := errUnauthorized
			if v, _ := r.Context().Value(keyRevoked).(bool); v {
				e = errSignedOutElsewhere
			}
			h(func(http.ResponseWriter, *http.Request) error { return e })(w, r)
			return
		}
		if !a.rl.allow(fmt.Sprintf("user:%d", u.ID), 60, 300) {
			h(func(http.ResponseWriter, *http.Request) error { return errRate })(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).isAdmin() {
			h(func(http.ResponseWriter, *http.Request) error { return errForbidden })(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Admin data and actions always need a recent verified PIN on this session.
// Each admin request slides the 15-minute window.
func (a *App) requireAdminUnlocked(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, s := currentUser(r), currentSession(r)
		if u == nil || s == nil || (!u.PinSet && !u.AdminPinSet) || !s.AdminUnlocked {
			h(func(http.ResponseWriter, *http.Request) error {
				return errf(http.StatusLocked, "admin_locked", "Unlock the admin panel with your PIN.")
			})(w, r)
			return
		}
		result, err := a.db.ExecContext(r.Context(), `UPDATE sessions SET admin_unlocked_until = $2 WHERE token_hash = $1
			AND revoked_at IS NULL AND expires_at>now() AND admin_unlocked_until>now()`, s.TokenHash, time.Now().Add(adminUnlockIdle))
		if err != nil {
			h(func(http.ResponseWriter, *http.Request) error { return err })(w, r)
			return
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			h(func(http.ResponseWriter, *http.Request) error { return errUnauthorized })(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- admin PIN (server-side, PBKDF2-SHA256) ----------

func hashSecret(secret string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key, _ := pbkdf2.Key(sha256.New, secret, salt, pinIterations, 32)
	return fmt.Sprintf("pbkdf2$%d$%s$%s", pinIterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func checkSecret(stored, secret string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2" {
		return false
	}
	var iter int
	if _, err := fmt.Sscanf(parts[1], "%d", &iter); err != nil || iter < 10000 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, secret, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

func validPin(p string) bool {
	if len(p) < 4 || len(p) > 8 {
		return false
	}
	for _, c := range p {
		if c < '0' || c > '9' {
			return false
		}
	}
	if strings.Count(p, string(p[0])) == len(p) || strings.Contains("0123456789", p) || strings.Contains("9876543210", p) {
		return false
	}
	return true
}

func normRecovery(c string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 32
		}
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, c)
}

func (a *App) pinStatus(w http.ResponseWriter, r *http.Request) error {
	u, s := currentUser(r), currentSession(r)
	// totp: "off" (PIN only), "on" (the unlock also needs a code) or "enroll" (set up the authenticator after the PIN)
	totp, err := a.totpState(r.Context(), a.db, u.ID)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"pinSet": u.PinSet || u.AdminPinSet, "dedicatedPinSet": u.AdminPinSet,
		"unlocked": (u.PinSet || u.AdminPinSet) && s != nil && s.AdminUnlocked, "totp": totp})
}

func (a *App) pinUnlock(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Pin        string `json:"pin"`
		Recovery   string `json:"recovery"`
		Code       string `json:"code"`       // the 6-digit code from the authenticator app
		BackupCode string `json:"backupCode"` // or a one-time backup code
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u, s := currentUser(r), currentSession(r)
	if !a.rl.allow(fmt.Sprintf("pin:%d", u.ID), 5, 1) {
		return errf(http.StatusTooManyRequests, "pin_locked", "Too many tries. Wait a few minutes and try again.")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var pinHash, loginHash, recHash, role string
	var fails int
	var locked sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT admin_pin_hash, pin_hash, admin_recovery_hash, admin_pin_fails, admin_pin_locked_until, role
		FROM users WHERE id=$1 FOR UPDATE`, u.ID).Scan(&pinHash, &loginHash, &recHash, &fails, &locked, &role); err != nil {
		return err
	}
	if role != "admin" {
		return errForbidden
	}
	if locked.Valid && locked.Time.After(time.Now()) {
		return errf(http.StatusTooManyRequests, "pin_locked", "Too many tries. Wait 15 minutes before trying again.")
	}
	if pinHash == "" {
		pinHash = loginHash
	}
	if pinHash == "" {
		return errf(http.StatusLocked, "admin_pin_required", "Log out and sign in to create your account PIN before opening admin.")
	}
	// wrong counts a wrong PIN or a wrong second-step code: five in a row lock the panel for 15 minutes.
	wrong := func(msg string) error {
		fails++
		var lockUntil any
		if fails >= pinMaxFails {
			fails, lockUntil = 0, time.Now().Add(pinLockFor)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET admin_pin_fails=$2, admin_pin_locked_until=$3 WHERE id=$1`, u.ID, fails, lockUntil); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if lockUntil != nil {
			return errf(http.StatusTooManyRequests, "pin_locked", "Too many tries. Wait 15 minutes before trying again.")
		}
		return badRequest(msg)
	}
	recovered := in.Recovery != "" && recHash != "" && checkSecret(recHash, normRecovery(in.Recovery))
	if !recovered && (in.Pin == "" || !checkSecret(pinHash, in.Pin)) {
		return wrong("That PIN or code is wrong.")
	}
	// The second step. A staff member who has not set up an authenticator yet gets a short window to do only that.
	totp, err := a.totpState(ctx, tx, u.ID)
	if err != nil {
		return err
	}
	if totp == "on" {
		if in.Code == "" && in.BackupCode == "" {
			return errf(http.StatusBadRequest, "totp_required", "Enter the 6-digit code from your authenticator app.")
		}
		good, err := a.secondFactorTx(ctx, tx, u.ID, in.Code, in.BackupCode)
		if err != nil {
			return err
		}
		if !good {
			return wrong("That code is wrong. Use the newest 6-digit code from your authenticator app.")
		}
	}
	if recovered {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET admin_pin_hash='', admin_recovery_hash='', updated_at=now() WHERE id=$1`, u.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET admin_unlocked_until=NULL WHERE user_id=$1`, u.ID); err != nil {
			return err
		}
		if err := a.auditTx(r, tx, "admin.pin_recovered", u.PublicID, nil); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET admin_pin_fails=0, admin_pin_locked_until=NULL WHERE id=$1`, u.ID); err != nil {
		return err
	}
	column, until := "admin_unlocked_until", time.Now().Add(adminUnlockIdle)
	if totp == "enroll" {
		column, until = "admin_setup_until", time.Now().Add(totpSetupWindow)
	}
	var fresh any // a code typed at unlock also counts as fresh for high-risk actions
	if totp == "on" {
		fresh = time.Now().Add(freshCodeFor)
	}
	result, err := tx.ExecContext(ctx, `UPDATE sessions SET `+column+`=$2, admin_fresh_until=$4 WHERE token_hash=$1 AND user_id=$3 AND revoked_at IS NULL AND expires_at>now()`, s.TokenHash, until, u.ID, fresh)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errUnauthorized
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true, "unlocked": totp != "enroll", "totp": totp})
}

func (a *App) pinSet(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Pin string `json:"pin"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !validPin(in.Pin) {
		return badRequest("Use 4 to 8 digits that aren't easy to guess.")
	}
	u := currentUser(r)
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var sb strings.Builder
	for i := 0; i < 12; i++ {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		sb.WriteByte(alphabet[n.Int64()])
	}
	code := sb.String()
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.lockAdminPINSession(r, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET admin_pin_hash=$2, admin_recovery_hash=$3, admin_pin_fails=0, admin_pin_locked_until=NULL, updated_at=now() WHERE id=$1`, u.ID, hashSecret(in.Pin), hashSecret(code)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET admin_unlocked_until=CASE WHEN token_hash=$2 THEN $3::timestamptz ELSE NULL END WHERE user_id=$1`, u.ID, currentSession(r).TokenHash, time.Now().Add(adminUnlockIdle)); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.pin_set", u.PublicID, nil); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true, "recoveryCode": code[:4] + "-" + code[4:8] + "-" + code[8:]})
}

func (a *App) pinClear(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Pin string `json:"pin"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u := currentUser(r)
	if !a.rl.allow(fmt.Sprintf("pin:%d", u.ID), 5, 1) {
		return errRate
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.lockAdminPINSession(r, tx); err != nil {
		return err
	}
	var pinHash string
	if err := tx.QueryRowContext(ctx, `SELECT admin_pin_hash FROM users WHERE id=$1`, u.ID).Scan(&pinHash); err != nil {
		return err
	}
	if pinHash == "" || !checkSecret(pinHash, in.Pin) {
		return badRequest("Current PIN is wrong.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET admin_pin_hash='', admin_recovery_hash='', admin_pin_fails=0, admin_pin_locked_until=NULL, updated_at=now() WHERE id=$1`, u.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET admin_unlocked_until=NULL WHERE user_id=$1`, u.ID); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.pin_cleared", u.PublicID, nil); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, nil)
}

// Serialize credential changes with account resets and staff removal, then
// recheck the current session. No dashboard permission is needed to manage one's PIN.
func (a *App) lockAdminPINSession(r *http.Request, tx *sql.Tx) error {
	var role string
	if err := tx.QueryRowContext(r.Context(), `SELECT role FROM users WHERE id=$1 FOR UPDATE`, currentUser(r).ID).Scan(&role); err != nil {
		return err
	}
	if role != "admin" {
		return errForbidden
	}
	var active bool
	if err := tx.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM sessions WHERE token_hash=$1 AND user_id=$2
		AND revoked_at IS NULL AND expires_at>now() AND admin_unlocked_until>now())`, currentSession(r).TokenHash, currentUser(r).ID).Scan(&active); err != nil {
		return err
	}
	if !active {
		return errf(http.StatusLocked, "admin_locked", "Unlock the admin panel with your PIN.")
	}
	return nil
}

func (a *App) pinLock(w http.ResponseWriter, r *http.Request) error {
	_, err := a.db.ExecContext(r.Context(), `UPDATE sessions SET admin_unlocked_until = NULL WHERE token_hash = $1`, currentSession(r).TokenHash)
	if err != nil {
		return err
	}
	return ok(w, nil)
}

// ---------- profile ----------

func (a *App) getMe(w http.ResponseWriter, r *http.Request) error {
	u := currentUser(r)
	return ok(w, meJSON(u))
}

func meJSON(u *user) map[string]any {
	m := map[string]any{"id": u.PublicID, "phone": u.Phone, "email": u.Email, "google": u.Google, "nick": u.Name, "area": u.Area, "upi": u.UPI, "isAdmin": u.isAdmin(), "paused": u.Paused, "pinSet": u.PinSet, "lat": nil, "lng": nil}
	if u.Lat.Valid && u.Lng.Valid {
		m["lat"], m["lng"] = u.Lat.Float64, u.Lng.Float64
	}
	m["nearby"] = nearbyJSON(u)
	m["mode"] = firstOf(u.Mode, "customer")
	return m
}

func (a *App) updateMe(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Nick string   `json:"nick"`
		Area string   `json:"area"`
		Lat  *float64 `json:"lat"`
		Lng  *float64 `json:"lng"`
		UPI  string   `json:"upi"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u := currentUser(r)
	nick, area, upi := clean(in.Nick, 30), clean(in.Area, 60), strings.TrimSpace(in.UPI)
	if nick == "" {
		return badRequest("Enter your name.")
	}
	cfg, err := a.configFresh(r.Context())
	if err != nil {
		return err
	}
	adminName := cfg.AdminName
	if !u.isAdmin() && (strings.EqualFold(nick, adminName) || strings.Contains(strings.ToLower(nick), "admin")) {
		return badRequest("That name is reserved for the admin. Please use your own name.")
	}
	if upi != "" && !upiRe.MatchString(upi) {
		return badRequest("That UPI ID doesn't look right. It should look like name@bank.")
	}
	if in.Lat == nil || in.Lng == nil || !okLatLng(*in.Lat, *in.Lng) {
		return badRequest("Pick your area.")
	}
	// stored coarse (about 100 m) so exact homes are never exposed
	lat, lng := math.Round(*in.Lat*1000)/1000, math.Round(*in.Lng*1000)/1000
	ctx, s := r.Context(), currentSession(r)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Login locks the user before sessions; keep that order here too. Compare the
	// current saved profile, not the middleware snapshot or automatic GPS point.
	var oldName, oldArea string
	var oldLat, oldLng sql.NullFloat64
	if err = tx.QueryRowContext(ctx, `SELECT name, area, ST_Y(loc::geometry), ST_X(loc::geometry) FROM users WHERE id=$1 FOR UPDATE`, u.ID).Scan(&oldName, &oldArea, &oldLat, &oldLng); err != nil {
		return err
	}
	n, err := lockNearby(ctx, tx, u, s)
	if err != nil {
		return err
	}
	if oldName != "" && oldLat.Valid && oldLng.Valid && (oldArea != area || oldLat.Float64 != lat || oldLng.Float64 != lng) {
		if err = tx.QueryRowContext(ctx, `UPDATE sessions SET nearby_mode='manual', nearby_loc=NULL, nearby_area='', nearby_observed_at=NULL,
			nearby_updated_at=now(), nearby_revision=nearby_revision+1 WHERE token_hash=$1
			RETURNING nearby_mode, nearby_revision, nearby_area, ST_Y(nearby_loc::geometry), ST_X(nearby_loc::geometry), nearby_observed_at, nearby_updated_at`, s.TokenHash).
			Scan(&n.Mode, &n.Revision, &n.Area, &n.Lat, &n.Lng, &n.ObservedAt, &n.UpdatedAt); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE users SET name = $2, area = $3, loc = ST_SetSRID(ST_MakePoint($5, $4), 4326)::geography, upi = $6, updated_at = now() WHERE id = $1`,
		u.ID, nick, area, lat, lng, upi)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	u.Nearby = n
	u.Name, u.Area, u.UPI = nick, area, upi
	u.Lat, u.Lng = sql.NullFloat64{Float64: lat, Valid: true}, sql.NullFloat64{Float64: lng, Valid: true}
	return ok(w, meJSON(u))
}

func (a *App) claimDues(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Amount int `json:"amount"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// lock the unpaid fees before the user row, the same order payFee uses, so the two can't deadlock
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM payments WHERE payee_id = $1 AND state = 'confirmed' AND fee > 0 AND fee_paid_at IS NULL ORDER BY post_id FOR UPDATE`, u.ID); err != nil {
		return err
	}
	due, err := duesLeft(ctx, tx, u.ID)
	if err != nil {
		return err
	}
	if in.Amount <= 0 || in.Amount > due {
		return badRequest("That amount doesn't match what you owe.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET dues_claimed = dues_claimed + $2 WHERE id = $1`, u.ID, in.Amount); err != nil {
		return err
	}
	// mark the oldest orders this amount fully covers, so they no longer say "Pay now"
	if _, err := tx.ExecContext(ctx, `
		UPDATE payments p SET fee_paid_at = now(), fee_ref = 'dues', updated_at = now()
		FROM (SELECT post_id, SUM(fee) OVER (ORDER BY COALESCE(confirmed_at, updated_at), post_id) AS run
		      FROM payments WHERE payee_id = $1 AND state = 'confirmed' AND fee > 0 AND fee_paid_at IS NULL) c
		WHERE p.post_id = c.post_id AND c.run <= $2`, u.ID, in.Amount); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.audit(r, "dues.claimed", u.PublicID, map[string]any{"amount": in.Amount})
	return ok(w, nil)
}

// duesLeft is the app fee a payee still owes; call it with the user's fee rows locked.
func duesLeft(ctx context.Context, tx *sql.Tx, uid int64) (int, error) {
	var fees, claimed int
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE((SELECT SUM(fee) FROM payments WHERE payee_id = $1 AND state = 'confirmed'), 0), dues_claimed
		FROM users WHERE id = $1 FOR UPDATE`, uid).Scan(&fees, &claimed)
	return fees - claimed, err
}
