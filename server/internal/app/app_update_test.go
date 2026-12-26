package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neighbor-app/server/internal/config"
)

type appUpdateTransport func(*http.Request) (*http.Response, error)

func (f appUpdateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func updateTestResponse(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)), Request: r}
}

func updateTestManifest() androidUpdateManifest {
	return androidUpdateManifest{SchemaVersion: 1, PackageName: "com.aitainment.neighbor", VersionCode: 8,
		VersionName: "1.4.0", MinSDK: 24, APKSHA256: strings.Repeat("a", 64), APKSize: 8,
		CertificateSHA256: strings.Repeat("b", 64), Notes: "A more reliable NeighborDoor."}
}

func updateTestJSON(t *testing.T, value any) string {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func updateTestMetadata(manifest string) map[string]any {
	return map[string]any{"id": 101, "draft": false, "prerelease": false, "published_at": "2026-10-25T01:00:00Z",
		"assets": []githubUpdateAsset{{ID: 201, Name: "neighbordoor.apk", Size: 8, State: "uploaded"},
			{ID: 202, Name: "android-update.json", Size: int64(len(manifest)), State: "uploaded"}},
		// Untrusted download URLs in GitHub metadata are never used, even for a private release.
		"browser_download_url": "https://attacker.invalid/collect-token"}
}

func updateTestApp(t *testing.T, mutate func(*http.Request) (*http.Response, error)) *App {
	t.Helper()
	a := New(nil, config.Config{AndroidReleaseRepo: "owner/private-repo", AndroidReleaseToken: "server-secret", WebDir: t.TempDir()})
	manifest := updateTestJSON(t, updateTestManifest())
	metadata := updateTestJSON(t, updateTestMetadata(manifest))
	a.updates.client.Transport = appUpdateTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer server-secret" {
			t.Errorf("unexpected authenticated destination %s or missing server credential", r.URL.Host)
		}
		if r.Header.Get("Cookie") != "" {
			t.Error("inbound app session was forwarded to GitHub")
		}
		if mutate != nil {
			if resp, err := mutate(r); resp != nil || err != nil {
				return resp, err
			}
		}
		switch r.URL.Path {
		case "/repos/owner/private-repo/releases/latest":
			return updateTestResponse(r, 200, metadata), nil
		case "/repos/owner/private-repo/releases/assets/202":
			return updateTestResponse(r, 200, manifest), nil
		case "/repos/owner/private-repo/releases/assets/201":
			return updateTestResponse(r, 200, "apkbytes"), nil
		default:
			t.Errorf("unexpected GitHub API path %s", r.URL.Path)
			return updateTestResponse(r, 500, ""), nil
		}
	})
	return a
}

func updateTestRequest(a *App, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Cookie", "nb_session=invalid-cookie-no-db-lookup")
	r.Header.Set("Authorization", "Bearer app-user-token")
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, r)
	return w
}

func TestAppUpdatePublicMetadataAndDownload(t *testing.T) {
	a := updateTestApp(t, nil)
	w := updateTestRequest(a, "/v1/app-update")
	if w.Code != 200 {
		t.Fatalf("metadata %d: %s", w.Code, w.Body.String())
	}
	var got struct {
		Available bool                  `json:"available"`
		Release   *androidUpdateRelease `json:"release"`
	}
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Available || got.Release == nil ||
		got.Release.DownloadPath != "/v1/app-update/apk/101/201" || got.Release.VersionCode != 8 {
		t.Fatalf("unexpected update metadata: %s", w.Body.String())
	}
	for _, secret := range []string{"server-secret", "api.github.com", "attacker.invalid", "app-user-token"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("private upstream information leaked: %q", secret)
		}
	}
	w = updateTestRequest(a, got.Release.DownloadPath)
	if w.Code != 200 || w.Body.String() != "apkbytes" || w.Header().Get("Content-Length") != "8" ||
		w.Header().Get("Content-Type") != "application/vnd.android.package-archive" ||
		w.Header().Get("Content-Disposition") != `attachment; filename="NeighborDoor.apk"` {
		t.Fatalf("download %d %v: %s", w.Code, w.Header(), w.Body.String())
	}
}

