package main

// The "store" scenario (Phase 2): thousands of customers near one NeighborDoor store browse, search, quote and
// order; then every shop packs its bags while many captains race for the same jobs, pick up with the shop codes
// and deliver with the customer's OTP. At the end the database is checked: every order delivered or cancelled,
// no captain with two jobs, and the ledger matches the orders exactly.
//
//	go run ./cmd/loadtest -scenario store -db postgres://... -url http://localhost:8089 -users 3000 -c 150 -d 30s
//
// Only for a disposable database: it seeds rows it never deletes (store history is append-only).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

type storeWorld struct {
	customers, shops, captains []vuser
	items                      []string
	names                      []string
}

type stat struct {
	mu   sync.Mutex
	lat  map[string][]time.Duration
	code map[string]map[int]int
	err  int64
}

func newStat() *stat { return &stat{lat: map[string][]time.Duration{}, code: map[string]map[int]int{}} }

func (s *stat) add(name string, code int, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.code[name] == nil {
		s.code[name] = map[int]int{}
	}
	s.code[name][code]++
	if code < 500 {
		s.lat[name] = append(s.lat[name], d)
	}
}

func (s *stat) print(title string, el float64) {
	fmt.Printf("\n== %s (%.1fs)\n", title, el)
	names := make([]string, 0, len(s.code))
	for n := range s.code {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		l := s.lat[n]
		sort.Slice(l, func(i, j int) bool { return l[i] < l[j] })
		pct := func(p float64) time.Duration {
			if len(l) == 0 {
				return 0
			}
			return l[int(float64(len(l)-1)*p)].Round(time.Millisecond / 10)
		}
		total := 0
		for _, c := range s.code[n] {
			total += c
		}
		fmt.Printf("%-22s %6d req (%5.0f/s)  p50 %-8v p95 %-8v p99 %-8v codes %v\n", n, total, float64(total)/el, pct(.5), pct(.95), pct(.99), s.code[n])
	}
	if s.err > 0 {
		fmt.Printf("transport errors: %d\n", s.err)
	}
}

type caller struct {
	base   string
	client *http.Client
	st     *stat
}

func (c *caller) do(u vuser, name, method, path string, body any) (int, map[string]any) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+"/v1"+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+u.token)
	req.Header.Set("X-Requested-With", "neighbor")
	req.Header.Set("X-Forwarded-For", u.ip)
	t0 := time.Now()
	res, err := c.client.Do(req)
	d := time.Since(t0)
	if err != nil {
		atomic.AddInt64(&c.st.err, 1)
		return 0, nil
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	c.st.add(name, res.StatusCode, d)
	return res.StatusCode, out
}

const (
	centreLat, centreLng = 12.9121, 77.6446
	maxOrders            = 600 // what 20 shops can pack inside their bag rate limit in a few minutes
)

