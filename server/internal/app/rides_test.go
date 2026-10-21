package app

import (
	"context"
	"testing"
	"time"
)

func pt(g geoPt, name string) map[string]any {
	return map[string]any{"lat": g.Lat, "lng": g.Lng, "name": name}
}

func TestSegmentedRides(t *testing.T) {
	_, client := setup(t)
	home := geoPt{28.4231, 77.3381}
	at := func(dx, dy float64) geoPt { return roundGeo(offset(home, dx, dy)) }
	asha, bala, chetan, dev, esha, farah := client("asha"), client("bala"), client("chetan"), client("dev"), client("esha"), client("farah")
	asha.login("+919876500101", home.Lat, home.Lng, "Asha")
	balaID := bala.login("+919876500102", at(0.4, 0.2).Lat, at(0.4, 0.2).Lng, "Bala")
	chetanID := chetan.login("+919876500103", at(6, 0.3).Lat, at(6, 0.3).Lng, "Chetan")
	dev.login("+919876500104", at(0.3, -0.3).Lat, at(0.3, -0.3).Lng, "Dev")
	esha.login("+919876500105", at(0.2, 0.1).Lat, at(0.2, 0.1).Lng, "Esha")
	farahID := farah.login("+919876500106", at(-0.2, 0.2).Lat, at(-0.2, 0.2).Lng, "Farah")
	now := time.Now()

	// two riders publish trips they're making anyway: Bala goes 6 km east, Chetan from there to 12 km east
	if code, _ := bala.do("POST", "/v1/trips", map[string]any{"to": pt(at(6, 0.4), "Sector 21"), "inMin": 10, "detourKm": 20}); code != 400 {
		t.Fatal("silly detour accepted")
	}
	tripB := bala.must("POST", "/v1/trips", map[string]any{"to": pt(at(6, 0.4), "Sector 21"), "inMin": 10, "detourKm": 3})["id"].(string)
	tripC := chetan.must("POST", "/v1/trips", map[string]any{"to": pt(at(12.2, 0.2), "Badarpur"), "departAt": now.Add(32 * time.Minute).UnixMilli(), "detourKm": 3})["id"].(string)
	_ = tripC

	// Asha only says where she wants to go
	dest := at(12, 0)
	res := asha.must("POST", "/v1/rides/plan", map[string]any{"to": pt(dest, "Badarpur Metro"), "inMin": 0, "flex": 30, "save": true})
	plans := res["plans"].([]any)
	if len(plans) == 0 {
		t.Fatalf("no plan: %v", res)
	}
	best := plans[0].(map[string]any)
	legs := best["legs"].([]any)
	if best["complete"] != true || len(legs) != 2 || legs[0].(map[string]any)["driver"] != balaID || legs[1].(map[string]any)["driver"] != chetanID {
		t.Fatalf("best plan should be Bala then Chetan: %v", best)
	}
	if best["save"].(float64) <= 0 || res["want"] == nil {
		t.Fatalf("plan should save money and keep the search: %v", res)
	}

	// she books it: each rider gets their part; nobody else sees these legs
	book := asha.must("POST", "/v1/rides/book", map[string]any{"to": pt(dest, "Badarpur Metro"), "inMin": 0, "flex": 30,
		"trips": []string{legs[0].(map[string]any)["trip"].(string), legs[1].(map[string]any)["trip"].(string)}})
	ids := book["legs"].([]any)
	leg1, leg2 := ids[0].(string), ids[1].(string)
	if p := findPost(bala.must("GET", "/v1/feed", nil), leg1); p == nil || p["invite"] != balaID || p["seg"].(map[string]any)["n"].(float64) != 2 {
		t.Fatalf("Bala should see leg 1: %v", p)
	}
	if findPost(bala.must("GET", "/v1/feed", nil), leg2) != nil {
		t.Fatal("Bala sees Chetan's part")
	}
	if findPost(esha.must("GET", "/v1/feed", nil), leg1) != nil {
		t.Fatal("a neighbor sees a private ride request")
	}
	if code, _ := esha.do("PUT", "/v1/posts/"+leg1+"/offer", map[string]any{"price": 10}); code != 404 {
		t.Fatal("a neighbor could offer on someone's leg")
	}
	if code, _ := esha.do("POST", "/v1/posts/"+leg1+"/respond", map[string]any{"accept": true}); code != 404 {
		t.Fatal("the wrong person accepted a leg")
	}
	if ms := listMsgs(bala, leg1, ""); len(ms) != 1 {
		t.Fatalf("Bala should have the request in chat: %v", ms)
	}

	// Bala says yes, Chetan says no
	bala.must("POST", "/v1/posts/"+leg1+"/respond", map[string]any{"accept": true})
	chetan.must("POST", "/v1/posts/"+leg2+"/respond", map[string]any{"accept": false})
	af := asha.must("GET", "/v1/feed", nil)
	if p := findPost(af, leg1); p["status"] != "accepted" || p["helper"] != balaID {
		t.Fatalf("leg 1 should be confirmed with Bala: %v", p)
	}
	if p := findPost(af, leg2); p != nil && p["status"] != "closed" {
		t.Fatalf("leg 2 should be closed: %v", p)
	}
	if code, _ := asha.do("POST", "/v1/posts/"+leg1+"/actions", map[string]any{"action": "reopen"}); code != 400 {
		t.Fatal("reopen should not apply to a segmented leg")
	}

	// Bala's bike seat is taken: another search can't use his trip now
	res = dev.must("POST", "/v1/rides/plan", map[string]any{"to": pt(at(5.5, 0.3), "Sector 21"), "inMin": 0, "flex": 30})
	for _, p := range res["plans"].([]any) {
		for _, l := range p.(map[string]any)["legs"].([]any) {
			if l.(map[string]any)["trip"] == tripB {
				t.Fatal("a full trip was offered")
			}
		}
	}

	// Farah finds nothing yet and saves her search; a new trip appears and the rider offers her a seat
	far := at(-6, 3)
	if res = farah.must("POST", "/v1/rides/plan", map[string]any{"to": pt(far, "Old Faridabad"), "inMin": 20, "flex": 60, "save": true}); len(res["plans"].([]any)) != 0 {
		t.Fatalf("there should be no plan yet: %v", res)
	}
	tripD := dev.must("POST", "/v1/trips", map[string]any{"to": pt(at(-7, 3.5), "NIT"), "inMin": 25, "detourKm": 3})
	if tripD["matches"].(float64) != 1 {
		t.Fatalf("the new trip should match Farah: %v", tripD)
	}
	mine := dev.must("GET", "/v1/rides", nil)["trips"].([]any)
	m := mine[0].(map[string]any)["matches"].([]any)
	if len(m) != 1 || m[0].(map[string]any)["user"] != farahID {
		t.Fatalf("Dev should see Farah going his way: %v", mine)
	}
	offer := dev.must("POST", "/v1/trips/"+tripD["id"].(string)+"/offer", map[string]any{"want": m[0].(map[string]any)["want"]})
	if code, _ := dev.do("POST", "/v1/trips/"+tripD["id"].(string)+"/offer", map[string]any{"want": m[0].(map[string]any)["want"]}); code != 409 {
		t.Fatal("offered twice")
	}
	if code, _ := dev.do("POST", "/v1/posts/"+offer["id"].(string)+"/respond", map[string]any{"accept": true}); code != 404 {
		t.Fatal("the rider accepted his own offer")
	}
	farah.must("POST", "/v1/posts/"+offer["id"].(string)+"/respond", map[string]any{"accept": true})
	if p := findPost(farah.must("GET", "/v1/feed", nil), offer["id"].(string)); p["status"] != "accepted" {
		t.Fatalf("Farah's ride should be confirmed: %v", p)
	}
	if w := farah.must("GET", "/v1/rides", nil)["want"]; w != nil {
		t.Fatal("Farah's search should be done after accepting")
	}

	// cancel, and a trip with a booking can't just be deleted
	if code, _ := bala.do("DELETE", "/v1/trips/"+tripB, nil); code != 409 {
		t.Fatal("deleted a trip with a passenger on it")
	}
	bala.must("POST", "/v1/posts/"+leg1+"/cancel-ride", nil)
	bala.must("DELETE", "/v1/trips/"+tripB, nil)

	// old trips and searches close by themselves
	if _, err := testApp.db.Exec(`UPDATE trips SET depart_at = now() - interval '5 hours'`); err != nil {
		t.Fatal(err)
	}
	if err := testApp.closeOldRides(context.Background()); err != nil {
		t.Fatal(err)
	}
	var open int
	_ = testApp.db.QueryRow(`SELECT COUNT(*) FROM trips WHERE status = 'open'`).Scan(&open)
	if open != 0 {
		t.Fatalf("%d old trips still open", open)
	}
}
