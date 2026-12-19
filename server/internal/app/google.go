package app

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- Sign in with Google ----------
//
// The website gets an ID token (a JWT signed by Google) from Google's own button and sends it here.
// We check it ourselves: RS256 signature against Google's published keys, issuer, audience (our
// client ID), expiry, and a verified email. No Google secret is needed, and no password is stored.

type googleClaims struct {
	Iss           string `json:"iss"`
	Aud           string `json:"aud"`
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"` // true or "true"
	Name          string `json:"name"`
	GivenName     string `json:"given_name"`
	Exp           int64  `json:"exp"`
	Iat           int64  `json:"iat"`
	Nbf           int64  `json:"nbf"`
}

type googleKeySet struct {
	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	expires time.Time
	lastTry time.Time
}

var googleKeys = &googleKeySet{}

var errBadGoogle = errf(http.StatusUnauthorized, "google_invalid", "Google sign-in didn't work. Please try again.")

func b64url(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// key returns Google's public key with this id, refreshing the published set when it's stale or
// the id is new (Google rotates keys every few weeks).
func (a *App) googleKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	g := googleKeys
	g.mu.Lock()
	defer g.mu.Unlock()
	if k := g.keys[kid]; k != nil && time.Now().Before(g.expires) {
		return k, nil
	}
	if time.Since(g.lastTry) < 10*time.Second && g.keys != nil { // don't hammer Google with unknown ids
		if k := g.keys[kid]; k != nil {
			return k, nil
		}
		return nil, errBadGoogle
	}
	g.lastTry = time.Now()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.GoogleCertsURL, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errf(http.StatusServiceUnavailable, "google_down", "Couldn't reach Google. Try again, or log in with your phone.")
	}
	defer res.Body.Close()
	var set struct {
		Keys []struct {
			Kid, Kty, Alg, N, E string
		} `json:"keys"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&set) != nil {
		return nil, errf(http.StatusServiceUnavailable, "google_down", "Couldn't reach Google. Try again, or log in with your phone.")
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, err1 := b64url(k.N)
		e, err2 := b64url(k.E)
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	ttl := time.Hour
	if cc := res.Header.Get("Cache-Control"); strings.Contains(cc, "max-age=") {
		if v, err := strconv.Atoi(strings.SplitN(strings.SplitN(cc, "max-age=", 2)[1], ",", 2)[0]); err == nil && v > 60 {
			ttl = time.Duration(v) * time.Second
		}
	}
	g.keys, g.expires = keys, time.Now().Add(ttl)
	if k := keys[kid]; k != nil {
		return k, nil
	}
	return nil, errBadGoogle
}

func (a *App) verifyGoogle(ctx context.Context, raw string) (*googleClaims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || len(raw) > 4096 {
		return nil, errBadGoogle
	}
	hb, err := b64url(parts[0])
	if err != nil {
		return nil, errBadGoogle
	}
	var head struct{ Alg, Kid string }
	if json.Unmarshal(hb, &head) != nil || head.Alg != "RS256" || head.Kid == "" {
		return nil, errBadGoogle
	}
	sig, err := b64url(parts[2])
	if err != nil {
		return nil, errBadGoogle
	}
	key, err := a.googleKey(ctx, head.Kid)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil {
		return nil, errBadGoogle
	}
	pb, err := b64url(parts[1])
	if err != nil {
		return nil, errBadGoogle
	}
	var c googleClaims
	if json.Unmarshal(pb, &c) != nil {
		return nil, errBadGoogle
	}
	now := time.Now().Unix()
	verified := c.EmailVerified == true || c.EmailVerified == "true"
	switch {
	case c.Iss != "accounts.google.com" && c.Iss != "https://accounts.google.com":
		return nil, errBadGoogle
	case a.cfg.GoogleClientID == "" || c.Aud != a.cfg.GoogleClientID:
		return nil, errBadGoogle
	case c.Exp < now-30 || c.Iat > now+300 || (c.Nbf != 0 && c.Nbf > now+300):
		return nil, errf(http.StatusUnauthorized, "google_expired", "That Google sign-in expired. Tap the button again.")
	case c.Sub == "" || c.Email == "" || !verified:
		return nil, errf(http.StatusUnauthorized, "google_unverified", "Use a Google account with a verified email.")
	}
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	return &c, nil
}

func (a *App) isAdminEmail(email string) bool {
	if containsIdentity(a.cfg.OwnerEmails, email) {
		return true
	}
	for _, e := range a.cfg.AdminEmails {
		if e == email {
			return true
		}
	}
	return false
}

// GET /v1/auth/config: what the login screen can offer.
func (a *App) authConfig(w http.ResponseWriter, r *http.Request) error {
	services, _ := a.loadServices(r.Context()) // on an error: the last known switches
	if services == nil {
		services = map[string]bool{} // never read yet: the login screen still works, every section shows as off
	}
	return ok(w, map[string]any{"googleClientId": a.cfg.GoogleClientID, "phone": true, "phoneSignup": !a.cfg.PhoneSignupClosed, "shopHome": a.cfg.ShopHome, "orderDeliveryFee": a.cfg.OrderDeliveryFee, "services": services})
}

// POST /v1/auth/google {credential, link}: log in (or sign up) with Google; with link=true while
// logged in, add Google to the current account instead.
func (a *App) googleLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Credential string `json:"credential"`
		Link       bool   `json:"link"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if a.cfg.GoogleClientID == "" {
		return errf(http.StatusServiceUnavailable, "google_off", "Google sign-in isn't set up yet. Log in with your phone.")
	}
	ctx := r.Context()
	if !a.rl.allow("google:"+a.clientIP(r), a.verifyIPBurst, 30) {
		return errRate
	}
	c, err := a.verifyGoogle(ctx, in.Credential)
	if err != nil {
		return err
	}
	if in.Link {
		u := currentUser(r)
		if u == nil {
			return errUnauthorized
		}
		var other sql.NullInt64
		_ = a.db.QueryRowContext(ctx, `SELECT id FROM users WHERE (google_sub = $1 OR lower(email) = $2) AND id <> $3`, c.Sub, c.Email, u.ID).Scan(&other)
		if other.Valid {
			return conflict("google_taken", "This Google account is already used by another NeighborDoor account.")
		}
		// Only an account without Google, or with this same Google account, is updated. Swapping to a different
		// one is refused: with a stolen logged-in phone it would hand the account over for good.
		res, err := a.db.ExecContext(ctx, `UPDATE users SET google_sub = $2, email = $3, updated_at = now() WHERE id = $1 AND (google_sub IS NULL OR google_sub = $2)`, u.ID, c.Sub, c.Email)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return conflict("google_linked", "This account already uses another Google account. Contact support to change it.")
		}
		a.audit(r, "google.linked", u.PublicID, nil)
		return ok(w, map[string]any{"ok": true, "email": c.Email})
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	role := "user"
	if a.isAdminEmail(c.Email) {
		role = "admin"
	}
	var uid int64
	isNew := false
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE google_sub = $1 OR lower(email) = $2 ORDER BY (google_sub = $1) DESC LIMIT 1 FOR UPDATE`, c.Sub, c.Email).Scan(&uid)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		name := clean(firstOf(c.GivenName, strings.SplitN(c.Name, " ", 2)[0]), 30)
		if err := tx.QueryRowContext(ctx, `INSERT INTO users (public_id, email, google_sub, name, role) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			newPublicID('u'), c.Email, c.Sub, name, role).Scan(&uid); err != nil {
			return err
		}
		isNew = true
	case err != nil:
		return err
	default:
		if _, err := tx.ExecContext(ctx, `UPDATE users SET google_sub = $2, email = $3, role = CASE WHEN $4 = 'admin' AND (NOT admin_access_revoked OR $5) THEN 'admin' ELSE role END, updated_at = now() WHERE id = $1`,
			uid, c.Sub, c.Email, role, containsIdentity(a.cfg.OwnerEmails, c.Email)); err != nil {
			return err
		}
	}
	out, err := a.loginStep(ctx, tx, uid, "google", isNew) // next: the account PIN
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, out)
}

// ---------- one device at a time ----------

// startSession creates a new session and ends every other session of this user.
func (a *App) startSession(ctx context.Context, tx *sql.Tx, uid int64) (string, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, uid); err != nil {
		return "", err
	}
	token := randToken(32)
	_, err := tx.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`, sha(token), uid, time.Now().Add(sessionTTL))
	return token, err
}

// afterLogin tells the other devices right away (their live connection closes and they show the
// login screen with the reason).
func (a *App) afterLogin(ctx context.Context, uid int64, token string) {
	a.publish(context.WithoutCancel(ctx), event{Type: "kick", Hid: sha(token), Users: []int64{uid}})
}

func (a *App) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: a.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: int(sessionTTL.Seconds())})
}

var errSignedOutElsewhere = errf(http.StatusUnauthorized, "signed_out_elsewhere", "You were logged out because your account was opened on another device.")
