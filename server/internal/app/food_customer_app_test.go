package app

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Food v1, plan 5a: what the customer app needs beyond plans 1–3: a gallery of dishes and a payment page.

func TestFoodGallery(t *testing.T) {
	_, client := setup(t)
	owner := foodOwner(t, client)
	chef, chefB, customer := client("chef"), client("chefB"), client("customer")
	chef.login("+919876500081", foodLat, foodLng, "Chef")
	chefB.login("+919876500082", foodLat, foodLng, "ChefB")
	customer.login("+919876500083", foodLat, foodLng, "Asha")
	rest, cat, paneer := liveRestaurantWithDish(t, owner, chef, "Sharma Kitchen", "+919876500081")
	restB, _, paneerB := liveRestaurantWithDish(t, owner, chefB, "Other Place", "+919876500082")
	p := "/v1/food/partner/restaurants/" + rest
	biryani := chef.must("POST", p+"/items", map[string]any{"categoryId": cat, "name": "Chicken Biryani", "pricePaise": 24900, "isVeg": false,
		"portion": "500 g · serves 1", "tags": []string{"spicy"}})["id"].(string)
	soldOut := chef.must("POST", p+"/items", map[string]any{"categoryId": cat, "name": "100% Mango Lassi", "pricePaise": 6900, "isVeg": true,
		"portion": "300 ml"})["id"].(string)
	chef.must("PUT", p+"/items/"+soldOut+"/available", map[string]any{"available": false})
	lat, lng := northOf(1000)
	at := fmt.Sprintf("lat=%f&lng=%f", lat, lng)

	// Behind the food switch like every customer path.
	if code, out := customer.do("GET", "/v1/food/gallery?"+at, nil); code != 503 || errCode(out) != "service_off" {
		t.Fatalf("gallery while food is off: %d %v", code, out)
	}
	// The app learns from the feed whether to show the food screens.
	if cfg := customer.must("GET", "/v1/feed", nil)["config"].(map[string]any); cfg["food"] != false {
		t.Fatalf("feed while food is off: %v", cfg)
	}
	foodOn(t, owner)
	if cfg := customer.must("GET", "/v1/feed", nil)["config"].(map[string]any); cfg["food"] != true {
		t.Fatalf("feed while food is on: %v", cfg)
	}
	if code, _ := customer.do("GET", "/v1/food/gallery", nil); code != 400 {
		t.Fatalf("gallery without a location: %d", code)
	}
	if code, _ := client("anon").do("GET", "/v1/food/gallery?"+at, nil); code != 401 {
		t.Fatalf("gallery without a login: %d", code)
	}

	ids := func(out map[string]any) []string {
		var got []string
		for _, it := range out["items"].([]any) {
			got = append(got, it.(map[string]any)["id"].(string))
		}
		return got
	}
	has := func(list []string, id string) bool {
		for _, x := range list {
			if x == id {
				return true
			}
		}
		return false
	}
	out := customer.must("GET", "/v1/food/gallery?"+at, nil)
	all := ids(out)
	if out["served"] != true || len(all) != 4 || !has(all, paneer) || !has(all, paneerB) || !has(all, biryani) || !has(all, soldOut) {
		t.Fatalf("gallery: %v", out)
	}
	if all[3] != soldOut {
		t.Fatalf("a dish that cannot be ordered now comes last: %v", all)
	}
	for _, it := range out["items"].([]any) {
		m := it.(map[string]any)
		r := m["restaurant"].(map[string]any)
		if m["name"] == "" || m["portion"] == "" || m["pricePaise"].(float64) <= 0 || r["id"] == "" || r["name"] == "" {
			t.Fatalf("a gallery card needs name, portion, price and its restaurant: %v", m)
		}
		if m["id"] == biryani && (m["isVeg"] != false || m["orderable"] != true || m["pricePaise"] != float64(24900) || r["id"] != rest || r["isOpen"] != true) {
			t.Fatalf("biryani card: %v", m)
		}
		if m["id"] == soldOut && (m["available"] != false || m["orderable"] != false) {
			t.Fatalf("sold-out card: %v", m)
		}
	}
	if s := fmt.Sprint(out); strings.Contains(s, "ommission") || strings.Contains(s, "gst") {
		t.Fatalf("the gallery leaks commission or tax rates: %v", out)
	}

	// Filters: veg only, a tag, and search in dish and restaurant names. A "%" is a plain character.
	if got := ids(customer.must("GET", "/v1/food/gallery?veg=1&"+at, nil)); len(got) != 3 || has(got, biryani) {
		t.Fatalf("veg only: %v", got)
	}
	if got := ids(customer.must("GET", "/v1/food/gallery?tag=spicy&"+at, nil)); len(got) != 1 || got[0] != biryani {
		t.Fatalf("tag: %v", got)
	}
	if got := ids(customer.must("GET", "/v1/food/gallery?q=BIRYANI&"+at, nil)); len(got) != 1 || got[0] != biryani {
		t.Fatalf("search by dish: %v", got)
	}
	if got := ids(customer.must("GET", "/v1/food/gallery?q=other+place&"+at, nil)); len(got) != 1 || got[0] != paneerB {
		t.Fatalf("search by restaurant: %v", got)
	}
	if got := ids(customer.must("GET", "/v1/food/gallery?q="+url.QueryEscape("%")+"&"+at, nil)); len(got) != 1 || got[0] != soldOut {
		t.Fatalf("a %% in the search is a plain character: %v", got)
	}
	if got := ids(customer.must("GET", "/v1/food/gallery?q="+url.QueryEscape("_")+"&"+at, nil)); len(got) != 0 {
		t.Fatalf("a _ in the search is a plain character: %v", got)
	}
	if code, _ := customer.do("GET", "/v1/food/gallery?q="+strings.Repeat("a", 61)+"&"+at, nil); code != 400 {
		t.Fatalf("an overlong search: %d", code)
	}

	// Pages: no dish twice, none missed, and a made-up cursor is refused.
	seen := map[string]bool{}
	next := ""
	for page := 0; page < 6; page++ {
		out := customer.must("GET", "/v1/food/gallery?limit=1&after="+url.QueryEscape(next)+"&"+at, nil)
		for _, id := range ids(out) {
			if seen[id] {
				t.Fatalf("dish %s came twice", id)
			}
			seen[id] = true
		}
		next, _ = out["next"].(string)
		if next == "" {
			break
		}
	}
	if len(seen) != 4 {
		t.Fatalf("paging returned %d of 4 dishes", len(seen))
	}
	if code, _ := customer.do("GET", "/v1/food/gallery?after=abc&"+at, nil); code != 400 {
		t.Fatalf("a made-up cursor: %d", code)
	}

	// A closed restaurant's dishes stay visible but cannot be ordered; a restaurant that is not live disappears.
	chefB.must("PUT", "/v1/food/partner/restaurants/"+restB+"/open", map[string]any{"open": false})
	out = customer.must("GET", "/v1/food/gallery?"+at, nil)
	for _, it := range out["items"].([]any) {
		if m := it.(map[string]any); m["id"] == paneerB && (m["orderable"] != false || m["restaurant"].(map[string]any)["isOpen"] != false) {
			t.Fatalf("a closed restaurant's dish: %v", m)
		}
	}
	owner.must("POST", "/v1/admin/food/restaurants/"+restB+"/status", map[string]any{"to": "paused", "reason": "hygiene check"})
	if got := ids(customer.must("GET", "/v1/food/gallery?"+at, nil)); has(got, paneerB) || len(got) != 3 {
		t.Fatalf("a paused restaurant's dishes must be gone: %v", got)
	}
	// An archived dish is gone too.
	chef.must("DELETE", p+"/items/"+biryani, nil)
	if got := ids(customer.must("GET", "/v1/food/gallery?"+at, nil)); has(got, biryani) {
		t.Fatalf("an archived dish is still shown: %v", got)
	}
	// Outside every delivery area: nothing, and the app is told so.
	out = customer.must("GET", "/v1/food/gallery?lat=19.076&lng=72.8777", nil)
	if out["served"] != false || len(out["items"].([]any)) != 0 {
		t.Fatalf("outside the delivery area: %v", out)
	}
}

