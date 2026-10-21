package app

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ---------- Website pushes: Web Push (RFC 8030) with VAPID (RFC 8292), encrypted (RFC 8291) ----------
//
// The browser gives us an endpoint URL at its push service (Google, Mozilla, Apple, Microsoft) and
// two keys. We encrypt the notification so only that browser can read it, sign a VAPID token so
// the push service knows it's us, and post it. The VAPID key pair is made once and kept in
// app_config, so there is nothing to set up.

type vapidKeys struct {
	priv      *ecdsa.PrivateKey
	publicB64 string // uncompressed P-256 point, base64url (what browsers call applicationServerKey)
}

// vapidKeys loads the server's VAPID keys, creating them the first time.
func (a *App) vapidKeys(ctx context.Context) (*vapidKeys, error) {
	st := &a.push.vapid
	st.Lock()
	defer st.Unlock()
	if st.keys != nil {
		return st.keys, nil
	}
	var privB64 string
	if err := a.db.QueryRowContext(ctx, `SELECT vapid_private FROM app_config WHERE id = 1`).Scan(&privB64); err != nil {
		return nil, err
	}
	if privB64 == "" {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			return nil, err
		}
		pub, _ := k.PublicKey.ECDH()
		// Only the first server to get here writes; everyone then reads the same keys.
		if _, err := a.db.ExecContext(ctx, `UPDATE app_config SET vapid_private = $1, vapid_public = $2 WHERE id = 1 AND vapid_private = ''`,
			base64.StdEncoding.EncodeToString(der), b64enc(pub.Bytes())); err != nil {
			return nil, err
		}
		if err := a.db.QueryRowContext(ctx, `SELECT vapid_private FROM app_config WHERE id = 1`).Scan(&privB64); err != nil {
			return nil, err
		}
	}
	der, err := base64.StdEncoding.DecodeString(privB64)
	if err != nil {
		return nil, err
	}
	k, err := x509.ParseECPrivateKey(der)
	if err != nil {
		return nil, err
	}
	pub, err := k.PublicKey.ECDH()
	if err != nil {
		return nil, err
	}
	st.keys = &vapidKeys{priv: k, publicB64: b64enc(pub.Bytes())}
	return st.keys, nil
}

// vapidJWT signs the token a push service checks: who we are, for which service, until when.
func vapidJWT(k *ecdsa.PrivateKey, audience, subject string, now time.Time) (string, error) {
	head := b64enc([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": audience, "exp": now.Add(12 * time.Hour).Unix(), "sub": subject})
	signing := head + "." + b64enc(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, k, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + b64enc(sig), nil
}

// encryptWebPush encrypts a payload for one browser (RFC 8291, "aes128gcm" content coding).
// salt and the sender key are random each time; tests pass fixed ones.
func encryptWebPush(payload, uaPublic, authSecret, salt []byte, as *ecdh.PrivateKey) ([]byte, error) {
	curve := ecdh.P256()
	ua, err := curve.NewPublicKey(uaPublic)
	if err != nil {
		return nil, err
	}
	if as == nil {
		if as, err = curve.GenerateKey(rand.Reader); err != nil {
			return nil, err
		}
	}
	if salt == nil {
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := as.PublicKey().Bytes()
	// IKM = HKDF(auth_secret, ecdh_secret, "WebPush: info" || 0x00 || ua_public || as_public, 32)
	prkKey, err := hkdf.Extract(sha256.New, shared, authSecret)
	if err != nil {
		return nil, err
	}
	keyInfo := "WebPush: info\x00" + string(uaPublic) + string(asPublic)
	ikm, err := hkdf.Expand(sha256.New, prkKey, keyInfo, 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain := append(append([]byte{}, payload...), 0x02) // 0x02: the last (and only) record, no padding
	sealed := gcm.Seal(nil, nonce, plain, nil)
	// header: salt (16) | record size (4) | key id length (1) | key id = sender public key (65)
	out := make([]byte, 0, 21+len(asPublic)+len(sealed))
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, 4096)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	return append(out, sealed...), nil
}

// webPushPayload is what the website's service worker (web/sw.js) reads.
func webPushPayload(n pushNote) []byte {
	b, _ := json.Marshal(map[string]any{"title": n.Title, "body": n.Body, "tag": n.Tag, "kind": n.Kind, "data": n.Data})
	return b
}

// sendWebPush sends one notification to one browser. gone=true: the subscription has ended.
func (a *App) sendWebPush(ctx context.Context, d pushDevice, n pushNote) (gone bool, err error) {
	ep, err := url.Parse(d.Token)
	if err != nil || ep.Scheme != "https" || !a.push.webHostOK(ep.Host) {
		return true, nil
	}
	uaPub, err1 := base64.RawURLEncoding.DecodeString(strings.TrimRight(d.P256dh, "="))
	auth, err2 := base64.RawURLEncoding.DecodeString(strings.TrimRight(d.Auth, "="))
	if err1 != nil || err2 != nil {
		return true, nil
	}
	keys, err := a.vapidKeys(ctx)
	if err != nil {
		return false, err
	}
	body, err := encryptWebPush(webPushPayload(n), uaPub, auth, nil, nil)
	if err != nil {
		return true, nil // the browser's key is unusable
	}
	jwt, err := vapidJWT(keys.priv, ep.Scheme+"://"+ep.Host, a.cfg.PushContact, time.Now())
	if err != nil {
		return false, err
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, d.Token, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", fmt.Sprint(int(pushMaxAge.Seconds())))
	req.Header.Set("Urgency", "high")
	if n.Tag != "" {
		req.Header.Set("Topic", topicFor(n.Tag))
	}
	req.Header.Set("Authorization", "vapid t="+jwt+", k="+keys.publicB64)
	res, err := a.push.client.Do(req)
	if err != nil {
		return false, err
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	res.Body.Close()
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return false, nil
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return true, nil
	default:
		return false, errors.New("web push: " + res.Status + " " + strings.TrimSpace(string(raw[:min(len(raw), 200)])))
	}
}

// topicFor makes a Web Push "Topic" (at most 32 URL-safe characters): a newer message with the same
// topic replaces an undelivered older one at the push service.
func topicFor(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return b64enc(sum[:])[:32]
}
