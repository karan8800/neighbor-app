package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// supportDesk signs in an owner, a support agent and a finance staff member (all PIN-unlocked).
func supportDesk(t *testing.T, client func(string) *tc) (owner, agent, finance *tc, agentID string) {
	t.Helper()
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	t.Cleanup(func() { testApp.cfg.OwnerPhones = nil })
	owner, agent, finance = client("owner"), client("agent"), client("finance")
	owner.login("+919999900001", 12.91, 77.64, "Karan")
	agentID = agent.login("+919876557001", 12.91, 77.64, "Asha")
	financeID := finance.login("+919876557002", 12.91, 77.64, "Ravi")
	for id, scope := range map[string]string{agentID: "support", financeID: "finance"} {
		if _, err := testApp.db.Exec(`UPDATE users SET role='admin', admin_scope=$2 WHERE public_id=$1`, id, scope); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []*tc{owner, agent, finance} {
		c.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	}
	return
}

func ticketOf(out map[string]any) map[string]any { m, _ := out["ticket"].(map[string]any); return m }

func TestSupportChatTicketLifecycle(t *testing.T) {
	_, client := setup(t)
	owner, agent, finance, agentID := supportDesk(t, client)
	cust, other := client("cust"), client("other")
	custID := cust.login("+919876557010", 12.91, 77.64, "Neha")
	other.login("+919876557011", 12.91, 77.64, "Vikram")

	// before the first message there is no ticket
	if out := cust.must("GET", "/v1/support", nil); out["ticket"] != nil || len(out["messages"].([]any)) != 0 {
		t.Fatalf("empty support thread: %v", out)
	}
	if code, out := cust.do("POST", "/v1/support/call", nil); code != 409 || errCode(out) != "no_ticket" {
		t.Fatalf("call before any message: %d %v", code, out)
	}
	if code, _ := cust.do("POST", "/v1/support/messages", map[string]any{"body": "  "}); code != 400 {
		t.Fatalf("empty message: %d", code)
	}
	if code, _ := cust.do("POST", "/v1/support/messages", map[string]any{"body": "hi", "topic": "refund-now"}); code != 400 {
		t.Fatalf("unknown topic: %d", code)
	}
	// another customer's order can't be attached
	pid := other.must("POST", "/v1/posts", map[string]any{"kind": "food", "title": "Dal rice", "price": 150, "plates": 1, "until": "Tonight",
		"drop": map[string]any{"landmark": "Gate 2", "lat": 12.91, "lng": 77.64}})["id"].(string)
	if code, _ := cust.do("POST", "/v1/support/messages", map[string]any{"body": "about this", "post": pid}); code != 400 {
		t.Fatalf("someone else's order attached: %d", code)
	}

	out := cust.must("POST", "/v1/support/messages", map[string]any{"body": "My UPI payment failed but money was cut", "topic": "payment"})
	tk := ticketOf(out)
	ref := tk["id"].(string)
	if !strings.HasPrefix(ref, "T-") || tk["status"] != "open" || tk["topic"] != "payment" {
		t.Fatalf("new ticket: %v", tk)
	}
	// a second message continues the same ticket
	out = cust.must("POST", "/v1/support/messages", map[string]any{"body": "Ref 123456789012", "topic": "ride"})
	if ticketOf(out)["id"] != ref || ticketOf(out)["topic"] != "payment" || len(out["messages"].([]any)) != 2 {
		t.Fatalf("second message: %v", out)
	}

	// who can open the desk
	if code, _ := cust.do("GET", "/v1/crm/tickets", nil); code != 403 {
		t.Fatalf("customer opened the desk: %d", code)
	}
	if code, _ := finance.do("GET", "/v1/crm/tickets", nil); code != 403 {
		t.Fatalf("finance opened the desk: %d", code)
	}
	agent.must("POST", "/v1/admin/pin/lock", nil)
	if code, out := agent.do("GET", "/v1/crm/tickets", nil); code != 423 {
		t.Fatalf("locked desk: %d %v", code, out)
	}
	agent.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})

	queue := agent.must("GET", "/v1/crm/tickets", nil)
	items := queue["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != ref || queue["counts"].(map[string]any)["open"] != float64(1) {
		t.Fatalf("open queue: %v", queue)
	}
	if found := agent.must("GET", "/v1/crm/tickets?q=Neha", nil)["items"].([]any); len(found) != 1 {
		t.Fatalf("search by name: %v", found)
	}
	if found := agent.must("GET", "/v1/crm/tickets?view=all&q=+919876557010", nil)["items"].([]any); len(found) != 0 {
		t.Fatal("agents can search by phone number")
	}
	if code, _ := agent.do("GET", "/v1/crm/tickets?view=everything", nil); code != 400 {
		t.Fatalf("bad view: %d", code)
	}

	// the agent's view: masked phone, no number before a call request
	view := agent.must("GET", "/v1/crm/tickets/"+ref, nil)
	cv := view["customer"].(map[string]any)
	if cv["id"] != custID || cv["phone"] == "+919876557010" || strings.Contains(fmt.Sprint(view), "9876557010") {
		t.Fatalf("customer contact leaked: %v", cv)
	}
	if code, out := agent.do("POST", "/v1/crm/tickets/"+ref+"/phone", nil); code != 403 || errCode(out) != "call_not_requested" {
		t.Fatalf("phone without a call request: %d %v", code, out)
	}

	// internal note: staff only
	agent.must("POST", "/v1/crm/tickets/"+ref+"/messages", map[string]any{"body": "Checked Razorpay: no payment found", "internal": true})
	if strings.Contains(fmt.Sprint(cust.must("GET", "/v1/support", nil)), "Razorpay") {
		t.Fatal("internal note reached the customer")
	}
	// reply: waiting, assigned to the agent, customer sees the first name only
	view = agent.must("POST", "/v1/crm/tickets/"+ref+"/messages", map[string]any{"body": "We are checking it, please wait.", "internal": false})
	vt := view["ticket"].(map[string]any)
	if vt["status"] != "waiting" || vt["assignee"].(map[string]any)["id"] != agentID {
		t.Fatalf("after reply: %v", vt)
	}
	thread := cust.must("GET", "/v1/support", nil)
	msgs := thread["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	if len(msgs) != 3 || last["fromAgent"] != true || last["name"] != "Asha · NeighborDoor Care" || ticketOf(thread)["status"] != "waiting" {
		t.Fatalf("customer thread: %v", thread)
	}
	var pushed int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM support_messages WHERE internal`).Scan(&pushed); err != nil || pushed != 1 {
		t.Fatalf("internal notes stored: %d %v", pushed, err)
	}

	// customer writes back → open again; asks for a call → number visible, audited
	cust.must("POST", "/v1/support/messages", map[string]any{"body": "Still not refunded"})
	out = cust.must("POST", "/v1/support/call", nil)
	if ticketOf(out)["callRequested"] != true || ticketOf(out)["status"] != "open" {
		t.Fatalf("call request: %v", out)
	}
	cust.must("POST", "/v1/support/call", nil) // idempotent
	if calls := agent.must("GET", "/v1/crm/tickets?view=calls", nil)["items"].([]any); len(calls) != 1 {
		t.Fatalf("calls queue: %v", calls)
	}
	if phone := agent.must("POST", "/v1/crm/tickets/"+ref+"/phone", nil)["phone"]; phone != "+919876557010" {
		t.Fatalf("phone for the call: %v", phone)
	}
	agent.must("POST", "/v1/crm/tickets/"+ref, map[string]any{"action": "call_done"})
	if code, _ := agent.do("POST", "/v1/crm/tickets/"+ref+"/phone", nil); code != 403 {
		t.Fatalf("phone after the call: %d", code)
	}
	if code, out := agent.do("POST", "/v1/crm/tickets/"+ref, map[string]any{"action": "call_done"}); code != 409 || errCode(out) != "no_call" {
		t.Fatalf("second call_done: %d %v", code, out)
	}

	// assigning only to staff with the desk permission
	if code, _ := agent.do("POST", "/v1/crm/tickets/"+ref, map[string]any{"action": "assign", "to": custID}); code != 400 {
		t.Fatalf("assigned to a customer: %d", code)
	}
	if code, _ := agent.do("POST", "/v1/crm/tickets/"+ref, map[string]any{"action": "delete"}); code != 400 {
		t.Fatalf("unknown action: %d", code)
	}

	// resolve: customer can't be replied to until reopened; writing again within a week reopens it
	agent.must("POST", "/v1/crm/tickets/"+ref, map[string]any{"action": "resolve"})
	if code, out := agent.do("POST", "/v1/crm/tickets/"+ref+"/messages", map[string]any{"body": "hello"}); code != 409 || errCode(out) != "resolved" {
		t.Fatalf("reply to resolved: %d %v", code, out)
	}
	out = cust.must("POST", "/v1/support/messages", map[string]any{"body": "It happened again"})
	if ticketOf(out)["id"] != ref || ticketOf(out)["status"] != "open" {
		t.Fatalf("reopen by customer: %v", out)
	}

	// an old resolved ticket starts a new one
	owner.must("POST", "/v1/crm/tickets/"+ref, map[string]any{"action": "resolve"})
	if _, err := testApp.db.Exec(`UPDATE support_tickets SET resolved_at = now() - interval '8 days' WHERE number = $1`, strings.TrimPrefix(ref, "T-")); err != nil {
		t.Fatal(err)
	}
	out = cust.must("POST", "/v1/support/messages", map[string]any{"body": "New problem with my account", "topic": "account"})
	ref2 := ticketOf(out)["id"].(string)
	if ref2 == ref || len(out["messages"].([]any)) != 1 {
		t.Fatalf("new ticket after a week: %v", out)
	}
	if code, out := owner.do("POST", "/v1/crm/tickets/"+ref, map[string]any{"action": "reopen"}); code != 409 || errCode(out) != "other_open" {
		t.Fatalf("reopen with another active ticket: %d %v", code, out)
	}
	view = owner.must("GET", "/v1/crm/tickets/"+ref2, nil)
	if len(view["otherTickets"].([]any)) != 1 {
		t.Fatalf("other tickets: %v", view["otherTickets"])
	}

	// history and audit
	var events, audits int
	testApp.db.QueryRow(`SELECT count(*) FROM support_ticket_events e JOIN support_tickets t ON t.id=e.ticket_id WHERE t.number=$1`, strings.TrimPrefix(ref, "T-")).Scan(&events)
	if events < 6 {
		t.Fatalf("ticket history rows: %d", events)
	}
	testApp.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action LIKE 'crm.%' AND target=$1`, ref).Scan(&audits)
	if audits < 5 {
		t.Fatalf("audit rows: %d", audits)
	}
	var leaked int
	testApp.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action LIKE 'crm.%' AND (detail::text LIKE '%Razorpay%' OR detail::text LIKE '%9876557010%')`).Scan(&leaked)
	if leaked != 0 {
		t.Fatal("audit copied message text or the phone number")
	}
	if _, err := testApp.db.Exec(`UPDATE support_messages SET body='x'`); err == nil {
		t.Fatal("support messages must be append-only")
	}
	if _, err := testApp.db.Exec(`DELETE FROM support_ticket_events`); err == nil {
		t.Fatal("ticket history must be append-only")
	}
}

// Only the customer's latest ticket can be reopened: the customer's Help screen always works on the latest one,
// so reopening an older ticket would hide the agent's replies and make every new message hit the
// one-active-ticket index (a 500). Rows already left in that state must keep working too.
func TestSupportReopenOnlyTheLatestTicket(t *testing.T) {
	_, client := setup(t)
	owner, _, _, _ := supportDesk(t, client)
	cust := client("cust")
	cust.login("+919876557020", 12.91, 77.64, "Neha")
	num := func(ref string) string { return strings.TrimPrefix(ref, "T-") }

	ref1 := ticketOf(cust.must("POST", "/v1/support/messages", map[string]any{"body": "Old problem", "topic": "account"}))["id"].(string)
	owner.must("POST", "/v1/crm/tickets/"+ref1, map[string]any{"action": "resolve"})
	if _, err := testApp.db.Exec(`UPDATE support_tickets SET resolved_at = now() - interval '8 days' WHERE number = $1`, num(ref1)); err != nil {
		t.Fatal(err)
	}
	ref2 := ticketOf(cust.must("POST", "/v1/support/messages", map[string]any{"body": "New problem", "topic": "account"}))["id"].(string)
	if ref2 == ref1 {
		t.Fatal("expected a second ticket")
	}
	owner.must("POST", "/v1/crm/tickets/"+ref2, map[string]any{"action": "resolve"})

	if code, out := owner.do("POST", "/v1/crm/tickets/"+ref1, map[string]any{"action": "reopen"}); code != 409 || errCode(out) != "newer_ticket" {
		t.Fatalf("reopen an older ticket: %d %v", code, out)
	}
	owner.must("POST", "/v1/crm/tickets/"+ref2, map[string]any{"action": "reopen"})
	owner.must("POST", "/v1/crm/tickets/"+ref2, map[string]any{"action": "resolve"})

	// A row already reopened by the old code (older ticket open, newer one resolved): the customer sees the
	// open ticket and can keep writing to it.
	if _, err := testApp.db.Exec(`UPDATE support_tickets SET status='open', resolved_at=NULL WHERE number = $1`, num(ref1)); err != nil {
		t.Fatal(err)
	}
	if got := ticketOf(cust.must("GET", "/v1/support", nil))["id"]; got != ref1 {
		t.Fatalf("customer sees %v, want the open ticket %s", got, ref1)
	}
	out := cust.must("POST", "/v1/support/messages", map[string]any{"body": "Still there?"})
	if got := ticketOf(out)["id"]; got != ref1 {
		t.Fatalf("message went to %v, want the open ticket %s", got, ref1)
	}
	var open int
	testApp.db.QueryRow(`SELECT count(*) FROM support_tickets t JOIN users u ON u.id=t.user_id WHERE u.phone='+919876557020' AND t.status IN ('open','waiting')`).Scan(&open)
	if open != 1 {
		t.Fatalf("active tickets: %d", open)
	}
}

func TestSupportTicketCustomerTimeline(t *testing.T) {
	_, client := setup(t)
	_, agent, _, _ := supportDesk(t, client)
	seller, buyer := client("seller"), client("buyer")
	seller.login("+919876557020", 12.91, 77.64, "Meera")
	buyer.login("+919876557021", 12.91, 77.64, "Kabir")
	pid := seller.must("POST", "/v1/posts", map[string]any{"kind": "sell", "title": "Study table", "details": "Good wood", "price": 1200,
		"cat": "furniture", "cond": "Good", "age": "1-2 years", "photos": []string{seller.uploadPNG()}})["id"].(string)

	// the seller attaches their own listing to the ticket
	ref := ticketOf(seller.must("POST", "/v1/support/messages", map[string]any{"body": "Buyer did not pay", "topic": "order", "post": pid}))["id"].(string)
	view := agent.must("GET", "/v1/crm/tickets/"+ref, nil)
	if view["ticket"].(map[string]any)["post"] != pid {
		t.Fatalf("attached order: %v", view["ticket"])
	}
	orders := view["orders"].([]any)
	if len(orders) != 1 || orders[0].(map[string]any)["title"] != "Study table" || orders[0].(map[string]any)["role"] != "owner" {
		t.Fatalf("customer orders: %v", orders)
	}
	if _, ok := view["money"].([]any); !ok {
		t.Fatalf("money history missing: %v", view)
	}
}

func TestSupportParallelFirstMessagesMakeOneTicket(t *testing.T) {
	_, client := setup(t)
	cust := client("cust")
	cust.login("+919876557030", 12.91, 77.64, "Neha")
	var wg sync.WaitGroup
	codes := make([]int, 4)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i], _ = cust.do("POST", "/v1/support/messages", map[string]any{"body": fmt.Sprintf("hello %d", i)})
		}(i)
	}
	wg.Wait()
	var tickets, msgs int
	testApp.db.QueryRow(`SELECT count(*) FROM support_tickets`).Scan(&tickets)
	testApp.db.QueryRow(`SELECT count(*) FROM support_messages`).Scan(&msgs)
	if tickets != 1 {
		t.Fatalf("parallel first messages made %d tickets (codes %v)", tickets, codes)
	}
	for i, c := range codes {
		if c != 200 && c != 429 {
			t.Fatalf("message %d: %d", i, c)
		}
	}
	if msgs < 1 {
		t.Fatal("no message stored")
	}
}

func TestSupportCallNeedsVerifiedPhone(t *testing.T) {
	_, client := setup(t)
	cust := client("cust")
	id := cust.login("+919876557040", 12.91, 77.64, "Neha")
	cust.must("POST", "/v1/support/messages", map[string]any{"body": "Please call me"})
	if _, err := testApp.db.Exec(`UPDATE users SET phone=NULL, email='neha@example.test', google_sub='g-neha-test' WHERE public_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if code, out := cust.do("POST", "/v1/support/call", nil); code != 409 || errCode(out) != "no_phone" {
		t.Fatalf("call without a phone: %d %v", code, out)
	}
}

