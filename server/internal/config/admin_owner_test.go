package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestOwnerConfigurationIsExplicitAndValidated(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://example/test")
	t.Setenv("OTP_PEPPER", "test-pepper-long-enough")
	t.Setenv("DEV_MODE", "true")
	t.Setenv("ADMIN_EMAILS", "legacy@example.com")
	t.Setenv("ADMIN_PHONES", "+919999900001")
	t.Setenv("OWNER_EMAILS", "")
	t.Setenv("OWNER_PHONES", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.OwnerEmails) != 0 || len(c.OwnerPhones) != 0 {
		t.Fatal("legacy admin allowlist silently became owner access")
	}
	t.Setenv("OWNER_EMAILS", " OWNER@example.com,owner@example.com ")
	t.Setenv("OWNER_PHONES", " +919876543210,+919876543210 ")
	c, err = Load()
	if err != nil || !reflect.DeepEqual(c.OwnerEmails, []string{"owner@example.com"}) || !reflect.DeepEqual(c.OwnerPhones, []string{"+919876543210"}) {
		t.Fatalf("owner identities not normalized and deduplicated: %v", err)
	}
	for _, tc := range []struct{ key, value string }{
		{"OWNER_EMAILS", "Owner <owner@example.com>"},
		{"OWNER_EMAILS", "not-an-email"},
		{"OWNER_PHONES", "+91XXXXXXXXXX"},
		{"OWNER_PHONES", "9876543210"},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("invalid owner identity was accepted: %v", err)
			}
		})
	}
}
