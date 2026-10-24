package app

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Deliberately exclude provider bodies: they can echo device tokens or private payloads.
type pushProviderError struct {
	provider   string
	status     int
	retryAfter time.Duration
}

func (e *pushProviderError) Error() string {
	return fmt.Sprintf("%s: provider HTTP %d", e.provider, e.status)
}

func providerFailure(provider string, res *http.Response) error {
	var delay time.Duration
	if seconds, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && seconds > 0 {
		delay = time.Duration(min(seconds, int(pushMaxAge.Seconds()))) * time.Second
	} else if at, err := http.ParseTime(res.Header.Get("Retry-After")); err == nil {
		delay = min(max(time.Until(at), 0), pushMaxAge)
	}
	return &pushProviderError{provider: provider, status: res.StatusCode, retryAfter: delay}
}
