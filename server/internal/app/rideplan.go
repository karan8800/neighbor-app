package app

import (
	"math"
	"sort"
	"time"
)

// ---------- Segmented rides: the matching algorithm ----------
//
// Riders who are going somewhere anyway (bike or car) publish a trip: from A to B, leaving at T,
// willing to go up to D km out of their way. Someone who needs a ride gives only a destination and
// a time. The planner joins 1 to 3 of those trips into one journey:
//
//   - a trip can serve a leg if its route passes near the passenger (the pick-up detour fits the
//     driver's limit) and heads towards the passenger's destination (the leg makes real progress);
//   - the driver drops the passenger at the destination if that fits the detour, otherwise at the
//     point of the driver's route closest to the destination, and the next trip carries on from there;
//   - times chain: the driver reaches the pick-up at (departure + distance / speed); the passenger
//     must be ready by then and the driver waits at most a few minutes; each transfer may wait up to
//     30 minutes.
//
// Plans are ranked by when you arrive, what you pay, how many changes you make and how much of the
// way is left. Routes are straight lines times a road factor; a road-network router can replace
// routeKm later without changing the rest.

const (
	roadFactor      = 1.3              // road distance vs straight line, typical for Indian cities
	bikeKmh         = 24.0             // average city speed, bike
	carKmh          = 22.0             // average city speed, car (traffic)
	walkKm          = 0.6              // the last bit you can walk
	maxLegs         = 3                // at most two changes
	transferWait    = 30 * time.Minute // longest wait between two rides
	driverWait      = 8 * time.Minute  // longest a driver waits at a pick-up
	minLegKm        = 0.8              // shorter legs aren't worth a stop
	beamWidth       = 40               // partial journeys kept per step
	plansReturned   = 5
	planSearchPadKm = 10 // trips whose route comes within this of the journey are considered
)

type geoPt struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// rideTrip is a published trip, as the planner sees it.
type rideTrip struct {
	ID          int64
	Pub         string
	UserID      int64
	UserPub     string
	Name        string
	Vehicle     string
	SeatsLeft   int
	From, To    geoPt
	FromName    string
	ToName      string
	Depart      time.Time
	MaxDetourKm float64
}

type rideLeg struct {
	Trip     *rideTrip
	Pick     geoPt
	Drop     geoPt
	PickAt   time.Time
	DropAt   time.Time
	Km       float64 // road km for the passenger
	Fare     int
	Detour   float64 // extra road km for the driver
	DoorDrop bool    // dropped at the destination itself
}

type ridePlan struct {
	Legs     []rideLeg
	ArriveAt time.Time
	LeftKm   float64 // straight-line km still to go after the last ride (0 when complete)
	Fare     int
	Complete bool
	Score    float64
}

type planQuery struct {
	From, To geoPt
	At       time.Time     // ready to leave
	Flex     time.Duration // how much later the first pick-up may be
	Exclude  int64         // the passenger (never matched with their own trip)
}

// plane is a local flat projection in km around an origin; accurate to well under 1% within 100 km.
type plane struct{ lat0, lng0, kx float64 }

func newPlane(o geoPt) plane {
	return plane{o.Lat, o.Lng, 111.32 * math.Cos(o.Lat*math.Pi/180)}
}
func (p plane) xy(g geoPt) (float64, float64) {
	return (g.Lng - p.lng0) * p.kx, (g.Lat - p.lat0) * 110.57
}
func (p plane) geo(x, y float64) geoPt { return geoPt{p.lat0 + y/110.57, p.lng0 + x/p.kx} }

func hyp(x, y float64) float64 { return math.Sqrt(x*x + y*y) }

func speedKmh(vehicle string) float64 {
	if vehicle == "car" {
		return carKmh
	}
	return bikeKmh
}

func travel(km float64, vehicle string) time.Duration {
	return time.Duration(km / speedKmh(vehicle) * float64(time.Hour))
}

// shareFare: a fair share of the petrol and the rider's time, well below app-cab prices.
func shareFare(roadKm float64) int {
	f := 8 + 3.5*roadKm
	return int(math.Max(15, math.Round(f/5)*5))
}

// cabFare is what a bike taxi app would roughly charge for the same distance (for "you save").
func cabFare(roadKm float64) int { return int(math.Round(math.Max(30, 20+8.5*roadKm))) }

