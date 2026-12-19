package app

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// ---------- two-step login: Google or phone code, then the account PIN ----------
//
// Step 1 (Google, or a code sent to the phone) proves who you are, but on a shared computer or a
// borrowed phone that alone could open your account. So it only gives a short-lived login ticket.
// Step 2 is the account PIN (4 to 8 digits) that only you know; new accounts create it here.
// Forgot the PIN? A code goes to the account's email; with it you set a new PIN.
// Wrong PINs: 5 in a row lock PIN entry for 15 minutes.

const (
	ticketTTL      = 10 * time.Minute
	pinMaxFails    = 5
	pinLockFor     = 15 * time.Minute
	mailCodeTTL    = 10 * time.Minute
	mailCodeGap    = 45 * time.Second
	mailCodeSends  = 4
	mailCodeTries  = 5
	pinTicketTries = 5
)

var errTicket = errf(http.StatusUnauthorized, "login_expired", "Your login timed out. Please log in again.")

type loginTicket struct {
	hash                       string
	userID                     int64
	method                     string
	newUser, resetOK           bool
	pinTries                   int
	codeHash                   string
	codeExpires, codeSent      sql.NullTime
	codeSends, codeTries       int
	email, pinHash, role, name string
	pinFails                   int
	lockedUntil                sql.NullTime
}