func storeSeed(db *sql.DB, nUsers, nShops, nItems, nCaptains int) storeWorld {
	ctx := context.Background()
	run := int(time.Now().Unix() % 90)
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	w := storeWorld{}
	tx, err := db.BeginTx(ctx, nil)
	must(err)
	n := 0
	person := func(mode string, lat, lng float64) (int64, vuser) {
		n++
		var id int64
		must(tx.QueryRowContext(ctx, `INSERT INTO users (public_id, phone, name, area, loc) VALUES ($1, $2, $3, 'Load', ST_SetSRID(ST_MakePoint($5, $4), 4326)::geography) RETURNING id`,
			fmt.Sprintf("u_s%02d%s", run, code(n)), fmt.Sprintf("+917%02d%07d", 10+run, n), fmt.Sprintf("Load %d", n), lat, lng).Scan(&id))
		tok := fmt.Sprintf("storeload-%d-%d-%d", run, n, r.Int63())
		sum := sha256.Sum256([]byte(tok))
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at, mode) VALUES ($1, $2, now() + interval '1 day', $3)`, hex.EncodeToString(sum[:]), id, mode)
		must(err)
		return id, vuser{token: tok, ip: fmt.Sprintf("10.%d.%d.%d", 100+n/65536%100, n/256%256, n%256)}
	}
	var storeID int64
	must(tx.QueryRowContext(ctx, `INSERT INTO stores (name, area, loc, serve_m) VALUES ($1, 'Load', ST_SetSRID(ST_MakePoint($3, $2), 4326)::geography, 5000) RETURNING id`,
		fmt.Sprintf("Load store %d", run), centreLat, centreLng).Scan(&storeID))
	shopIDs := make([]int64, 0, nShops)
	for i := 0; i < nShops; i++ {
		lat, lng := centreLat+(r.Float64()-0.5)*0.004, centreLng+(r.Float64()-0.5)*0.004
		uid, u := person("shop", lat, lng)
		var sid int64
		must(tx.QueryRowContext(ctx, `INSERT INTO shops (public_id, owner_id, name, category, area, address, loc, shop_type, store_id)
			VALUES ($1, $2, $3, 'grocery', 'Load', 'Load market', ST_SetSRID(ST_MakePoint($5, $4), 4326)::geography, 'G', $6) RETURNING id`,
			fmt.Sprintf("s_s%02d%s", run, code(i)), uid, fmt.Sprintf("Load shop %d", i), lat, lng, storeID).Scan(&sid))
		shopIDs = append(shopIDs, sid)
		w.shops = append(w.shops, u)
	}
	words := []string{"Atta", "Rice", "Dal", "Salt", "Sugar", "Tea", "Oil", "Milk", "Butter", "Biscuits", "Soap", "Ghee"}
	for i := 0; i < nItems; i++ {
		name := fmt.Sprintf("%s %d", words[i%len(words)], i)
		pub := "c_" + code(run) + code(i)[4:]
		price := 20 + r.Intn(400)
		var cid int64
		must(tx.QueryRowContext(ctx, `INSERT INTO catalog_items (public_id, name, category, unit, price, shop_price, search_key)
			VALUES ($1, $2, 'grocery', '1 pc', $3, $4, lower($2)) RETURNING id`, pub, name, price, price*9/10).Scan(&cid))
		w.items = append(w.items, pub)
		w.names = append(w.names, name)
		// each item is at two shops; one item in five has tracked stock, so stock locks are exercised
		var stock any
		if i%5 == 0 {
			stock = 400
		}
		for k, sid := range []int64{shopIDs[i%nShops], shopIDs[(i+1)%nShops]} {
			_, err := tx.ExecContext(ctx, `INSERT INTO products (public_id, shop_id, name, category, unit, price, catalog_id, shop_price, stock, search_key)
				VALUES ($1, $2, $3, 'grocery', '1 pc', $4, $5, $6, $7, lower($3))`, "g_"+code(run)+code(i*2 + k)[4:], sid, name, price, cid, price*9/10, stock)
			must(err)
		}
	}
	for i := 0; i < nCaptains; i++ {
		lat, lng := centreLat+(r.Float64()-0.5)*0.02, centreLng+(r.Float64()-0.5)*0.02
		uid, u := person("captain", lat, lng)
		_, err := tx.ExecContext(ctx, `INSERT INTO captains (user_id, status, vehicle, number, online, loc, loc_at, approved_at)
			VALUES ($1, 'approved', 'bike', nextval('captain_no'), true, ST_SetSRID(ST_MakePoint($3, $2), 4326)::geography, now(), now())`, uid, lat, lng)
		must(err)
		w.captains = append(w.captains, u)
	}
	for i := 0; i < nUsers; i++ {
		_, u := person("customer", centreLat+(r.Float64()-0.5)*0.06, centreLng+(r.Float64()-0.5)*0.06)
		w.customers = append(w.customers, u)
	}
	must(tx.Commit())
	_, _ = db.ExecContext(ctx, `ANALYZE`)
	return w
}

func runStore(db *sql.DB, base string, nUsers, conc int, dur time.Duration, writes float64) {
	w := storeSeed(db, nUsers, 20, 60, 80)
	fmt.Printf("seeded 1 store, %d shops, %d catalogue items, %d captains, %d customers\n", len(w.shops), len(w.items), len(w.captains), len(w.customers))
	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: conc * 2}}

	// ---- phase 1: customers browse, search, quote and order ----
	c := &caller{base: base, client: client, st: newStat()}
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()
	var placed int64
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < conc; i++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			r := rand.New(rand.NewSource(seed))
			for ctx.Err() == nil {
				u := w.customers[r.Intn(len(w.customers))]
				pt := fmt.Sprintf("lat=%.5f&lng=%.5f", centreLat+(r.Float64()-0.5)*0.05, centreLng+(r.Float64()-0.5)*0.05)
				x := r.Float64()
				switch {
				case x < writes && atomic.LoadInt64(&placed) < maxOrders:
					lines := []map[string]any{}
					for _, k := range r.Perm(len(w.items))[:1+r.Intn(4)] {
						lines = append(lines, map[string]any{"item": w.items[k], "qty": 1 + r.Intn(3)})
					}
					pay := "cash"
					if r.Intn(3) == 0 {
						pay = "upi"
					}
					code, _ := c.do(u, "POST /store/orders", "POST", "/store/orders", map[string]any{"items": lines, "payment": pay, "address": "Flat 1, Load Apartments",
						"lat": centreLat + (r.Float64()-0.5)*0.03, "lng": centreLng + (r.Float64()-0.5)*0.03})
					if code == 200 {
						atomic.AddInt64(&placed, 1)
					}
				case x < writes+0.2:
					lines := []map[string]any{}
					for _, k := range r.Perm(len(w.items))[:1+r.Intn(5)] {
						lines = append(lines, map[string]any{"item": w.items[k], "qty": 1 + r.Intn(3)})
					}
					c.do(u, "POST /store/quote", "POST", "/store/quote", map[string]any{"items": lines, "lat": centreLat, "lng": centreLng})
				case x < writes+0.4:
					q := w.names[r.Intn(len(w.names))][:3]
					c.do(u, "GET /store?q", "GET", "/store?q="+q+"&"+pt, nil)
				default:
					c.do(u, "GET /store", "GET", "/store?"+pt, nil)
				}
			}
		}(int64(i) + time.Now().UnixNano())
	}
	wg.Wait()
	c.st.print(fmt.Sprintf("customers: %d clients, %d orders placed", conc, placed), time.Since(start).Seconds())

	// ---- phase 2: shops pack, captains race for jobs, pick up and deliver ----
	f := &caller{base: base, client: client, st: newStat()}
	fctx, fcancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer fcancel()
	var open int64 = 1
	start = time.Now()
	for _, s := range w.shops {
		wg.Add(1)
		go func(u vuser) {
			defer wg.Done()
			for fctx.Err() == nil && atomic.LoadInt64(&open) > 0 {
				_, out := f.do(u, "GET /me/shop/bags", "GET", "/me/shop/bags", nil)
				packed := 0
				for _, b := range asList(out["items"]) {
					if m, _ := b.(map[string]any); m != nil && m["status"] == "placed" {
						if code, _ := f.do(u, "POST bag packed", "POST", "/me/shop/bags/"+fmt.Sprint(m["order"]), map[string]any{"action": "packed"}); code == 429 {
							time.Sleep(time.Second)
						}
						packed++
					}
				}
				if packed == 0 {
					time.Sleep(300 * time.Millisecond)
				}
			}
		}(s)
	}
	for _, cp := range w.captains {
		wg.Add(1)
		go func(u vuser) {
			defer wg.Done()
			for fctx.Err() == nil && atomic.LoadInt64(&open) > 0 {
				_, out := f.do(u, "GET /me/captain/jobs", "GET", "/me/captain/jobs", nil)
				if a, _ := out["active"].(map[string]any); a != nil {
					id, ref := fmt.Sprint(a["id"]), fmt.Sprint(a["order"])
					if a["status"] == "assigned" {
						for _, b := range asList(a["bags"]) {
							m, _ := b.(map[string]any)
							if m == nil || m["status"] != "packed" {
								continue
							}
							var pc string
							_ = db.QueryRow(`SELECT b.pickup_code FROM store_bags b JOIN shops s ON s.id = b.shop_id JOIN store_orders o ON o.id = b.order_id
								WHERE 'ND-' || o.number = $1 AND s.shop_type || '-' || s.shop_no = $2`, ref, m["shopCode"]).Scan(&pc)
							f.do(u, "POST job pickup", "POST", "/me/captain/jobs/"+id, map[string]any{"action": "pickup", "shop": m["shopCode"], "code": pc})
						}
					} else if a["status"] == "picked" {
						var otp string
						_ = db.QueryRow(`SELECT delivery_otp FROM store_orders WHERE 'ND-' || number = $1`, ref).Scan(&otp)
						f.do(u, "POST job deliver", "POST", "/me/captain/jobs/"+id, map[string]any{"action": "deliver", "otp": otp})
					}
					time.Sleep(200 * time.Millisecond)
					continue
				}
				offers := asList(out["offers"])
				if len(offers) == 0 {
					time.Sleep(300 * time.Millisecond)
					continue
				}
				// captains tap one of the top offers, so several often race for the same job: the server must give it to one
				if m, _ := offers[rand.Intn(min(len(offers), 4))].(map[string]any); m != nil {
					if code, _ := f.do(u, "POST job accept", "POST", "/me/captain/jobs/"+fmt.Sprint(m["id"]), map[string]any{"action": "accept"}); code == 429 {
						time.Sleep(time.Second)
					}
				}
			}
		}(cp)
	}
	go func() {
		for fctx.Err() == nil {
			var n int64
			_ = db.QueryRow(`SELECT count(*) FROM store_orders WHERE closed_at IS NULL`).Scan(&n)
			atomic.StoreInt64(&open, n)
			if n == 0 {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
	}()
	wg.Wait()
	f.st.print("fulfilment: 20 shops, 80 captains", time.Since(start).Seconds())

	// ---- invariants ----
	check := func(name, q string, want int64) {
		var got int64
		must(db.QueryRow(q).Scan(&got))
		mark := "ok  "
		if got != want {
			mark = "FAIL"
		}
		fmt.Printf("%s %-62s %d (want %d)\n", mark, name, got, want)
	}
	fmt.Println()
	check("orders still open", `SELECT count(*) FROM store_orders WHERE closed_at IS NULL`, 0)
	check("orders not delivered and not cancelled", `SELECT count(*) FROM store_orders WHERE status NOT IN ('delivered', 'cancelled')`, 0)
	check("captains holding more than one job", `SELECT count(*) FROM (SELECT captain_id FROM delivery_jobs WHERE status IN ('assigned','picked') GROUP BY 1 HAVING count(*) > 1) x`, 0)
	check("delivered orders without exactly one rider_fee row", `SELECT count(*) FROM store_orders o WHERE o.status = 'delivered' AND o.rider_fee > 0
		AND (SELECT count(*) FROM store_ledger l WHERE l.order_id = o.id AND l.kind = 'rider_fee') <> 1`, 0)
	check("delivered orders whose shop_share rows ≠ shops_share", `SELECT count(*) FROM store_orders o WHERE o.status = 'delivered'
		AND (SELECT COALESCE(sum(amount), 0) FROM store_ledger l WHERE l.order_id = o.id AND l.kind = 'shop_share') <> o.shops_share`, 0)
	check("cash orders delivered without cash_collected = −total", `SELECT count(*) FROM store_orders o WHERE o.status = 'delivered' AND o.payment_method = 'cash'
		AND (SELECT COALESCE(sum(amount), 0) FROM store_ledger l WHERE l.order_id = o.id AND l.kind = 'cash_collected') <> -o.total`, 0)
	check("ledger rows for cancelled orders", `SELECT count(*) FROM store_ledger l JOIN store_orders o ON o.id = l.order_id WHERE o.status = 'cancelled'`, 0)
	check("orders whose money does not add up", `SELECT count(*) FROM store_orders WHERE total <> subtotal + delivery_fee OR subtotal <> shops_share + margin`, 0)
	check("tracked stock below zero", `SELECT count(*) FROM products WHERE stock < 0`, 0)
	var delivered, cancelled int64
	_ = db.QueryRow(`SELECT count(*) FILTER (WHERE status = 'delivered'), count(*) FILTER (WHERE status = 'cancelled') FROM store_orders`).Scan(&delivered, &cancelled)
	fmt.Printf("delivered %d, cancelled %d\n", delivered, cancelled)
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}
