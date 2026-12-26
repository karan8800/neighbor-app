package app

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGzipResponses(t *testing.T) {
	a := &App{}
	bigJSON := `{"items":["` + strings.Repeat("butter paneer masala ", 120) + `"]}`

	t.Run("compresses large GET JSON when accepted", func(t *testing.T) {
		h := a.gzipResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write([]byte(bigJSON))
		}))
		req := httptest.NewRequest(http.MethodGet, "/v1/feed", nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)

		if w.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("expected gzip Content-Encoding, got %q", w.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
			t.Fatalf("expected Vary: Accept-Encoding, got %q", w.Header().Get("Vary"))
		}
		if w.Body.Len() >= len(bigJSON)/2 {
			t.Fatalf("expected strong compression: wire=%d raw=%d", w.Body.Len(), len(bigJSON))
		}
		gr, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		defer gr.Close()
		out, err := io.ReadAll(gr)
		if err != nil || string(out) != bigJSON {
			t.Fatalf("gunzip mismatch: err=%v len=%d", err, len(out))
		}
	})

	t.Run("skips small payloads", func(t *testing.T) {
		small := `{"ok":true}`
		h := a.gzipResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(small))
		}))
		req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Header().Get("Content-Encoding") != "" || w.Body.String() != small {
			t.Fatalf("small response altered: ce=%q body=%q", w.Header().Get("Content-Encoding"), w.Body.String())
		}
	})

	t.Run("skips excluded methods, headers, and paths", func(t *testing.T) {
		cases := []struct {
			name   string
			method string
			path   string
			ae     string
			rng    string
			ct     string
		}{
			{"post", http.MethodPost, "/v1/feed", "gzip", "", "application/json"},
			{"uploads", http.MethodGet, "/v1/uploads/u_1", "gzip", "", "application/json"},
			{"apk", http.MethodGet, "/v1/app-update/apk/1/2", "gzip", "", "application/json"},
			{"ws", http.MethodGet, "/v1/ws", "gzip", "", "application/json"},
			{"range", http.MethodGet, "/v1/feed", "gzip", "bytes=0-100", "application/json"},
			{"qzero", http.MethodGet, "/v1/feed", "gzip;q=0", "", "application/json"},
			{"binary", http.MethodGet, "/v1/feed", "gzip", "", "image/jpeg"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h := a.gzipResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", tc.ct)
					_, _ = w.Write([]byte(bigJSON))
				}))
				req := httptest.NewRequest(tc.method, tc.path, nil)
				if tc.ae != "" {
					req.Header.Set("Accept-Encoding", tc.ae)
				}
				if tc.rng != "" {
					req.Header.Set("Range", tc.rng)
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Header().Get("Content-Encoding") != "" {
					t.Fatalf("%s unexpectedly compressed", tc.name)
				}
			})
		}
	})
}
