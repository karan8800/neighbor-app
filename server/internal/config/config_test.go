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

func TestReelsStoreConfig(t *testing.T) {
	full := Config{ReelsS3Endpoint: "https://abc.r2.cloudflarestorage.com", ReelsS3Bucket: "reels", ReelsS3Region: "auto", ReelsS3KeyID: "id", ReelsS3KeySecret: "secret"}
	if err := validateReelsStore(Config{ReelsS3Region: "auto"}); err != nil {
		t.Fatalf("reels off must be fine: %v", err)
	}
	if err := validateReelsStore(full); err != nil {
		t.Fatalf("a complete bucket: %v", err)
	}
	half := full
	half.ReelsS3KeySecret = ""
	plain := full
	plain.ReelsS3Endpoint = "http://abc.r2.cloudflarestorage.com"
	withPath := full
	withPath.ReelsS3Endpoint = "https://abc.r2.cloudflarestorage.com/reels"
	noRegion := full
	noRegion.ReelsS3Region = ""
	for name, c := range map[string]Config{"half set": half, "not https": plain, "bucket in the address": withPath, "no region": noRegion} {
		if err := validateReelsStore(c); err == nil {
			t.Errorf("%s must be refused at startup", name)
		}
	}
	local := plain
	local.DevMode, local.ReelsS3Endpoint = true, "http://127.0.0.1:9000"
	if err := validateReelsStore(local); err != nil {
		t.Fatalf("a local bucket in dev mode: %v", err)
	}
}

func TestFoodTestPayConfig(t *testing.T) {
	if err := validateFoodTestPay(Config{}); err != nil {
		t.Fatalf("off by default must pass: %v", err)
	}
	if err := validateFoodTestPay(Config{FoodTestPay: true, FoodTestPayPhones: []string{"+919876543210"}}); err != nil {
		t.Fatalf("allowlisted phone must pass: %v", err)
	}
	if err := validateFoodTestPay(Config{FoodTestPay: true, FoodTestPayEmails: []string{"qa@example.com"}}); err != nil {
		t.Fatalf("allowlisted email must pass: %v", err)
	}
	if err := validateFoodTestPay(Config{FoodTestPay: true}); err == nil {
		t.Fatal("missing allowlist must be rejected")
	}
	if err := validateFoodTestPay(Config{FoodTestPay: true, FoodTestPayPhones: []string{"+919876543210"}, RazorpayKeyID: "rzp_test_1"}); err == nil {
		t.Fatal("Razorpay conflict must be rejected")
	}
	t.Setenv("DATABASE_URL", "postgres://x/y")
	t.Setenv("OTP_PEPPER", "0123456789abcdef0123")
	t.Setenv("DEV_MODE", "true")
	t.Setenv("FCM_SERVICE_ACCOUNT", "")
	t.Setenv("FCM_SERVICE_ACCOUNT_FILE", "")
	t.Setenv("RAZORPAY_KEY_ID", "")
	t.Setenv("RAZORPAY_KEY_SECRET", "")
	t.Setenv("RAZORPAY_WEBHOOK_SECRET", "")
	t.Setenv("FOOD_TEST_PAY", "true")
	t.Setenv("FOOD_TEST_PAY_PHONES", "9876543210")
	t.Setenv("FOOD_TEST_PAY_EMAILS", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "FOOD_TEST_PAY_PHONES") {
		t.Fatalf("bad phone format must fail: %v", err)
	}
	t.Setenv("FOOD_TEST_PAY_PHONES", "+919876543210")
	t.Setenv("FOOD_TEST_PAY_EMAILS", "Tester@Example.com")
	c, err := Load()
	if err != nil || !c.FoodTestPay || len(c.FoodTestPayPhones) != 1 || c.FoodTestPayEmails[0] != "tester@example.com" {
		t.Fatalf("expected valid test pay config, got %+v err=%v", c, err)
	}
}

func TestNormalizeCertFingerprints(t *testing.T) {
	raw := strings.Repeat("ab", 32)
	want := strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	got, err := NormalizeCertFingerprints(raw)
	if err != nil || got != want {
		t.Fatalf("raw hex: got=%q err=%v want=%q", got, err, want)
	}
	got2, err := NormalizeCertFingerprints(strings.ToLower(want) + ", " + raw)
	if err != nil || got2 != want+","+want {
		t.Fatalf("multiple certs: got=%q err=%v", got2, err)
	}
	if _, err := NormalizeCertFingerprints("1234"); err == nil {
		t.Fatal("short fingerprint must fail")
	}
	if _, err := NormalizeCertFingerprints(strings.Repeat("zz", 32)); err == nil {
		t.Fatal("non-hex fingerprint must fail")
	}
}
