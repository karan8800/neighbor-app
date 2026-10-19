package config

import "testing"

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
