package app

import (
	"context"
	"testing"
)

// ageStoreBags makes every bag and line 21 minutes old (order lines are append-only, so triggers are skipped
// inside this one test transaction).
func ageStoreBags(t *testing.T) {
	t.Helper()
	tx, err := testApp.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, q := range []string{`SET LOCAL session_replication_role = replica`, `UPDATE store_bags SET created_at = now() - interval '21 minutes'`,
		`UPDATE store_order_items SET created_at = now() - interval '21 minutes'`} {
		if _, err := tx.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// A shop that never packs doesn't hold the order forever: after 20 minutes the sweep treats its bag as "can't
// supply", the items go to another shop of the store (or drop), and the slow shop's stock switches stay as they were.
func TestStoreBagPackTimeout(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70900)
	ref := f.cust.must("POST", "/v1/store/orders", storeCart(f.atta, 1, f.salt, 1))["id"].(string)
	// atta + salt both sit at Suresh (shop 2), so the order is one bag there. Suresh is slow: his bag times out,
	// atta moves to Ramesh and salt (only at Suresh) drops
	ctx := context.Background()
	if err := testApp.expireStoreBags(ctx); err != nil {
		t.Fatal(err)
	}
	if o := f.cust.must("GET", "/v1/store/orders/"+ref, nil); o["status"] != "placed" {
		t.Fatalf("a fresh bag must not time out: %v", o["status"])
	}
	ageStoreBags(t)
	if err := testApp.expireStoreBags(ctx); err != nil {
		t.Fatal(err)
	}
	o := f.cust.must("GET", "/v1/store/orders/"+ref, nil)
	if o["status"] != "placed" || o["total"].(float64) != 245+o["deliveryFee"].(float64) {
		t.Fatalf("atta moved, salt dropped: %v", o)
	}
	var moved bool
	for _, b := range f.s1.must("GET", "/v1/me/shop/bags", nil)["items"].([]any) {
		if m := b.(map[string]any); m["order"] == ref && m["status"] == "placed" {
			moved = true
		}
	}
	if !moved {
		t.Fatal("Ramesh should now have the atta bag")
	}
	var rejected string
	testApp.db.QueryRow(`SELECT b.reject_reason FROM store_bags b JOIN shops s ON s.id = b.shop_id WHERE s.shop_type || '-' || s.shop_no = $1`, f.shop2).Scan(&rejected)
	if rejected == "" {
		t.Fatal("Suresh's bag should be closed as not packed in time")
	}
	var outOfStock int
	testApp.db.QueryRow(`SELECT count(*) FROM products p JOIN shops s ON s.id = p.shop_id WHERE s.shop_type || '-' || s.shop_no = $1 AND NOT p.in_stock`, f.shop2).Scan(&outOfStock)
	if outOfStock != 0 {
		t.Fatalf("a slow shop's products stay in stock: %d switched off", outOfStock)
	}
	// Ramesh is slow too: nothing left anywhere, the order is cancelled
	ageStoreBags(t)
	if err := testApp.expireStoreBags(ctx); err != nil {
		t.Fatal(err)
	}
	if o := f.cust.must("GET", "/v1/store/orders/"+ref, nil); o["status"] != "cancelled" || o["cancelledBy"] != "system" {
		t.Fatalf("no shop packed: %v", o)
	}
}

// Re-offers stop after an hour (12 offers); the job stays visible to captains and staff.
func TestStoreJobReofferCap(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 71000)
	readyTwoBagOrder(t, f)
	testApp.db.Exec(`UPDATE delivery_jobs SET offers = 12, updated_at = now() - interval '6 minutes'`)
	if err := testApp.reofferJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	var offers int
	testApp.db.QueryRow(`SELECT offers FROM delivery_jobs`).Scan(&offers)
	if offers != 12 {
		t.Fatalf("re-offered past the cap: %d", offers)
	}
}
