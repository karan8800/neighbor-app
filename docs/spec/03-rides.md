# 03 · Rides (direct + segmented), fares, maps and place search

The source of truth is the code. Files: `server/internal/app/rideplan.go` (matching algorithm), `rides.go` (trips, saved searches, plans, bookings, leg answers), `geo.go` (Photon proxy), `posts.go` (direct bike posts), `feed.go`/`hub.go`/`sweep.go` (visibility, realtime, expiry), migration `0007_segmented_rides.sql`; web `web/index.html`; mobile `mobile/lib/core/geo.dart`, `features/bike/*`, `features/maps/*`.

There are two ride products in **Bike Friend**:

| | Direct ride | Segmented ride |
|---|---|---|
| Who starts it | Passenger posts a `bike` request with pickup, destination, price | Riders publish **trips** they are taking anyway; passengers search for plans |
| Seen by | Everyone within 3 km (feed) | Only the passenger, the invited rider and chat participants (never in the 3 km feed) |
| Price | Passenger picks it (default "friend price", ₹10–₹5,000) | Server computes `shareFare` per leg |
| Data | `posts` row `kind='bike'` | `trips`, `ride_wants` tables; each booked leg is a `posts` row `kind='bike'` with `extra.seg` + `extra.invite` |

---

## 1. Segmented-ride algorithm (`rideplan.go`)

### 1.1 Constants

| Const | Value | Meaning |
|---|---|---|
| `roadFactor` | 1.3 | road km = straight km × 1.3 |
| `bikeKmh` | 24.0 | bike speed (anything not `"car"`) |
| `carKmh` | 22.0 | car speed (traffic) |
| `walkKm` | 0.6 | if ≤ this straight-line km remains after the last ride, the plan is **complete** (walk) |
| `maxLegs` | 3 | at most 3 rides (2 changes) |
| `transferWait` | 30 min | flex window for legs 2 and 3 |
| `driverWait` | 8 min | a driver may arrive at most 8 min before the passenger is ready |
| `minLegKm` | 0.8 | minimum road km of a leg and minimum progress |
| `beamWidth` | 40 | partial journeys kept per depth |
| `plansReturned` | 5 | max plans returned |
| `planSearchPadKm` | 10 | bounding-box padding used when loading trips/wants from the DB |

Other numbers: trip segments shorter than 0.5 km (straight) are ignored; detour tolerance epsilon `1e-9`; "getting off and on" adds 2 min before a transfer; arrival-in-the-past tolerance 2 min; walking speed 4.5 km/h; unfinished journeys estimate the rest as 5 min + bike-speed travel of `left × 1.3`.

### 1.2 Data structures

