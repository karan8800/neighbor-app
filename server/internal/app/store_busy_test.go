package app

import (
	"context"

	"testing"
)

// A busy shop: more bags are packed and waiting for captains than the list shows. A new bag to pack must still be
// on top, with the right count, or the shop never sees the order (found by the store load test).
func TestStoreBusyShopSeesNewBags(t *testing.T) {
	_, client := setup(t)
	f := storeWorld(t, client, 70800)
	ref, _, _, _ := readyTwoBagOrder(t, f)
	ctx := context.Background()
	if _, err := testApp.db.ExecContext(ctx, `WITH o AS (
			INSERT INTO store_orders (store_id, customer_id, status, subtotal, delivery_fee, total, shops_share, margin, payment_method, address, drop_loc, delivery_otp)
			SELECT x.store_id, x.customer_id, 'ready', x.subtotal, x.delivery_fee, x.total, x.shops_share, x.margin, x.payment_method, x.address, x.drop_loc, x.delivery_otp
			FROM store_orders x, generate_series(1, 65) WHERE 'ND-' || x.number = $1 RETURNING id)
		INSERT INTO store_bags (order_id, shop_id, status, pickup_code, packed_at)
		SELECT o.id, s.id, 'packed', '1234', now() FROM o, shops s WHERE s.shop_type || '-' || s.shop_no = $2`, ref, f.shop1); err != nil {
		t.Fatal(err)
	}
	fresh := f.cust.must("POST", "/v1/store/orders", storeCart(f.tea, 1, f.salt, 1))["id"].(string)
	list := f.s1.must("GET", "/v1/me/shop/bags", nil)
	items := list["items"].([]any)
	if first := items[0].(map[string]any); first["order"] != fresh || first["status"] != "placed" {
		t.Fatalf("the bag to pack must come first, got %v", first)
	}
	if list["toPack"] != 1.0 {
		t.Fatalf("toPack: %v", list["toPack"])
	}
	packed := 0
	for _, b := range items[1:] {
		if b.(map[string]any)["status"] == "packed" {
			packed++
		}
	}
	if len(items) != 60 || packed != 59 {
		t.Fatalf("then the packed bags waiting for a captain: %d items, %d packed", len(items), packed)
	}
}