func TestFoodPayPage(t *testing.T) {
	w, client := newFoodWorld(t)
	out := w.customer.must("POST", "/v1/food/orders", w.orderBody("paypage-0001", 1))
	orderID := out["order"].(map[string]any)["id"].(string)
	checkout := out["checkout"].(map[string]any)
	rzpOrderID := checkout["rzpOrderId"].(string)
	payURL, _ := checkout["payUrl"].(string)
	if !strings.HasPrefix(payURL, "/pay/food/"+orderID+"?k=") {
		t.Fatalf("checkout must carry a payment page link: %v", checkout)
	}
	// Fetching the order again gives a working link too (the app resumes a payment it started).
	again := w.customer.must("GET", "/v1/food/orders/"+orderID, nil)["checkout"].(map[string]any)["payUrl"].(string)
	if !strings.HasPrefix(again, "/pay/food/"+orderID+"?k=") {
		t.Fatalf("resume link: %v", again)
	}
	k, _ := url.QueryUnescape(strings.SplitN(payURL, "?k=", 2)[1])

	// The page opens without the login cookie and shows the server's amount.
	code, body, h := getPage(t, w.srvURL, payURL)
	if code != 200 || !strings.Contains(body, "Pay ₹241.43") || !strings.Contains(body, rzpOrderID) || !strings.Contains(body, "Sharma Kitchen") {
		t.Fatalf("pay page: %d %s", code, body)
	}
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "https://checkout.razorpay.com") || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("pay page headers: %v", h)
	}
	if strings.Contains(body, "rzp_test_secret") || strings.Contains(body, "+919876500062") && strings.Contains(body, "B-204") {
		t.Fatalf("the pay page leaks a secret or the address: %s", body)
	}

	// A link is good for this order and this customer only, and only for a while.
	other := w.customer.must("POST", "/v1/food/orders", w.orderBody("paypage-0002", 1))["order"].(map[string]any)["id"].(string)
	var uid int64
	if err := testApp.db.QueryRow(`SELECT customer_id FROM food_orders WHERE public_id = $1`, orderID).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute).Unix()
	expired := fmt.Sprintf("%d.%d.%s", uid, old, testApp.paySig("food:"+orderID, uid, old))
	deal := time.Now().Add(time.Minute).Unix()
	dealKey := fmt.Sprintf("%d.%d.%s", uid, deal, testApp.paySig(orderID, uid, deal)) // a key of the other (deal) payment page
	for name, link := range map[string]string{
		"no key":        "/pay/food/" + orderID,
		"changed key":   "/pay/food/" + orderID + "?k=" + url.QueryEscape(k[:len(k)-2]+"00"),
		"other order":   "/pay/food/" + other + "?k=" + url.QueryEscape(k),
		"expired":       "/pay/food/" + orderID + "?k=" + url.QueryEscape(expired),
		"deal page key": "/pay/food/" + orderID + "?k=" + url.QueryEscape(dealKey),
	} {
		if code, body, _ := getPage(t, w.srvURL, link); code != 403 || strings.Contains(body, rzpOrderID) {
			t.Fatalf("%s: %d %s", name, code, body)
		}
	}

	// The page's answer is confirmed with the link's key, without a login.
	paymentID := w.paid(rzpOrderID, "captured", billToPay)
	anon := client("browser")
	verify := func(order, key, signature string) (int, map[string]any) {
		return anon.do("POST", "/v1/food/pay/verify", map[string]any{"orderId": order, "paymentId": paymentID, "signature": signature, "k": key})
	}
	good := hmacHex("rzp_test_secret", rzpOrderID+"|"+paymentID)
	if code, out := verify(orderID, k[:len(k)-2]+"00", good); code != 403 {
		t.Fatalf("verify with a changed key: %d %v", code, out)
	}
	if code, out := verify(other, k, good); code != 403 {
		t.Fatalf("verify another order with this key: %d %v", code, out)
	}
	if code, out := verify(orderID, k, strings.Repeat("0", 64)); code != 400 {
		t.Fatalf("verify with a wrong signature: %d %v", code, out)
	}
	if w.status(orderID) != "pending_payment" {
		t.Fatalf("a refused answer must not place the order: %s", w.status(orderID))
	}
	code, res := verify(orderID, k, good)
	if code != 200 || res["status"] != "placed" {
		t.Fatalf("verify: %d %v", code, res)
	}
	if s := fmt.Sprint(res); strings.Contains(s, "B-204") || strings.Contains(s, "items") {
		t.Fatalf("the browser is told only the status: %v", res)
	}
	if w.status(orderID) != "placed" {
		t.Fatalf("order after payment: %s", w.status(orderID))
	}
	// Twice is harmless, and the page now says so instead of asking for money again.
	if code, res := verify(orderID, k, good); code != 200 || res["status"] != "placed" {
		t.Fatalf("verify twice: %d %v", code, res)
	}
	if n := len(w.refundsSent()); n != 0 {
		t.Fatalf("a normal payment must not be refunded: %d", n)
	}
	code, body, _ = getPage(t, w.srvURL, payURL)
	if code != 200 || !strings.Contains(body, "Payment done") || strings.Contains(body, "checkout.js") {
		t.Fatalf("pay page after payment: %d %s", code, body)
	}
	// An order that ended unpaid has nothing to pay.
	if _, err := testApp.db.Exec(`UPDATE food_orders SET status = 'expired', closed_at = now() WHERE public_id = $1`, other); err != nil {
		t.Fatal(err)
	}
	link := w.customer.must("GET", "/v1/food/orders/"+other, nil)
	if _, has := link["checkout"]; has {
		t.Fatalf("an expired order has no checkout: %v", link)
	}
	var okey = fmt.Sprintf("%d.%d.%s", uid, deal, testApp.paySig("food:"+other, uid, deal))
	if code, body, _ := getPage(t, w.srvURL, "/pay/food/"+other+"?k="+url.QueryEscape(okey)); code != 409 || strings.Contains(body, "checkout.js") {
		t.Fatalf("pay page of an expired order: %d %s", code, body)
	}
}