- `geoPt{Lat,Lng}` (JSON `lat`,`lng`).
- `rideTrip`: `ID, Pub, UserID, UserPub, Name, Vehicle, SeatsLeft, From, To, FromName, ToName, Depart, MaxDetourKm`.
- `rideLeg`: `Trip *rideTrip, Pick, Drop geoPt, PickAt, DropAt, Km` (passenger road km, rounded 0.1), `Fare` (₹), `Detour` (extra road km for driver, rounded 0.1), `DoorDrop` (dropped at destination).
- `ridePlan`: `Legs, ArriveAt, LeftKm` (straight km left, rounded 0.1, 0 when complete), `Fare` (sum), `Complete, Score`.
- `planQuery`: `From, To, At` (ready time), `Flex` (how much later the first pick-up may be), `Exclude` (passenger's user id).
- `plane`: local flat projection centred on an origin: `x = (lng−lng0)·111.32·cos(lat0)`, `y = (lat−lat0)·110.57` (km); `geo(x,y)` inverts it. `hyp(x,y)=√(x²+y²)`.
- `travel(km, vehicle) = km / speedKmh(vehicle)` hours.

### 1.3 Fares

```
shareFare(roadKm) = max(15, round((8 + 3.5·roadKm) / 5) · 5)     // ₹, multiples of 5, min ₹15
cabFare(roadKm)   = round(max(30, 20 + 8.5·roadKm))              // "bike taxi app" estimate (for "you save")
```
`math.Round` = half away from zero.

### 1.4 `legOn(pl, t, p, g, ready, flex, now)` — can trip `t` carry the passenger from `p` towards goal `g`?

```
A,B = xy(t.From), xy(t.To); P = xy(p); G = xy(g); d = B−A; L = |d|
if L < 0.5: reject
proj(X, lo) = clamp(((X−A)·d)/L², lo, 1)
sP = proj(P, 0)                      // passenger's position along the route
sG = proj(G, sP)                     // goal's position, never behind the pick-up
Q  = A + sG·d                        // route point closest to the goal, after pick-up
toGoal = |G−P|
best = none; bestLeft = +inf
for C in [ (G, door=true), (Q, door=false) ]:          // door first
    detour = (|P−A| + |C−P| + |B−C| − L) · 1.3
    if detour > t.MaxDetourKm + 1e-9: continue
    legStraight = |C−P|; left = |G−C|; progress = toGoal − left
    if legStraight·1.3 < 0.8 or progress < max(0.8, 0.2·toGoal): continue
    arrive = t.Depart + travel(|P−A|·1.3, t.Vehicle)   // driver reaches pick-up
    if arrive < now−2min or arrive < ready−8min or arrive > ready+flex: continue
    pickAt = max(arrive, ready)
    km = legStraight·1.3
    if left < bestLeft:                                 // strict: door wins ties
        best = Leg{Pick=p, Drop = (door ? g : geo(Q)), PickAt=pickAt,
                   DropAt = pickAt + travel(km, vehicle), Km=round1(km),
                   Fare=shareFare(km), Detour=round1(detour), DoorDrop=door}
        bestLeft = left
return best
```
So the driver drops at the destination when the full A→P→G→B detour fits; otherwise at the projection point Q (if that still fits and makes progress). The detour includes going *to* the pick-up. Drop time does not add the driver's own wait.

### 1.5 `planRides(q, trips, now)` — beam search over 1–3 legs

```
pl = plane(q.From); start = max(q.At, now)
frontier = [ {at: q.From, t: start, legs: [], fare: 0} ]; plans = []
for depth in 0..2 while frontier not empty:
    next = []
    for st in frontier:
        if depth == 0: ready = st.t;           flex = q.Flex
        else:          ready = st.t + 2 min;   flex = 30 min      // st.t = previous DropAt
        for t in trips:
            skip if t.UserID == q.Exclude or t.SeatsLeft <= 0 or t already in st.legs
            skip if st.legs non-empty and last leg's driver == t.UserID    // never same person twice in a row
            leg = legOn(pl, t, st.at, q.To, ready, flex, now) or skip
            ns = {at: leg.Drop, t: leg.DropAt, legs: st.legs+[leg], fare: st.fare+leg.Fare}
            p = finish(ns); plans += p
            if !p.Complete: next += ns
    sort next by h(s) = 3·|goal − s.at| + 0.5·minutes(s.t − start) + 0.2·s.fare
    frontier = first 40 of next
```
`finish(st)`: `left = |goal − st.at|` (straight km).
- `left ≤ 0.6` → `Complete`, `LeftKm = 0`, `ArriveAt = lastDrop + left/4.5 h` (walk).
- else `ArriveAt = lastDrop + 5 min + travel(left·1.3, "bike")`, `LeftKm = round1(left)`.
- `Score = minutes(ArriveAt − start) + 0.35·Fare + 10·(legs−1)` and, if incomplete, `+ 8·left`.

Partial plans are returned too ("Get closer"), so a single ride covering only part of the way is still offered.

### 1.6 Ranking and dedup
Stable sort by `Score` ascending, then walk the list and keep a plan only if:
1. its trip sequence key (`pub1>pub2>…`) was not seen;
2. its **first** trip starts fewer than 2 already-kept plans;
3. no kept plan `o` dominates it: `len(o.Legs) ≤ len(p.Legs) && o.ArriveAt ≤ p.ArriveAt && o.Fare ≤ p.Fare && o.LeftKm ≤ p.LeftKm`.
Stop at 5 plans.

### 1.7 Tests (`rideplan_test.go`)
- `TestPlanRidesSegments`: airport→home 70 km east. Trips: 1 (airport→halfway, +5 min), 2 (halfway→home, +120 min), 3 wrong way, 4 too far for 2 km detour, 5 all the way but +3 h, 6 the passenger's own. With 30 min flex the best plan is trip 1 then 2, complete; leg 1 drops on the route, leg 2 at the door; leg 2 picks up after leg 1 drops; fare < `cabFare(70·1.3)`; trips 3,4,5,6 never used. With 4 h flex the single trip 5 appears. With only trip 1, exactly one partial plan with LeftKm in 30–40.
- `TestLegNeighborhood`: a neighbour heading past a friend's house ~3 km away drops at the door, fare ≥ 15, pickAt ≥ now; a trip that left an hour ago or arrives 40 min after the window is rejected.
- `TestPlanRidesFastWithManyTrips`: 800 random trips; planning < 400 ms, at least one plan, legs in time order.
- Integration: `rides_test.go` `TestSegmentedRides` (plan, book, privacy of legs, accept/decline, reopen refused, full trip not offered, saved search + offer, cancel, delete-with-booking refused, sweeper).

---

## 2. Server handlers (`rides.go`)

### 2.1 Constants and helpers
`maxOpenTrips=3`, `maxOpenLegs=6`, `tripLinger=3h` (trip stays matchable after leaving), `ridesAhead=20h`, `homeRadiusKm=15`, `minJourneyKm=0.8`, `maxJourneyKm=200`, `defaultDetour=3.0`.

- `startPoint(u, p)`: needs the user's area (`"Set your area first."`). No point → home (name = area or "Your area"). Else must be valid and ≤ 15 km from home (`"The starting point must be within 15 km of your area."`); rounded to 5 decimals; name `clean(name,60)` or "Starting point".
- `endPoint(p)`: required (`"Choose where you want to go."`), rounded, name or "Destination".
- `whenAt(atMs, inMin, now)`: `atMs>0` wins, else now+inMin. Error `"Pick a time between now and tomorrow."` if `inMin<0`, earlier than now−5 min or later than now+20 h; earlier than now is clamped to now.
- `degPad(lat, km)` → (km/110.57, km/(111.32·cos lat)); `kmBetween` = haversine.
- `loadTrips(from,to,after,before,pad)`: open trips of non-paused users with `depart_at BETWEEN after AND before` whose from/to bounding box overlaps the journey box padded by `pad` km; `SeatsLeft = seats − COUNT(accepted legs with extra.seg.trip = trip)`; ordered by `depart_at`, LIMIT 2000.
- `loadWants(where…)`: open wants of non-paused users, LIMIT 500.
- `wantsFor(trip)`: other users' wants with `at` within ±4 h of departure whose box overlaps the trip box padded 10 km, filtered by `legOn(plane(w.From), trip, w.From, w.To, w.At, w.Flex, now)`.
- `placeName(g)`: reverse-geocode (cache key `r:%.4f,%.4f`, 2.5 s timeout, 7-day cache), returns `label` or `n`, "" if unknown.
- `clock(t)`: Asia/Kolkata (fallback fixed +5:30) `"3:04 pm"` lowercase.

### 2.2 Endpoints

| Route | Handler | Rate limit (burst, /min) |
|---|---|---|
| `GET /v1/rides` | `myRides` | – |
| `POST /v1/rides/plan` | `planRide` | `plan:<uid>` 10, 30 |
| `POST /v1/rides/book` | `bookRide` | `book:<uid>` 3, 6 |
| `DELETE /v1/rides/want` | `deleteWant` | – |
| `POST /v1/trips` | `createTrip` | `trip:<uid>` 3, 6 |
| `DELETE /v1/trips/{id}` | `deleteTrip` | – |
| `POST /v1/trips/{id}/offer` | `offerTrip` | `tripoffer:<uid>` 5, 10 |
| `POST /v1/posts/{id}/respond` | `respondLeg` | – |
| `POST /v1/posts/{id}/cancel-ride` | `cancelRide` | – |

All require a logged-in user (`requireUser` group in `app.go`).

**createTrip** `{from?, to, departAt|inMin, vehicle, seats, detourKm, note}` (clients never send `from`, so trips start at the rider's home area). Rules: not paused; 1–200 km straight (`"The trip must be between 1 and 200 km."`); `vehicle != "car"` → bike with 1 seat; car 1–4 seats; detour 0 → 3, allowed 0.5–10; ≤ 3 open trips departing after now−1 h (`conflict limit`); note `clean(…,140)`. Inserts a `t_…` public id. Then finds `wantsFor` and publishes realtime `event{Type:"ride", Post: tripPub, Users: wantUserIDs}`. Returns `{ok, id, matches: <count>}`.

**deleteTrip**: owner only (else 404); refused if any accepted leg (`conflict booked`); sets `status='closed'`, closes open legs on it (`posts.status='closed'`) and sends `changed` for each.

**myRides** → `{trips: [tripJSON], want?}`. Trips: own open trips departing after now−3 h, LIMIT 10. `tripJSON = {id, vehicle, seats, seatsLeft, from, fromName, to, toName, departAt(ms), detourKm, note, matches}`. For trips with seats left, `matches` = `wantsFor` → `matchJSON = {want, user, name, fromName, toName, at, pickAt, drop, km, fare, door, leftKm (haversine drop→want.to, 0.1), offered}` where `offered` = the passenger already has an open/accepted leg on this trip. `want = {id, from, fromName, to, toName, at, flex}` (first open want).

**planRide** input `planIn {from?, to, at|inMin, flex, save, trips[]}`. `planInput`: start/end points, distance 0.8–200 km (`"Your destination must be between 1 and 200 km away."`), time, flex default 30, allowed 5–240 (`"Pick how flexible your time is."`). Loads trips departing `now−3h … at+flex+6h`, runs `planRides`. Response:
```
{ plans: [planJSON], directKm: round1(straight·1.3), cabFare: cabFare(straight·1.3),
  from, fromName, to, toName, at, want?: "w_…" }
planJSON = { legs:[legJSON], arriveAt, leftKm, fare, complete, save }
legJSON  = { trip, driver(userPub), name, vehicle, tripTo, pick, drop, pickAt, dropAt, km, fare, door, detourKm }
save = cabFare(straight·1.3) − (fare + (complete ? 0 : cabFare(leftKm·1.3)))   // only if > 0
```
`save:true` (not paused) closes the user's open want and inserts a new one (transaction) → one open want per user (also a unique partial index).

**bookRide** (same body + `trips`: 1–3 trip pubs in order). Not paused; ≤ 6 open/accepted legs in total (`conflict limit`). The plan is **re-computed**: for each trip, `legOn` from the previous drop with `ready = prevDrop+2min, flex = 30 min` (first leg: `max(at,now)`, `q.Flex`); missing/own/full → `conflict gone "One of these rides isn't available any more. Search again."`; failed leg → `"The timing of one of these rides changed. Search again."`. Drop names: door → destination name; else `placeName(drop)` or `"On the way to <to>"`. In one transaction, with `plan = randToken(8)`, each leg is created by `createLeg` and an auto chat message from the passenger to the driver: `🧩 Ride request: can you pick me up at <pick> at <time> and drop me at <drop>? It's on your way to <tripTo>. ₹<fare> for <km> km.`; the passenger's open want is closed. Returns `{ok, plan, legs:[postPubs]}`; `changed` for each leg.

**createLeg** inserts a `posts` row: `kind='bike'`, owner = passenger, `loc` = pick point, `area` = pick name, `title=''`, `details = "Part i+1 of n"`, `price = leg.Fare`, `expires_at = max(pickAt+10 min, now+15 min)`, `extra = {toName: dropName, toLat, toLng (5 dp), roadKm: leg.Km, rapido: cabFare(leg.Km), when: "Now", seg: segInfo, invite}`.

**offerTrip** `{want}` (rider offers to a saved search): trip must be the caller's and open (else 404); want must exist (`conflict gone`); trip reloaded via `loadTrips(want.From, want.To, now−3h, now+23h)`, needs seats (`conflict full`); `legOn` with the want's time/flex (`conflict gone "Your trip doesn't fit…"`); duplicate open/accepted leg on this trip for that passenger → `conflict dup`. Creates one leg (`i=0,n=1`, owner = passenger, `invite` = passenger, `offeredBy` = rider) plus message from the rider: `🛵 I'm going to <tripTo> and can take you from <from> at <time> to <drop>. ₹<fare> for <km> km. Accept it in Bike → Segmented ride.` Returns `{ok, id}`.

**respondLeg** `{accept}`: only the invitee (`extra.invite == me`), not paused; leg must be open and not expired. Accept: locks the trip row `FOR UPDATE`, trip must be open, accepted legs < seats (`conflict full`), sets `status='accepted', helper_id = driver, deal_at = now`; if the leg was an offer, the passenger's want closes. Message `✅ Confirmed! Pick-up at <area> at <time>, drop at <toName>.` Decline: `seg.declined = true`, `status='closed'`, message `Sorry, I can't make this ride. Please find another one in Segmented ride.` Messages are written with `helper_id = driver`.

**cancelRide**: passenger or helper; status `open|accepted`; refused if a payment row exists with state ≠ `notreceived` (`conflict paid`). Sets `closed`, posts `❌ Ride cancelled by the passenger|the rider.` The seat frees automatically (seats are counted from accepted legs).

**Other post rules for legs** (`posts.go`): owner actions `reopen`, `choose`, or `close` when not open → `"Use Cancel ride for a segmented ride."`; `PUT /offer` on a leg → 404; `repost` → `"Search again in Segmented ride to book this journey."`. Owner `close` on an *open* leg is allowed (web/mobile "Cancel" while waiting).

**closeOldRides** (`sweep.go`, every 30 s): trips `depart_at < now − 3h` → closed; wants `at + flex_min < now` → closed. Open legs expire through the normal `expireRequests` sweep (kind `bike`), which marks `expired_at`; history excludes legs.

### 2.3 Visibility and notifications
- Feed (`feed.go`): the 3 km query excludes `extra ? 'seg'`; legs reach a user as owner, helper, chat participant (`messages.helper_id`), or open invite (`extra->>'invite' = me`). Driver and invitee pubs are added to `people`.
- `interested()` (`hub.go`) includes the invitee. `changed` → realtime `{type:"changed", post}`.
- `"ride"` event: web shows toast `🛵 A neighbor just shared a trip going your way. Open Bike → Segmented ride.` and reloads rides; mobile `store.dart` shows the same notice (go `bike:seg`) and emits `ridesChanged`.
- Push: no `enqueuePush` in rides.go; every auto message goes through the `messages_push` trigger (recipient = the other person).
- Client toasts (web `notifyChanges`, mobile store): new invite (`🛵 <driver> can take you to … Accept in…` / `🙋 <name> wants to ride with you…`), `✅ <helper> confirmed part i of your journey.`, and `A rider couldn't take part of your journey. Search again in Segmented ride.`

---

## 3. Direct ride (fare estimate)

Web `fare(roadKm)` (`index.html` ~l.1185) and mobile `fareFor` (`core/geo.dart`) are identical:
```
rapido = round(max(30, 20 + 8.5·roadKm))
friend = max(20, round(rapido·0.85 / 5)·5)       // 15 % below, rounded to ₹5, min ₹20
rideMin / rideMinutes(roadKm) = max(3, round(roadKm / 22 · 60))
```
Road km: web `km(...)·1.3` (unrounded, shown `toFixed(1)`); mobile `roadKmFor(straight) = round(straight·1.3·10)/10`. The −/+ stepper moves ±₹5, clamped ₹10–₹5,000. Text: "You save ₹X, your neighbor earns a little" / "Same as Rapido" / "More than Rapido, your neighbor will be happy".

Server (`createPost` case `bike`): optional pickup ≤ 10 km from home; destination required, 0.2–60 km straight; price ₹10–₹5,000; `when ∈ {Now, In 15 min, In 30 min, In 1 hour}` else "Now"; `details` ≤ 140. The server **recomputes** `roadKm = round1(d·1.3)` and `rapido = round(max(30, 20+8.5·roadKm))`; client values are ignored. Requests expire after 30 min (`requestWindow`); max 5 open per kind.

---

## 4. Distance

- Haversine: Go `haversineKm` (`validate.go`, R = 6371), web `km()` (12742·asin), mobile `kmBetween` (12742·asin).
- Radius: Go `RadiusMeters = 3000`; web `RADIUS = 3`; mobile `AppConfig.radiusKm = 3`.
- PostGIS `ST_DWithin(..., 3000, false)` (sphere, not spheroid): feed (`feed.go`), realtime "near" users (`hub.go`); `history.go` uses 3500 m; haversine checks for food/market use 3 km + 0.5.
- Shown to users: `fmtKm(k)` = `< 1 km → max(50, round(k·1000/50)·50) m`, else `k.toFixed(1) km`; post cards show `"<fmtKm(dist)> away"`; `distTo` returns 99 without a location.

---

## 5. Place search (`geo.go`)

- Upstream: Photon, `GEO_URL` (default `https://photon.komoot.io`), `lang=en`, User-Agent `NeighborApp/1.0 (…)`, 6 s client timeout, body ≤ 2 MiB.
- Budgets: global `geo:global` 40 burst / 240 per min (→ 503 `geo_busy`); per user `geo:<uid>` 20 / 40 per min, checked only on a cache miss. Upstream errors → 502 `geo_down`.
- Cache `geoMem`: in-process map, TTL per entry, wiped completely when it exceeds 20,000 entries.
- `GET /v1/geo/reverse?lat&lng`: invalid → 400 "Location is missing."; key `r:%.4f,%.4f` (~10 m); Photon `/reverse limit=1`; TTL 7 days.
- `GET /v1/geo/search?q&lat?&lng?`: q of 2–80 runes, else `{items: []}`; key `s:<lowercase q>` plus `|%.1f,%.1f` bias (~10 km); Photon `/api/ limit=15` (+`lat`,`lon` bias); keeps `countrycode == IN` only (the "India bound"; no bbox), valid coordinates, non-empty `n`, dedup by `n|t`, drops `full`, max 8; TTL 6 h.
- Response `geoPlace = {n, t, label?, full?, city?, lat, lng}` (5 dp), built by `toPlace`: `city = city|county|state`; area name only for place-like types; `local = locality|district|area|street`; `n = name|"houseno street"|local|city`; `t = local, city, state` (de-duplicated); `label = local, city`; `full = name, street, local, city, state, postcode`.

Clients:
- Web `geoReverse` (memo by 4 dp; only caches results with label/n), `geoSearch(q, near)` (adds `d` km). `attachCombo`: 300 ms debounce, sequence guard, "Searching places…", "No place found. Try another spelling, or choose on the map.", keyboard navigation, ARIA combobox. Recent places: `localStorage` key `recentPlaces` (`neighbor:` prefix via `LS`), last 5 `{n,t,lat,lng}`, shown when the box is empty.
- Mobile `Geo.reverse/search` (same endpoints; reverse memo map). `PlaceSearchField` (`maps/place_search.dart`): debounce 300 ms, recent places in `Prefs` `recentPlaces` (adds `label`), distance on each row, `PlaceAction` rows (GPS, My area, Choose on map), Enter picks the first result; `myPlace()`.

## 6. Maps

- Web: Leaflet 1.9.4 from cdnjs loaded on demand (`loadLeaflet`, 12 s timeout), OSM tiles `tile.openstreetmap.org` (allowed in CSP `img-src`). `pinPicker(opt)`: centre pin stays fixed, map moves; starts at `opt.start`, home or India (22.6, 79.0, zoom 5); dashed 3 km circle; reverse lookup 350 ms after move; search box; "go to my location"; "Paste coordinates instead"; `maxKm` check (default 60) and "That's where you are…" when < 50 m with `needName`; fallback message when the map can't load.
- Mobile: `pickPlace(...)` (`maps/place_picker.dart`) full-screen `flutter_map` page with the same behaviour (heroTag `pp-gps`, 3 km circle, keyboard-aware layout, "Use this location" disabled while looking up a name); `RouteMap(stops)` read-only map with a dashed straight line; `osmTiles()` (`userAgentPackageName: in.neighbor.app`), OSM attribution.
- Route sheet for a confirmed ride (web `routeSheet`, mobile `showRideRoute` in `chats/chat_screen.dart`): only for passenger/rider of an accepted/done bike post; stops rider start → pickup → drop, "approx. road" and minutes; Google Maps link `https://www.google.com/maps/dir/?api=1&origin=…&destination=…[&waypoints=pickup]&travelmode=two-wheeler` (origin = rider location when I'm the rider, else pickup) and an OSM directions link (`engine=fossgis_osrm_car`). Food delivery uses a destination-only Google link (`googleMapsDirections`).

---

## 7. UI

### Web (`index.html`)
- `bikeHTML()`: header + tabs "⚡ Direct ride" / "🧩 Segmented ride" (badge `#segN` = open invites). Default tab is Segmented when I have an open/accepted leg as owner, helper or invitee (`bikeTabPicked` keeps a manual choice).
- Direct pane = `askHTML("bike")` + `bindAskForm`: PICKUP combo (GPS, My area, Choose on map; pickup ≤ 10 km), WHERE TO combo (Choose on map, Paste coordinates; ≤ 60 km), destination chip ("Exact pin set" / "Adjust on map"), `#fareBox`, WHEN select, note; plus my requests and neighbours' requests.
- `segHTML()`: hero SVG (You → Change → There, two neighbours); `#sgInvites` "Waiting for your answer" (Accept/Decline/Chat; "pay" when the rider offered, "earn" when I am the rider); `#sgMine` "Your journeys" grouped by `seg.plan` (open part: "waiting for X to accept", Chat, Cancel) and "Rides you're giving"; search form (FROM ≤ 15 km, WHERE TO ≤ 200 km, WHEN `WHEN_SEG` = Now/15/30/60/120 min/Pick a time…, "I can wait up to" 15/30/60/120, checkbox "Tell me when a ride going my way appears", Find rides); `#sgPlans`; `#sgWant` (🔔 + Stop); "Riding somewhere today?" trip form (I'M GOING TO ≤ 200 km, WHEN, Bike/Car, free seats 1–4 for car, detour 1/2/3/5 km) and "Your trips" with matches (Offer ride / Offered pill, Remove).
- `drawPlans()`: summary "from → to · X km · a bike taxi would cost about ₹Y"; empty state with "Book a direct ride"; each plan card: "N rides · ₹fare", "Reach/Get closer by <time>", "Save ₹X" pill, a proportional bar (legs by km, grey rest = leftKm·1.3), per-leg rows (time · name's bike/car, pick → drop name via `fillGeoNames`, km · ₹ · going to), "🔁 Change rides · wait about N min", final 🏁 row or "X km still to go", button "Request this ride / these N rides" (`sg-book` → `/rides/book` with the same query + `trips`).

### Mobile (`features/bike`, `features/maps`)
- `bike_screen.dart` `BikeScreen`: `SegmentedButton` Direct/Segmented (badge = `segInvites`), inner tab from `AppNav.sub('bike')`, both panes kept alive (`Offstage`), reloads `Rides` on `ridesChanged`, feed changes and pull-to-refresh.
- `direct_ride.dart`: `DirectRidePane` (form + "My requests" + "Requests from neighbors") and `_AskRideForm`/`_FareBox` (same rules as web; POST `/posts`).
- `seg_ride.dart`: `SegRidePane` = port of `segHTML`/`drawPlans`/`drawWant`/`drawTrips`/`refreshSeg`; `segInvites()`.
- `rides_api.dart`: typed parsers `RideMatch`, `RideTrip`, `RideWant`, `PlanLeg`, `RidePlan`, `PlanResult` and the `Rides` ChangeNotifier (debounced 200 ms `GET /rides`, last plans + query).
- `bike_card.dart` `BikeCard`: request/leg card (pills: price, km, "Part i of n", "Pick-up time" or "km ride", when; Route map; Mark done; Choose someone else (not for legs); Remove; Accept/Withdraw/Chat for others; Cancel ride for accepted legs without payment; `RatePanel`, `OffersList`, `PayPanel`, status pill).
- `bike_bits.dart`: `RidePoint`, `round5`, `kmNum`, `vehWord`, `askForArea`, `checkPostAllowed` (8 s gap, 5 open), `isRideParty`, `postAction`, `SubHead`, `BoxCard`, `whenSeg`/`WhenChoice`/`WhenField`, `GeoName`.

---

## 8. Database (`0007_segmented_rides.sql`)

**trips**: `id BIGSERIAL PK, public_id TEXT UNIQUE, user_id → users ON DELETE CASCADE, vehicle ('bike'|'car', default bike), seats SMALLINT 1–4 (default 1), from_lat/from_lng/from_name, to_lat/to_lng/to_name, depart_at TIMESTAMPTZ, max_detour_km REAL 0.5–10 (default 3), note TEXT, status ('open'|'closed'), created_at`. Indexes `trips_open_idx (depart_at) WHERE status='open'`, `trips_user_idx (user_id, depart_at DESC)`.

**ride_wants**: `id, public_id UNIQUE, user_id → users CASCADE, from_*, to_*, at TIMESTAMPTZ, flex_min SMALLINT 0–240 (default 30), status, created_at`. Indexes `ride_wants_open_idx (at) WHERE status='open'`, **unique** `ride_wants_one_open (user_id) WHERE status='open'`.

**posts.extra on a leg**: `seg = {plan, i, n, trip, tripTo, driver, offeredBy?, pickAt, dropAt, door?, vehicle, declined?}` (`segInfo`, times in ms) and `invite` = public id of the person who must say yes (driver for a booking, passenger for an offer). Indexes `posts_invite_idx ((extra->>'invite')) WHERE status='open' AND extra ? 'invite'` and `posts_trip_idx ((extra->'seg'->>'trip')) WHERE extra ? 'seg'`. The web validates `seg` in `cleanPost` (l.1057) and mobile in `SegInfo.parse` (`core/models.dart`).