func TestAppUpdateDisabledAndNoRelease(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		a := New(nil, config.Config{WebDir: t.TempDir()})
		a.updates.client.Transport = appUpdateTransport(func(*http.Request) (*http.Response, error) {
			t.Error("disabled updater made a network request")
			return nil, errors.New("unexpected")
		})
		w := updateTestRequest(a, "/v1/app-update")
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"available":false}` {
			t.Fatalf("disabled: %d %s", w.Code, w.Body.String())
		}
	})
	t.Run("no published release", func(t *testing.T) {
		a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/repos/owner/private-repo/releases" && r.URL.RawQuery == "per_page=1" {
				return updateTestResponse(r, 200, "[]"), nil
			}
			return updateTestResponse(r, 404, "private detail"), nil
		})
		w := updateTestRequest(a, "/v1/app-update")
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"available":false}` {
			t.Fatalf("no release: %d %s", w.Code, w.Body.String())
		}
	})
}

func TestAppUpdateHiddenPrivateRepositoryIsUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"revoked", 401, "private token detail"},
		{"forbidden", 403, "private permission detail"},
		{"hidden", 404, "private repository detail"},
		{"outage", 503, "upstream detail"},
		{"invalid JSON", 200, "{broken"},
		{"null", 200, "null"},
		{"wrong shape", 200, "{}"},
		{"oversized", 200, strings.Repeat("x", appUpdateMaxMetadata+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probes := 0
			a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/latest") {
					return updateTestResponse(r, 404, "not found"), nil
				}
				if r.URL.Path != "/repos/owner/private-repo/releases" || r.URL.RawQuery != "per_page=1" {
					t.Errorf("unexpected probe: %s", r.URL)
					return updateTestResponse(r, 500, ""), nil
				}
				probes++
				return updateTestResponse(r, tc.status, tc.body), nil
			})
			w := updateTestRequest(a, "/v1/app-update")
			if probes != 1 || w.Code != 503 || w.Header().Get("Retry-After") != "30" || strings.Contains(w.Body.String(), "private") {
				t.Fatalf("access failure reported as healthy or leaked details: probes=%d status=%d body=%s", probes, w.Code, w.Body.String())
			}
		})
	}
}

func TestAppUpdateManifestValidation(t *testing.T) {
	valid := updateTestJSON(t, updateTestManifest())
	cases := map[string]string{
		"unknown":        strings.TrimSuffix(valid, "}") + `,"download_url":"https://evil.invalid"}`,
		"duplicate":      strings.TrimSuffix(valid, "}") + `,"schema_version":1}`,
		"trailing":       valid + `{}`,
		"missing":        strings.Replace(valid, `"schema_version":1,`, "", 1),
		"null notes":     strings.Replace(valid, `"notes":"A more reliable NeighborDoor."`, `"notes":null`, 1),
		"overflow":       strings.Replace(valid, `"version_code":8`, `"version_code":9223372036854775808`, 1),
		"version float":  strings.Replace(valid, `"version_code":8`, `"version_code":8.5`, 1),
		"wrong schema":   strings.Replace(valid, `"schema_version":1`, `"schema_version":2`, 1),
		"wrong package":  strings.Replace(valid, "com.aitainment.neighbor", "com.other.app", 1),
		"zero version":   strings.Replace(valid, `"version_code":8`, `"version_code":0`, 1),
		"empty version":  strings.Replace(valid, `"version_name":"1.4.0"`, `"version_name":" "`, 1),
		"zero sdk":       strings.Replace(valid, `"min_sdk":24`, `"min_sdk":0`, 1),
		"negative size":  strings.Replace(valid, `"apk_size":8`, `"apk_size":-1`, 1),
		"oversized apk":  strings.Replace(valid, `"apk_size":8`, `"apk_size":262144001`, 1),
		"uppercase hash": strings.Replace(valid, strings.Repeat("a", 64), strings.Repeat("A", 64), 1),
		"bad cert":       strings.Replace(valid, strings.Repeat("b", 64), "not-a-certificate", 1),
		"long notes":     strings.Replace(valid, "A more reliable NeighborDoor.", strings.Repeat("x", 2001), 1),
		"invalid utf8":   strings.Replace(valid, "A more reliable NeighborDoor.", string([]byte{0xff}), 1),
	}
	if _, err := parseAndroidUpdateManifest([]byte(valid)); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseAndroidUpdateManifest([]byte(value)); err == nil {
				t.Fatal("accepted invalid manifest")
			}
		})
	}
}

