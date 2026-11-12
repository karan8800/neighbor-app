package app

import (
	"net/http/httptest"
	"testing"

	"github.com/neighbor-app/server/internal/config"
)

// Render puts Cloudflare in front of the app, and its proxy appends to X-Forwarded-For without removing what
// the caller sent. A request arrives as "<anything the caller wrote>, <real client>, <Cloudflare edge>", so the
// client is the rightmost address that isn't one of our proxies. The leftmost one is whatever an attacker typed.
func TestClientIPIgnoresSpoofedForwardedFor(t *testing.T) {
	a := &App{cfg: config.Config{TrustProxy: true}}
	ip := func(remote string, xff ...string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		for _, v := range xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		return a.clientIP(r)
	}
	cases := []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"render + cloudflare", "10.21.157.68:4000", []string{"99.61.165.29, 104.22.17.40"}, "99.61.165.29"},
		{"spoofed first hop", "10.21.157.68:4000", []string{"1.2.3.4, 99.61.165.29, 104.22.17.40"}, "99.61.165.29"},
		{"many spoofed hops", "10.21.157.68:4000", []string{"8.8.8.8,9.9.9.9 , 99.61.165.29,172.70.1.1"}, "99.61.165.29"},
		{"spoof in a second header", "10.21.157.68:4000", []string{"5.5.5.5", "99.61.165.29, 162.158.3.4"}, "99.61.165.29"},
		{"ipv6 client via cloudflare", "10.0.0.1:1", []string{"2401:4900:1c5a::1, 2400:cb00:2049::1"}, "2401:4900:1c5a::1"},
		{"no cloudflare (plain load balancer)", "10.0.0.1:1", []string{"6.6.6.6, 99.61.165.29"}, "99.61.165.29"},
		{"spoofed private address is skipped", "10.0.0.1:1", []string{"99.61.165.29, 192.168.1.9, 104.22.17.40"}, "99.61.165.29"},
		{"only internal hops (load test)", "127.0.0.1:1", []string{"10.0.3.7"}, "10.0.3.7"},
		{"junk to the left of the client", "10.0.0.1:1", []string{"not-an-ip, 99.61.165.29, 104.22.17.40"}, "99.61.165.29"},
		{"junk where the client should be", "10.0.0.1:1", []string{"99.61.165.29, junk, 104.22.17.40"}, "10.0.0.1"},
		{"no header", "203.0.113.7:5555", nil, "203.0.113.7"},
	}
	for _, c := range cases {
		if got := ip(c.remote, c.xff...); got != c.want {
			t.Errorf("%s: clientIP = %q, want %q", c.name, got, c.want)
		}
	}

	// Without TRUST_PROXY the header is never read.
	a.cfg.TrustProxy = false
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.7:5555"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := a.clientIP(r); got != "203.0.113.7" {
		t.Errorf("TRUST_PROXY=false: clientIP = %q, want the socket address", got)
	}
}
