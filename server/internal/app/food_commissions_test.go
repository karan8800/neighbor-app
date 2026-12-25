package app

import (
	"context"
	"strings"
	"testing"

	"github.com/neighbor-app/server/internal/food/pricing"
)

func TestFoodCreatorCommissionsAndPayoutUnlock(t *testing.T) {
	w, client := newFoodWorld(t)
	s3 := newFakeS3(t)
	testApp.reels, testApp.reelBurst = s3.store(), 1000

	creator := client("creator")
	creator.login("+919876500091", foodLat, foodLng, "Riya")
	buyer := w.customer

	// Customer reel from creator's own delivered order -> approved live.
	reelID := newReel(t, w, creator, map[string]any{"itemId": w.item, "caption": "Real paneer review"})
	uploadLinksExpired(t)
	w.owner.must("POST", "/v1/admin/food/reels/"+reelID, map[string]any{"action": "approve"})

	placePaid := func(body map[string]any) string {
		t.Helper()
		out := buyer.must("POST", "/v1/food/orders", body)
		orderID := out["order"].(map[string]any)["id"].(string)
		ch := out["checkout"].(map[string]any)
		rzpOrderID := ch["rzpOrderId"].(string)
		amount := int(ch["amountPaise"].(float64))
		payID := w.paid(rzpOrderID, "captured", amount)
		if code, res := w.verify(orderID, rzpOrderID, payID); code != 200 {
			t.Fatalf("verify paid order %s: %d %v", orderID, code, res)
		}
		return orderID
	}

	// Buyer places order via creator's live reel -> delivered -> commission locked pending restaurant payout.
	body := w.orderBody("comm-reel-0001", 1)
	body["sourceReelId"] = reelID
	orderID := placePaid(body)
	var oDBID int64
	if err := testApp.db.QueryRow(`SELECT id FROM food_orders WHERE public_id = $1`, orderID).Scan(&oDBID); err != nil {
		t.Fatal(err)
	}
	// Attach a rider delivery task so EndDelivered settles rider pay + creator commission cleanly.
	rider := client("rider")
	rider.login("+919876500092", foodLat, foodLng, "Vikram")
	var riderDBID int64
	if err := testApp.db.QueryRow(`SELECT id FROM users WHERE phone = '+919876500092'`).Scan(&riderDBID); err != nil {
		t.Fatal(err)
	}
	if _, err := testApp.db.Exec(`INSERT INTO delivery_tasks (public_id, order_id, rider_id, status, fee_paise, tip_paise, distance_m, pickup_otp, delivery_otp)
		VALUES ($1, $2, $3, 'at_door', 3000, 0, 1000, '1111', '2222')`, newPublicID('d'), oDBID, riderDBID); err != nil {
		t.Fatal(err)
	}
	tx, err := testApp.begin(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	o, err := loadFoodOrder(context.Background(), tx, true, `o.id = $1`, oDBID)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := testApp.closeFoodOrderTx(context.Background(), tx, o, "delivered", "system", "", pricing.EndDelivered, nil); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	comm := creator.must("GET", "/v1/food/me/commissions", nil)
	pending := int64(comm["pendingPaise"].(float64))
	if pending <= 0 || comm["eligiblePaise"].(float64) != 0 || comm["paidPaise"].(float64) != 0 || comm["refCode"].(string) == "" {
		t.Fatalf("expected pending commission before restaurant payout, got %v", comm)
	}
	commID := comm["items"].([]any)[0].(map[string]any)["id"].(string)

	// Cannot pay creator before restaurant payout completes.
	if code, out := w.owner.do("POST", "/v1/admin/food/commissions/"+commID+"/paid", map[string]any{"reason": "Too early"}); code != 409 || errCode(out) != "not_eligible" {
		t.Fatalf("expected not_eligible before restaurant payout: %d %v", code, out)
	}

	// Ledger must sum to zero.
	var ledgerSum int64
	if err := testApp.db.QueryRow(`SELECT COALESCE(sum(amount_paise), 0) FROM food_ledger WHERE order_id = $1`, oDBID).Scan(&ledgerSum); err != nil || ledgerSum != 0 {
		t.Fatalf("ledger sum must be 0, got %d err=%v", ledgerSum, err)
	}

	// Restaurant payout unlocks creator commission to eligible -> then finance marks it paid.
	payOut := w.owner.must("POST", "/v1/admin/food/restaurants/"+w.rest+"/payout", map[string]any{"reason": "Weekly bank payout"})
	if payOut["ordersMarked"].(float64) < 1 || payOut["commissionsUnlocked"].(float64) != 1 {
		t.Fatalf("unexpected payout result: %v", payOut)
	}
	comm2 := creator.must("GET", "/v1/food/me/commissions", nil)
	if comm2["pendingPaise"].(float64) != 0 || int64(comm2["eligiblePaise"].(float64)) != pending {
		t.Fatalf("expected eligible commission after restaurant payout, got %v", comm2)
	}
	w.owner.must("POST", "/v1/admin/food/commissions/"+commID+"/paid", map[string]any{"reason": "UPI transfer sent"})
	comm3 := creator.must("GET", "/v1/food/me/commissions", nil)
	if int64(comm3["paidPaise"].(float64)) != pending || comm3["eligiblePaise"].(float64) != 0 {
		t.Fatalf("expected paid commission, got %v", comm3)
	}

	// Dish share link attribution works and self-referral earns ₹0.
	refCode := comm["refCode"].(string)
	shareBody := w.orderBody("comm-share-0001", 1)
	shareBody["shareRef"], shareBody["shareKind"] = refCode, "dish"
	shareOrderID := placePaid(shareBody)
	var shareKind string
	if err := testApp.db.QueryRow(`SELECT source_share_kind FROM food_orders WHERE public_id = $1`, shareOrderID).Scan(&shareKind); err != nil || shareKind != "dish" {
		t.Fatalf("expected dish share attribution, got %q err=%v", shareKind, err)
	}

	buyerRef := buyer.must("GET", "/v1/food/me/commissions", nil)["refCode"].(string)
	selfBody := w.orderBody("comm-self-0001", 1)
	selfBody["shareRef"], selfBody["shareKind"] = buyerRef, "restaurant"
	selfOrderID := placePaid(selfBody)
	if err := testApp.db.QueryRow(`SELECT source_share_kind FROM food_orders WHERE public_id = $1`, selfOrderID).Scan(&shareKind); err != nil || shareKind != "" {
		t.Fatalf("self-referral must be ignored, got %q err=%v", shareKind, err)
	}

	// Public share landing pages render safely with Open-in-App intent fallback.
	if code, body, _ := getPage(t, w.srvURL, "/f/d/"+w.item+"?ref="+refCode); code != 200 || !strings.Contains(body, "Paneer Butter Masala") || !strings.Contains(body, "Open in NeighborDoor App") || !strings.Contains(body, "ref="+refCode) {
		t.Fatalf("dish share page (%d): %s", code, body)
	}
	if code, body, _ := getPage(t, w.srvURL, "/f/r/"+w.rest+"?ref="+refCode); code != 200 || !strings.Contains(body, "Sharma Kitchen") || !strings.Contains(body, "Open in NeighborDoor App") {
		t.Fatalf("restaurant share page (%d): %s", code, body)
	}
	// Android App Links assetlinks.json returns [] when unconfigured and a valid entry when configured.
	prevCert := testApp.cfg.AndroidCertSHA256
	defer func() { testApp.cfg.AndroidCertSHA256 = prevCert }()
	testApp.cfg.AndroidCertSHA256 = ""
	if code, body, _ := getPage(t, w.srvURL, "/.well-known/assetlinks.json"); code != 200 || strings.TrimSpace(body) != "[]" {
		t.Fatalf("empty assetlinks (%d): %s", code, body)
	}
	testApp.cfg.AndroidCertSHA256 = "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"
	if code, body, _ := getPage(t, w.srvURL, "/.well-known/assetlinks.json"); code != 200 || !strings.Contains(body, "com.aitainment.neighbor") || !strings.Contains(body, "AA:BB:CC:DD") {
		t.Fatalf("configured assetlinks (%d): %s", code, body)
	}
}
