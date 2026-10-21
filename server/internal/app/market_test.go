package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// uploadRaw sends raw bytes to /v1/uploads with a query string; returns status and JSON.
func (c *tc) uploadRaw(query string, data []byte) (int, map[string]any) {
	c.t.Helper()
	req, _ := http.NewRequest("POST", c.srv.URL+"/v1/uploads"+query, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Requested-With", "neighbor")
	req.Header.Set("Origin", c.srv.URL)
	res, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (c *tc) get(path string, hdr map[string]string) (*http.Response, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest("GET", c.srv.URL+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

var (
	fakePDF   = []byte("%PDF-1.4\n1 0 obj << /Type /Catalog >> endobj\ntrailer << /Root 1 0 R >>\n%%EOF\n")
	fakeVoice = append([]byte{0x1A, 0x45, 0xDF, 0xA3}, bytes.Repeat([]byte{0x42, 0x86, 0x81, 0x01}, 400)...)
)

func listMsgs(c *tc, post, with string) []any {
	path := "/v1/posts/" + post + "/messages"
	if with != "" {
		path += "?with=" + with
	}
	return c.must("GET", path, nil)["messages"].([]any)
}

func lastMsg(c *tc, post, with string) map[string]any {
	ms := listMsgs(c, post, with)
	if len(ms) == 0 {
		return nil
	}
	return ms[len(ms)-1].(map[string]any)
}

func TestMarketplaceListingRequestsAndBill(t *testing.T) {
	_, client := setup(t)
	seller, buyer, other, far := client("seller"), client("buyer"), client("other"), client("far")
	seller.login("+919876500071", 28.4231, 77.3381, "Vikram")
	buyerID := buyer.login("+919876500072", 28.4250, 77.3400, "Pooja")
	otherID := other.login("+919876500073", 28.4210, 77.3360, "Arjun")
	far.login("+919876500074", 28.6139, 77.2090, "Delhi")

	photo, thumb := seller.uploadPNG(), seller.uploadPNG()
	_, billOut := seller.uploadRaw("?kind=pdf&name=Invoice%20March.pdf", fakePDF)
	bill := billOut["id"].(string)
	if billOut["k"] != "pdf" || billOut["n"] != "Invoice March.pdf" {
		t.Fatalf("pdf upload: %v", billOut)
	}
	if code, _ := seller.uploadRaw("?kind=pdf", []byte("not a pdf at all")); code != 400 {
		t.Fatal("fake PDF accepted")
	}
	listing := func(photos, thumbs []string, extra map[string]any) map[string]any {
		m := map[string]any{"kind": "sell", "title": "iPhone 12, 128 GB", "details": "Battery 86%, box and bill included", "price": 28000,
			"cat": "mobile", "cond": "Good", "age": "1-2 years", "neg": true, "photos": photos, "thumbs": thumbs}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	if code, _ := seller.do("POST", "/v1/posts", listing(nil, nil, nil)); code != 400 {
		t.Fatal("a listing needs a photo")
	}
	if code, _ := seller.do("POST", "/v1/posts", listing([]string{photo}, []string{thumb}, map[string]any{"cat": "weapons"})); code != 400 {
		t.Fatal("unknown category accepted")
	}
	if code, _ := seller.do("POST", "/v1/posts", listing([]string{buyer.uploadPNG()}, nil, nil)); code != 400 {
		t.Fatal("someone else's photo accepted")
	}
	id := seller.must("POST", "/v1/posts", listing([]string{photo}, []string{thumb}, map[string]any{"bill": bill}))["id"].(string)

	// a neighbor sees photos and that a bill exists, but not the bill itself
	p := findPost(other.must("GET", "/v1/feed", nil), id)
	if p == nil || p["cat"] != "mobile" || p["age"] != "1-2 years" || p["neg"] != true || p["hasBill"] != true || p["bill"] != nil {
		t.Fatalf("neighbor view: %v", p)
	}
	if p["thumbs"].([]any)[0] != thumb || other.status("/v1/uploads/"+photo) != 200 || other.status("/v1/uploads/"+thumb) != 200 {
		t.Fatal("listing photos should be public")
	}
	if other.status("/v1/uploads/"+bill) != 404 {
		t.Fatal("bill visible before asking")
	}
	if findPost(far.must("GET", "/v1/feed", nil), id) != nil {
		t.Fatal("listing leaked beyond 3 km")
	}
	// a seller with a live listing near you has a visible profile; far away it stays private
	sellerID := p["by"].(string)
	if prof := other.must("GET", "/v1/people/"+sellerID, nil); prof["forSale"].(float64) != 1 {
		t.Fatalf("seller profile: %v", prof)
	}
	if code, _ := far.do("GET", "/v1/people/"+sellerID, nil); code != 404 {
		t.Fatal("profile visible from far away")
	}
	if code, _ := far.do("PUT", "/v1/posts/"+id+"/offer", map[string]any{"price": 25000}); code != 400 {
		t.Fatal("far user could send a request")
	}
	if code, _ := seller.do("PUT", "/v1/posts/"+id+"/offer", map[string]any{"price": 25000}); code != 400 {
		t.Fatal("seller could request own item")
	}

	// a buyer sends a request: it shows in chat, and the bill opens for them
	buyer.must("PUT", "/v1/posts/"+id+"/offer", map[string]any{"price": 25000, "note": "Can pick up tonight"})
	if m := lastMsg(seller, id, buyerID); m == nil || !strings.Contains(m["t"].(string), "₹25,000") || !strings.Contains(m["t"].(string), "pick up tonight") {
		t.Fatalf("request message: %v", m)
	}
	if bp := findPost(buyer.must("GET", "/v1/feed", nil), id); bp["bill"] != bill || bp["billPdf"] != true {
		t.Fatalf("buyer should see the bill: %v", bp)
	}
	res, body := buyer.get("/v1/uploads/"+bill, nil)
	if res.StatusCode != 200 || !bytes.Equal(body, fakePDF) || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") ||
		!strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") || res.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("bill download: %d %v", res.StatusCode, res.Header)
	}
	buyer.must("PUT", "/v1/posts/"+id+"/offer", map[string]any{"price": 26000})
	if m := lastMsg(seller, id, buyerID); !strings.Contains(m["t"].(string), "changed my offer to ₹26,000") {
		t.Fatalf("changed offer message: %v", m)
	}
	other.must("PUT", "/v1/posts/"+id+"/offer", map[string]any{"price": 20000})
	if sp := findPost(seller.must("GET", "/v1/feed", nil), id); len(sp["offers"].(map[string]any)) != 2 {
		t.Fatalf("seller should see 2 requests: %v", sp["offers"])
	}

	// price drop: shows the old price and tells the people asking
	seller.must("POST", "/v1/posts/"+id+"/actions", map[string]any{"action": "price", "price": 27000})
	if sp := findPost(other.must("GET", "/v1/feed", nil), id); sp["price"].(float64) != 27000 || sp["was"].(float64) != 28000 {
		t.Fatalf("price drop: %v", sp)
	}
	if m := lastMsg(other, id, ""); !strings.Contains(m["t"].(string), "Price dropped to ₹27,000") {
		t.Fatalf("price drop message: %v", m)
	}
	seller.must("POST", "/v1/posts/"+id+"/actions", map[string]any{"action": "price", "price": 29000})
	if sp := findPost(other.must("GET", "/v1/feed", nil), id); sp["was"] != nil {
		t.Fatal("raising the price above the original should clear the drop")
	}
	if code, out := seller.do("POST", "/v1/posts/"+id+"/actions", map[string]any{"action": "renew"}); code != 409 || errCode(out) != "early" {
		t.Fatal("renew should wait for the last week")
	}

	// decline one request, accept the other at the buyer's price
	seller.must("POST", "/v1/posts/"+id+"/actions", map[string]any{"action": "decline", "helper": otherID})
	if op := findPost(other.must("GET", "/v1/feed", nil), id); len(op["offers"].(map[string]any)) != 0 {
		t.Fatal("declined request still there")
	}
	if m := lastMsg(other, id, ""); !strings.Contains(m["t"].(string), "can't accept ₹20,000") {
		t.Fatalf("decline message: %v", m)
	}
	seller.must("POST", "/v1/posts/"+id+"/actions", map[string]any{"action": "choose", "helper": buyerID})
	bp := findPost(buyer.must("GET", "/v1/feed", nil), id)
	if bp["status"] != "accepted" || bp["price"].(float64) != 26000 || bp["helper"] != buyerID {
		t.Fatalf("accepted deal: %v", bp)
	}
	if code, out := other.do("POST", "/v1/posts/"+id+"/messages", map[string]any{"body": "still there?"}); code != 409 || errCode(out) != "chat_closed" {
		t.Fatal("the declined buyer can still chat")
	}

	// free items and limits
	free := other.must("POST", "/v1/posts", map[string]any{"kind": "sell", "title": "Old newspapers", "price": 0, "cat": "other", "cond": "Fair",
		"age": "Over 5 years", "neg": true, "photos": []string{other.uploadPNG()}})["id"].(string)
	if fp := findPost(seller.must("GET", "/v1/feed", nil), free); fp["price"].(float64) != 0 || fp["neg"] == true {
		t.Fatalf("free item: %v", fp)
	}
}

func TestChatAttachments(t *testing.T) {
	_, client := setup(t)
	owner, helper, stranger := client("owner"), client("helper"), client("stranger")
	owner.login("+919876500081", 28.4231, 77.3381, "Meena")
	helperID := helper.login("+919876500082", 28.4250, 77.3400, "Kabir")
	strangerID := stranger.login("+919876500083", 28.4240, 77.3390, "Zoya")
	post := owner.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Need a drill", "price": 100, "dur": "1 day"})["id"].(string)

	// the poster can't start a chat with someone unrelated
	if code, _ := owner.do("POST", "/v1/posts/"+post+"/messages", map[string]any{"with": strangerID, "body": "hi"}); code != 400 {
		t.Fatal("poster messaged a stranger")
	}

	photo := helper.uploadPNG()
	_, v := helper.uploadRaw("?kind=voice&dur=7", fakeVoice)
	voice := v["id"].(string)
	if v["k"] != "voice" || v["d"].(float64) != 7 {
		t.Fatalf("voice upload: %v", v)
	}
	if code, _ := helper.uploadRaw("?kind=voice", []byte("hello")); code != 400 {
		t.Fatal("bad voice accepted")
	}
	if code, _ := helper.uploadRaw("?kind=exe", fakePDF); code != 400 {
		t.Fatal("unknown kind accepted")
	}
	_, pd := helper.uploadRaw("?kind=pdf&name=../../etc/passwd", fakePDF)
	pdf := pd["id"].(string)
	if pd["n"] != "passwd.pdf" {
		t.Fatalf("file name not cleaned: %v", pd["n"])
	}

	// someone else's file can't be attached
	if code, _ := owner.do("POST", "/v1/posts/"+post+"/messages", map[string]any{"with": helperID, "att": photo}); code != 400 {
		t.Fatal("attached someone else's file")
	}
	helper.must("POST", "/v1/posts/"+post+"/messages", map[string]any{"body": "Here it is", "att": photo})
	helper.must("POST", "/v1/posts/"+post+"/messages", map[string]any{"att": voice})
	helper.must("POST", "/v1/posts/"+post+"/messages", map[string]any{"att": pdf})
	if code, _ := helper.do("POST", "/v1/posts/"+post+"/messages", map[string]any{}); code != 400 {
		t.Fatal("empty message accepted")
	}
	ms := listMsgs(owner, post, helperID)
	if len(ms) != 3 {
		t.Fatalf("messages: %v", ms)
	}
	a0, a1, a2 := ms[0].(map[string]any)["a"].(map[string]any), ms[1].(map[string]any)["a"].(map[string]any), ms[2].(map[string]any)["a"].(map[string]any)
	if a0["k"] != "img" || ms[0].(map[string]any)["t"] != "Here it is" || a1["k"] != "voice" || a1["d"].(float64) != 7 || a2["k"] != "pdf" || a2["n"] != "passwd.pdf" {
		t.Fatalf("attachments: %v %v %v", a0, a1, a2)
	}
	// the chat list preview names the file
	if th := findPost(owner.must("GET", "/v1/feed", nil), post)["threads"].(map[string]any)[helperID].(map[string]any); th["t"] != "📄 PDF" {
		t.Fatalf("preview: %v", th)
	}

	// both people in the chat can open the files; nobody else can
	for _, id := range []string{photo, voice, pdf} {
		if owner.status("/v1/uploads/"+id) != 200 || helper.status("/v1/uploads/"+id) != 200 || stranger.status("/v1/uploads/"+id) != 404 {
			t.Fatalf("access for %s", id)
		}
	}
	// a short-lived link opens a PDF without the login (for the phone's PDF viewer); only for people who may see it
	link := owner.must("POST", "/v1/uploads/"+pdf+"/link", nil)["url"].(string)
	anon := client("anon")
	if anon.status(link) != 200 || anon.status("/v1/uploads/"+pdf) != 401 {
		t.Fatal("file link should open the PDF, and only with the key")
	}
	if anon.status(link[:len(link)-2]+"00") == 200 || anon.status(strings.Replace(link, pdf, voice, 1)) == 200 {
		t.Fatal("a changed key or another file must not open")
	}
	if code, _ := stranger.do("POST", "/v1/uploads/"+pdf+"/link", nil); code != 404 {
		t.Fatal("strangers can't make links")
	}
	// voice notes support byte ranges (needed by Safari to play audio)
	res, body := owner.get("/v1/uploads/"+voice, map[string]string{"Range": "bytes=0-3"})
	if res.StatusCode != 206 || len(body) != 4 || res.Header.Get("Content-Type") != "audio/webm" {
		t.Fatalf("range: %d %d %s", res.StatusCode, len(body), res.Header.Get("Content-Type"))
	}

	// files never attached are cleaned up after a day; attached ones stay
	stray := helper.uploadPNG()
	if _, err := testApp.db.Exec(`UPDATE uploads SET created_at = now() - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	n, err := testApp.cleanUploads(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("cleanup removed %d (%v)", n, err)
	}
	if helper.status("/v1/uploads/"+stray) != 404 || owner.status("/v1/uploads/"+photo) != 200 {
		t.Fatal("cleanup removed the wrong files")
	}
}