func TestAppUpdateRejectsUnsafeOrIncompleteRelease(t *testing.T) {
	manifest := updateTestJSON(t, updateTestManifest())
	cases := map[string]func(map[string]any){
		"draft":          func(r map[string]any) { r["draft"] = true },
		"prerelease":     func(r map[string]any) { r["prerelease"] = true },
		"unpublished":    func(r map[string]any) { r["published_at"] = nil },
		"bad id":         func(r map[string]any) { r["id"] = -1 },
		"missing assets": func(r map[string]any) { r["assets"] = nil },
		"duplicate asset": func(r map[string]any) {
			assets := r["assets"].([]githubUpdateAsset)
			r["assets"] = append(assets, assets[0])
		},
		"unuploaded asset": func(r map[string]any) {
			assets := r["assets"].([]githubUpdateAsset)
			assets[0].State = "new"
		},
		"size mismatch": func(r map[string]any) { r["assets"].([]githubUpdateAsset)[0].Size = 9 },
		"manifest too big": func(r map[string]any) {
			r["assets"].([]githubUpdateAsset)[1].Size = appUpdateMaxManifest + 1
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			metadata := updateTestMetadata(manifest)
			mutate(metadata)
			a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/latest") {
					return updateTestResponse(r, 200, updateTestJSON(t, metadata)), nil
				}
				return nil, nil
			})
			w := updateTestRequest(a, "/v1/app-update")
			if w.Code != 503 || !strings.Contains(w.Body.String(), "update_unavailable") {
				t.Fatalf("unsafe release accepted: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAppUpdateRejectsUpstreamFailureAndOversizedBodies(t *testing.T) {
	for _, tc := range []struct {
		name, suffix, body string
		status             int
	}{
		{"private error", "/latest", "secret upstream details", 401},
		{"malformed release", "/latest", "{broken", 200},
		{"oversize release", "/latest", strings.Repeat("x", appUpdateMaxMetadata+1), 200},
		{"oversize manifest", "/assets/202", strings.Repeat("x", appUpdateMaxManifest+1), 200},
		{"manifest not available", "/assets/202", "private upstream details", 404},
		{"manifest truncated", "/assets/202", "{}", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, tc.suffix) {
					return updateTestResponse(r, tc.status, tc.body), nil
				}
				return nil, nil
			})
			w := updateTestRequest(a, "/v1/app-update")
			if w.Code != 503 || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "secret") {
				t.Fatalf("unsafe error: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAppUpdateCacheCoalescesAndFailsClosed(t *testing.T) {
	var latestCalls atomic.Int32
	var failed atomic.Bool
	started, proceed := make(chan struct{}), make(chan struct{})
	a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/latest") {
			if latestCalls.Add(1) == 1 {
				close(started)
				<-proceed
			}
			if failed.Load() {
				return updateTestResponse(r, 503, "unavailable"), nil
			}
		}
		return nil, nil
	})
	var wg sync.WaitGroup
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := a.updates.current(context.Background())
			if err != nil || release == nil {
				t.Errorf("coalesced metadata failed: %v", err)
			}
		}()
	}
	<-started
	close(proceed)
	wg.Wait()
	if latestCalls.Load() != 1 {
		t.Fatalf("concurrent checks fetched %d times", latestCalls.Load())
	}
	failed.Store(true)
	a.updates.mu.Lock()
	a.updates.expires = time.Now().Add(-time.Second)
	a.updates.mu.Unlock()
	for range 2 {
		if release, err := a.updates.current(context.Background()); release != nil || err == nil {
			t.Fatal("failed refresh served the stale release")
		}
	}
	if latestCalls.Load() != 2 {
		t.Fatalf("failure cache did not coalesce retry: %d", latestCalls.Load())
	}
}

func TestAppUpdateCanceledWaitDoesNotCancelOtherChecks(t *testing.T) {
	started, proceed := make(chan struct{}), make(chan struct{})
	a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/latest") {
			close(started)
			<-proceed
		}
		return nil, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := a.updates.current(ctx); done <- err }()
	<-started
	cancel()
	if !errors.Is(<-done, context.Canceled) {
		t.Fatal("canceled waiter did not stop")
	}
	close(proceed)
	if release, err := a.updates.current(context.Background()); err != nil || release == nil {
		t.Fatalf("another check was canceled too: %v", err)
	}
}

