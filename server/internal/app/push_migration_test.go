package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/neighbor-app/server/internal/db"
)

// setup has already created an isolated test database. Remove only 0014's
// additions so db.Migrate exercises the embedded upgrade against legacy rows.
func restoreLegacyPushSchema(t *testing.T, a *App) {
	t.Helper()
	if _, err := a.db.Exec(`
		DROP TRIGGER push_outbox_devices ON push_outbox;
		DROP FUNCTION snapshot_push_devices();
		DROP TABLE push_deliveries;
		DELETE FROM schema_migrations WHERE version = '0014_push_delivery';`); err != nil {
		t.Fatal(err)
	}
}

func insertMigrationPush(t *testing.T, a *App, userID int64, at time.Time, body string) int64 {
	t.Helper()
	var id int64
	if err := a.db.QueryRow(`INSERT INTO push_outbox (user_id, kind, title, body, data, created_at)
		VALUES ($1, 'chat', 'Private chat', $2, '{"type":"chat"}'::jsonb, $3) RETURNING id`,
		userID, body, at).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPushMigrationBackfillsOnlyEligibleLegacyPairs(t *testing.T) {
	setup(t)
	a := testApp
	restoreLegacyPushSchema(t, a)
	var now time.Time
	if err := a.db.QueryRow(`SELECT now()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	var users [2]int64
	for i := range users {
		if err := a.db.QueryRow(`INSERT INTO users (public_id, phone) VALUES ($1, $2) RETURNING id`,
			newPublicID('u'), fmt.Sprintf("+91987651300%d", i)).Scan(&users[i]); err != nil {
			t.Fatal(err)
		}
	}
	for _, session := range []struct {
		hash    string
		user    int64
		expires time.Time
		revoked any
	}{
		{"migration-live", users[0], now.Add(time.Hour), nil},
		{"migration-expired", users[0], now.Add(-time.Minute), nil},
		{"migration-revoked", users[0], now.Add(time.Hour), now.Add(-time.Minute)},
		{"migration-other", users[1], now.Add(time.Hour), nil},
	} {
		if _, err := a.db.Exec(`INSERT INTO sessions (token_hash, user_id, created_at, expires_at, revoked_at)
			VALUES ($1, $2, $3, $4, $5)`, session.hash, session.user, now.Add(-time.Hour), session.expires, session.revoked); err != nil {
			t.Fatal(err)
		}
	}
	eventAt := now.Add(-10 * time.Minute)
	for _, device := range []struct {
		token   string
		user    int64
		session string
		seen    time.Time
	}{
		{"eligible-before", users[0], "migration-live", now.Add(-20 * time.Minute)},
		{"eligible-at-event", users[0], "migration-live", eventAt},
		{"expired-session", users[0], "migration-expired", now.Add(-20 * time.Minute)},
		{"revoked-session", users[0], "migration-revoked", now.Add(-20 * time.Minute)},
		{"newer-registration", users[0], "migration-live", now.Add(-5 * time.Minute)},
		{"missing-session", users[0], "migration-missing", now.Add(-20 * time.Minute)},
		{"mismatched-session-owner", users[0], "migration-other", now.Add(-20 * time.Minute)},
		{"other-account", users[1], "migration-other", now.Add(-20 * time.Minute)},
	} {
		if _, err := a.db.Exec(`INSERT INTO push_devices (user_id, session_hash, kind, token, created_at, seen_at)
			VALUES ($1, $2, 'fcm', $3, $4, $4)`, device.user, device.session, device.token, device.seen); err != nil {
			t.Fatal(err)
		}
	}
	recent := insertMigrationPush(t, a, users[0], eventAt, "Recent private alert")
	insertMigrationPush(t, a, users[0], now.Add(-2*time.Hour), "Expired private alert")
	other := insertMigrationPush(t, a, users[1], eventAt, "Other account's alert")
	if err := db.Migrate(context.Background(), a.db); err != nil {
		t.Fatal(err)
	}
	// A subsequent application startup must not duplicate the converted work.
	if err := db.Migrate(context.Background(), a.db); err != nil {
		t.Fatal(err)
	}
	type pair struct {
		outbox int64
		token  string
	}
	want := map[pair]string{
		{recent, "eligible-before"}:   "migration-live",
		{recent, "eligible-at-event"}: "migration-live",
		{other, "other-account"}:      "migration-other",
	}
	rows, err := a.db.Query(`SELECT q.outbox_id, d.token, q.session_hash, q.attempts, q.lease_until IS NULL
		FROM push_deliveries q JOIN push_devices d ON d.id = q.device_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var p pair
		var session string
		var attempts int
		var unleased bool
		if err := rows.Scan(&p.outbox, &p.token, &session, &attempts, &unleased); err != nil {
			t.Fatal(err)
		}
		if expected, ok := want[p]; !ok || session != expected || attempts != 0 || !unleased {
			t.Fatalf("unexpected backfill: pair=%+v session=%q attempts=%d unleased=%v", p, session, attempts, unleased)
		}
		delete(want, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(want) != 0 {
		t.Fatalf("eligible legacy deliveries missing: %v", want)
	}
}

func TestPushMigrationDoesNotTransferPrivateAlertsToLaterLogin(t *testing.T) {
	for _, sameAccount := range []bool{true, false} {
		name := "different-account"
		if sameAccount {
			name = "same-account-new-session"
		}
		t.Run(name, func(t *testing.T) {
			_, client := setup(t)
			a := testApp
			fcm := newFakeFCM(t)
			a.cfg.FCM = testServiceAccount(t, fcm.srv.URL+"/token")
			a.cfg.FCMAPI = fcm.srv.URL
			original := client("original")
			original.login("+919876513101", 12.91, 77.64, "Original")
			restoreLegacyPushSchema(t, a)
			const token = "migration-shared-0123456789abcdefghij"
			original.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": token})
			var originalDevice, originalUser int64
			var originalSession string
			var eventAt time.Time
			if err := a.db.QueryRow(`SELECT id, user_id, session_hash, now() FROM push_devices WHERE token = $1`, token).
				Scan(&originalDevice, &originalUser, &originalSession, &eventAt); err != nil {
				t.Fatal(err)
			}
			oldEvent := insertMigrationPush(t, a, originalUser, eventAt, "Old private alert")
			if err := db.Migrate(context.Background(), a.db); err != nil {
				t.Fatal(err)
			}
			var snapshot string
			if err := a.db.QueryRow(`SELECT session_hash FROM push_deliveries WHERE outbox_id = $1 AND device_id = $2`,
				oldEvent, originalDevice).Scan(&snapshot); err != nil || snapshot != originalSession {
				t.Fatalf("legacy session snapshot: got %q, want %q, error %v", snapshot, originalSession, err)
			}
			phone := "+919876513102"
			if sameAccount {
				phone = "+919876513101"
			}
			replacement := client("replacement")
			replacementPublicID := replacement.login(phone, 12.91, 77.64, "Replacement")
			replacement.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": token})
			var currentDevice, currentUser int64
			var currentSession string
			if err := a.db.QueryRow(`SELECT id, user_id, session_hash FROM push_devices WHERE token = $1`, token).
				Scan(&currentDevice, &currentUser, &currentSession); err != nil {
				t.Fatal(err)
			}
			if currentDevice != originalDevice || currentSession == originalSession || (currentUser == originalUser) != sameAccount {
				t.Fatalf("fixture did not reassign the existing device to the expected new login")
			}
			if n := a.sendPushes(context.Background()); n != 0 {
				t.Fatalf("later login inherited %d legacy private alerts", n)
			}
			if messages := fcm.take(); len(messages) != 0 {
				t.Fatalf("old private alert reached the provider: %v", messages)
			}
			// The reassigned token remains usable for this login's new notifications.
			insertMigrationPush(t, a, currentUser, time.Now(), "Current private alert")
			if n := a.sendPushes(context.Background()); n != 1 {
				t.Fatalf("new login's alert: sent %d, want 1", n)
			}
			messages := fcm.take()
			if len(messages) != 1 || messages[0]["token"] != token {
				t.Fatalf("new login's push: %v", messages)
			}
			if messages[0]["notification"].(map[string]any)["body"] != "Current private alert" ||
				messages[0]["data"].(map[string]any)["recipient"] != replacementPublicID {
				t.Fatalf("new login's push content: %v", messages[0])
			}
		})
	}
}

func TestPushLegacyAndroidDeleteOnlyNamedToken(t *testing.T) {
	_, client := setup(t)
	a := testApp
	fcm := newFakeFCM(t)
	a.cfg.FCM = testServiceAccount(t, fcm.srv.URL+"/token")
	a.cfg.FCMAPI = fcm.srv.URL
	c := client("legacy-android")
	c.login("+919876513201", 12.91, 77.64, "Legacy")
	const first = "legacy-first-0123456789abcdefghij"
	const second = "legacy-second-0123456789abcdefghij"
	// Older Android clients omit replace and remove a specific token on opt-out.
	c.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": first})
	c.must("PUT", "/v1/push/device", map[string]string{"kind": "fcm", "token": second})
	var count int
	if err := a.db.QueryRow(`SELECT count(*) FROM push_devices WHERE token IN ($1, $2)`, first, second).Scan(&count); err != nil || count != 2 {
		t.Fatalf("legacy registration replaced another token: count=%d error=%v", count, err)
	}
	var userID int64
	if err := a.db.QueryRow(`SELECT user_id FROM push_devices WHERE token = $1`, second).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	insertMigrationPush(t, a, userID, time.Now(), "Pending private alert")
	c.must("DELETE", "/v1/push/device", map[string]string{"token": first})
	var remaining string
	if err := a.db.QueryRow(`SELECT count(*), COALESCE(min(token), '') FROM push_devices`).Scan(&count, &remaining); err != nil || count != 1 || remaining != second {
		t.Fatalf("token-specific deletion removed the other registration: count=%d token=%q error=%v", count, remaining, err)
	}
	if n := a.sendPushes(context.Background()); n != 1 {
		t.Fatalf("remaining device's pending alert: sent %d, want 1", n)
	}
	if messages := fcm.take(); len(messages) != 1 || messages[0]["token"] != second {
		t.Fatalf("legacy token-specific unsubscribe delivery: %v", messages)
	}
}
