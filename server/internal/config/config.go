// Package config reads settings from environment variables.
package config

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

type Config struct {
	Addr        string // listen address, e.g. :8080
	DatabaseURL string // postgres://...
	MaxDBConns  int    // pool size per instance
	DevMode     bool   // prints OTPs to the log and returns them in the response; never enable in production
	// PhoneSignupClosed (PHONE_SIGNUP=false): phone login only for accounts that already have a PIN, and the
	// owner. New accounts sign up with Google. Use it while there is no real SMS provider.
	PhoneSignupClosed bool
	// ShopHome (SHOP_HOME=true) makes the bazaar the home page. Sellers can list before it is on.
	ShopHome bool
	// OrderDeliveryFee: the flat delivery charge (rupees) on bazaar orders until surge/distance pricing exists.
	OrderDeliveryFee int
	AdminPhones      []string // phone numbers (E.164) that become admin on login
	OwnerPhones      []string // explicitly configured verified identities with owner permissions
	OwnerEmails      []string // never inferred from legacy ADMIN_* values
	AllowedOrigins   []string // extra origins allowed to call the API (the site itself is always allowed)
	WebDir           string   // folder with the website (served at /)
	UploadDir        string   // where photos are stored (local disk; swap for S3 in production)
	OTPPepper        string   // secret mixed into OTP hashes
	AdminSecretKey   string   // secret that encrypts staff authenticator secrets; empty = staff two-step login is off
	SMSProvider      string   // console | msg91
	MSG91AuthKey     string
	MSG91Template    string
	CookieSecure     bool // Secure flag on cookies (true behind HTTPS)
	TrustProxy       bool // read the client IP from X-Forwarded-For (only behind a load balancer)
	// DevShowAdminOTP also shows admin login codes on screen in DEV_MODE. Off by default so a shared
	// test link can't be used to log in as the admin; admins read their code from the server log.
	DevShowAdminOTP bool
	// GeoURL is the place search / address service (Photon, built on OpenStreetMap). Self-host it or
	// point it at a paid provider when traffic grows; the public instance is for fair, light use.
	GeoURL string
	// Google Maps Platform for place search and addresses (server-side only: the key never reaches a
	// browser or APK). Empty key = OpenStreetMap only. GoogleMapsDailyCap bounds billable Google calls
	// per day (India free tier: 70,000 a month per service); past it, search falls back to Photon.
	GoogleMapsKey      string
	GoogleMapsDailyCap int
	GooglePlacesURL    string
	GoogleGeocodeURL   string
	// Ola Maps (Krutrim) is tried before Google for search and addresses when OLA_MAPS_KEY is set.
	OlaMapsKey      string
	OlaMapsDailyCap int
	OlaMapsURL      string
	// UploadStore: "db" keeps photos, PDFs and voice notes inside PostgreSQL (survives redeploys on
	// hosts with a temporary disk, like Render free); "disk" writes them to UploadDir.
	UploadStore string
	// Sign in with Google: the OAuth web client ID from Google Cloud (public, not a secret).
	// Empty hides the Google button. AdminEmails are Google accounts that become admin.
	GoogleClientID string
	GoogleCertsURL string
	AdminEmails    []string
	// Email for "Forgot PIN" codes: console (server log, local only) | resend | brevo. Empty = off.
	EmailProvider string
	EmailAPIKey   string
	EmailFrom     string // e.g. NeighborDoor <login@yourdomain.in>
	// Razorpay (online payments with Route: the buyer pays in the app, the money goes to the
	// seller's bank/UPI, the commission stays with NeighborDoor). Off when the keys are empty.
	RazorpayKeyID         string
	RazorpayKeySecret     string
	RazorpayWebhookSecret string
	RazorpayAPI           string // https://api.razorpay.com (tests point it at a fake)
	// FoodTestPay (FOOD_TEST_PAY=true) lets allowlisted test accounts simulate food order payments
	// on /pay/food/{id} without Razorpay keys. Never allowed alongside Razorpay keys or without an allowlist.
	FoodTestPay       bool
	FoodTestPayPhones []string
	FoodTestPayEmails []string
	// Push notifications. Android: Firebase Cloud Messaging with a service account (the JSON key from
	// Firebase → Project settings → Service accounts), given as FCM_SERVICE_ACCOUNT (the file's text) or
	// FCM_SERVICE_ACCOUNT_FILE (a path, e.g. a Render secret file). Empty = no Android pushes.
	// Websites use Web Push; its keys are created by the server itself, nothing to set.
	FCM         *FCMAccount
	FCMAPI      string // https://fcm.googleapis.com (tests point it at a fake)
	PushContact string // contact sent to browser push services (VAPID "sub")
	// Android updates come from this private GitHub release repository. Its required token stays
	// on the server and must have read-only Contents permission for this repository.
	AndroidReleaseRepo  string
	AndroidReleaseToken string
	// Comma-separated SHA-256 signing certificate fingerprints (with or without colons) for Android App Links.
	AndroidCertSHA256 string
	// Reels (short food videos) live in a private S3-compatible bucket: Cloudflare R2 today, AWS S3 by changing
	// only these values. The phone uploads and plays with short-lived signed links, so the keys never leave
	// the server. Reels are off while any of endpoint, bucket, key id or secret is empty.
	ReelsS3Endpoint  string // https://<account id>.r2.cloudflarestorage.com
	ReelsS3Bucket    string
	ReelsS3Region    string // "auto" for R2
	ReelsS3KeyID     string
	ReelsS3KeySecret string
}

