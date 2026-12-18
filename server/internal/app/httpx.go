package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

// apiError is returned to clients as {"error": {"code": ..., "message": ...}}.
type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func errf(status int, code, msg string) *apiError {
	return &apiError{Status: status, Code: code, Message: msg}
}

var (
	errUnauthorized = errf(http.StatusUnauthorized, "unauthorized", "Please log in again.")
	errForbidden    = errf(http.StatusForbidden, "forbidden", "You can't do that.")
	errNotFound     = errf(http.StatusNotFound, "not_found", "This was removed or doesn't exist.")
	errRate         = errf(http.StatusTooManyRequests, "rate_limited", "Slow down a little and try again in a few seconds.")
	errPaused       = errf(http.StatusForbidden, "paused", "The admin has paused posting and messaging for your account.")
)

func badRequest(msg string) *apiError { return errf(http.StatusBadRequest, "bad_request", msg) }
func conflict(code, msg string) *apiError {
	return errf(http.StatusConflict, code, msg)
}

type handlerFunc func(w http.ResponseWriter, r *http.Request) error

// h adapts a handler that returns an error into an http.HandlerFunc with consistent error JSON.
func h(fn handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := fn(w, r)
		if err == nil {
			return
		}
		var ae *apiError
		if errors.As(err, &ae) {
			writeJSON(w, ae.Status, map[string]any{"error": map[string]string{"code": ae.Code, "message": ae.Message}})
			return
		}
		slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err, "rid", requestID(r))
		if errors.Is(r.Context().Err(), context.DeadlineExceeded) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]string{"code": "timeout", "message": "That took too long. Please try again."}})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": map[string]string{"code": "internal", "message": "Something went wrong on our side. Please try again."}})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// readJSON decodes a small JSON body; unknown fields are rejected so typos surface early.
func readJSON(r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return badRequest("Send JSON.")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return badRequest("The request body is not valid.")
	}
	return nil
}

func ok(w http.ResponseWriter, v any) error {
	if v == nil {
		v = map[string]bool{"ok": true}
	}
	writeJSON(w, http.StatusOK, v)
	return nil
}
