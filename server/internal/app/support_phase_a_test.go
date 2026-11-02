package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/lib/pq"
)

func TestSupportPriorityAndEscalation(t *testing.T) {
	_, client := setup(t)
	owner, agent, _, _ := supportDesk(t, client)
	a, b := client("a"), client("b")
	a.login("+919876558001", 12.91, 77.64, "Neha")
	b.login("+919876558002", 12.91, 77.64, "Vikram")

	normal := ticketOf(a.must("POST", "/v1/support/messages", map[string]any{"body": "How do app fees work?", "topic": "payment"}))["id"].(string)
	safety := ticketOf(b.must("POST", "/v1/support/messages", map[string]any{"body": "The rider was rude and unsafe", "topic": "safety"}))["id"].(string)

	// safety starts urgent and comes first
	queue := agent.must("GET", "/v1/crm/tickets", nil)["items"].([]any)
	if len(queue) != 2 || queue[0].(map[string]any)["id"] != safety || queue[0].(map[string]any)["priority"] != "urgent" {
		t.Fatalf("urgent first: %v", queue)
	}
	if code, _ := agent.do("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "set_priority", "priority": "asap"}); code != 400 {
		t.Fatalf("bad priority: %d", code)
	}

	// escalate needs a reason; the reason is a staff-only note
	if code, _ := agent.do("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "escalate"}); code != 400 {
		t.Fatalf("escalate without a reason: %d", code)
	}
	view := agent.must("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "escalate", "reason": "Customer asks for a fee waiver"})
	tk := view["ticket"].(map[string]any)
	if tk["escalated"] != true || tk["priority"] != "high" || tk["escalatedBy"] != "Asha" {
		t.Fatalf("escalated ticket: %v", tk)
	}
	if strings.Contains(fmt.Sprint(a.must("GET", "/v1/support", nil)), "fee waiver") {
		t.Fatal("the escalation reason reached the customer")
	}
	if code, out := agent.do("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "escalate", "reason": "again please"}); code != 409 || errCode(out) != "escalated" {
		t.Fatalf("double escalation: %d %v", code, out)
	}

	// escalated tickets lead every queue, and have their own tab
	list := agent.must("GET", "/v1/crm/tickets", nil)
	if first := list["items"].([]any)[0].(map[string]any); first["id"] != normal || list["counts"].(map[string]any)["escalated"] != float64(1) {
		t.Fatalf("escalated first: %v", list)
	}
	if esc := agent.must("GET", "/v1/crm/tickets?view=escalated", nil)["items"].([]any); len(esc) != 1 {
		t.Fatalf("escalated view: %v", esc)
	}

	// only a senior clears or closes an escalation
	if code, out := agent.do("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "resolve"}); code != 403 || errCode(out) != "senior_only" {
		t.Fatalf("support resolved an escalated ticket: %d %v", code, out)
	}
	if code, out := agent.do("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "de_escalate"}); code != 403 || errCode(out) != "senior_only" {
		t.Fatalf("support cleared an escalation: %d %v", code, out)
	}
	if me := agent.must("GET", "/v1/crm/me", nil); strings.Contains(fmt.Sprint(me["permissions"]), "support_senior") {
		t.Fatal("support agents are not seniors")
	}
	owner.must("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "de_escalate"})
	if code, _ := owner.do("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "de_escalate"}); code != 409 {
		t.Fatalf("clearing twice: %d", code)
	}
	agent.must("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "set_priority", "priority": "normal"})
	agent.must("POST", "/v1/crm/tickets/"+normal, map[string]any{"action": "resolve"})

	// history keeps every priority and escalation change
	events := owner.must("GET", "/v1/crm/tickets/"+normal, nil)["events"].([]any)
	var esc, deEsc, prio int
	for _, e := range events {
		m := e.(map[string]any)
		switch {
		case m["escalated"] == true:
			esc++
		case m["escalated"] == false:
			deEsc++
		}
		if m["priority"] == "normal" && m["from"] != "" {
			prio++
		}
	}
	if esc != 1 || deEsc != 1 || prio != 1 {
		t.Fatalf("ticket history: %v", events)
	}
}

func TestSupportTicketViewsAreAuditedWithIP(t *testing.T) {
	_, client := setup(t)
	owner, agent, _, _ := supportDesk(t, client)
	cust := client("cust")
	cust.login("+919876558010", 12.91, 77.64, "Neha")
	ref := ticketOf(cust.must("POST", "/v1/support/messages", map[string]any{"body": "Help please"}))["id"].(string)

	agent.must("GET", "/v1/crm/tickets/"+ref, nil)
	agent.must("GET", "/v1/crm/tickets/"+ref, nil) // the desk refreshing: not a second record
	var views int
	var ip string
	if err := testApp.db.QueryRow(`SELECT count(*), max(ip) FROM audit_log WHERE action='crm.ticket.view' AND target=$1`, ref).Scan(&views, &ip); err != nil {
		t.Fatal(err)
	}
	if views != 1 || ip == "" {
		t.Fatalf("ticket views audited %d times, ip %q", views, ip)
	}
	agent.must("POST", "/v1/crm/tickets/"+ref, map[string]any{"action": "assign_me"})

	// the owner sees care desk actions in Activity, with the IP
	audit := owner.must("GET", "/v1/admin/audit?q=crm.", nil)
	items := audit["items"].([]any)
	if len(items) < 2 {
		t.Fatalf("care desk activity missing: %v", audit)
	}
	for _, it := range items {
		if it.(map[string]any)["ip"] == "" {
			t.Fatalf("audit row without ip: %v", it)
		}
	}
}

func TestSupportStaffGetLiveUpdates(t *testing.T) {
	_, client := setup(t)
	_, _, _, _ = supportDesk(t, client)
	ids := testApp.supportStaff(context.Background())
	var names []string
	rows, err := testApp.db.Query(`SELECT name FROM users WHERE id = ANY($1) ORDER BY name`, pq.Array(ids))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		rows.Scan(&n)
		names = append(names, n)
	}
	if strings.Join(names, ",") != "Asha,Karan" { // the agent and the owner; never finance or customers
		t.Fatalf("desk staff: %v", names)
	}
}