func TestAppUpdateDownloadOnlyVettedIDsAndBoundedSlots(t *testing.T) {
	t.Run("arbitrary ID", func(t *testing.T) {
		var apkCalls atomic.Int32
		a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/assets/201") {
				apkCalls.Add(1)
			}
			return nil, nil
		})
		for _, path := range []string{"/v1/app-update/apk/101/999", "/v1/app-update/apk/102/201", "/v1/app-update/apk/0101/201"} {
			if w := updateTestRequest(a, path); w.Code != 404 {
				t.Fatalf("unvetted ID accepted: %s => %d", path, w.Code)
			}
		}
		if apkCalls.Load() != 0 {
			t.Fatal("arbitrary asset download attempted")
		}
	})
	t.Run("slots", func(t *testing.T) {
		a := updateTestApp(t, nil)
		for range cap(a.updates.downloads) {
			a.updates.downloads <- struct{}{}
		}
		w := updateTestRequest(a, "/v1/app-update/apk/101/201")
		if w.Code != 503 || !strings.Contains(w.Body.String(), "update_busy") || w.Header().Get("Retry-After") == "" {
			t.Fatalf("unbounded download: %d %s", w.Code, w.Body.String())
		}
	})
	t.Run("size", func(t *testing.T) {
		a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/assets/201") {
				return updateTestResponse(r, 200, "wrong-size"), nil
			}
			return nil, nil
		})
		w := updateTestRequest(a, "/v1/app-update/apk/101/201")
		if w.Code != 503 || strings.Contains(w.Body.String(), "wrong-size") {
			t.Fatalf("wrong size streamed: %d %s", w.Code, w.Body.String())
		}
	})
	t.Run("rate", func(t *testing.T) {
		a := updateTestApp(t, nil)
		for range 3 {
			if w := updateTestRequest(a, "/v1/app-update/apk/101/201"); w.Code != 200 {
				t.Fatalf("initial download failed: %d", w.Code)
			}
		}
		if w := updateTestRequest(a, "/v1/app-update/apk/101/201"); w.Code != 429 {
			t.Fatalf("download rate limit missing: %d", w.Code)
		}
	})
}

func TestAppUpdateRedirectsNeverForwardToken(t *testing.T) {
	s := newAppUpdateState(config.Config{AndroidReleaseRepo: "owner/private-repo", AndroidReleaseToken: "server-secret"})
	var hosts []string
	s.client.Transport = appUpdateTransport(func(r *http.Request) (*http.Response, error) {
		hosts = append(hosts, r.URL.Host)
		resp := updateTestResponse(r, 200, "asset")
		if r.URL.Host == "api.github.com" {
			if r.Header.Get("Authorization") != "Bearer server-secret" {
				t.Error("private API request has no credential")
			}
			resp.StatusCode = 302
			resp.Header.Set("Location", "https://release-assets.githubusercontent.com/private.apk?signature=private")
		} else if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("credential forwarded to redirected asset host")
		}
		return resp, nil
	})
	resp, err := s.getAsset(context.Background(), 201)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if len(hosts) != 2 || hosts[1] != "release-assets.githubusercontent.com" {
		t.Fatalf("unexpected redirects: %v", hosts)
	}
}

func TestAppUpdateDownloadFailureReleasesSlot(t *testing.T) {
	a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/assets/201") {
			deadline, ok := r.Context().Deadline()
			if !ok || time.Until(deadline) > appUpdateTimeout || time.Until(deadline) < appUpdateTimeout-time.Second {
				t.Error("APK request is missing its bounded deadline")
			}
			return nil, context.DeadlineExceeded
		}
		return nil, nil
	})
	for range 2 {
		w := updateTestRequest(a, "/v1/app-update/apk/101/201")
		if w.Code != 503 || len(a.updates.downloads) != 0 {
			t.Fatalf("failed download leaked a slot: status %d, held %d", w.Code, len(a.updates.downloads))
		}
	}
}

func TestAppUpdateDownloadBoundsActualBody(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"oversized", "apkbytesextra-untrusted-data", "apkbytes"},
		{"truncated", "apk", "apk"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/assets/201") {
					resp := updateTestResponse(r, 200, tc.body)
					resp.ContentLength = 8
					return resp, nil
				}
				return nil, nil
			})
			w := updateTestRequest(a, "/v1/app-update/apk/101/201")
			if w.Code != 200 || w.Body.String() != tc.want || w.Header().Get("Content-Length") != "8" || len(a.updates.downloads) != 0 {
				t.Fatalf("unsafe streamed body: status %d, body %q, slots %d", w.Code, w.Body.String(), len(a.updates.downloads))
			}
		})
	}
}

