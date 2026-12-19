package app

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Staff two-step login (docs/designs/food-delivery-v1.md §9.5).
//
// Opening the admin panel or the care desk needs the PIN and then a 6-digit code from an authenticator app
// (TOTP, RFC 6238: HMAC-SHA1, 30-second steps, 6 digits, which every authenticator app supports).
//
//   - It is on when the server has ADMIN_SECRET_KEY. Without the key nothing changes (PIN only), so a deploy
//     can never lock the Owner out; with it, every staff member must set up their app before the panel opens.
//   - The secret is stored encrypted with a key derived from ADMIN_SECRET_KEY and bound to the staff member's
//     id, so a copied row is useless for another account and a database leak alone reveals no secret.
//   - A code is accepted for the current step and one step either side (clock drift), and never twice.
//   - Eight one-time backup codes are shown once at setup, for a lost phone. They are stored as keyed hashes.
//   - Wrong codes count on the same counter as wrong PINs: five lock the panel for 15 minutes.
//   - Break-glass for an Owner who lost both the phone and the backup codes: change ADMIN_SECRET_KEY in Render.
//     Stored secrets can then no longer be read, and every staff member sets up again after their PIN.

const (
	totpStepSeconds  = 30
	totpDigits       = 6
	totpSecretBytes  = 20
	totpSetupWindow  = 10 * time.Minute
	totpBackupCodes  = 8
	totpBackupLength = 10
)

var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// totpAt is the code for one 30-second step (RFC 4226 dynamic truncation).
func totpAt(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, n%1_000_000)
}

func (a *App) totpOn() bool { return a.cfg.AdminSecretKey != "" }

func (a *App) totpAEAD() (cipher.AEAD, error) {
	key := sha256.Sum256([]byte("neighbordoor-admin-totp:" + a.cfg.AdminSecretKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func totpAAD(userID int64) []byte { return []byte("admin_totp:" + strconv.FormatInt(userID, 10)) }

func (a *App) sealTOTP(userID int64, secret []byte) ([]byte, error) {
	aead, err := a.totpAEAD()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, secret, totpAAD(userID)), nil
}

// openTOTP returns nil when the stored secret cannot be read with the current key (the key was changed).
func (a *App) openTOTP(userID int64, sealed []byte) []byte {
	aead, err := a.totpAEAD()
	if err != nil || len(sealed) < aead.NonceSize() {
		return nil
	}
	secret, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], totpAAD(userID))
	if err != nil {
		return nil
	}
	return secret
}

type totpRow struct {
	Secret    []byte // nil when there is none that can be read
	Confirmed bool
	LastStep  int64
}

// loadTOTP reads a staff member's authenticator row. Pass lock inside a transaction that will change it.
func (a *App) loadTOTP(ctx context.Context, q rowQueryer, userID int64, lock bool) (totpRow, error) {
	query := `SELECT secret_enc, confirmed_at IS NOT NULL, last_step FROM admin_totp WHERE user_id = $1`
	if lock {
		query += ` FOR UPDATE`
	}
	var sealed []byte
	var t totpRow
	err := q.QueryRowContext(ctx, query, userID).Scan(&sealed, &t.Confirmed, &t.LastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return totpRow{}, nil
	}
	if err != nil {
		return totpRow{}, err
	}
	if t.Secret = a.openTOTP(userID, sealed); t.Secret == nil {
		return totpRow{}, nil
	}
	return t, nil
}

// totpState is "off" (the server has no key), "on" (set up) or "enroll" (must set up before the panel opens).
func (a *App) totpState(ctx context.Context, q rowQueryer, userID int64) (string, error) {
	if !a.totpOn() {
		return "off", nil
	}
	t, err := a.loadTOTP(ctx, q, userID, false)
	if err != nil {
		return "", err
	}
	if t.Secret != nil && t.Confirmed {
		return "on", nil
	}
	return "enroll", nil
}

// acceptTOTPTx checks a 6-digit code against the secret and, when right, remembers its step so it cannot be
// used again. The row must be locked.
func acceptTOTPTx(ctx context.Context, tx *sql.Tx, userID int64, t totpRow, code string, now time.Time) (bool, error) {
	if len(code) != totpDigits || t.Secret == nil {
		return false, nil
	}
	current := now.Unix() / totpStepSeconds
	for step := current - 1; step <= current+1; step++ {
		if step <= t.LastStep {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(totpAt(t.Secret, step)), []byte(code)) == 1 {
			_, err := tx.ExecContext(ctx, `UPDATE admin_totp SET last_step = $2, updated_at = now() WHERE user_id = $1`, userID, step)
			return err == nil, err
		}
	}
	return false, nil
}

func (a *App) backupHash(userID int64, code string) string {
	return sha(a.cfg.OTPPepper + ":admin-backup:" + strconv.FormatInt(userID, 10) + ":" + normRecovery(code))
}

// secondFactorTx checks the second step of a staff unlock: a code from the app, or a one-time backup code.
func (a *App) secondFactorTx(ctx context.Context, tx *sql.Tx, userID int64, code, backup string) (bool, error) {
	if backup != "" {
		res, err := tx.ExecContext(ctx, `UPDATE admin_backup_codes SET used_at = now() WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`,
			userID, a.backupHash(userID, backup))
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n == 1, nil
	}
	t, err := a.loadTOTP(ctx, tx, userID, true)
	if err != nil {
		return false, err
	}
	return acceptTOTPTx(ctx, tx, userID, t, strings.TrimSpace(code), time.Now())
}

var errTOTPSetupClosed = errf(http.StatusLocked, "admin_locked", "Enter your PIN again to set up two-step login.")

