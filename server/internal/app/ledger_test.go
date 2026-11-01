package app

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/neighbor-app/server/internal/db"
)

type dealEvent struct {
	From, To, Source string
	Helper, Actor    sql.NullInt64
	Price            int
}

func dealEvents(t *testing.T, pid string) []dealEvent {
	t.Helper()
	rows, err := testApp.db.Query(`SELECT COALESCE(from_status, ''), to_status, helper_id, price, actor_id, source
		FROM deal_events WHERE post_public_id = $1 ORDER BY id`, pid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []dealEvent
	for rows.Next() {
		var e dealEvent
		if err := rows.Scan(&e.From, &e.To, &e.Helper, &e.Price, &e.Actor, &e.Source); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

type ledgerRow struct {
	Entry, State, Method, Source string
	Amount, Fee                  int
	Balance, Actor               sql.NullInt64
}

func ledger(t *testing.T, where string, arg any) []ledgerRow {
	t.Helper()
	rows, err := testApp.db.Query(`SELECT entry, COALESCE(state, ''), COALESCE(method, ''), source, amount, fee, balance, actor_id
		FROM payment_ledger WHERE `+where+` ORDER BY id`, arg)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []ledgerRow
	for rows.Next() {
		var l ledgerRow
		if err := rows.Scan(&l.Entry, &l.State, &l.Method, &l.Source, &l.Amount, &l.Fee, &l.Balance, &l.Actor); err != nil {
			t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

func userID(t *testing.T, publicID string) int64 {
	t.Helper()
	var id int64
	if err := testApp.db.QueryRow(`SELECT id FROM users WHERE public_id = $1`, publicID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestDealEventsAndPaymentLedger(t *testing.T) {
	_, client := setup(t)
	owner, helper, admin := client("owner"), client("helper"), client("admin")
	ownerPub := owner.login("+919876500701", 12.9121, 77.6446, "Neha")
	helperPub := helper.login("+919876500702", 12.9150, 77.6400, "Ravi")
	admin.login("+919999900001", 12.92, 77.64, "Boss")
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	admin.must("PUT", "/v1/admin/config", map[string]any{"reason": "Test commission setup", "adminName": "Karan", "notice": "", "fee": 10, "adminUpi": "karan@okaxis"})
	ownerID, helperID := userID(t, ownerPub), userID(t, helperPub)

	// request → choose: one event each, tagged with who did it
	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "details": "", "price": 60, "dur": "1 day"})["id"].(string)
	helper.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 60})
	owner.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": helperPub})
	ev := dealEvents(t, pid)
	if len(ev) != 2 || ev[0].From != "" || ev[0].To != "open" || ev[0].Actor.Int64 != ownerID ||
		ev[1].From != "open" || ev[1].To != "accepted" || ev[1].Helper.Int64 != helperID || ev[1].Price != 60 || ev[1].Actor.Int64 != ownerID {
		t.Fatalf("events after choose: %+v", ev)
	}

	// the owner says they paid, the helper says it never arrived, the owner reopens:
	// every step stays in the ledger even though the payments row itself is deleted
	owner.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payer", "method": "upi", "ref": "123456789012"})
	helper.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "notreceived"})
	owner.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "reopen"})
	var postID int64
	if err := testApp.db.QueryRow(`SELECT id FROM posts WHERE public_id = $1`, pid).Scan(&postID); err != nil {
		t.Fatal(err)
	}
	lg := ledger(t, "post_id = $1", postID)
	if len(lg) != 3 || lg[0].Entry != "payment" || lg[0].State != "paid" || lg[0].Amount != 60 || lg[0].Actor.Int64 != ownerID ||
		lg[1].Entry != "payment" || lg[1].State != "notreceived" || lg[1].Actor.Int64 != helperID ||
		lg[2].Entry != "payment_removed" || lg[2].Actor.Int64 != ownerID {
		t.Fatalf("ledger after reopen: %+v", lg)
	}
	if ev := dealEvents(t, pid); len(ev) != 3 || ev[2].From != "accepted" || ev[2].To != "open" || ev[2].Helper.Valid {
		t.Fatalf("reopen event: %+v", ev)
	}

	// choose again; the helper confirms the money, which completes the deal and sets the 10% fee
	owner.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": helperPub})
	helper.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "upi"})
	lg = ledger(t, "post_id = $1", postID)
	if last := lg[len(lg)-1]; last.Entry != "payment" || last.State != "confirmed" || last.Method != "upi" || last.Amount != 60 || last.Fee != 6 || last.Actor.Int64 != helperID {
		t.Fatalf("confirmed payment: %+v", lg)
	}
	if ev := dealEvents(t, pid); ev[len(ev)-1].From != "accepted" || ev[len(ev)-1].To != "done" || ev[len(ev)-1].Actor.Int64 != helperID {
		t.Fatalf("done event: %+v", ev)
	}

	// paying dues records the order's fee and the helper's running dues total
	helper.must("POST", "/v1/me/dues", map[string]any{"amount": 6})
	if lg := ledger(t, "post_id = $1", postID); lg[len(lg)-1].Entry != "fee_paid" || lg[len(lg)-1].Amount != 6 {
		t.Fatalf("fee paid entry: %+v", lg)
	}
	if d := ledger(t, "user_id = $1", helperID); len(d) != 1 || d[0].Entry != "dues_claimed" || d[0].Amount != 6 || d[0].Balance.Int64 != 6 || d[0].Actor.Int64 != helperID {
		t.Fatalf("dues entry: %+v", d)
	}
}

