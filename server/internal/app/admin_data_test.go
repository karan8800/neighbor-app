package app

import (
	"fmt"
	"strings"
	"testing"
)

func TestAdminCustomerSearchIsServerPaginated(t *testing.T) {
	_, client := setup(t)
	admin := client("admin")
	admin.login("+919999900001", 12.91, 77.64, "Operator")
	for i := 0; i < 6; i++ {
		_, err := testApp.db.Exec(`INSERT INTO users (public_id,phone,name,area) VALUES ($1,$2,$3,'Test area')`, fmt.Sprintf("Usearch%02d", i), fmt.Sprintf("+9198765560%02d", i), fmt.Sprintf("Search person %02d", i))
		if err != nil {
			t.Fatal(err)
		}
	}
	page := admin.must("GET", "/v1/admin/users?q=Search&limit=2&offset=2", nil)
	if page["total"] != float64(6) || len(page["items"].([]any)) != 2 || page["offset"] != float64(2) {
		t.Fatalf("bad pagination: %v", page)
	}
	for _, item := range page["items"].([]any) {
		u := item.(map[string]any)
		if u["phone"] == "+919876556003" || u["phone"] == "+919876556002" {
			t.Fatal("operational staff received raw phone")
		}
	}
	if code, _ := admin.do("GET", "/v1/admin/users?limit=-1", nil); code != 400 {
		t.Fatalf("negative page size: %d", code)
	}
}

func TestAdminOwnerContactsAndPermissionMatrix(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	owner, staff, customer := client("owner"), client("staff"), client("customer")
	owner.login("+919999900001", 12.91, 77.64, "Owner")
	staffID := staff.login("+919876556202", 12.91, 77.64, "Support")
	customerID := customer.login("+919876556203", 12.91, 77.64, "Customer")
	if _, err := testApp.db.Exec(`UPDATE users SET email='customer@example.test' WHERE public_id=$1`, customerID); err != nil {
		t.Fatal(err)
	}
	if _, err := testApp.db.Exec(`UPDATE users SET role='admin',admin_scope='support' WHERE public_id=$1`, staffID); err != nil {
		t.Fatal(err)
	}
	staff.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
	detail := owner.must("GET", "/v1/admin/users/"+customerID, nil)["profile"].(map[string]any)
	if detail["phone"] != "+919876556203" || detail["email"] != "customer@example.test" {
		t.Fatalf("owner contacts missing: %v", detail)
	}
	masked := staff.must("GET", "/v1/admin/users/"+customerID, nil)["profile"].(map[string]any)
	if masked["phone"] == detail["phone"] || masked["email"] == detail["email"] {
		t.Fatal("raw contacts leaked to support")
	}
	// A masked response is insufficient if a hidden-field search can reveal the identity.
	searched := staff.must("GET", "/v1/admin/users?q=customer%40example.test", nil)
	if searched["total"] != float64(0) {
		t.Fatal("staff can search a hidden email")
	}
	for _, path := range []string{"/v1/admin/finance", "/v1/admin/payments", "/v1/admin/payment-reviews", "/v1/admin/audit"} {
		if code, _ := staff.do("GET", path, nil); code != 403 {
			t.Fatalf("support reached %s: %d", path, code)
		}
	}
	if code, _ := customer.do("GET", "/v1/admin/users", nil); code != 403 {
		t.Fatalf("customer reached admin: %d", code)
	}
	if code, _ := staff.do("POST", "/v1/admin/users/"+customerID, map[string]any{"action": "pause", "reason": "Support escalation"}); code != 403 {
		t.Fatalf("support mutated customer: %d", code)
	}
	audit := owner.must("GET", "/v1/admin/audit?q=admin.contacts.view", nil)
	if audit["total"].(float64) < 1 {
		t.Fatal("contact access was not audited")
	}
	for _, row := range audit["items"].([]any) {
		if strings.Contains(fmt.Sprint(row), "customer@example.test") {
			t.Fatal("audit copied raw contact data")
		}
	}
	if _, err := testApp.db.Exec(`UPDATE users SET admin_scope='finance' WHERE public_id=$1`, staffID); err != nil {
		t.Fatal(err)
	}
	staff.must("GET", "/v1/admin/finance", nil)
	if code, _ := staff.do("GET", "/v1/admin/users", nil); code != 403 {
		t.Fatalf("finance reached customers: %d", code)
	}
}