// totpSetupTx checks that this session may set up an authenticator right now: the PIN was entered a moment
// ago and the staff member is not set up yet. It locks the staff member's row.
func (a *App) totpSetupTx(r *http.Request, tx *sql.Tx) error {
	ctx, u, s := r.Context(), currentUser(r), currentSession(r)
	if !a.totpOn() {
		return conflict("totp_off", "Two-step login is not switched on for this server.")
	}
	var role string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id = $1 FOR UPDATE`, u.ID).Scan(&role); err != nil {
		return err
	}
	if role != "admin" {
		return errForbidden
	}
	var open bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE token_hash = $1 AND user_id = $2 AND revoked_at IS NULL
		AND expires_at > now() AND admin_setup_until > now())`, s.TokenHash, u.ID).Scan(&open); err != nil {
		return err
	}
	if !open {
		return errTOTPSetupClosed
	}
	t, err := a.loadTOTP(ctx, tx, u.ID, true)
	if err != nil {
		return err
	}
	if t.Secret != nil && t.Confirmed {
		return conflict("totp_set", "Two-step login is already set up. Unlock with your PIN and code.")
	}
	return nil
}

// POST /v1/admin/totp/setup: a new secret for the staff member's authenticator app. Asking again replaces a
// secret that was never confirmed.
func (a *App) totpSetup(w http.ResponseWriter, r *http.Request) error {
	u, ctx := currentUser(r), r.Context()
	if !a.rl.allow(fmt.Sprintf("totp:%d", u.ID), 10, 2) {
		return errRate
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.totpSetupTx(r, tx); err != nil {
		return err
	}
	secret := make([]byte, totpSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	sealed, err := a.sealTOTP(u.ID, secret)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO admin_totp (user_id, secret_enc) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET secret_enc = EXCLUDED.secret_enc, confirmed_at = NULL, last_step = 0, updated_at = now()`, u.ID, sealed); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	key := totpBase32.EncodeToString(secret)
	label := url.PathEscape("NeighborDoor:" + u.PublicID)
	return ok(w, map[string]any{"secret": key,
		"uri": "otpauth://totp/" + label + "?secret=" + key + "&issuer=NeighborDoor&algorithm=SHA1&digits=6&period=30"})
}

// POST /v1/admin/totp/confirm {code}: the first code from the app proves the setup worked. Two-step login is
// then on for this staff member, the panel unlocks, and the backup codes are shown this once.
func (a *App) totpConfirm(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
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
	if err := a.totpSetupTx(r, tx); err != nil {
		return err
	}
	t, err := a.loadTOTP(ctx, tx, u.ID, true)
	if err != nil {
		return err
	}
	if t.Secret == nil {
		return conflict("totp_no_setup", "Start the setup again.")
	}
	if good, err := acceptTOTPTx(ctx, tx, u.ID, t, strings.TrimSpace(in.Code), time.Now()); err != nil {
		return err
	} else if !good {
		return badRequest("That code is wrong. Check the 6-digit code in your authenticator app.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE admin_totp SET confirmed_at = now(), updated_at = now() WHERE user_id = $1`, u.ID); err != nil {
		return err
	}
	codes, err := a.newBackupCodesTx(ctx, tx, u.ID)
	if err != nil {
		return err
	}
	// every other session of this staff member must pass the second step too
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET admin_setup_until = NULL,
		admin_unlocked_until = CASE WHEN token_hash = $2 THEN $3::timestamptz ELSE NULL END WHERE user_id = $1`,
		u.ID, s.TokenHash, time.Now().Add(adminUnlockIdle)); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.totp_enrolled", u.PublicID, nil); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true, "unlocked": true, "backupCodes": codes})
}

func (a *App) newBackupCodesTx(ctx context.Context, tx *sql.Tx, userID int64) ([]string, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM admin_backup_codes WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	codes := make([]string, 0, totpBackupCodes)
	for len(codes) < totpBackupCodes {
		var sb strings.Builder
		for i := 0; i < totpBackupLength; i++ {
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
			if err != nil {
				return nil, err
			}
			sb.WriteByte(alphabet[n.Int64()])
		}
		code := sb.String()
		res, err := tx.ExecContext(ctx, `INSERT INTO admin_backup_codes (user_id, code_hash) VALUES ($1, $2) ON CONFLICT DO NOTHING`, userID, a.backupHash(userID, code))
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			codes = append(codes, code[:5]+"-"+code[5:])
		}
	}
	return codes, nil
}

// POST /v1/admin/totp/reset {code}: the staff member moves to a new phone. Needs an unlocked panel and a fresh
// code (or a backup code); the panel then locks and the setup starts again after the PIN.
func (a *App) totpReset(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code       string `json:"code"`
		BackupCode string `json:"backupCode"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u, ctx := currentUser(r), r.Context()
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
	if good, err := a.secondFactorTx(ctx, tx, u.ID, in.Code, in.BackupCode); err != nil {
		return err
	} else if !good {
		return badRequest("That code is wrong.")
	}
	if err := clearTOTPTx(ctx, tx, u.ID); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.totp_reset", u.PublicID, map[string]any{"by": "self"}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, nil)
}

// clearTOTPTx removes a staff member's authenticator and backup codes and locks all their sessions.
func clearTOTPTx(ctx context.Context, tx *sql.Tx, userID int64) error {
	for _, q := range []string{`DELETE FROM admin_totp WHERE user_id = $1`, `DELETE FROM admin_backup_codes WHERE user_id = $1`,
		`UPDATE sessions SET admin_unlocked_until = NULL, admin_setup_until = NULL WHERE user_id = $1`} {
		if _, err := tx.ExecContext(ctx, q, userID); err != nil {
			return err
		}
	}
	return nil
}