func TestAppUpdateMetadataRateLimit(t *testing.T) {
	a := updateTestApp(t, nil)
	for range 20 {
		if w := updateTestRequest(a, "/v1/app-update"); w.Code != 200 {
			t.Fatalf("initial check failed: %d", w.Code)
		}
	}
	if w := updateTestRequest(a, "/v1/app-update"); w.Code != 429 {
		t.Fatalf("metadata rate limit missing: %d", w.Code)
	}
}

func TestAppUpdateRejectsRedirectAttacks(t *testing.T) {
	for _, target := range []string{
		"http://release-assets.githubusercontent.com/app.apk", "https://evil.invalid/app.apk",
		"https://release-assets.githubusercontent.com.evil.invalid/app.apk", "https://127.0.0.1/app.apk",
		"https://release-assets.githubusercontent.com:444/app.apk", "https://user:password@objects.githubusercontent.com/app.apk",
		"https://api.github.com/repos/other/private/releases/assets/201", "file:///etc/passwd",
	} {
		t.Run(target, func(t *testing.T) {
			s := newAppUpdateState(config.Config{AndroidReleaseRepo: "owner/private-repo", AndroidReleaseToken: "server-secret"})
			calls := 0
			s.client.Transport = appUpdateTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				resp := updateTestResponse(r, 302, "")
				resp.Header.Set("Location", target)
				return resp, nil
			})
			if resp, err := s.getAsset(context.Background(), 201); err == nil || resp != nil || calls != 1 {
				t.Fatalf("unsafe redirect followed: calls %d error %v", calls, err)
			}
		})
	}
	t.Run("loop", func(t *testing.T) {
		s := newAppUpdateState(config.Config{AndroidReleaseRepo: "owner/private-repo"})
		calls := 0
		s.client.Transport = appUpdateTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			resp := updateTestResponse(r, 302, "")
			resp.Header.Set("Location", "https://objects.githubusercontent.com/loop.apk")
			return resp, nil
		})
		if _, err := s.getAsset(context.Background(), 201); err == nil || calls != 4 {
			t.Fatalf("redirects not bounded: %d %v", calls, err)
		}
	})
	for _, host := range []string{"release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com"} {
		u, _ := url.Parse("https://" + host + "/release.apk")
		if !allowedUpdateAssetURL(u) {
			t.Errorf("approved asset host blocked: %s", host)
		}
	}
}

func TestAppUpdateDirectRedirectsWithoutProxyingAPK(t *testing.T) {
	t.Run("redirects without reading APK bytes or holding slot", func(t *testing.T) {
		var cdnCalls atomic.Int32
		const signed = "https://release-assets.githubusercontent.com/private.apk?signature=short"
		a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "release-assets.githubusercontent.com" {
				cdnCalls.Add(1)
				return updateTestResponse(r, 200, "apkbytes"), nil
			}
			if strings.HasSuffix(r.URL.Path, "/assets/201") {
				resp := updateTestResponse(r, 302, "")
				resp.Header.Set("Location", signed)
				return resp, nil
			}
			return nil, nil
		})
		for range cap(a.updates.downloads) {
			a.updates.downloads <- struct{}{}
		}
		w := updateTestRequest(a, "/v1/app-update/apk/101/201?direct=1")
		if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != signed || w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() != 0 {
			t.Fatalf("unexpected direct response: code %d loc %q cc %q body %q", w.Code, w.Header().Get("Location"), w.Header().Get("Cache-Control"), w.Body.String())
		}
		if cdnCalls.Load() != 0 {
			t.Fatalf("server proxied APK bytes during direct redirect: %d calls", cdnCalls.Load())
		}
	})
	t.Run("rejects disallowed redirect host", func(t *testing.T) {
		a := updateTestApp(t, func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/assets/201") {
				resp := updateTestResponse(r, 302, "")
				resp.Header.Set("Location", "https://evil.invalid/app.apk")
				return resp, nil
			}
			return nil, nil
		})
		w := updateTestRequest(a, "/v1/app-update/apk/101/201?direct=1")
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Location") != "" {
			t.Fatalf("unsafe direct redirect allowed: code %d loc %q", w.Code, w.Header().Get("Location"))
		}
	})
}