// loginStep ends step 1: it stores a ticket and tells the screen what to ask next.
func (a *App) loginStep(ctx context.Context, tx *sql.Tx, uid int64, method string, isNew bool) (map[string]any, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM login_tickets WHERE user_id = $1 OR expires_at < now()`, uid); err != nil {
		return nil, err
	}
	token := randToken(32)
	if _, err := tx.ExecContext(ctx, `INSERT INTO login_tickets (token_hash, user_id, method, new_user, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		sha(token), uid, method, isNew, time.Now().Add(ticketTTL)); err != nil {
		return nil, err
	}
	var pinHash, email string
	var locked sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT pin_hash, COALESCE(email, ''), pin_locked_until FROM users WHERE id = $1`, uid).Scan(&pinHash, &email, &locked); err != nil {
		return nil, err
	}
	step := "pin"
	if pinHash == "" {
		step = "set_pin"
	}
	out := map[string]any{"ok": true, "step": step, "ticket": token, "newUser": isNew, "canEmail": email != "" && a.mail != nil, "email": maskEmail(email)}
	if locked.Valid && locked.Time.After(time.Now()) {
		out["lockedFor"] = int(time.Until(locked.Time).Seconds()) + 1
	}
	return out, nil
}

func (a *App) loadTicket(ctx context.Context, tx *sql.Tx, raw string) (*loginTicket, error) {
	if raw == "" || len(raw) > 100 {
		return nil, errTicket
	}
	t := &loginTicket{hash: sha(raw)}
	var expires time.Time
	err := tx.QueryRowContext(ctx, `
		SELECT t.user_id, t.method, t.new_user, t.expires_at, t.pin_tries, t.reset_ok, t.code_hash, t.code_expires_at, t.code_sent_at, t.code_sends, t.code_tries,
		       COALESCE(u.email, ''), u.pin_hash, u.role, u.name, u.pin_fails, u.pin_locked_until
		FROM login_tickets t JOIN users u ON u.id = t.user_id WHERE t.token_hash = $1 FOR UPDATE OF t, u`, t.hash).
		Scan(&t.userID, &t.method, &t.newUser, &expires, &t.pinTries, &t.resetOK, &t.codeHash, &t.codeExpires, &t.codeSent, &t.codeSends, &t.codeTries,
			&t.email, &t.pinHash, &t.role, &t.name, &t.pinFails, &t.lockedUntil)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && time.Now().After(expires)) {
		return nil, errTicket
	}
	return t, err
}

// POST /v1/auth/pin {ticket, pin}: enter the PIN (or create it) and finish logging in.
func (a *App) loginPin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Ticket string `json:"ticket"`
		Pin    string `json:"pin"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !a.rl.allow("pin-ip:"+a.clientIP(r), a.verifyIPBurst, a.verifyIPBurst) {
		return errRate
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := a.loadTicket(ctx, tx, in.Ticket)
	if err != nil {
		return err
	}
	if t.pinHash == "" || t.resetOK { // create a new PIN
		if !validPin(in.Pin) {
			return badRequest("Use 4 to 8 digits that aren't easy to guess (not 1234 or 1111).")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET pin_hash = $2, recovery_hash = '', pin_fails = 0, pin_locked_until = NULL, updated_at = now() WHERE id = $1`,
			t.userID, hashSecret(in.Pin)); err != nil {
			return err
		}
	} else { // check it
		if t.lockedUntil.Valid && t.lockedUntil.Time.After(time.Now()) {
			return a.pinLocked(t.lockedUntil.Time, t.email != "" && a.mail != nil)
		}
		if !checkSecret(t.pinHash, in.Pin) {
			t.pinFails++
			t.pinTries++
			var lock any
			if t.pinFails >= pinMaxFails {
				lock, t.pinFails = time.Now().Add(pinLockFor), 0
			}
			if _, err := tx.ExecContext(ctx, `UPDATE users SET pin_fails = $2, pin_locked_until = $3 WHERE id = $1`, t.userID, t.pinFails, lock); err != nil {
				return err
			}
			if t.pinTries >= pinTicketTries {
				_, err = tx.ExecContext(ctx, `DELETE FROM login_tickets WHERE token_hash = $1`, t.hash)
			} else {
				_, err = tx.ExecContext(ctx, `UPDATE login_tickets SET pin_tries = $2 WHERE token_hash = $1`, t.hash, t.pinTries)
			}
			if err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			if lock != nil {
				return a.pinLocked(lock.(time.Time), t.email != "" && a.mail != nil)
			}
			left := pinMaxFails - t.pinFails
			return errf(http.StatusBadRequest, "pin_wrong", fmt.Sprintf("Wrong PIN. %d %s left.", left, plural(left, "try", "tries")))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET pin_fails = 0, pin_locked_until = NULL WHERE id = $1`, t.userID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM login_tickets WHERE token_hash = $1`, t.hash); err != nil {
		return err
	}
	token, err := a.startSession(ctx, tx, t.userID) // logs out any other device
	if err != nil {
		return err
	}
	// A separate panel PIN, when configured, still needs its own unlock. With two-step login on, logging in
	// never opens the panel: that always takes the PIN and a code (pinUnlock).
	if t.role == "admin" && !a.totpOn() {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET admin_unlocked_until = $2 WHERE token_hash = $1
			AND NOT EXISTS (SELECT 1 FROM users WHERE id=$3 AND admin_pin_hash<>'')`, sha(token), time.Now().Add(adminUnlockIdle), t.userID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.afterLogin(ctx, t.userID, token)
	a.setSessionCookie(w, token)
	a.audit(r, "login."+t.method, fmt.Sprint(t.userID), map[string]any{"newPin": t.pinHash == "" || t.resetOK})
	// mobile apps can't rely on cookies, so the token is also returned
	return ok(w, map[string]any{"ok": true, "token": token, "newUser": t.newUser})
}

func (a *App) pinLocked(until time.Time, canEmail bool) error {
	mins := int(time.Until(until).Minutes()) + 1
	msg := fmt.Sprintf("Too many wrong PINs. Try again in %d %s", mins, plural(mins, "minute", "minutes"))
	if canEmail {
		msg += ", or tap \"Forgot PIN\"."
	} else {
		msg += "."
	}
	return errf(http.StatusTooManyRequests, "pin_locked", msg)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// POST /v1/auth/pin/forgot {ticket}: email a code to the account's address.
func (a *App) forgotPin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Ticket string `json:"ticket"`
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
	t, err := a.loadTicket(ctx, tx, in.Ticket)
	if err != nil {
		return err
	}
	if a.mail == nil || t.email == "" {
		return errf(http.StatusBadRequest, "no_email", "This account has no email for resetting the PIN. Ask support to reset it.")
	}
	if t.codeSent.Valid && time.Since(t.codeSent.Time) < mailCodeGap {
		return errf(http.StatusTooManyRequests, "code_wait", fmt.Sprintf("Please wait %d seconds before asking for a new code.", int((mailCodeGap-time.Since(t.codeSent.Time)).Seconds())+1))
	}
	if t.codeSends >= mailCodeSends || !a.rl.allow(fmt.Sprintf("pinmail:%d", t.userID), 6, 0.1) {
		return errf(http.StatusTooManyRequests, "code_limit", "Too many codes asked for. Try again in an hour.")
	}
	code := randomDigits(6)
	if _, err := tx.ExecContext(ctx, `UPDATE login_tickets SET code_hash = $2, code_expires_at = $3, code_sent_at = now(), code_sends = code_sends + 1, code_tries = 0,
		expires_at = GREATEST(expires_at, $3) WHERE token_hash = $1`, t.hash, a.otpHash(fmt.Sprintf("mail:%d", t.userID), code), time.Now().Add(mailCodeTTL)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := a.mail.SendCode(sctx, t.email, code); err != nil {
		return errf(http.StatusBadGateway, "email_failed", "We couldn't send the email. Please try again.")
	}
	return ok(w, map[string]any{"ok": true, "email": maskEmail(t.email)})
}

// POST /v1/auth/pin/forgot/verify {ticket, code}: the emailed code allows setting a new PIN.
func (a *App) forgotPinVerify(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !a.rl.allow("pin-ip:"+a.clientIP(r), a.verifyIPBurst, a.verifyIPBurst) {
		return errRate
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := a.loadTicket(ctx, tx, in.Ticket)
	if err != nil {
		return err
	}
	if t.codeHash == "" || !t.codeExpires.Valid || time.Now().After(t.codeExpires.Time) {
		return badRequest("This code has expired. Ask for a new one.")
	}
	if t.codeTries >= mailCodeTries {
		return errf(http.StatusTooManyRequests, "code_locked", "Too many wrong tries. Ask for a new code.")
	}
	if subtle.ConstantTimeCompare([]byte(t.codeHash), []byte(a.otpHash(fmt.Sprintf("mail:%d", t.userID), in.Code))) != 1 {
		if _, err := tx.ExecContext(ctx, `UPDATE login_tickets SET code_tries = code_tries + 1 WHERE token_hash = $1`, t.hash); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return badRequest("That code is wrong.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE login_tickets SET reset_ok = TRUE, code_hash = '', expires_at = $2 WHERE token_hash = $1`, t.hash, time.Now().Add(ticketTTL)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true, "step": "set_pin"})
}

// PUT /v1/me/pin {current, pin}: change the PIN while logged in.
func (a *App) changePin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Current string `json:"current"`
		Pin     string `json:"pin"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u := currentUser(r)
	if !a.rl.allow(fmt.Sprintf("pin:%d", u.ID), 10, 2) { // spam guard only; the stored lock below stops guessing
		return errf(http.StatusTooManyRequests, "pin_locked", "Too many tries. Wait a few minutes and try again.")
	}
	// Wrong tries here count against the same stored lock as wrong PINs at login. The in-memory limiter above
	// alone let a stolen, logged-in phone try about 1,400 PINs a day.
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var cur, email string
	var fails int
	var locked sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT pin_hash, COALESCE(email, ''), pin_fails, pin_locked_until FROM users WHERE id = $1 FOR UPDATE`, u.ID).Scan(&cur, &email, &fails, &locked); err != nil {
		return err
	}
	if cur != "" {
		canEmail := email != "" && a.mail != nil
		if locked.Valid && locked.Time.After(time.Now()) {
			return a.pinLocked(locked.Time, canEmail)
		}
		if !checkSecret(cur, in.Current) {
			fails++
			var lock any
			if fails >= pinMaxFails {
				lock, fails = time.Now().Add(pinLockFor), 0
			}
			if _, err := tx.ExecContext(ctx, `UPDATE users SET pin_fails = $2, pin_locked_until = $3 WHERE id = $1`, u.ID, fails, lock); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			if lock != nil {
				return a.pinLocked(lock.(time.Time), canEmail)
			}
			return errf(http.StatusBadRequest, "pin_wrong", "Your current PIN is wrong.")
		}
	}
	if !validPin(in.Pin) {
		return badRequest("Use 4 to 8 digits that aren't easy to guess (not 1234 or 1111).")
	}
	if in.Pin == in.Current {
		return badRequest("The new PIN is the same as the old one.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET pin_hash = $2, recovery_hash = '', pin_fails = 0, pin_locked_until = NULL, updated_at = now() WHERE id = $1`,
		u.ID, hashSecret(in.Pin)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.audit(r, "pin.changed", u.PublicID, nil)
	return ok(w, map[string]any{"ok": true})
}