func TestDealEventsAndLedgerAreAppendOnly(t *testing.T) {
	_, client := setup(t)
	owner := client("owner")
	owner.login("+919876500711", 12.9121, 77.6446, "Neha")
	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Ladder", "details": "", "price": 50, "dur": "1 day"})["id"].(string)
	if _, err := testApp.db.Exec(`INSERT INTO payment_ledger (entry, user_id, amount, balance, source) VALUES ('dues_claimed', 1, 5, 5, 'test')`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE deal_events SET to_status = 'done'`,
		`DELETE FROM deal_events`,
		`TRUNCATE deal_events`,
		`UPDATE payment_ledger SET amount = 0`,
		`DELETE FROM payment_ledger`,
		`TRUNCATE payment_ledger`,
	} {
		if _, err := testApp.db.Exec(q); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Fatalf("%s: want append-only error, got %v", q, err)
		}
	}
	if ev := dealEvents(t, pid); len(ev) != 1 {
		t.Fatalf("history changed: %+v", ev)
	}
}

func TestLedgerMigrationOpensExistingDataAndSweepIsTagged(t *testing.T) {
	_, client := setup(t)
	owner, helper, admin := client("owner"), client("helper"), client("admin")
	owner.login("+919876500721", 12.9121, 77.6446, "Neha")
	helperPub := helper.login("+919876500722", 12.9150, 77.6400, "Ravi")
	admin.login("+919999900001", 12.92, 77.64, "Boss")
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	admin.must("PUT", "/v1/admin/config", map[string]any{"reason": "Test commission setup", "adminName": "Karan", "notice": "", "fee": 10, "adminUpi": "karan@okaxis"})
	helperID := userID(t, helperPub)

	// data that existed before migration 0017: a paid deal with its fee settled through dues
	pid := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "details": "", "price": 60, "dur": "1 day"})["id"].(string)
	helper.must("PUT", "/v1/posts/"+pid+"/offer", map[string]any{"price": 60})
	owner.must("POST", "/v1/posts/"+pid+"/actions", map[string]any{"action": "choose", "helper": helperPub})
	helper.must("POST", "/v1/posts/"+pid+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "upi"})
	helper.must("POST", "/v1/me/dues", map[string]any{"amount": 6})

	// roll 0017 back and apply it again, as production will on its first start
	if _, err := testApp.db.Exec(`
		DROP TRIGGER posts_deal_events ON posts; DROP TRIGGER payments_ledger ON payments; DROP TRIGGER users_dues_ledger ON users;
		DROP TABLE deal_events, payment_ledger;
		DELETE FROM schema_migrations WHERE version = '0017_deal_events_ledger'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(context.Background(), testApp.db); err != nil {
		t.Fatal(err)
	}
	if ev := dealEvents(t, pid); len(ev) != 1 || ev[0].To != "done" || ev[0].Helper.Int64 != helperID || ev[0].Source != "migration" {
		t.Fatalf("opening deal event: %+v", ev)
	}
	var postID int64
	if err := testApp.db.QueryRow(`SELECT id FROM posts WHERE public_id = $1`, pid).Scan(&postID); err != nil {
		t.Fatal(err)
	}
	if lg := ledger(t, "post_id = $1", postID); len(lg) != 2 || lg[0].Entry != "payment" || lg[0].State != "confirmed" || lg[0].Fee != 6 ||
		lg[1].Entry != "fee_paid" || lg[1].Amount != 6 || lg[0].Source != "migration" {
		t.Fatalf("opening payment rows: %+v", lg)
	}
	if d := ledger(t, "user_id = $1", helperID); len(d) != 1 || d[0].Entry != "dues_claimed" || d[0].Balance.Int64 != 6 {
		t.Fatalf("opening dues row: %+v", d)
	}

	// the sweeper closing an expired request is recorded as the system, with no person behind it
	old := helper.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Ladder", "details": "", "price": 50, "dur": "1 day"})["id"].(string)
	if _, err := testApp.db.Exec(`UPDATE posts SET expires_at = now() - interval '1 minute' WHERE public_id = $1`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := testApp.expireRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ev := dealEvents(t, old); len(ev) != 2 || ev[1].To != "closed" || ev[1].Source != "sweep" || ev[1].Actor.Valid {
		t.Fatalf("sweeper event: %+v", ev)
	}
}
