package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The worked example from the AWS documentation ("Authenticating Requests: Using Query Parameters"). If this
// signature is right, any S3-compatible service accepts our links.
func TestPresignMatchesAWSExample(t *testing.T) {
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	got := sigV4Query("GET", "examplebucket.s3.amazonaws.com", "/test.txt", "us-east-1", "AKIAIOSFODNN7EXAMPLE",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", nil, 24*time.Hour, at)
	want := "X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request" +
		"&X-Amz-Date=20130524T000000Z&X-Amz-Expires=86400&X-Amz-SignedHeaders=host" +
		"&X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if got != want {
		t.Fatalf("presigned query\n got %s\nwant %s", got, want)
	}
	if e := awsEscape("/a b/ü+~.mp4", true); e != "/a%20b/%C3%BC%2B~.mp4" {
		t.Fatalf("path escaping: %s", e)
	}
}

// fakeS3 is a small S3-compatible bucket. It checks every request's presigned signature the way S3 does: from the
// method, path and headers that really arrived, so a link used for something else is refused.
type fakeS3 struct {
	t       *testing.T
	srv     *httptest.Server
	mu      sync.Mutex
	objects map[string]fakeObject
	down    bool // answer 500 to everything
}

type fakeObject struct {
	body []byte
	kind string
}

const fakeS3KeyID, fakeS3Secret, fakeS3Bucket = "test-key-id", "test-key-secret", "reels-test"

