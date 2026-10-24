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

func TestAndroidReleaseConfig(t *testing.T) {
	for _, tc := range []struct {
		repo, token string
		valid       bool
	}{
		{"", "", true},
		{"owner/repo", "", false},
		{"karan8800/neighbor-app", "read-only-token", true},
		{"", "server-token", false},
		{"https://github.com/owner/repo", "token", false},
		{"owner/../private", "token", false},
		{"owner/repo?query=token", "token", false},
		{"owner/repo#fragment", "token", false},
		{"owner/repo", "token\ninjected", false},
		{"owner/repo", "token with spaces", false},
	} {
		if err := validateAndroidRelease(tc.repo, tc.token); (err == nil) != tc.valid {
			t.Errorf("repo %q: valid=%t, error=%v", tc.repo, tc.valid, err)
		}
	}
	t.Setenv("DATABASE_URL", "postgres://x/y")
	t.Setenv("OTP_PEPPER", "0123456789abcdef0123")
	t.Setenv("DEV_MODE", "true")
	t.Setenv("FCM_SERVICE_ACCOUNT", "")
	t.Setenv("FCM_SERVICE_ACCOUNT_FILE", "")
	t.Setenv("ANDROID_RELEASE_REPO", "karan8800/neighbor-app")
	t.Setenv("ANDROID_RELEASE_TOKEN", "read-only-token")
	c, err := Load()
	if err != nil || c.AndroidReleaseRepo != "karan8800/neighbor-app" || c.AndroidReleaseToken != "read-only-token" {
		t.Fatalf("release configuration was not loaded: %v", err)
	}
	t.Setenv("ANDROID_RELEASE_REPO", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ANDROID_RELEASE_REPO") {
		t.Fatalf("token without repository accepted: %v", err)
	}
}
