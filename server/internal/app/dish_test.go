package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"sync"
	"testing"
)

func (c *tc) uploadPNG() string {
	c.t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{200, 80, 40, 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	req, _ := http.NewRequest("POST", c.srv.URL+"/v1/uploads", &buf)
	req.Header.Set("Content-Type", "image/png")
	req.Header.Set("X-Requested-With", "neighbor")
	req.Header.Set("Origin", c.srv.URL)
	res, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	if res.StatusCode != 200 {
		c.t.Fatalf("upload: %d %v", res.StatusCode, out)
	}
	return out["id"].(string)
}

func (c *tc) status(path string) int {
	req, _ := http.NewRequest("GET", c.srv.URL+path, nil)
	res, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func dishOf(feed map[string]any, id string) map[string]any { return findPost(feed, id) }

func TestHomeFoodListingAndOrders(t *testing.T) {
	_, client := setup(t)
	seller, b1, b2, b3, far := client("seller"), client("b1"), client("b2"), client("b3"), client("far")
	seller.login("+919876500061", 28.4231, 77.3381, "Sunita")
	b1.login("+919876500062", 28.4250, 77.3400, "Neha")
	b2.login("+919876500063", 28.4210, 77.3360, "Aman")
	b3.login("+919876500064", 28.4240, 77.3390, "Ravi")
	far.login("+919876500065", 28.6139, 77.2090, "Delhi")

	photo := seller.uploadPNG()
	other := b1.uploadPNG()
	base := func(photos []string) map[string]any {
		return map[string]any{"kind": "dish", "title": "Rajma chawal & roti", "details": "Fresh, home style", "price": 0,
			"items":  []map[string]any{{"name": "Rajma chawal", "price": 80, "qty": 3}, {"name": "Roti", "price": 10, "qty": 10}},
			"photos": photos, "cookedAgo": 30, "avail": "2 hours", "veg": "veg", "pickup": true, "delivery": true}
	}
	if code, _ := seller.do("POST", "/v1/posts", base([]string{})); code != 400 {
		t.Fatal("a listing needs a photo")
	}
	if code, _ := seller.do("POST", "/v1/posts", base([]string{other})); code != 400 {
		t.Fatal("someone else's photo accepted")
	}
	dish := seller.must("POST", "/v1/posts", base([]string{photo}))["id"].(string)

	// nearby buyer sees it with items, photos and when it was cooked; far away doesn't
	d := dishOf(b1.must("GET", "/v1/feed", nil), dish)
	if d == nil || d["price"].(float64) != 10 || len(d["items"].([]any)) != 2 || d["cookedAt"] == nil || d["photos"].([]any)[0] != photo {
		t.Fatalf("buyer view: %v", d)
	}
	if dishOf(far.must("GET", "/v1/feed", nil), dish) != nil {
		t.Fatal("listing leaked beyond 3 km")
	}
	if code := b1.status("/v1/uploads/" + photo); code != 200 {
		t.Fatalf("listing photo should be visible to neighbours, got %d", code)
	}
	if code := b2.status("/v1/uploads/" + other); code != 404 {
		t.Fatal("private photo leaked")
	}
	if code, _ := b1.do("PUT", "/v1/posts/"+dish+"/offer", map[string]any{"price": 10, "eta": 30}); code == 200 {
		t.Fatal("offers don't apply to listings")
	}
	if code, _ := seller.do("POST", "/v1/posts/"+dish+"/order", map[string]any{"items": []map[string]any{{"i": 0, "qty": 1}}, "mode": "pickup"}); code != 400 {
		t.Fatal("seller ordered own food")
	}
	if code, _ := far.do("POST", "/v1/posts/"+dish+"/order", map[string]any{"items": []map[string]any{{"i": 0, "qty": 1}}, "mode": "pickup"}); code == 200 {
		t.Fatal("far buyer could order")
	}
	if code, _ := b1.do("POST", "/v1/posts/"+dish+"/order", map[string]any{"items": []map[string]any{{"i": 0, "qty": 1}}, "mode": "delivery"}); code != 400 {
		t.Fatal("delivery without address accepted")
	}

	// order: 2 rajma + 4 roti, delivered
	out := b1.must("POST", "/v1/posts/"+dish+"/order", map[string]any{"items": []map[string]any{{"i": 0, "qty": 2}, {"i": 1, "qty": 4}},
		"mode": "delivery", "drop": map[string]any{"landmark": "Tower B, flat 1203"}, "note": "less spicy"})
	order := out["id"].(string)
	if out["total"].(float64) != 200 {
		t.Fatalf("total: %v", out)
	}
	sf := seller.must("GET", "/v1/feed", nil)
	o := findPost(sf, order)
	if o == nil || o["status"] != "accepted" || o["title"] != "2× Rajma chawal, 4× Roti" || o["fromDish"] != dish || o["drop"] == nil {
		t.Fatalf("seller order view: %v", o)
	}
	items := findPost(sf, dish)["items"].([]any)
	if items[0].(map[string]any)["left"].(float64) != 1 || items[1].(map[string]any)["left"].(float64) != 6 {
		t.Fatalf("stock not taken: %v", items)
	}
	if code, out := b2.do("POST", "/v1/posts/"+dish+"/order", map[string]any{"items": []map[string]any{{"i": 0, "qty": 2}}, "mode": "pickup"}); code != 409 || errCode(out) != "soldout" {
		t.Fatalf("over-order: %d %v", code, out)
	}

	// two people race for the last plate: exactly one wins
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, c := range []*tc{b2, b3} {
		wg.Add(1)
		go func(i int, c *tc) {
			defer wg.Done()
			codes[i], _ = c.do("POST", "/v1/posts/"+dish+"/order", map[string]any{"items": []map[string]any{{"i": 0, "qty": 1}}, "mode": "pickup"})
		}(i, c)
	}
	wg.Wait()
	if !((codes[0] == 200 && codes[1] == 409) || (codes[0] == 409 && codes[1] == 200)) {
		t.Fatalf("last plate race: %v", codes)
	}

	// the buyer cancels: portions go back, chat records it
	if code, _ := b2.do("POST", "/v1/posts/"+order+"/cancel-order", nil); code != 404 {
		t.Fatal("a stranger cancelled someone's order")
	}
	b1.must("POST", "/v1/posts/"+order+"/cancel-order", nil)
	items = findPost(seller.must("GET", "/v1/feed", nil), dish)["items"].([]any)
	if items[0].(map[string]any)["left"].(float64) != 2 || items[1].(map[string]any)["left"].(float64) != 10 {
		t.Fatalf("stock not restored: %v", items)
	}

	// a paid order can't be cancelled, and completes through the normal payment flow
	o2 := b1.must("POST", "/v1/posts/"+dish+"/order", map[string]any{"items": []map[string]any{{"i": 1, "qty": 2}}, "mode": "pickup"})["id"].(string)
	seller.must("POST", "/v1/posts/"+o2+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": "cash"})
	if code, _ := b1.do("POST", "/v1/posts/"+o2+"/cancel-order", nil); code != 409 {
		t.Fatal("cancelled a completed order")
	}
	if st := findPost(b1.must("GET", "/v1/feed", nil), o2)["status"]; st != "done" {
		t.Fatalf("order should be done, got %v", st)
	}
	hist := seller.must("GET", "/v1/me/history", nil)["items"].([]any)
	if len(hist) == 0 || hist[0].(map[string]any)["title"] != "2× Roti" {
		t.Fatalf("history: %v", hist)
	}

	// cook updates stock, then sold out
	if code, _ := b1.do("POST", "/v1/posts/"+dish+"/actions", map[string]any{"action": "stock", "left": []int{5, 5}}); code != 403 {
		t.Fatal("buyer changed stock")
	}
	seller.must("POST", "/v1/posts/"+dish+"/actions", map[string]any{"action": "stock", "left": []int{0, 0}})
	if code, out := b3.do("POST", "/v1/posts/"+dish+"/order", map[string]any{"items": []map[string]any{{"i": 1, "qty": 1}}, "mode": "pickup"}); code != 409 || errCode(out) != "soldout" {
		t.Fatalf("sold out order: %d %v", code, out)
	}
	seller.must("POST", "/v1/posts/"+dish+"/actions", map[string]any{"action": "close"})
	if dishOf(b1.must("GET", "/v1/feed", nil), dish) != nil {
		t.Fatal("closed listing still shown")
	}
}
