package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/neighbor-app/server/internal/config"
)

const (
	appUpdateMaxAPK      = 250 << 20
	appUpdateMaxManifest = 16 << 10
	appUpdateMaxMetadata = 1 << 20
	appUpdateTimeout     = 10 * time.Minute
)

var errAppUpdateUpstream = errors.New("app update source unavailable")
var appUpdateSHA256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Keep this schema aligned with the release builder and the Android verifier. APK digests and
// certificates are checked again on the device before the system installer is opened.
type androidUpdateManifest struct {
	SchemaVersion     int    `json:"schema_version"`
	PackageName       string `json:"package_name"`
	VersionCode       int64  `json:"version_code"`
	VersionName       string `json:"version_name"`
	MinSDK            int    `json:"min_sdk"`
	APKSHA256         string `json:"apk_sha256"`
	APKSize           int64  `json:"apk_size"`
	CertificateSHA256 string `json:"certificate_sha256"`
	Notes             string `json:"notes"`
}

type androidUpdateRelease struct {
	androidUpdateManifest
	DownloadPath string `json:"download_path"`
	releaseID    int64
	assetID      int64
}

type appUpdateState struct {
	repo             string
	token            string
	appPackage       string
	tagPrefix        string
	apkAsset         string
	manifestAsset    string
	downloadPrefix   string
	downloadFilename string
	client           *http.Client // tests replace only the transport; production hosts are fixed below
	downloads        chan struct{}
	mu               sync.Mutex
	release          *androidUpdateRelease
	err              error
	expires          time.Time
	loading          chan struct{}
}

func newAppUpdateState(cfg config.Config) *appUpdateState {
	return newScopedAppUpdateState(cfg, "com.aitainment.neighbor", "", "neighbordoor.apk", "android-update.json",
		"/v1/app-update/apk", "NeighborDoor.apk")
}

func newRiderAppUpdateState(cfg config.Config) *appUpdateState {
	return newScopedAppUpdateState(cfg, "com.aitainment.neighbor.rider", "rider-android-v", "neighbordoor-rider.apk", "rider-update.json",
		"/v1/app-update/rider/apk", "NeighborDoor-Rider.apk")
}

func newScopedAppUpdateState(cfg config.Config, appPackage, tagPrefix, apkAsset, manifestAsset, downloadPrefix, downloadFilename string) *appUpdateState {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
		MaxConnsPerHost:       8,
		DisableCompression:    true,
	}
	return &appUpdateState{
		repo: cfg.AndroidReleaseRepo, token: cfg.AndroidReleaseToken,
		appPackage: appPackage, tagPrefix: tagPrefix, apkAsset: apkAsset, manifestAsset: manifestAsset,
		downloadPrefix: downloadPrefix, downloadFilename: downloadFilename,
		client: &http.Client{Transport: transport, Timeout: appUpdateTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		downloads: make(chan struct{}, 4),
	}
}

// One refresh serves all concurrent callers. A canceled phone request does not cancel everyone's
// refresh. Both success and failure are bounded; failed refreshes remove the old release immediately.
func (s *appUpdateState) current(ctx context.Context) (*androidUpdateRelease, error) {
	s.mu.Lock()
	if time.Now().Before(s.expires) {
		release, err := s.release, s.err
		s.mu.Unlock()
		return release, err
	}
	if s.loading == nil {
		s.loading = make(chan struct{})
		go s.refresh()
	}
	done := s.loading
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-done:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.release, s.err
	}
}

func (s *appUpdateState) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	release, err := s.fetch(ctx)
	ttl := 30 * time.Second
	if release != nil && err == nil {
		ttl = 2 * time.Minute
	}
	s.mu.Lock()
	s.release, s.err, s.expires = release, err, time.Now().Add(ttl)
	close(s.loading)
	s.loading = nil
	s.mu.Unlock()
}

func (a *App) getAppUpdate(w http.ResponseWriter, r *http.Request) error {
	return a.serveAppUpdate(w, r, a.updates)
}

func (a *App) getRiderAppUpdate(w http.ResponseWriter, r *http.Request) error {
	return a.serveAppUpdate(w, r, a.riderUpdates)
}

func (a *App) serveAppUpdate(w http.ResponseWriter, r *http.Request, state *appUpdateState) error {
	if !a.rl.allow("update-check:"+a.clientIP(r), 20, 30) {
		return errRate
	}
	release, err := state.current(r.Context())
	if err != nil {
		w.Header().Set("Retry-After", "30")
		return errf(http.StatusServiceUnavailable, "update_unavailable", "Updates are temporarily unavailable. Please try again later.")
	}
	if release == nil {
		return ok(w, map[string]bool{"available": false})
	}
	return ok(w, map[string]any{"available": true, "release": release})
}