// FCMAccount is the part of a Google service-account key that FCM needs.
type FCMAccount struct {
	ProjectID   string
	ClientEmail string
	TokenURI    string
	Key         *rsa.PrivateKey
}

func Load() (Config, error) {
	c := Config{
		Addr:                  env("ADDR", portAddr()),
		DatabaseURL:           normalizeDBURL(env("DATABASE_URL", "")),
		MaxDBConns:            envInt("DB_MAX_CONNS", 20),
		DevMode:               env("DEV_MODE", "false") == "true",
		PhoneSignupClosed:     strings.EqualFold(strings.TrimSpace(env("PHONE_SIGNUP", "true")), "false"),
		ShopHome:              env("SHOP_HOME", "false") == "true",
		OrderDeliveryFee:      envInt("ORDER_DELIVERY_FEE", 20),
		WebDir:                env("WEB_DIR", "../web"),
		UploadDir:             env("UPLOAD_DIR", "./uploads"),
		OTPPepper:             env("OTP_PEPPER", ""),
		AdminSecretKey:        strings.TrimSpace(env("ADMIN_SECRET_KEY", "")),
		SMSProvider:           env("SMS_PROVIDER", "console"),
		MSG91AuthKey:          env("MSG91_AUTH_KEY", ""),
		MSG91Template:         env("MSG91_TEMPLATE_ID", ""),
		CookieSecure:          env("COOKIE_SECURE", "true") == "true",
		TrustProxy:            env("TRUST_PROXY", "false") == "true",
		DevShowAdminOTP:       env("DEV_SHOW_ADMIN_OTP", "false") == "true",
		GeoURL:                strings.TrimRight(env("GEO_URL", "https://photon.komoot.io"), "/"),
		GoogleMapsKey:         strings.TrimSpace(env("GOOGLE_MAPS_KEY", "")),
		GoogleMapsDailyCap:    envInt("GOOGLE_MAPS_DAILY_CAP", 2000),
		GooglePlacesURL:       strings.TrimRight(env("GOOGLE_PLACES_URL", "https://places.googleapis.com"), "/"),
		GoogleGeocodeURL:      strings.TrimRight(env("GOOGLE_GEOCODE_URL", "https://maps.googleapis.com"), "/"),
		OlaMapsKey:            strings.TrimSpace(env("OLA_MAPS_KEY", "")),
		OlaMapsDailyCap:       envInt("OLA_MAPS_DAILY_CAP", 3000),
		OlaMapsURL:            strings.TrimRight(env("OLA_MAPS_URL", "https://api.olamaps.io"), "/"),
		UploadStore:           env("UPLOAD_STORE", "db"),
		GoogleClientID:        strings.TrimSpace(env("GOOGLE_CLIENT_ID", "")),
		GoogleCertsURL:        env("GOOGLE_CERTS_URL", "https://www.googleapis.com/oauth2/v3/certs"),
		EmailProvider:         strings.ToLower(strings.TrimSpace(env("EMAIL_PROVIDER", ""))),
		EmailAPIKey:           strings.TrimSpace(env("EMAIL_API_KEY", "")),
		EmailFrom:             strings.TrimSpace(env("EMAIL_FROM", "")),
		RazorpayKeyID:         strings.TrimSpace(env("RAZORPAY_KEY_ID", "")),
		RazorpayKeySecret:     strings.TrimSpace(env("RAZORPAY_KEY_SECRET", "")),
		RazorpayWebhookSecret: strings.TrimSpace(env("RAZORPAY_WEBHOOK_SECRET", "")),
		RazorpayAPI:           strings.TrimRight(env("RAZORPAY_API", "https://api.razorpay.com"), "/"),
		FoodTestPay:           env("FOOD_TEST_PAY", "false") == "true",
		FCMAPI:                strings.TrimRight(env("FCM_API", "https://fcm.googleapis.com"), "/"),
		PushContact:           strings.TrimSpace(env("PUSH_CONTACT", "mailto:karanshrivastav359@gmail.com")),
		AndroidReleaseRepo:    strings.TrimSpace(env("ANDROID_RELEASE_REPO", "")),
		AndroidReleaseToken:   strings.TrimSpace(env("ANDROID_RELEASE_TOKEN", "")),
		AndroidCertSHA256:     strings.TrimSpace(env("ANDROID_CERT_SHA256", "")),
		ReelsS3Endpoint:       strings.TrimRight(strings.TrimSpace(env("REELS_S3_ENDPOINT", "")), "/"),
		ReelsS3Bucket:         strings.TrimSpace(env("REELS_S3_BUCKET", "")),
		ReelsS3Region:         strings.TrimSpace(env("REELS_S3_REGION", "auto")),
		ReelsS3KeyID:          strings.TrimSpace(env("REELS_S3_ACCESS_KEY_ID", "")),
		ReelsS3KeySecret:      strings.TrimSpace(env("REELS_S3_SECRET_ACCESS_KEY", "")),
	}
	if err := validateAndroidRelease(c.AndroidReleaseRepo, c.AndroidReleaseToken); err != nil {
		return c, err
	}
	if normalized, err := NormalizeCertFingerprints(c.AndroidCertSHA256); err != nil {
		return c, err
	} else {
		c.AndroidCertSHA256 = normalized
	}
	if err := validateReelsStore(c); err != nil {
		return c, err
	}
	fcmJSON := strings.TrimSpace(env("FCM_SERVICE_ACCOUNT", ""))
	if f := strings.TrimSpace(env("FCM_SERVICE_ACCOUNT_FILE", "")); fcmJSON == "" && f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return c, errors.New("FCM_SERVICE_ACCOUNT_FILE: can't read " + f)
		}
		fcmJSON = strings.TrimSpace(string(b))
	}
	if fcmJSON != "" {
		acc, err := ParseFCMAccount(fcmJSON)
		if err != nil {
			return c, err
		}
		c.FCM = acc
	}
	if !strings.HasPrefix(c.PushContact, "mailto:") && !strings.HasPrefix(c.PushContact, "https://") {
		return c, errors.New("PUSH_CONTACT must start with mailto: or https://")
	}
	for _, e := range strings.Split(env("ADMIN_EMAILS", ""), ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			c.AdminEmails = append(c.AdminEmails, e)
		}
	}
	for _, p := range strings.Split(env("ADMIN_PHONES", ""), ",") {
		if p = strings.TrimSpace(p); p != "" {
			c.AdminPhones = append(c.AdminPhones, p)
		}
	}
	var ownerErr error
	if c.OwnerEmails, ownerErr = ownerIdentities("OWNER_EMAILS", true); ownerErr != nil {
		return c, ownerErr
	}
	if c.OwnerPhones, ownerErr = ownerIdentities("OWNER_PHONES", false); ownerErr != nil {
		return c, ownerErr
	}
	for _, o := range strings.Split(env("ALLOWED_ORIGINS", ""), ",") {
		if o = strings.TrimSpace(o); o != "" {
			c.AllowedOrigins = append(c.AllowedOrigins, o)
		}
	}
	if c.UploadStore != "db" && c.UploadStore != "disk" {
		return c, errors.New("UPLOAD_STORE must be db or disk")
	}
	switch c.EmailProvider {
	case "", "console":
		if c.EmailProvider == "console" && !c.DevMode {
			return c, errors.New("EMAIL_PROVIDER=console is only allowed with DEV_MODE=true")
		}
	case "resend", "brevo":
		if c.EmailAPIKey == "" || !strings.Contains(c.EmailFrom, "@") {
			return c, errors.New("EMAIL_API_KEY and EMAIL_FROM are required for EMAIL_PROVIDER=" + c.EmailProvider)
		}
	default:
		return c, errors.New("EMAIL_PROVIDER must be resend, brevo or console")
	}
	if (c.RazorpayKeyID == "") != (c.RazorpayKeySecret == "") {
		return c, errors.New("set both RAZORPAY_KEY_ID and RAZORPAY_KEY_SECRET (or neither)")
	}
	if c.FoodTestPayPhones, ownerErr = ownerIdentities("FOOD_TEST_PAY_PHONES", false); ownerErr != nil {
		return c, ownerErr
	}
	if c.FoodTestPayEmails, ownerErr = ownerIdentities("FOOD_TEST_PAY_EMAILS", true); ownerErr != nil {
		return c, ownerErr
	}
	if err := validateFoodTestPay(c); err != nil {
		return c, err
	}
	if c.DatabaseURL == "" {
		return c, errors.New("DATABASE_URL is required")
	}
	if len(c.OTPPepper) < 16 {
		return c, errors.New("OTP_PEPPER must be at least 16 characters")
	}
	if c.AdminSecretKey != "" && len(c.AdminSecretKey) < 32 {
		return c, errors.New("ADMIN_SECRET_KEY must be at least 32 random characters (or unset to keep staff two-step login off)")
	}
	if !c.DevMode && c.SMSProvider == "console" {
		return c, errors.New("SMS_PROVIDER=console is only allowed with DEV_MODE=true")
	}
	return c, nil
}

var androidReleaseRepoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

var ownerPhonePattern = regexp.MustCompile(`^\+91[6-9][0-9]{9}$`)

func ownerIdentities(key string, email bool) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range strings.Split(env(key, ""), ",") {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if email {
			value = strings.ToLower(value)
			address, err := mail.ParseAddress(value)
			if err != nil || address.Address != value || strings.ContainsAny(value, "\r\n\t ") {
				return nil, errors.New(key + " must contain email addresses only, separated by commas")
			}
		} else if !ownerPhonePattern.MatchString(value) {
			return nil, errors.New(key + " must contain verified Indian phone numbers in +91 format")
		}
		if !seen[value] {
			out = append(out, value)
			seen[value] = true
		}
	}
	return out, nil
}

func validateFoodTestPay(c Config) error {
	if !c.FoodTestPay {
		return nil
	}
	if c.RazorpayKeyID != "" || c.RazorpayKeySecret != "" || c.RazorpayWebhookSecret != "" {
		return errors.New("FOOD_TEST_PAY cannot be enabled while Razorpay is configured")
	}
	if len(c.FoodTestPayPhones) == 0 && len(c.FoodTestPayEmails) == 0 {
		return errors.New("FOOD_TEST_PAY=true requires FOOD_TEST_PAY_PHONES or FOOD_TEST_PAY_EMAILS")
	}
	return nil
}