func TestAdminTotalsAndHistoryAreNotLimitedToCurrentPage(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	owner := client("owner")
	uid := owner.login("+919999900001", 12.91, 77.64, "Owner")
	// Past the previous 500-post and 50-history limits; deterministic created_at order.
	_, err := testApp.db.Exec(`INSERT INTO posts(public_id,user_id,kind,status,loc,title,price,expires_at,created_at) SELECT 'p_history'||i,u.id,'rent','done',ST_SetSRID(ST_Point(77.64,12.91),4326)::geography,'History '||i,100,now(),now()-i*interval '1 minute' FROM users u CROSS JOIN generate_series(1,510) i WHERE u.public_id=$1`, uid)
	if err != nil {
		t.Fatal(err)
	}
	page := owner.must("GET", "/v1/admin/users/"+uid+"?limit=10&offset=500", nil)
	if page["total"] != float64(510) || len(page["posts"].([]any)) != 10 {
		t.Fatalf("history truncated: total=%v", page["total"])
	}
	overview := owner.must("GET", "/v1/admin/overview", nil)
	if overview["stats"].(map[string]any)["done"] != float64(510) {
		t.Fatal("global stats use current page")
	}
	if overview["byKind"].(map[string]any)["rent"].(map[string]any)["done"] != float64(510) {
		t.Fatal("section totals truncated")
	}
	_, err = testApp.db.Exec(`INSERT INTO payments(post_id,payer_id,payee_id,method,state,amount,fee) SELECT p.id,p.user_id,p.user_id,'upi','confirmed',100,5 FROM posts p`)
	if err != nil {
		t.Fatal(err)
	}
	fin := owner.must("GET", "/v1/admin/finance?limit=1", nil)["financial"].(map[string]any)
	if fin["online"] != float64(51000) || fin["fees"] != float64(2550) {
		t.Fatalf("financial aggregates truncated: %v", fin)
	}
}

func TestAdminOrderSearchFindsOldRecord(t *testing.T) {
	_, client := setup(t)
	admin, buyer := client("admin"), client("buyer")
	admin.login("+919999900001", 12.91, 77.64, "Operator")
	buyer.login("+919876556101", 12.91, 77.64, "Buyer")
	p := buyer.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Unique old helmet", "price": 50, "dur": "3 hours"})
	page := admin.must("GET", "/v1/admin/posts?q=Unique&limit=1", nil)
	if page["total"] != float64(1) || page["posts"].([]any)[0].(map[string]any)["id"] != p["id"] {
		t.Fatalf("search missed order: %v", page)
	}
}

func TestAdminOverviewCountsOnlyVisibleUnexpiredOpenListings(t *testing.T) {
	_, client := setup(t)
	admin := client("admin")
	uid := admin.login("+919999900001", 12.91, 77.64, "Operator")
	_, err := testApp.db.Exec(`INSERT INTO posts(public_id,user_id,kind,status,loc,title,price,hidden,expires_at)
		SELECT 'p_visibility_'||kind||'_'||i,u.id,kind,'open',ST_SetSRID(ST_Point(77.64,12.91),4326)::geography,'Visibility test',100,i=2,
		CASE WHEN i=3 THEN now()-interval '1 hour' ELSE now()+interval '1 hour' END
		FROM users u CROSS JOIN (VALUES ('rent'),('sell')) kinds(kind) CROSS JOIN generate_series(1,3) i WHERE u.public_id=$1`, uid)
	if err != nil {
		t.Fatal(err)
	}
	result := admin.must("GET", "/v1/admin/overview", nil)
	stats := result["stats"].(map[string]any)
	if stats["open"] != float64(1) || stats["forSale"] != float64(1) {
		t.Fatalf("hidden or expired listings counted as active: %v", stats)
	}
	for _, kind := range []string{"rent", "sell"} {
		if got := result["byKind"].(map[string]any)[kind].(map[string]any)["open"]; got != float64(1) {
			t.Fatalf("section %s counted hidden or expired listings: %v", kind, got)
		}
	}
}
