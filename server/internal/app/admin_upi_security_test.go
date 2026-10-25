package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAdminUPIResponseCapabilities(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	owner, staff := client("owner"), client("staff")
	buyer, payee, unrelated := client("buyer"), client("payee"), client("unrelated")
	owner.login("+919999900001", 12.91, 77.64, "Owner")
	staffID := staff.login("+919876558101", 12.91, 77.64, "Staff")
	buyerID := buyer.login("+919876558102", 12.91, 77.64, "Buyer")
	payeeID := payee.login("+919876558103", 12.91, 77.64, "Payee")
	unrelated.login("+919876558104", 12.91, 77.64, "Unrelated")
	rawUPIs := []string{"staff@okaxis", "buyer@okaxis", "payee@okaxis"}

	createDeal := func(payer *tc) string {
		t.Helper()
		id := payer.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Helmet", "price": 50, "dur": "3 hours"})["id"].(string)
		payee.must("PUT", "/v1/posts/"+id+"/offer", map[string]any{"price": 50})
		payer.must("POST", "/v1/posts/"+id+"/actions", map[string]any{"action": "choose", "helper": payeeID})
		return id
	}
	buyerOrder, staffOrder := createDeal(buyer), createDeal(staff)
	// A visible open listing ensures unrelated-feed checks are not empty results.
	publicOrder := payee.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Drill", "price": 40, "dur": "3 hours"})["id"].(string)
	endpoints := []struct {
		name, path, order, payerID, payerUPI string
	}{
		{"orders", "/v1/admin/posts", buyerOrder, buyerID, "buyer@okaxis"},
		{"unrelated_order", "/v1/admin/posts/" + buyerOrder, buyerOrder, buyerID, "buyer@okaxis"},
		{"own_order", "/v1/admin/posts/" + staffOrder, staffOrder, staffID, "staff@okaxis"},
		{"customer_history", "/v1/admin/users/" + buyerID, buyerOrder, buyerID, "buyer@okaxis"},
		{"own_history", "/v1/admin/users/" + staffID, staffOrder, staffID, "staff@okaxis"},
	}
	setScope := func(scope string) {
		t.Helper()
		if _, err := testApp.db.Exec(`UPDATE users SET role='admin',admin_scope=$2 WHERE public_id=$1`, staffID, scope); err != nil {
			t.Fatal(err)
		}
		staff.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	}
	assertNoUPI := func(t *testing.T, response map[string]any, forbidden ...string) {
		t.Helper()
		body, err := json.Marshal(response)
		if err != nil {
			t.Fatal(err)
		}
		// Scan the entire JSON response, not just the profile or people fields.
		for _, upi := range forbidden {
			if strings.Contains(string(body), upi) {
				t.Errorf("response exposes raw fixture UPI %q", upi)
			}
		}
	}
	assertPersonUPI := func(t *testing.T, response map[string]any, id, expected string) {
		t.Helper()
		people, ok := response["people"].(map[string]any)
		if !ok {
			t.Fatal("response is missing people")
		}
		person, ok := people[id].(map[string]any)
		if !ok {
			t.Fatalf("response is missing fixture person %s", id)
		}
		if person["upi"] != expected {
			t.Errorf("person %s UPI = %v, want %q", id, person["upi"], expected)
		}
	}
	assertOrder := func(t *testing.T, response map[string]any, id string) {
		t.Helper()
		if findPost(response, id) == nil {
			t.Fatalf("response is missing fixture order %s", id)
		}
	}

	for _, scope := range []string{"support", "operations"} {
		setScope(scope)
		for _, endpoint := range endpoints {
			t.Run(scope+"/"+endpoint.name, func(t *testing.T) {
				response := staff.must("GET", endpoint.path, nil)
				assertOrder(t, response, endpoint.order)
				assertNoUPI(t, response, rawUPIs...)
			})
		}
		t.Run(scope+"/ordinary_payer_feed", func(t *testing.T) {
			response := staff.must("GET", "/v1/feed", nil)
			assertOrder(t, response, staffOrder)
			assertPersonUPI(t, response, payeeID, "payee@okaxis")
			assertNoUPI(t, response, "buyer@okaxis")
		})
	}

	for _, endpoint := range endpoints {
		t.Run("owner/"+endpoint.name, func(t *testing.T) {
			response := owner.must("GET", endpoint.path, nil)
			assertOrder(t, response, endpoint.order)
			assertPersonUPI(t, response, endpoint.payerID, endpoint.payerUPI)
			assertPersonUPI(t, response, payeeID, "payee@okaxis")
			if profile, ok := response["profile"].(map[string]any); ok && profile["upi"] != endpoint.payerUPI {
				t.Errorf("owner profile UPI = %v, want %q", profile["upi"], endpoint.payerUPI)
			}
		})
	}
	t.Run("customer/ordinary_payer_feed", func(t *testing.T) {
		response := buyer.must("GET", "/v1/feed", nil)
		assertOrder(t, response, buyerOrder)
		assertPersonUPI(t, response, payeeID, "payee@okaxis")
		assertNoUPI(t, response, "staff@okaxis")
	})
	for _, viewer := range []*tc{unrelated, owner} {
		t.Run(viewer.name+"/unrelated_feed", func(t *testing.T) {
			response := viewer.must("GET", "/v1/feed", nil)
			assertOrder(t, response, publicOrder)
			assertPersonUPI(t, response, payeeID, "")
			assertNoUPI(t, response, rawUPIs...)
		})
	}

	t.Run("finance", func(t *testing.T) {
		setScope("finance")
		for _, endpoint := range endpoints {
			if code, response := staff.do("GET", endpoint.path, nil); code != 403 {
				t.Errorf("finance reached %s: %d %v", endpoint.path, code, response)
			}
		}
		// Confirm a real deal so the ledger contains a receiver with a payout UPI.
		payee.must("POST", "/v1/posts/"+buyerOrder+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "cash"})
		response := staff.must("GET", "/v1/admin/finance", nil)
		items := response["items"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["id"] != payeeID || items[0].(map[string]any)["upi"] != "payee@okaxis" {
			t.Fatalf("finance lost receiver payout UPI: %v", items)
		}
		var audits int
		if err := testApp.db.QueryRow(`SELECT count(*) FROM audit_log l JOIN users u ON u.id=l.actor_id WHERE u.public_id=$1 AND l.action='admin.finance.view'`, staffID).Scan(&audits); err != nil {
			t.Fatal(err)
		}
		if audits != 1 {
			t.Errorf("finance payout view audit count = %d, want 1", audits)
		}
		assertPersonUPI(t, staff.must("GET", "/v1/feed", nil), payeeID, "payee@okaxis")
	})
}
