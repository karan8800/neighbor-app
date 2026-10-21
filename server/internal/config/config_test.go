package config

import (
	"strings"
	"testing"
)

func TestNormalizeDBURL(t *testing.T) {
	cases := map[string]string{
		"postgresql://u:p@ep-cool-name-123-pooler.ap-southeast-1.aws.neon.tech/neondb?sslmode=require&channel_binding=require": "postgresql://u:p@ep-cool-name-123.ap-southeast-1.aws.neon.tech/neondb?sslmode=require",
		"postgres://neighbor:x@db:5432/neighbor?sslmode=disable":                                                               "postgres://neighbor:x@db:5432/neighbor?sslmode=disable",
		"host=localhost dbname=x": "host=localhost dbname=x",
	}
	for in, want := range cases {
		if got := normalizeDBURL(in); got != want {
			t.Errorf("normalizeDBURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPortAddr(t *testing.T) {
	t.Setenv("PORT", "10000")
	if got := portAddr(); got != ":10000" {
		t.Fatalf("got %q", got)
	}
	t.Setenv("PORT", "")
	if got := portAddr(); got != ":8080" {
		t.Fatalf("got %q", got)
	}
}

func TestFCMServiceAccount(t *testing.T) {
	for _, raw := range []string{"nope", `{"type":"service_account","project_id":"p","client_email":"e","private_key":"x"}`, `{"type":"user"}`} {
		if _, err := ParseFCMAccount(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	t.Setenv("DATABASE_URL", "postgres://x/y")
	t.Setenv("OTP_PEPPER", "0123456789abcdef0123")
	t.Setenv("DEV_MODE", "true")
	t.Setenv("FCM_SERVICE_ACCOUNT", "{}")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "FCM_SERVICE_ACCOUNT") {
		t.Fatalf("bad FCM key not reported: %v", err)
	}
}
