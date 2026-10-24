package app

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ---------- Android pushes: Firebase Cloud Messaging (HTTP v1 API) ----------
//
// The server signs a short JWT with the Firebase service account's key, swaps it for an OAuth
// access token (cached for most of its hour), and posts one message per phone. A phone that
// uninstalled the app answers UNREGISTERED and is forgotten.

const fcmChannel = "neighbor_alerts" // the Android notification channel the app creates (pop-ups on)

func b64enc(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// fcmAccessToken returns a cached OAuth token for FCM.
func (a *App) fcmAccessToken(ctx context.Context, fresh bool) (string, error) {
	acc := a.cfg.FCM
	st := &a.push.fcm
	st.Lock()
	defer st.Unlock()
	if !fresh && st.token != "" && time.Now().Before(st.until) {
		return st.token, nil
	}
	now := time.Now()
	head := b64enc([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{
		"iss": acc.ClientEmail, "scope": "https://www.googleapis.com/auth/firebase.messaging",
		"aud": acc.TokenURI, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	signing := head + "." + b64enc(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, acc.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {signing + "." + b64enc(sig)}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, acc.TokenURI, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := a.push.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error_description"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&out)
	if res.StatusCode != http.StatusOK || out.AccessToken == "" {
		return "", providerFailure("fcm auth (check FCM_SERVICE_ACCOUNT)", res)
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 3600
	}
	st.token, st.until = out.AccessToken, now.Add(time.Duration(out.ExpiresIn)*time.Second-5*time.Minute)
	return st.token, nil
}

// sendFCM sends one notification to one phone. gone=true: the token is dead, forget the device.
func (a *App) sendFCM(ctx context.Context, token string, n pushNote) (gone bool, err error) {
	data := map[string]string{"kind": n.Kind}
	for k, v := range n.Data {
		data[k] = v
	}
	android := map[string]any{
		"priority": "HIGH",
		"ttl":      fmt.Sprintf("%ds", int(pushMaxAge.Seconds())),
		"notification": map[string]any{
			"channel_id": fcmChannel, "icon": "ic_stat_neighbor", "color": "#1F8A5B",
			"sound": "default", "default_vibrate_timings": true,
		},
	}
	if n.Tag != "" {
		android["notification"].(map[string]any)["tag"] = n.Tag
	}
	body, _ := json.Marshal(map[string]any{"message": map[string]any{
		"token":        token,
		"notification": map[string]string{"title": n.Title, "body": n.Body},
		"data":         data,
		"android":      android,
	}})
	for attempt := 0; attempt < 2; attempt++ {
		at, err := a.fcmAccessToken(ctx, attempt > 0)
		if err != nil {
			return false, err
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.FCMAPI+"/v1/projects/"+url.PathEscape(a.cfg.FCM.ProjectID)+"/messages:send", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+at)
		res, err := a.push.client.Do(req)
		if err != nil {
			return false, err
		}
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		res.Body.Close()
		switch {
		case res.StatusCode == http.StatusOK:
			return false, nil
		case res.StatusCode == http.StatusUnauthorized && attempt == 0:
			continue // token expired early: get a new one and retry once
		case fcmUnregistered(raw):
			return true, nil
		default:
			return false, providerFailure("fcm", res)
		}
	}
	return false, errors.New("fcm: unauthorized")
}

func fcmUnregistered(raw []byte) bool {
	var response struct {
		Error struct {
			Details []struct {
				Code string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return false
	}
	for _, d := range response.Error.Details {
		if d.Code == "UNREGISTERED" {
			return true
		}
	}
	return false
}
