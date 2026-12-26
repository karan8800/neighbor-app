package app

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

const gzipMinBytes = 1024

var gzipPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, 4)
		return w
	},
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(strings.ToLower(header), ",") {
		part = strings.TrimSpace(part)
		name, params, hasParams := strings.Cut(part, ";")
		if strings.TrimSpace(name) != "gzip" {
			continue
		}
		if !hasParams {
			return true
		}
		qZero := false
		for _, p := range strings.Split(params, ";") {
			p = strings.TrimSpace(p)
			if strings.HasPrefix(p, "q=") {
				v := strings.TrimSpace(strings.TrimPrefix(p, "q="))
				if v == "0" || v == "0.0" || v == "0.00" || v == "0.000" {
					qZero = true
				}
			}
		}
		if !qZero {
			return true
		}
	}
	return false
}

func skipGzipPath(path string) bool {
	return path == "/healthz" ||
		path == "/v1/ws" ||
		path == "/v1/uploads" ||
		strings.HasPrefix(path, "/v1/uploads/") ||
		strings.HasPrefix(path, "/v1/app-update/apk/") ||
		strings.HasPrefix(path, "/v1/app-update/rider/apk/")
}

func compressibleType(ct string) bool {
	ct = strings.ToLower(ct)
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = ct[:idx]
	}
	ct = strings.TrimSpace(ct)
	switch ct {
	case "application/json",
		"text/html",
		"text/css",
		"text/javascript",
		"application/javascript",
		"image/svg+xml",
		"text/plain":
		return true
	}
	return false
}

type gzipWriter struct {
	http.ResponseWriter
	buf         bytes.Buffer
	gz          *gzip.Writer
	status      int
	wroteHeader bool
	decided     bool
	useGzip     bool
}

func (g *gzipWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.status = code
	g.wroteHeader = true
}

func (g *gzipWriter) headerReady() bool {
	if g.status == 0 {
		g.status = http.StatusOK
	}
	if g.status < 200 || g.status >= 300 || g.status == http.StatusNoContent || g.status == http.StatusNotModified {
		return false
	}
	if g.Header().Get("Content-Encoding") != "" {
		return false
	}
	ct := g.Header().Get("Content-Type")
	if ct == "" && g.buf.Len() > 0 {
		ct = http.DetectContentType(g.buf.Bytes())
	}
	return compressibleType(ct)
}

func (g *gzipWriter) addVary() {
	for _, v := range g.Header().Values("Vary") {
		for _, tok := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), "Accept-Encoding") {
				return
			}
		}
	}
	g.Header().Add("Vary", "Accept-Encoding")
}

func (g *gzipWriter) commit(wantGzip bool) {
	if g.decided {
		return
	}
	g.decided = true
	if g.status == 0 {
		g.status = http.StatusOK
	}
	if wantGzip && g.headerReady() {
		g.useGzip = true
		g.addVary()
		g.Header().Set("Content-Encoding", "gzip")
		g.Header().Del("Content-Length")
		g.ResponseWriter.WriteHeader(g.status)
		w := gzipPool.Get().(*gzip.Writer)
		w.Reset(g.ResponseWriter)
		g.gz = w
		if g.buf.Len() > 0 {
			_, _ = g.gz.Write(g.buf.Bytes())
			g.buf.Reset()
		}
		return
	}
	if g.headerReady() {
		g.addVary()
	}
	g.ResponseWriter.WriteHeader(g.status)
	if g.buf.Len() > 0 {
		_, _ = g.ResponseWriter.Write(g.buf.Bytes())
		g.buf.Reset()
	}
}

func (g *gzipWriter) Write(p []byte) (int, error) {
	if g.useGzip {
		return g.gz.Write(p)
	}
	if g.decided {
		return g.ResponseWriter.Write(p)
	}
	if !g.headerReady() {
		g.commit(false)
		return g.ResponseWriter.Write(p)
	}
	if g.buf.Len()+len(p) < gzipMinBytes {
		return g.buf.Write(p)
	}
	g.commit(true)
	return g.gz.Write(p)
}

func (g *gzipWriter) Flush() {
	if !g.decided {
		g.commit(g.buf.Len() >= gzipMinBytes)
	}
	if g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipWriter) finish() {
	if !g.decided {
		g.commit(g.buf.Len() >= gzipMinBytes)
	}
	if g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipPool.Put(g.gz)
		g.gz = nil
	}
}

func (g *gzipWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}

// gzipResponses compresses large GET JSON/HTML/JS/CSS responses when the client accepts gzip.
// Mutations (POST/PUT/PATCH), WebSockets, uploads, APK streams, and Range requests are untouched.
func (a *App) gzipResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet ||
			r.Header.Get("Upgrade") != "" ||
			r.Header.Get("Range") != "" ||
			skipGzipPath(r.URL.Path) ||
			!acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipWriter{ResponseWriter: w}
		completed := false
		defer func() {
			if completed {
				gw.finish()
			} else if gw.gz != nil {
				_ = gw.gz.Close()
				gw.gz.Reset(io.Discard)
				gzipPool.Put(gw.gz)
				gw.gz = nil
			}
		}()
		next.ServeHTTP(gw, r)
		completed = true
	})
}
