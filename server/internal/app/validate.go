package app

import (
	"crypto/rand"
	"encoding/base32"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	RadiusMeters   = 3000
	MaxOpenPerKind = 5
	PostGap        = 8 * time.Second
	MsgMaxLen      = 500
)

var (
	kinds      = map[string]time.Duration{"bike": requestWindow, "food": requestWindow, "rent": requestWindow, "sell": 30 * 24 * time.Hour, "dish": 4 * time.Hour}
	whenOpts   = set("Now", "In 15 min", "In 30 min", "In 1 hour")
	untilOpts  = set("Within 1 hour", "Within 2 hours", "Tonight", "Tomorrow morning")
	durOpts    = set("1 hour", "3 hours", "Half a day", "1 day", "2 days")
	condOpts   = set("Like new", "Good", "Fair")
	stageOrder = []string{"accepted", "shopping", "cooking", "packing", "ready", "onway", "delivered"}
	etaOpts    = map[int]bool{20: true, 30: true, 45: true, 60: true, 90: true, 120: true, 180: true}
	phoneRe    = regexp.MustCompile(`^\+91[6-9]\d{9}$`)
	upiRe      = regexp.MustCompile(`^[A-Za-z0-9._-]{2,256}@[A-Za-z][A-Za-z0-9]{1,63}$`)
	refRe      = regexp.MustCompile(`^[A-Za-z0-9]{0,30}$`)
	publicIDRe = regexp.MustCompile(`^[a-z]_[a-z2-7]{10,32}$`)
	uploadIDRe = regexp.MustCompile(`^[a-z2-7]{32}$`)
)

func set(v ...string) map[string]bool {
	m := map[string]bool{}
	for _, s := range v {
		m[s] = true
	}
	return m
}

func stageIndex(s string) int {
	for i, x := range stageOrder {
		if x == s {
			return i
		}
	}
	return -1
}

// clean trims, removes control characters and caps the length (in runes).
func clean(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

// normPhone accepts 10-digit Indian numbers with or without +91/0 and returns E.164.
func normPhone(p string) (string, bool) {
	d := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, p)
	switch {
	case len(d) == 10:
		d = "91" + d
	case len(d) == 11 && d[0] == '0':
		d = "91" + d[1:]
	}
	e := "+" + d
	return e, phoneRe.MatchString(e)
}

func okLatLng(lat, lng float64) bool {
	return !math.IsNaN(lat) && !math.IsNaN(lng) && lat >= -90 && lat <= 90 && lng >= -180 && lng <= 180 && !(lat == 0 && lng == 0)
}

func haversineKm(lat1, lng1, lat2, lng2 float64) float64 {
	const r = 6371.0
	t := math.Pi / 180
	dLat, dLng := (lat2-lat1)*t, (lng2-lng1)*t
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*t)*math.Cos(lat2*t)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(a)))
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func randToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return strings.ToLower(b32.EncodeToString(b))
}

// newPublicID makes ids like u_xxxxxxxxxxxxxxxx (users) or p_... (posts).
func newPublicID(prefix byte) string { return string(prefix) + "_" + randToken(10) }

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