func (a *App) downloadAppUpdate(w http.ResponseWriter, r *http.Request) error {
	return a.serveAppUpdateDownload(w, r, a.updates)
}

func (a *App) downloadRiderAppUpdate(w http.ResponseWriter, r *http.Request) error {
	return a.serveAppUpdateDownload(w, r, a.riderUpdates)
}

func (a *App) serveAppUpdateDownload(w http.ResponseWriter, r *http.Request, state *appUpdateState) error {
	if !a.rl.allow("update-download:"+a.clientIP(r), 3, 2) {
		return errRate
	}
	release, err := state.current(r.Context())
	if err != nil {
		return errf(http.StatusServiceUnavailable, "update_unavailable", "The update could not be downloaded. Please try again later.")
	}
	if release == nil || chi.URLParam(r, "releaseID") != strconv.FormatInt(release.releaseID, 10) ||
		chi.URLParam(r, "assetID") != strconv.FormatInt(release.assetID, 10) {
		return errf(http.StatusNotFound, "update_changed", "This update is no longer available. Please check for updates again.")
	}
	direct := r.URL.Query().Get("direct") == "1"
	if direct {
		ctx, cancel := context.WithTimeout(r.Context(), appUpdateTimeout)
		defer cancel()
		signedURL, fallbackResp, err := state.resolveAssetRedirect(ctx, release.assetID)
		if err != nil {
			return errf(http.StatusServiceUnavailable, "update_unavailable", "The update could not be downloaded. Please try again later.")
		}
		if signedURL != "" {
			// Hand back the short-lived GitHub CDN URL so the APK bypasses Render's bandwidth quota.
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Location", signedURL)
			w.WriteHeader(http.StatusTemporaryRedirect)
			return nil
		}
		defer fallbackResp.Body.Close()
		select {
		case state.downloads <- struct{}{}:
			defer func() { <-state.downloads }()
		default:
			w.Header().Set("Retry-After", "30")
			return errf(http.StatusServiceUnavailable, "update_busy", "Many people are downloading this update. Please try shortly.")
		}
		return streamAppUpdateAPK(w, fallbackResp, release.APKSize, state.downloadFilename)
	}
	select {
	case state.downloads <- struct{}{}:
		defer func() { <-state.downloads }()
	default:
		w.Header().Set("Retry-After", "30")
		return errf(http.StatusServiceUnavailable, "update_busy", "Many people are downloading this update. Please try shortly.")
	}
	ctx, cancel := context.WithTimeout(r.Context(), appUpdateTimeout)
	defer cancel()
	resp, err := state.getAsset(ctx, release.assetID)
	if err != nil {
		return errf(http.StatusServiceUnavailable, "update_unavailable", "The update could not be downloaded. Please try again later.")
	}
	defer resp.Body.Close()
	return streamAppUpdateAPK(w, resp, release.APKSize, state.downloadFilename)
}

func streamAppUpdateAPK(w http.ResponseWriter, resp *http.Response, size int64, filename string) error {
	if resp.StatusCode != http.StatusOK || resp.ContentLength != size ||
		(resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity") {
		return errf(http.StatusServiceUnavailable, "update_unavailable", "The update could not be downloaded. Please try again later.")
	}
	// Slow readers cannot hold a download slot indefinitely. The response length also lets clients
	// reject a broken connection; never append JSON to a partially streamed APK.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(appUpdateTimeout))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.CopyN(w, resp.Body, size)
	return nil
}

type githubUpdateAsset struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	State string `json:"state"`
}

