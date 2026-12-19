package main

import "testing"

func TestCheckTarget(t *testing.T) {
	for _, tc := range []struct {
		url         string
		allowRemote bool
		ok          bool
	}{
		{"postgres://postgres:test@127.0.0.1:15432/neighbor_test?sslmode=disable", false, true},
		{"postgres://postgres:test@localhost/neighbor_test", false, true},
		{"postgres://postgres:test@[::1]:5432/neighbor_test", false, true},
		{"", false, false},
		{"not a url", false, false},
		{"postgres://u:p@ep-cool-name.ap-southeast-1.aws.neon.tech/neondb?sslmode=require", false, false},
		{"postgres://u:p@db.internal:5432/app", false, false},
		{"postgres://u:p@localhost.evil.example/app", false, false},
		{"postgres://u:p@nd-testdb:5432/neighbor_test", false, false},
		{"postgres://u:p@nd-testdb:5432/neighbor_test", true, true},
		{"", true, false},
	} {
		if err := checkTarget(tc.url, tc.allowRemote); (err == nil) != tc.ok {
			t.Errorf("checkTarget(%q, %v) = %v, want ok=%v", tc.url, tc.allowRemote, err, tc.ok)
		}
	}
}