func validateAndroidRelease(repo, token string) error {
	if repo == "" {
		if token != "" {
			return errors.New("ANDROID_RELEASE_REPO is required when ANDROID_RELEASE_TOKEN is set")
		}
		return nil
	}
	if !androidReleaseRepoPattern.MatchString(repo) {
		return errors.New("ANDROID_RELEASE_REPO must be a GitHub owner/repository, not a URL")
	}
	if token == "" {
		return errors.New("ANDROID_RELEASE_TOKEN is required when ANDROID_RELEASE_REPO is set")
	}
	if strings.ContainsAny(token, "\r\n\t ") {
		return errors.New("ANDROID_RELEASE_TOKEN must not contain whitespace")
	}
	return nil
}

// ParseFCMAccount reads a Google service-account JSON key (as downloaded from Firebase).
func ParseFCMAccount(raw string) (*FCMAccount, error) {
	bad := errors.New("FCM_SERVICE_ACCOUNT isn't a valid Firebase service-account key: paste the whole JSON file " +
		"from Firebase → Project settings → Service accounts → Generate new private key")
	var k struct {
		Type        string `json:"type"`
		ProjectID   string `json:"project_id"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
		TokenURI    string `json:"token_uri"`
	}
	if err := json.Unmarshal([]byte(raw), &k); err != nil || k.Type != "service_account" || k.ProjectID == "" || k.ClientEmail == "" {
		return nil, bad
	}
	block, _ := pem.Decode([]byte(k.PrivateKey))
	if block == nil {
		return nil, bad
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, bad
	}
	rk, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, bad
	}
	if k.TokenURI == "" {
		k.TokenURI = "https://oauth2.googleapis.com/token"
	}
	if u, err := url.Parse(k.TokenURI); err != nil || u.Scheme != "https" && u.Hostname() != "127.0.0.1" {
		return nil, bad
	}
	return &FCMAccount{ProjectID: k.ProjectID, ClientEmail: k.ClientEmail, TokenURI: k.TokenURI, Key: rk}, nil
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func envInt(k string, d int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil && v > 0 {
		return v
	}
	return d
}

// portAddr honours PORT, which hosts like Render and Railway set, when ADDR isn't given.
func portAddr() string {
	if p := os.Getenv("PORT"); p != "" {
		return ":" + p
	}
	return ":8080"
}

// normalizeDBURL makes hosted connection strings (for example Neon) work with lib/pq:
// it drops the channel_binding option lib/pq doesn't know and switches a "-pooler" host to the
// direct host, because realtime updates use LISTEN/NOTIFY, which poolers don't support.
func normalizeDBURL(raw string) string {
	if !strings.HasPrefix(raw, "postgres://") && !strings.HasPrefix(raw, "postgresql://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	q.Del("channel_binding")
	u.RawQuery = q.Encode()
	if host := u.Hostname(); strings.Contains(host, "-pooler.") {
		h := strings.Replace(host, "-pooler.", ".", 1)
		if port := u.Port(); port != "" {
			h += ":" + port
		}
		u.Host = h
	}
	return u.String()
}

// validateReelsStore refuses a half-configured or unsafe video bucket at startup, where the mistake is easy to
// see, instead of at the first upload. All four values empty means reels are off.
// NormalizeCertFingerprints validates comma-separated SHA-256 cert fingerprints (64 hex chars, optional colons)
// and returns uppercase colon-separated format required by Android Digital Asset Links.
func NormalizeCertFingerprints(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		hexOnly := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(p), ":", ""))
		if len(hexOnly) != 64 {
			return "", errors.New("ANDROID_CERT_SHA256 entries must be 64 hex characters (with or without colons)")
		}
		var b strings.Builder
		for i := 0; i < 64; i++ {
			c := hexOnly[i]
			if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F')) {
				return "", errors.New("ANDROID_CERT_SHA256 must contain only hexadecimal characters")
			}
			if i > 0 && i%2 == 0 {
				b.WriteByte(':')
			}
			b.WriteByte(c)
		}
		out = append(out, b.String())
	}
	return strings.Join(out, ","), nil
}

func validateReelsStore(c Config) error {
	set := 0
	for _, v := range []string{c.ReelsS3Endpoint, c.ReelsS3Bucket, c.ReelsS3KeyID, c.ReelsS3KeySecret} {
		if v != "" {
			set++
		}
	}
	if set == 0 {
		return nil
	}
	if set != 4 {
		return errors.New("REELS_S3_ENDPOINT, REELS_S3_BUCKET, REELS_S3_ACCESS_KEY_ID and REELS_S3_SECRET_ACCESS_KEY must be set together")
	}
	u, err := url.Parse(c.ReelsS3Endpoint)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Path != "" || (u.Scheme != "https" && !(c.DevMode && u.Scheme == "http")) {
		return errors.New("REELS_S3_ENDPOINT must be an https address without a path, like https://<account id>.r2.cloudflarestorage.com")
	}
	if c.ReelsS3Region == "" {
		return errors.New("REELS_S3_REGION must not be empty (use auto for Cloudflare R2)")
	}
	return nil
}