func newFakeS3(t *testing.T) *fakeS3 {
	f := &fakeS3{t: t, objects: map[string]fakeObject{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeS3) store() *objectStore {
	return newObjectStore(f.srv.URL, fakeS3Bucket, "auto", fakeS3KeyID, fakeS3Secret)
}

func (f *fakeS3) has(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.objects["/"+fakeS3Bucket+"/"+key]
	return ok
}

func (f *fakeS3) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		http.Error(w, "down", http.StatusInternalServerError)
		return
	}
	q := r.URL.Query()
	at, err := time.Parse("20060102T150405Z", q.Get("X-Amz-Date"))
	secs, err2 := strconv.Atoi(q.Get("X-Amz-Expires"))
	if err != nil || err2 != nil || time.Now().After(at.Add(time.Duration(secs)*time.Second)) {
		http.Error(w, "expired", http.StatusForbidden)
		return
	}
	headers := map[string]string{}
	for _, name := range strings.Split(q.Get("X-Amz-SignedHeaders"), ";") {
		switch name {
		case "host":
		case "content-length":
			headers[name] = strconv.FormatInt(r.ContentLength, 10)
		default:
			headers[name] = r.Header.Get(name)
		}
	}
	if r.URL.RawQuery != sigV4Query(r.Method, r.Host, r.URL.Path, "auto", fakeS3KeyID, fakeS3Secret, headers, time.Duration(secs)*time.Second, at) {
		http.Error(w, "SignatureDoesNotMatch", http.StatusForbidden)
		return
	}
	obj, found := f.objects[r.URL.Path]
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.objects[r.URL.Path] = fakeObject{body: body, kind: r.Header.Get("Content-Type")}
	case http.MethodHead, http.MethodGet:
		if !found {
			http.Error(w, "NoSuchKey", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", obj.kind)
		body := obj.body
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=0-") {
			if n, _ := strconv.Atoi(strings.TrimPrefix(rng, "bytes=0-")); n+1 < len(body) {
				body = body[:n+1]
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		if r.Method == http.MethodGet {
			w.Write(body)
		}
	case http.MethodDelete:
		delete(f.objects, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

// mp4Bytes is a file of the given size that starts like an MP4 (an "ftyp" box).
func mp4Bytes(n int) []byte {
	b := bytes.Repeat([]byte{7}, n)
	copy(b, []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'})
	return b
}

// putUpload sends a body to the upload link the server gave, the way the phone does.
func putUpload(t *testing.T, upload map[string]any, body []byte) int {
	t.Helper()
	req, err := http.NewRequest(upload["method"].(string), upload["url"].(string), bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range upload["headers"].(map[string]any) {
		if !strings.EqualFold(k, "Content-Length") { // the HTTP client sets it from the body
			req.Header.Set(k, v.(string))
		}
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func fetchBytes(t *testing.T, link string) (int, []byte) {
	t.Helper()
	res, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

// newReel creates a reel and uploads a valid video for it. It returns the reel id.
// newDeliveredOrder creates a delivered order belonging to c so customer reel tests satisfy the verified-order rule.
func newDeliveredOrder(t *testing.T, w *foodWorld, c *tc, key string) string {
	t.Helper()
	var custID, restID, itemID int64
	var phone string
	if err := testApp.db.QueryRow(`SELECT id FROM restaurants WHERE public_id = $1`, w.rest).Scan(&restID); err != nil {
		t.Fatal(err)
	}
	if err := testApp.db.QueryRow(`SELECT id FROM menu_items WHERE public_id = $1`, w.item).Scan(&itemID); err != nil {
		t.Fatal(err)
	}
	switch c {
	case w.customer:
		phone = "+919876500062"
	default:
		// Look up the most recent non-chef test user matching c's session cookie via /v1/me.
		me := c.must("GET", "/v1/me", nil)
		if err := testApp.db.QueryRow(`SELECT id FROM users WHERE public_id = $1`, me["id"].(string)).Scan(&custID); err != nil {
			t.Fatal(err)
		}
	}
	if custID == 0 {
		if err := testApp.db.QueryRow(`SELECT id FROM users WHERE phone = $1`, phone).Scan(&custID); err != nil {
			t.Fatal(err)
		}
	}
	pid := newPublicID('o')
	var orderDBID int64
	if err := testApp.db.QueryRow(`INSERT INTO food_orders (public_id, customer_id, restaurant_id, idempotency_key,
			drop_flat, drop_area, drop_loc, distance_m, item_total_paise, delivery_fee_paise, food_tax_paise,
			platform_fee_paise, platform_gst_paise, tip_paise, to_pay_paise, settings, status, pay_by, placed_at, closed_at)
		VALUES ($1, $2, $3, $4, 'A-1', 'Sector 62', ST_SetSRID(ST_MakePoint($5, $6), 4326)::geography, 1000,
			18900, 3000, 945, 1100, 198, 0, 24143, '{}'::jsonb, 'delivered', now(), now(), now())
		RETURNING id`, pid, custID, restID, key, foodLng, foodLat).Scan(&orderDBID); err != nil {
		t.Fatal(err)
	}
	if _, err := testApp.db.Exec(`INSERT INTO food_order_items (order_id, item_id, name, portion, is_veg, unit_paise, qty, gst_bps, commission_bps)
		VALUES ($1, $2, 'Paneer Butter Masala', '300 g', true, 18900, 1, 500, 1700)`, orderDBID, itemID); err != nil {
		t.Fatal(err)
	}
	return pid
}

var reelSeq int

func newReel(t *testing.T, w *foodWorld, c *tc, body map[string]any) string {
	t.Helper()
	size := 2048
	if body == nil {
		body = map[string]any{}
	}
	if body["orderId"] == nil {
		reelSeq++
		body["orderId"] = newDeliveredOrder(t, w, c, fmt.Sprintf("reel-ord-%04d", reelSeq))
	}
	body["bytes"], body["contentType"] = size, "video/mp4"
	if body["durationMs"] == nil {
		body["durationMs"] = 20000
	}
	out := c.must("POST", "/v1/food/reels", body)
	if code := putUpload(t, out["upload"].(map[string]any), mp4Bytes(size)); code != 200 {
		t.Fatalf("upload answered %d", code)
	}
	id := out["reel"].(map[string]any)["id"].(string)
	if got := c.must("POST", "/v1/food/reels/"+id+"/uploaded", nil); got["status"] != "review" {
		t.Fatalf("after upload: %v", got)
	}
	return id
}

// uploadLinksExpired moves every reel back in time, past the life of its upload link (staff can't approve before).
func uploadLinksExpired(t *testing.T) {
	t.Helper()
	if _, err := testApp.db.Exec(`UPDATE reels SET created_at = created_at - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
}

func reelField(t *testing.T, id, col string) string {
	t.Helper()
	var v string
	if err := testApp.db.QueryRow(`SELECT COALESCE(`+col+`::text, '') FROM reels WHERE public_id = $1`, id).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func reelIDs(out map[string]any) []string {
	ids := []string{}
	for _, x := range out["items"].([]any) {
		ids = append(ids, x.(map[string]any)["id"].(string))
	}
	return ids
}

func TestFoodReels(t *testing.T) {
	w, client := newFoodWorld(t)
	asha, owner := w.customer, w.owner
	ravi := client("ravi")
	ravi.login("+919876500071", foodLat, foodLng, "Ravi")
	testApp.reelBurst = 1000

	// No bucket configured: the app is told so and shows "coming soon"; nothing can be uploaded.
	if out := asha.must("GET", "/v1/food/reels", nil); out["enabled"] != false || len(out["items"].([]any)) != 0 {
		t.Fatalf("feed without a bucket: %v", out)
	}
	if code, out := asha.do("POST", "/v1/food/reels", map[string]any{"bytes": 2048, "durationMs": 20000, "contentType": "video/mp4"}); code != 503 || errCode(out) != "reels_off" {
		t.Fatalf("create without a bucket: %d %v", code, out)
	}
	s3 := newFakeS3(t)
	testApp.reels = s3.store()

	ord1 := newDeliveredOrder(t, w, asha, "reel-main-0001")
	// What the server refuses before it gives an upload link.
	for name, body := range map[string]map[string]any{
		"no order":     {"bytes": 2048, "durationMs": 20000, "contentType": "video/mp4"},
		"not a video":  {"orderId": ord1, "bytes": 2048, "durationMs": 20000, "contentType": "image/png"},
		"too big":      {"orderId": ord1, "bytes": reelMaxBytes + 1, "durationMs": 20000, "contentType": "video/mp4"},
		"empty":        {"orderId": ord1, "bytes": 0, "durationMs": 20000, "contentType": "video/mp4"},
		"too long":     {"orderId": ord1, "bytes": 2048, "durationMs": reelMaxMs + 1, "contentType": "video/mp4"},
		"over 30s":     {"orderId": ord1, "bytes": 2048, "durationMs": 30001, "contentType": "video/mp4"},
		"too short":    {"orderId": ord1, "bytes": 2048, "durationMs": 500, "contentType": "video/mp4"},
		"long caption": {"orderId": ord1, "bytes": 2048, "durationMs": 20000, "contentType": "video/mp4", "caption": strings.Repeat("a", reelCaptionMax+1)},
		"unknown dish": {"orderId": ord1, "bytes": 2048, "durationMs": 20000, "contentType": "video/mp4", "itemId": "i_nope"},
	} {
		if code, out := asha.do("POST", "/v1/food/reels", body); code != 400 {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}

	// Another user cannot create a reel for Asha's delivered order.
	if code, _ := ravi.do("POST", "/v1/food/reels", map[string]any{"orderId": ord1, "bytes": 2048, "durationMs": 20000, "contentType": "video/mp4"}); code != 404 {
		t.Fatalf("another user's order: %d", code)
	}

	// Create: the answer carries a link that allows exactly this upload.
	out := asha.must("POST", "/v1/food/reels", map[string]any{"orderId": ord1, "bytes": 2048, "durationMs": 21000, "contentType": "video/mp4",
		"caption": "  Paneer at Sharma Kitchen  ", "itemId": w.item})
	// Only one active reel per delivered order.
	if code, out := asha.do("POST", "/v1/food/reels", map[string]any{"orderId": ord1, "bytes": 2048, "durationMs": 20000, "contentType": "video/mp4"}); code != 409 || errCode(out) != "already_exists" {
		t.Fatalf("second reel on same order: %d %v", code, out)
	}
	reel, upload := out["reel"].(map[string]any), out["upload"].(map[string]any)
	id := reel["id"].(string)
	if reel["status"] != "uploading" || reel["caption"] != "Paneer at Sharma Kitchen" || reel["videoUrl"] != "" {
		t.Fatalf("new reel: %v", reel)
	}
	if strings.Contains(fmt.Sprint(out), fakeS3Secret) {
		t.Fatal("the bucket secret must never reach a client")
	}
	if code, out := asha.do("POST", "/v1/food/reels/"+id+"/uploaded", nil); code != 409 || errCode(out) != "not_uploaded" {
		t.Fatalf("uploaded before the upload: %d %v", code, out)
	}
	if code := putUpload(t, upload, mp4Bytes(4096)); code != 403 {
		t.Fatalf("a bigger file than allowed must not fit the link: %d", code)
	}
	wrongType := map[string]any{"method": "PUT", "url": upload["url"], "headers": map[string]any{"Content-Type": "text/html"}}
	if code := putUpload(t, wrongType, mp4Bytes(2048)); code != 403 {
		t.Fatalf("another content type must not fit the link: %d", code)
	}
	if code, _ := fetchBytes(t, upload["url"].(string)); code != 403 {
		t.Fatalf("an upload link must not read: %d", code)
	}
	if code := putUpload(t, upload, mp4Bytes(2048)); code != 200 {
		t.Fatalf("upload: %d", code)
	}
	// Someone else can neither finish nor delete it.
	if code, _ := ravi.do("POST", "/v1/food/reels/"+id+"/uploaded", nil); code != 404 {
		t.Fatalf("another user finishing the upload: %d", code)
	}
	if code, _ := ravi.do("DELETE", "/v1/food/reels/"+id, nil); code != 404 {
		t.Fatalf("another user deleting: %d", code)
	}
	if got := asha.must("POST", "/v1/food/reels/"+id+"/uploaded", nil); got["status"] != "review" {
		t.Fatalf("uploaded: %v", got)
	}
	if got := asha.must("POST", "/v1/food/reels/"+id+"/uploaded", nil); got["status"] != "review" { // a retry is fine
		t.Fatalf("uploaded twice: %v", got)
	}

	// Waiting for review: the author sees it, nobody else does.
	if ids := reelIDs(ravi.must("GET", "/v1/food/reels", nil)); len(ids) != 0 {
		t.Fatalf("a reel in review is public: %v", ids)
	}
	mine := asha.must("GET", "/v1/food/reels/mine", nil)["items"].([]any)
	if len(mine) != 1 || mine[0].(map[string]any)["status"] != "review" {
		t.Fatalf("my reels: %v", mine)
	}
	if code, body := fetchBytes(t, mine[0].(map[string]any)["videoUrl"].(string)); code != 200 || len(body) != 2048 {
		t.Fatalf("the author's own video link: %d, %d bytes", code, len(body))
	}

	// Staff review. Only staff with the permission, never before the upload link has run out.
	if code, _ := asha.do("GET", "/v1/admin/food/reels", nil); code != 403 && code != 404 {
		t.Fatalf("a customer reading the review queue: %d", code)
	}
	queue := owner.must("GET", "/v1/admin/food/reels", nil)["items"].([]any)
	if len(queue) != 1 || queue[0].(map[string]any)["id"] != id || queue[0].(map[string]any)["author"].(map[string]any)["nick"] != "Asha Verma" {
		t.Fatalf("review queue: %v", queue)
	}
	if code, body := fetchBytes(t, queue[0].(map[string]any)["videoUrl"].(string)); code != 200 || len(body) != 2048 {
		t.Fatalf("staff video link: %d", code)
	}
	if code, out := owner.do("POST", "/v1/admin/food/reels/"+id, map[string]any{"action": "approve"}); code != 409 || errCode(out) != "too_soon" {
		t.Fatalf("approve while the upload link still works: %d %v", code, out)
	}
	uploadLinksExpired(t)
	if code, _ := asha.do("POST", "/v1/admin/food/reels/"+id, map[string]any{"action": "approve"}); code != 403 && code != 404 {
		t.Fatalf("a customer approving: %d", code)
	}
	if code, _ := owner.do("POST", "/v1/admin/food/reels/"+id, map[string]any{"action": "publish"}); code != 400 {
		t.Fatalf("unknown action: %d", code)
	}
	before := auditCount(t, "food.reel.approve")
	if got := owner.must("POST", "/v1/admin/food/reels/"+id, map[string]any{"action": "approve"}); got["status"] != "live" {
		t.Fatalf("approve: %v", got)
	}
	if auditCount(t, "food.reel.approve") != before+1 {
		t.Fatal("approving a reel must be audited")
	}
	if code, out := owner.do("POST", "/v1/admin/food/reels/"+id, map[string]any{"action": "approve"}); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("approve twice: %d %v", code, out)
	}

	// Live: everyone sees it, with who made it and the dish to order.
	feed := ravi.must("GET", "/v1/food/reels", nil)
	if feed["enabled"] != true || len(feed["items"].([]any)) != 1 {
		t.Fatalf("feed: %v", feed)
	}
	first := feed["items"].([]any)[0].(map[string]any)
	item := first["item"].(map[string]any)
	if first["id"] != id || first["caption"] != "Paneer at Sharma Kitchen" || first["author"].(map[string]any)["nick"] != "Asha Verma" ||
		item["id"] != w.item || item["name"] != "Paneer Butter Masala" || item["pricePaise"] != float64(18900) ||
		item["restaurant"].(map[string]any)["id"] != w.rest || first["durationMs"] != float64(21000) {
		t.Fatalf("feed card: %v", first)
	}
	if code, body := fetchBytes(t, first["videoUrl"].(string)); code != 200 || !bytes.Equal(body, mp4Bytes(2048)) {
		t.Fatalf("playing the reel: %d", code)
	}
	if strings.Contains(fmt.Sprint(feed), "+9198765") {
		t.Fatal("the feed must not carry phone numbers")
	}

	// Pages: newest first, a cursor to the next page.
	second := newReel(t, w, ravi, map[string]any{"caption": "Kitchen highlight"})
	uploadLinksExpired(t)
	owner.must("POST", "/v1/admin/food/reels/"+second, map[string]any{"action": "approve"})
	page := asha.must("GET", "/v1/food/reels?limit=1", nil)
	if ids := reelIDs(page); len(ids) != 1 || ids[0] != second || page["next"] != second {
		t.Fatalf("page 1: %v next %v", ids, page["next"])
	}
	if page["items"].([]any)[0].(map[string]any)["verifiedOrder"] != true {
		t.Fatalf("customer order reel must be marked verifiedOrder: %v", page["items"])
	}
	page = asha.must("GET", "/v1/food/reels?limit=1&after="+second, nil)
	if ids := reelIDs(page); len(ids) != 1 || ids[0] != id || page["next"] != "" {
		t.Fatalf("page 2: %v next %v", ids, page["next"])
	}
	if code, _ := asha.do("GET", "/v1/food/reels?limit=500", nil); code != 400 {
		t.Fatalf("huge page: %d", code)
	}

	// Restaurant partner can upload a kitchen-promo reel (no dish required, source=restaurant).
	pOut := w.chef.must("POST", "/v1/food/partner/restaurants/"+w.rest+"/reels", map[string]any{
		"bytes": 2048, "durationMs": 15000, "contentType": "video/mp4", "caption": "Fresh from our kitchen",
	})
	pReel := pOut["reel"].(map[string]any)["id"].(string)
	if pOut["reel"].(map[string]any)["source"] != "restaurant" || pOut["reel"].(map[string]any)["verifiedOrder"] != false {
		t.Fatalf("partner reel flags: %v", pOut["reel"])
	}
	if code := putUpload(t, pOut["upload"].(map[string]any), mp4Bytes(2048)); code != 200 {
		t.Fatalf("partner upload: %d", code)
	}
	if got := w.chef.must("POST", "/v1/food/partner/restaurants/"+w.rest+"/reels/"+pReel+"/uploaded", nil); got["status"] != "review" {
		t.Fatalf("partner reel uploaded: %v", got)
	}
	w.chef.must("DELETE", "/v1/food/partner/restaurants/"+w.rest+"/reels/"+pReel, nil)

	// Staff say no: the author sees why, the reel never goes public, and it can't be approved afterwards.
	third := newReel(t, w, ravi, nil)
	uploadLinksExpired(t)
	if code, _ := owner.do("POST", "/v1/admin/food/reels/"+third, map[string]any{"action": "reject"}); code != 400 {
		t.Fatalf("reject without a reason: %d", code)
	}
	owner.must("POST", "/v1/admin/food/reels/"+third, map[string]any{"action": "reject", "reason": "The video is not about food."})
	raviMine := ravi.must("GET", "/v1/food/reels/mine", nil)["items"].([]any)
	if len(raviMine) != 2 || raviMine[0].(map[string]any)["status"] != "rejected" || raviMine[0].(map[string]any)["reason"] != "The video is not about food." {
		t.Fatalf("author's view of a rejected reel: %v", raviMine)
	}
	if code, out := owner.do("POST", "/v1/admin/food/reels/"+third, map[string]any{"action": "approve"}); code != 409 || errCode(out) != "wrong_step" {
		t.Fatalf("approving a rejected reel: %d %v", code, out)
	}
	if ids := reelIDs(asha.must("GET", "/v1/food/reels", nil)); len(ids) != 2 {
		t.Fatalf("feed after a rejection: %v", ids)
	}

	// Staff take a live reel down: gone from the feed at once; the video stays in the bucket for a while.
	if code, _ := owner.do("POST", "/v1/admin/food/reels/"+second, map[string]any{"action": "remove"}); code != 400 {
		t.Fatalf("take-down without a reason: %d", code)
	}
	owner.must("POST", "/v1/admin/food/reels/"+second, map[string]any{"action": "remove", "reason": "Reported by the restaurant."})
	if ids := reelIDs(asha.must("GET", "/v1/food/reels", nil)); len(ids) != 1 || ids[0] != id {
		t.Fatalf("feed after a take-down: %v", ids)
	}
	testApp.sweepReels(context.Background())
	if !s3.has(reelField(t, second, "object_key")) {
		t.Fatal("a video staff took down is kept for a while, in case of a dispute")
	}
	if _, err := testApp.db.Exec(`UPDATE reels SET purge_after = now() - interval '1 minute' WHERE public_id = $1`, second); err != nil {
		t.Fatal(err)
	}
	testApp.sweepReels(context.Background())
	if s3.has(reelField(t, second, "object_key")) || reelField(t, second, "object_deleted_at") == "" {
		t.Fatal("the sweep must delete the video once its time is over")
	}

	// The author deletes a reel: gone everywhere, and the video leaves the bucket at the next sweep.
	key := reelField(t, id, "object_key")
	asha.must("DELETE", "/v1/food/reels/"+id, nil)
	if code, _ := asha.do("DELETE", "/v1/food/reels/"+id, nil); code != 404 {
		t.Fatalf("deleting twice: %d", code)
	}
	if ids := reelIDs(ravi.must("GET", "/v1/food/reels", nil)); len(ids) != 0 {
		t.Fatalf("feed after the author deleted: %v", ids)
	}
	if n := len(asha.must("GET", "/v1/food/reels/mine", nil)["items"].([]any)); n != 0 {
		t.Fatalf("my reels after deleting: %d", n)
	}
	// The bucket being down must not lose the deletion: the sweep tries again.
	s3.mu.Lock()
	s3.down = true
	s3.mu.Unlock()
	testApp.sweepReels(context.Background())
	s3.mu.Lock()
	s3.down = false
	s3.mu.Unlock()
	if !s3.has(key) || reelField(t, id, "object_deleted_at") != "" {
		t.Fatal("a failed delete must stay due")
	}
	testApp.sweepReels(context.Background())
	if s3.has(key) || reelField(t, id, "object_deleted_at") == "" {
		t.Fatal("the author's video must leave the bucket")
	}
	if reelField(t, id, "status") != "removed" {
		t.Fatal("a deleted reel keeps its row (soft delete)")
	}

	// The food switch covers reels like every customer screen.
	owner.must("PUT", "/v1/admin/services/food", map[string]any{"enabled": false, "reason": "pause for the test"})
	if code, out := asha.do("GET", "/v1/food/reels", nil); code != 503 || errCode(out) != "service_off" {
		t.Fatalf("reels while food is off: %d %v", code, out)
	}
	// ...but a person can always take their own video down.
	ravi.must("DELETE", "/v1/food/reels/"+third, nil)
	if reelField(t, third, "status") != "removed" {
		t.Fatal("deleting a reel while food is off")
	}
}

func TestFoodReelUploadChecks(t *testing.T) {
	w, client := newFoodWorld(t)
	asha := w.customer
	s3 := newFakeS3(t)
	testApp.reels, testApp.reelBurst = s3.store(), 1000
	create := func(c *tc) (string, map[string]any) {
		reelSeq++
		ord := newDeliveredOrder(t, w, c, fmt.Sprintf("reel-chk-%04d", reelSeq))
		out := c.must("POST", "/v1/food/reels", map[string]any{"orderId": ord, "bytes": 2048, "durationMs": 20000, "contentType": "video/mp4"})
		return out["reel"].(map[string]any)["id"].(string), out["upload"].(map[string]any)
	}

	// A file that only claims to be a video is refused and removed.
	junk, upload := create(asha)
	if code := putUpload(t, upload, bytes.Repeat([]byte("<html>"), 2048/6+1)[:2048]); code != 200 {
		t.Fatalf("upload: %d", code)
	}
	if code, out := asha.do("POST", "/v1/food/reels/"+junk+"/uploaded", nil); code != 400 {
		t.Fatalf("a file that is not a video: %d %v", code, out)
	}
	if reelField(t, junk, "status") != "removed" {
		t.Fatal("a refused upload must be removed")
	}
	testApp.sweepReels(context.Background())
	if s3.has(reelField(t, junk, "object_key")) {
		t.Fatal("a refused upload must leave the bucket")
	}

	// The bucket not answering is our problem, not the customer's file: the reel stays and can be retried.
	retry, upload := create(asha)
	putUpload(t, upload, mp4Bytes(2048))
	s3.mu.Lock()
	s3.down = true
	s3.mu.Unlock()
	if code, out := asha.do("POST", "/v1/food/reels/"+retry+"/uploaded", nil); code != 503 || errCode(out) != "storage_down" {
		t.Fatalf("uploaded while the bucket is down: %d %v", code, out)
	}
	s3.mu.Lock()
	s3.down = false
	s3.mu.Unlock()
	if got := asha.must("POST", "/v1/food/reels/"+retry+"/uploaded", nil); got["status"] != "review" {
		t.Fatalf("retry: %v", got)
	}

	// Only a few reels may wait at once, so one person can't fill the bucket or the review queue.
	for i := 1; i < reelWaitingMax; i++ {
		create(asha)
	}
	extraOrd := newDeliveredOrder(t, w, asha, "reel-limit-extra")
	if code, out := asha.do("POST", "/v1/food/reels", map[string]any{"orderId": extraOrd, "bytes": 2048, "durationMs": 20000, "contentType": "video/mp4"}); code != 409 || errCode(out) != "too_many_waiting" {
		t.Fatalf("one more than the waiting limit: %d %v", code, out)
	}
	// An upload that never arrives is cleaned up, which frees the author's slots.
	if _, err := testApp.db.Exec(`UPDATE reels SET created_at = now() - interval '3 hours' WHERE status = 'uploading'`); err != nil {
		t.Fatal(err)
	}
	testApp.sweepReels(context.Background())
	var stale int
	if err := testApp.db.QueryRow(`SELECT count(*) FROM reels WHERE status = 'uploading'`).Scan(&stale); err != nil || stale != 0 {
		t.Fatalf("stale uploads left: %d %v", stale, err)
	}
	create(asha)

	// A paused account can't post; operations staff can review, support staff can't.
	if _, err := testApp.db.Exec(`UPDATE users SET paused = true WHERE phone = '+919876500062'`); err != nil {
		t.Fatal(err)
	}
	if code, _ := asha.do("POST", "/v1/food/reels", map[string]any{"bytes": 2048, "durationMs": 20000, "contentType": "video/mp4"}); code != 403 {
		t.Fatalf("a paused account posting a reel: %d", code)
	}
	ops, support := client("ops"), client("support")
	makeStaff(t, ops, ops.login("+919876500072", foodLat, foodLng, "Opsy"), "operations")
	makeStaff(t, support, support.login("+919876500073", foodLat, foodLng, "Suppy"), "support")
	if code, _ := support.do("GET", "/v1/admin/food/reels", nil); code != 403 {
		t.Fatalf("support reading the review queue: %d", code)
	}
	if code, _ := support.do("POST", "/v1/admin/food/reels/"+retry, map[string]any{"action": "reject", "reason": "not food"}); code != 403 {
		t.Fatalf("support rejecting: %d", code)
	}
	uploadLinksExpired(t)
	if got := ops.must("POST", "/v1/admin/food/reels/"+retry, map[string]any{"action": "approve"}); got["status"] != "live" {
		t.Fatalf("operations approving: %v", got)
	}
	// Two staff deciding at the same moment: exactly one wins.
	race := newReelFor(t, w, client, "+919876500074", "Meena")
	uploadLinksExpired(t)
	codes := make(chan int, 2)
	for _, c := range []*tc{w.owner, ops} {
		go func(c *tc) {
			code, _ := c.do("POST", "/v1/admin/food/reels/"+race, map[string]any{"action": "reject", "reason": "decided twice"})
			codes <- code
		}(c)
	}
	if a, b := <-codes, <-codes; a+b != 200+409 {
		t.Fatalf("two decisions at once: %d and %d", a, b)
	}
}

func newReelFor(t *testing.T, w *foodWorld, client func(string) *tc, phone, nick string) string {
	t.Helper()
	c := client(nick)
	c.login(phone, foodLat, foodLng, nick)
	return newReel(t, w, c, nil)
}
