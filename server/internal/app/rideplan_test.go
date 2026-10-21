package app

import (
	"testing"
	"time"
)

// offset moves a point by dx km east and dy km north.
func offset(o geoPt, dx, dy float64) geoPt { return newPlane(o).geo(dx, dy) }

func TestPlanRidesSegments(t *testing.T) {
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	airport := geoPt{28.5562, 77.1000}
	home := offset(airport, 70, 0) // 70 km east
	mk := func(id int64, user int64, from, to geoPt, depart time.Duration, detour float64) *rideTrip {
		return &rideTrip{ID: id, Pub: string(rune('a' + id)), UserID: user, Vehicle: "bike", SeatsLeft: 1, From: from, To: to,
			Depart: now.Add(depart), MaxDetourKm: detour}
	}
	trips := []*rideTrip{
		mk(1, 11, offset(airport, 0.5, 0.3), offset(airport, 36, 1), 5*time.Minute, 3),    // airport → halfway
		mk(2, 12, offset(airport, 35, 0.5), offset(airport, 71, 0.2), 120*time.Minute, 3), // halfway → home, leaves later
		mk(3, 13, offset(airport, 1, 0), offset(airport, -30, 0), 5*time.Minute, 5),       // the wrong way
		mk(4, 14, offset(airport, 8, 8), offset(airport, 70, 8), 5*time.Minute, 2),        // too far off for a 2 km detour
		mk(5, 15, offset(airport, 0.4, 0), offset(airport, 69.8, 0.3), 3*time.Hour, 3),    // all the way, but 3 hours later
		mk(6, 99, offset(airport, 0.2, 0), offset(airport, 70, 0), 5*time.Minute, 3),      // the passenger's own trip
	}
	plans := planRides(planQuery{From: airport, To: home, At: now, Flex: 30 * time.Minute, Exclude: 99}, trips, now)
	if len(plans) == 0 {
		t.Fatal("no plan found")
	}
	best := plans[0]
	if !best.Complete || len(best.Legs) != 2 || best.Legs[0].Trip.ID != 1 || best.Legs[1].Trip.ID != 2 {
		t.Fatalf("best plan should be trip 1 then trip 2: %+v", summary(plans))
	}
	if !best.Legs[1].DoorDrop || best.Legs[0].DoorDrop {
		t.Fatalf("leg 1 drops on the route, leg 2 at the door: %+v", best.Legs)
	}
	if best.Legs[1].PickAt.Before(best.Legs[0].DropAt) {
		t.Fatal("second ride picks up before the first one drops")
	}
	if best.Fare >= cabFare(70*roadFactor) {
		t.Fatalf("shared fare ₹%d should be well below a cab", best.Fare)
	}
	for _, p := range plans {
		for _, l := range p.Legs {
			if l.Trip.ID == 3 || l.Trip.ID == 4 || l.Trip.ID == 6 || l.Trip.ID == 5 {
				t.Fatalf("trip %d should never be used: %+v", l.Trip.ID, summary(plans))
			}
		}
	}
	// with a 4-hour window, the single all-the-way trip becomes possible too
	plans = planRides(planQuery{From: airport, To: home, At: now, Flex: 4 * time.Hour, Exclude: 99}, trips, now)
	one := false
	for _, p := range plans {
		if len(p.Legs) == 1 && p.Legs[0].Trip.ID == 5 && p.Complete {
			one = true
		}
	}
	if !one {
		t.Fatalf("direct shared trip missing: %+v", summary(plans))
	}

	// a partial ride is still offered when nobody covers the rest
	plans = planRides(planQuery{From: airport, To: home, At: now, Flex: 30 * time.Minute, Exclude: 99}, trips[:1], now)
	if len(plans) != 1 || plans[0].Complete || plans[0].LeftKm < 30 || plans[0].LeftKm > 40 {
		t.Fatalf("partial plan: %+v", summary(plans))
	}
}

func TestLegNeighborhood(t *testing.T) {
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	pg := geoPt{28.4231, 77.3381}
	patel := offset(pg, 2.4, 1.6) // a friend's house ~3 km away
	tr := &rideTrip{ID: 1, Pub: "x", UserID: 2, Vehicle: "bike", SeatsLeft: 1, From: offset(pg, -0.3, 0.1), To: offset(pg, 6, 4), Depart: now.Add(10 * time.Minute), MaxDetourKm: 2}
	pl := newPlane(pg)
	leg, ok := legOn(pl, tr, pg, patel, now, 30*time.Minute, now)
	if !ok || !leg.DoorDrop || leg.Fare < 15 || leg.PickAt.Before(now) {
		t.Fatalf("neighbor heading past the friend's house should drop at the door: %+v %v", leg, ok)
	}
	// the driver left an hour ago: gone
	tr.Depart = now.Add(-time.Hour)
	if _, ok := legOn(pl, tr, pg, patel, now, 30*time.Minute, now); ok {
		t.Fatal("matched a trip that already passed")
	}
	// the driver comes 40 minutes after the latest time the passenger accepts
	tr.Depart = now.Add(70 * time.Minute)
	if _, ok := legOn(pl, tr, pg, patel, now, 30*time.Minute, now); ok {
		t.Fatal("matched a trip outside the time window")
	}
}

func summary(ps []ridePlan) []string {
	var out []string
	for _, p := range ps {
		s := ""
		for _, l := range p.Legs {
			s += l.Trip.Pub + " "
		}
		out = append(out, s+map[bool]string{true: "complete", false: "partial"}[p.Complete])
	}
	return out
}

// A busy city: 800 trips. Planning must stay fast enough to run on every search.
func TestPlanRidesFastWithManyTrips(t *testing.T) {
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	o := geoPt{28.4595, 77.0266}
	seed := uint32(1)
	rnd := func() float64 { seed = seed*1664525 + 1013904223; return float64(seed>>8) / float64(1<<24) }
	var trips []*rideTrip
	for i := 0; i < 800; i++ {
		trips = append(trips, &rideTrip{ID: int64(i + 1), Pub: "t", UserID: int64(1000 + i), Vehicle: "bike", SeatsLeft: 1,
			From: offset(o, rnd()*30-15, rnd()*30-15), To: offset(o, rnd()*40-20, rnd()*40-20), Depart: now.Add(time.Duration(rnd()*120) * time.Minute), MaxDetourKm: 3})
	}
	start := time.Now()
	plans := planRides(planQuery{From: o, To: offset(o, 14, 9), At: now, Flex: 45 * time.Minute}, trips, now)
	if took := time.Since(start); took > 400*time.Millisecond {
		t.Fatalf("planning took %v", took)
	}
	if len(plans) == 0 {
		t.Fatal("a busy city should give some plan")
	}
	for _, p := range plans {
		for i := 1; i < len(p.Legs); i++ {
			if p.Legs[i].PickAt.Before(p.Legs[i-1].DropAt) {
				t.Fatal("legs out of order")
			}
		}
	}
	t.Logf("plans: %v in %v", summary(plans), time.Since(start))
}