// legOn works out whether trip t can carry the passenger from p (ready at ready, may wait until
// ready+flex) towards goal g, and where it should drop them.
func legOn(pl plane, t *rideTrip, p, g geoPt, ready time.Time, flex time.Duration, now time.Time) (rideLeg, bool) {
	ax, ay := pl.xy(t.From)
	bx, by := pl.xy(t.To)
	px, py := pl.xy(p)
	gx, gy := pl.xy(g)
	dx, dy := bx-ax, by-ay
	L := hyp(dx, dy)
	if L < 0.5 {
		return rideLeg{}, false
	}
	proj := func(x, y, lo float64) float64 {
		s := ((x-ax)*dx + (y-ay)*dy) / (L * L)
		return math.Max(lo, math.Min(1, s))
	}
	sP := proj(px, py, 0)
	sG := proj(gx, gy, sP)
	qx, qy := ax+sG*dx, ay+sG*dy // closest point of the route to the goal, after the pick-up
	toGoal := hyp(gx-px, gy-py)
	type cand struct {
		x, y float64
		door bool
	}
	best, found := rideLeg{}, false
	bestLeft := math.Inf(1)
	for _, c := range []cand{{gx, gy, true}, {qx, qy, false}} {
		detour := (hyp(px-ax, py-ay) + hyp(c.x-px, c.y-py) + hyp(bx-c.x, by-c.y) - L) * roadFactor
		if detour > t.MaxDetourKm+1e-9 {
			continue
		}
		legStraight := hyp(c.x-px, c.y-py)
		left := hyp(gx-c.x, gy-c.y)
		progress := toGoal - left
		if legStraight*roadFactor < minLegKm || progress < math.Max(minLegKm, 0.2*toGoal) {
			continue
		}
		arrive := t.Depart.Add(travel(hyp(px-ax, py-ay)*roadFactor, t.Vehicle))
		if arrive.Before(now.Add(-2*time.Minute)) || arrive.Before(ready.Add(-driverWait)) || arrive.After(ready.Add(flex)) {
			continue
		}
		pickAt := arrive
		if pickAt.Before(ready) {
			pickAt = ready
		}
		km := legStraight * roadFactor
		if left < bestLeft {
			bestLeft, found = left, true
			best = rideLeg{Trip: t, Pick: p, Drop: pl.geo(c.x, c.y), PickAt: pickAt, DropAt: pickAt.Add(travel(km, t.Vehicle)),
				Km: math.Round(km*10) / 10, Fare: shareFare(km), Detour: math.Round(detour*10) / 10, DoorDrop: c.door}
			if c.door {
				best.Drop = g
			}
		}
	}
	return best, found
}

// planRides finds the best journeys made of up to three shared rides.
func planRides(q planQuery, trips []*rideTrip, now time.Time) []ridePlan {
	pl := newPlane(q.From)
	gx, gy := pl.xy(q.To)
	type state struct {
		at   geoPt
		t    time.Time
		legs []rideLeg
		fare int
	}
	start := q.At
	if start.Before(now) {
		start = now
	}
	frontier := []state{{at: q.From, t: start}}
	var plans []ridePlan
	used := func(st state, id int64) bool {
		for _, l := range st.legs {
			if l.Trip.ID == id {
				return true
			}
		}
		return false
	}
	finish := func(st state) ridePlan {
		lx, ly := pl.xy(st.at)
		left := hyp(gx-lx, gy-ly)
		p := ridePlan{Legs: st.legs, Fare: st.fare, LeftKm: math.Round(left*10) / 10}
		last := st.legs[len(st.legs)-1]
		if left <= walkKm {
			p.Complete, p.LeftKm = true, 0
			p.ArriveAt = last.DropAt.Add(time.Duration(left / 4.5 * float64(time.Hour)))
		} else { // the rest by a direct ride, estimated
			p.ArriveAt = last.DropAt.Add(5*time.Minute + travel(left*roadFactor, "bike"))
		}
		mins := p.ArriveAt.Sub(start).Minutes()
		p.Score = mins + 0.35*float64(p.Fare) + 10*float64(len(p.Legs)-1)
		if !p.Complete {
			p.Score += 8 * left // unfinished journeys rank below finished ones of similar speed
		}
		return p
	}
	for depth := 0; depth < maxLegs && len(frontier) > 0; depth++ {
		var next []state
		for _, st := range frontier {
			ready, flex := st.t, transferWait
			if depth == 0 {
				flex = q.Flex
			} else {
				ready = ready.Add(2 * time.Minute) // getting off and on
			}
			for _, t := range trips {
				if t.UserID == q.Exclude || t.SeatsLeft <= 0 || used(st, t.ID) {
					continue
				}
				// never ride with the same person twice in a row (they'd just carry you on)
				if n := len(st.legs); n > 0 && st.legs[n-1].Trip.UserID == t.UserID {
					continue
				}
				leg, ok := legOn(pl, t, st.at, q.To, ready, flex, now)
				if !ok {
					continue
				}
				ns := state{at: leg.Drop, t: leg.DropAt, legs: append(append([]rideLeg{}, st.legs...), leg), fare: st.fare + leg.Fare}
				p := finish(ns)
				plans = append(plans, p)
				if !p.Complete {
					next = append(next, ns)
				}
			}
		}
		// keep the most promising partial journeys: closest to the goal, soonest
		sort.Slice(next, func(i, j int) bool {
			hi := func(s state) float64 {
				x, y := pl.xy(s.at)
				return hyp(gx-x, gy-y)*3 + s.t.Sub(start).Minutes()*0.5 + 0.2*float64(s.fare)
			}
			return hi(next[i]) < hi(next[j])
		})
		if len(next) > beamWidth {
			next = next[:beamWidth]
		}
		frontier = next
	}
	sort.SliceStable(plans, func(i, j int) bool { return plans[i].Score < plans[j].Score })
	// a varied short list: no two plans with the same rides, at most two starting with the same ride
	var out []ridePlan
	seen, firsts := map[string]bool{}, map[int64]int{}
	for _, p := range plans {
		key := ""
		for _, l := range p.Legs {
			key += l.Trip.Pub + ">"
		}
		if seen[key] || firsts[p.Legs[0].Trip.ID] >= 2 {
			continue
		}
		// a longer plan that doesn't get closer than a shorter one already listed adds nothing
		dominated := false
		for _, o := range out {
			if len(o.Legs) <= len(p.Legs) && o.ArriveAt.Compare(p.ArriveAt) <= 0 && o.Fare <= p.Fare && o.LeftKm <= p.LeftKm {
				dominated = true
				break
			}
		}
		if dominated {
			continue
		}
		seen[key] = true
		firsts[p.Legs[0].Trip.ID]++
		out = append(out, p)
		if len(out) == plansReturned {
			break
		}
	}
	return out
}