func (s *appUpdateState) fetch(ctx context.Context) (*androidUpdateRelease, error) {
	if s.repo == "" {
		return nil, nil
	}
	if s.token == "" {
		return nil, errAppUpdateUpstream
	}
	type githubReleaseItem struct {
		ID          int64               `json:"id"`
		TagName     string              `json:"tag_name"`
		Draft       bool                `json:"draft"`
		Prerelease  bool                `json:"prerelease"`
		PublishedAt string              `json:"published_at"`
		Assets      []githubUpdateAsset `json:"assets"`
	}
	var release githubReleaseItem
	if s.tagPrefix == "" {
		resp, err := s.githubRequest(ctx, "https://api.github.com/repos/"+s.repo+"/releases/latest", false)
		if err != nil {
			return nil, errAppUpdateUpstream
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			// GitHub also hides inaccessible private repositories behind 404. Verify release-list
			// access (Contents permission, not merely repository metadata) before declaring no update.
			return nil, s.checkReleaseAccess(ctx)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, errAppUpdateUpstream
		}
		b, err := readUpdateLimited(resp.Body, appUpdateMaxMetadata)
		if err != nil || json.Unmarshal(b, &release) != nil {
			return nil, errAppUpdateUpstream
		}
	} else {
		resp, err := s.githubRequest(ctx, "https://api.github.com/repos/"+s.repo+"/releases?per_page=30", false)
		if err != nil {
			return nil, errAppUpdateUpstream
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, errAppUpdateUpstream
		}
		b, err := readUpdateLimited(resp.Body, appUpdateMaxMetadata)
		var list []githubReleaseItem
		if err != nil || json.Unmarshal(b, &list) != nil {
			return nil, errAppUpdateUpstream
		}
		found := false
		for _, item := range list {
			if !item.Draft && !item.Prerelease && strings.HasPrefix(item.TagName, s.tagPrefix) {
				release = item
				found = true
				break
			}
		}
		if !found {
			return nil, nil
		}
	}
	if release.ID <= 0 || release.Draft || release.Prerelease || len(release.Assets) > 1000 {
		return nil, errAppUpdateUpstream
	}
	if _, err := time.Parse(time.RFC3339, release.PublishedAt); err != nil {
		return nil, errAppUpdateUpstream
	}
	var apk, manifest *githubUpdateAsset
	for i := range release.Assets {
		asset := &release.Assets[i]
		switch asset.Name {
		case s.apkAsset:
			if apk != nil {
				return nil, errAppUpdateUpstream
			}
			apk = asset
		case s.manifestAsset:
			if manifest != nil {
				return nil, errAppUpdateUpstream
			}
			manifest = asset
		}
	}
	if apk == nil || manifest == nil || apk.ID <= 0 || manifest.ID <= 0 || apk.ID == manifest.ID ||
		apk.Size < 1 || apk.Size > appUpdateMaxAPK || manifest.Size < 1 || manifest.Size > appUpdateMaxManifest ||
		apk.State != "uploaded" || manifest.State != "uploaded" {
		return nil, errAppUpdateUpstream
	}
	mr, err := s.getAsset(ctx, manifest.ID)
	if err != nil {
		return nil, errAppUpdateUpstream
	}
	defer mr.Body.Close()
	if mr.StatusCode != http.StatusOK {
		return nil, errAppUpdateUpstream
	}
	b, err := readUpdateLimited(mr.Body, appUpdateMaxManifest)
	if err != nil || int64(len(b)) != manifest.Size {
		return nil, errAppUpdateUpstream
	}
	m, err := parseAndroidUpdateManifestFor(b, s.appPackage)
	if err != nil || m.APKSize != apk.Size {
		return nil, errAppUpdateUpstream
	}
	return &androidUpdateRelease{androidUpdateManifest: m, releaseID: release.ID, assetID: apk.ID,
		DownloadPath: fmt.Sprintf("%s/%d/%d", s.downloadPrefix, release.ID, apk.ID)}, nil
}

func (s *appUpdateState) checkReleaseAccess(ctx context.Context) error {
	resp, err := s.githubRequest(ctx, "https://api.github.com/repos/"+s.repo+"/releases?per_page=1", false)
	if err != nil {
		return errAppUpdateUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errAppUpdateUpstream
	}
	b, err := readUpdateLimited(resp.Body, appUpdateMaxMetadata)
	var releases []json.RawMessage
	if err != nil || json.Unmarshal(b, &releases) != nil || releases == nil || len(releases) > 1 {
		return errAppUpdateUpstream
	}
	return nil
}

func readUpdateLimited(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, errAppUpdateUpstream
	}
	return b, nil
}

func parseAndroidUpdateManifest(b []byte) (androidUpdateManifest, error) {
	return parseAndroidUpdateManifestFor(b, "com.aitainment.neighbor")
}