func TestCrmPageIsServed(t *testing.T) {
	srv, _ := setup(t)
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "crm.html")) // the real desk page
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(testApp.cfg.WebDir, "crm.html"), page, 0o644); err != nil {
		t.Fatal(err)
	}
	code, body, h := getPage(t, srv.URL, "/crm")
	if code != 200 || !strings.Contains(body, "Care desk") || !strings.Contains(body, "noindex") || h.Get("Cache-Control") != "no-cache" {
		t.Fatalf("/crm page: %d %v", code, h)
	}
}

// The food desk page is served at /ops with its own stricter policy: it may load nothing from outside and talk only to this server.
func TestOpsPageIsServed(t *testing.T) {
	srv, _ := setup(t)
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "ops.html")) // the real desk page
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(testApp.cfg.WebDir, "ops.html"), page, 0o644); err != nil {
		t.Fatal(err)
	}
	code, body, h := getPage(t, srv.URL, "/ops")
	if code != 200 || !strings.Contains(body, "Food desk") || !strings.Contains(body, "noindex") || h.Get("Cache-Control") != "no-cache" {
		t.Fatalf("/ops page: %d %v", code, h)
	}
	csp := h.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "connect-src 'self'", "img-src 'self' blob:", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("/ops policy misses %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "http") {
		t.Fatalf("/ops policy allows an outside domain: %s", csp)
	}
	if _, _, other := getPage(t, srv.URL, "/crm"); strings.Contains(other.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatal("the stricter policy must apply to /ops only")
	}
}
