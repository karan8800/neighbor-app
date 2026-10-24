package app

import (
	"testing"
)

// Paying for a future journey must not make its seat available to another passenger.
func TestRidePaymentKeepsSeatAndChatUntilDone(t *testing.T) {
	for _, method := range []string{"cash", "upi"} {
		t.Run(method, func(t *testing.T) {
			_, client := setup(t)
			home := geoPt{28.4231, 77.3381}
			dest := roundGeo(offset(home, 5, 0))
			passenger, driver, other := client("passenger"), client("driver"), client("other")
			passenger.login("+919876501601", home.Lat, home.Lng, "Asha")
			driverID := driver.login("+919876501602", home.Lat, home.Lng, "Bala")
			other.login("+919876501603", home.Lat, home.Lng, "Meena")
			trip := driver.must("POST", "/v1/trips", map[string]any{"to": pt(dest, "Metro"), "inMin": 10, "detourKm": 3})["id"].(string)
			book := passenger.must("POST", "/v1/rides/book", map[string]any{"to": pt(dest, "Metro"), "inMin": 0, "flex": 30, "trips": []string{trip}})
			leg := book["legs"].([]any)[0].(string)
			driver.must("POST", "/v1/posts/"+leg+"/respond", map[string]any{"accept": true})
			passenger.must("POST", "/v1/posts/"+leg+"/pay", map[string]any{"role": "payer", "method": method})
			driver.must("POST", "/v1/posts/"+leg+"/pay", map[string]any{"role": "payee", "state": "confirmed", "method": method})
			p := findPost(passenger.must("GET", "/v1/feed", nil), leg)
			if p["status"] != "accepted" || p["pay"].(map[string]any)["state"] != "confirmed" {
				t.Fatalf("payment must leave ride active: %v", p)
			}
			passenger.must("POST", "/v1/posts/"+leg+"/messages", map[string]any{"with": driverID, "body": "I am waiting at the gate."})
			plans := other.must("POST", "/v1/rides/plan", map[string]any{"to": pt(dest, "Metro"), "inMin": 0, "flex": 30})["plans"].([]any)
			for _, plan := range plans {
				for _, l := range plan.(map[string]any)["legs"].([]any) {
					if l.(map[string]any)["trip"] == trip {
						t.Fatal("paying released the booked seat")
					}
				}
			}
			if code, _ := other.do("POST", "/v1/rides/book", map[string]any{"to": pt(dest, "Metro"), "inMin": 0, "flex": 30, "trips": []string{trip}}); code != 409 {
				t.Fatalf("paid seat could be booked again: %d", code)
			}
			passenger.must("POST", "/v1/posts/"+leg+"/actions", map[string]any{"action": "done"})
			if p = findPost(passenger.must("GET", "/v1/feed", nil), leg); p["status"] != "done" {
				t.Fatal("explicit ride completion failed")
			}
			var active int
			if err := testApp.db.QueryRow(`SELECT count(*) FROM posts WHERE extra->'seg'->>'trip' = $1 AND status = 'accepted'`, trip).Scan(&active); err != nil || active != 0 {
				t.Fatalf("completed ride still reserves seat: %d, %v", active, err)
			}
		})
	}
}