func parseAndroidUpdateManifestFor(b []byte, expectedPackage string) (androidUpdateManifest, error) {
	var m androidUpdateManifest
	if !utf8.Valid(b) || len(b) > appUpdateMaxManifest {
		return m, errAppUpdateUpstream
	}
	// Reject duplicate keys as well as unknown fields, trailing JSON and integer overflow.
	dec := json.NewDecoder(bytes.NewReader(b))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return m, errAppUpdateUpstream
	}
	keys := map[string]bool{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return m, errAppUpdateUpstream
		}
		name, ok := key.(string)
		if !ok || keys[name] {
			return m, errAppUpdateUpstream
		}
		keys[name] = true
		var value json.RawMessage
		if dec.Decode(&value) != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return m, errAppUpdateUpstream
		}
	}
	if _, err := dec.Token(); err != nil {
		return m, errAppUpdateUpstream
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return m, errAppUpdateUpstream
	}
	dec = json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&m) != nil || len(keys) != 9 || m.SchemaVersion != 1 ||
		m.PackageName != expectedPackage || m.VersionCode <= 0 || m.VersionCode > 2100000000 ||
		strings.TrimSpace(m.VersionName) == "" || len(m.VersionName) > 100 || strings.ContainsAny(m.VersionName, "\r\n\x00") ||
		m.MinSDK < 1 || m.MinSDK > 10000 || m.APKSize < 1 || m.APKSize > appUpdateMaxAPK ||
		!appUpdateSHA256.MatchString(m.APKSHA256) || !appUpdateSHA256.MatchString(m.CertificateSHA256) ||
		!utf8.ValidString(m.Notes) || utf8.RuneCountInString(m.Notes) > 2000 {
		return m, errAppUpdateUpstream
	}
	return m, nil
}

// The only authenticated destination is the exact GitHub API repository. Never read URLs from
// release metadata. Asset redirects use fresh requests and a small explicit HTTPS host allowlist.
func (s *appUpdateState) githubRequest(ctx context.Context, raw string, binary bool) (*http.Response, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errAppUpdateUpstream
	}
	releasePath := "/repos/" + s.repo + "/releases"
	listProbe := u.Path == releasePath && (u.RawQuery == "per_page=1" || (s.tagPrefix != "" && u.RawQuery == "per_page=30")) && !binary
	assetOrLatest := strings.HasPrefix(u.Path, releasePath+"/") && u.RawQuery == ""
	if u.Scheme != "https" || u.Host != "api.github.com" || u.User != nil ||
		u.Fragment != "" || (!listProbe && !assetOrLatest) {
		return nil, errAppUpdateUpstream
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, errAppUpdateUpstream
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if binary {
		req.Header.Set("Accept", "application/octet-stream")
	}
	req.Header.Set("User-Agent", "NeighborDoor-Updater")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Accept-Encoding", "identity")
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, errAppUpdateUpstream
	}
	return resp, nil
}

func (s *appUpdateState) resolveAssetRedirect(ctx context.Context, id int64) (string, *http.Response, error) {
	if id <= 0 {
		return "", nil, errAppUpdateUpstream
	}
	resp, err := s.githubRequest(ctx, fmt.Sprintf("https://api.github.com/repos/%s/releases/assets/%d", s.repo, id), true)
	if err != nil {
		return "", nil, err
	}
	switch resp.StatusCode {
	case 301, 302, 303, 307, 308:
		u, err := resp.Location()
		resp.Body.Close()
		if err != nil || !allowedUpdateAssetURL(u) {
			return "", nil, errAppUpdateUpstream
		}
		return u.String(), nil, nil
	case http.StatusOK:
		return "", resp, nil
	default:
		resp.Body.Close()
		return "", nil, errAppUpdateUpstream
	}
}

func (s *appUpdateState) getAsset(ctx context.Context, id int64) (*http.Response, error) {
	if id <= 0 {
		return nil, errAppUpdateUpstream
	}
	resp, err := s.githubRequest(ctx, fmt.Sprintf("https://api.github.com/repos/%s/releases/assets/%d", s.repo, id), true)
	if err != nil {
		return nil, err
	}
	for redirects := 0; ; redirects++ {
		switch resp.StatusCode {
		case 301, 302, 303, 307, 308:
			u, err := resp.Location()
			resp.Body.Close()
			if err != nil || redirects >= 3 || !allowedUpdateAssetURL(u) {
				return nil, errAppUpdateUpstream
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
			if err != nil {
				return nil, errAppUpdateUpstream
			}
			req.Header.Set("Accept-Encoding", "identity")
			req.Header.Set("User-Agent", "NeighborDoor-Updater")
			resp, err = s.client.Do(req)
			if err != nil {
				return nil, errAppUpdateUpstream
			}
		default:
			return resp, nil
		}
	}
}

func allowedUpdateAssetURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
		return true
	}
	return false
}
