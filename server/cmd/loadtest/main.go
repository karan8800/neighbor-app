// Command loadtest seeds users and posts across Bengaluru, then measures how the API holds up
// under many neighbors refreshing their feed and sending offers at once.
//
//	go run ./cmd/loadtest -db postgres://... -url http://localhost:8081 -users 3000 -posts 2000 -c 100 -d 30s
//
// Run the API with TRUST_PROXY=true so each virtual user gets its own client IP (X-Forwarded-For),
// like real phones would.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/lib/pq"
)

type vuser struct {
	token string
	ip    string
}

func main() {
	dbURL := flag.String("db", os.Getenv("DATABASE_URL"), "database to seed")
	base := flag.String("url", "http://localhost:8081", "API base URL")
	nUsers := flag.Int("users", 3000, "users to seed")
	nPosts := flag.Int("posts", 2000, "open posts to seed")
	conc := flag.Int("c", 100, "concurrent clients")
	dur := flag.Duration("d", 30*time.Second, "test duration")
	writes := flag.Float64("writes", 0.1, "share of requests that are writes (offers, or store orders)")
	scenario := flag.String("scenario", "feed", "feed (posts and offers) or store (store orders, bags and captain jobs; see store.go)")
	allowRemote := flag.Bool("allow-remote-db", false, "allow a database that is not on this machine (it must be disposable: users are deleted)")
	flag.Parse()
	must(checkTarget(*dbURL, *allowRemote))

	db, err := sql.Open("postgres", *dbURL)
	must(err)
	defer db.Close()
	if *scenario == "store" {
		runStore(db, *base, *nUsers, *conc, *dur, *writes)
		return
	}
	users, posts := seed(db, *nUsers, *nPosts)
	fmt.Printf("seeded %d users, %d posts\n", len(users), len(posts))

	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: *conc * 2}}
	var okN, errN, rateN int64
	var mu sync.Mutex
	lat := make([]time.Duration, 0, 200000)
	ctx, cancel := context.WithTimeout(context.Background(), *dur)
	defer cancel()
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < *conc; i++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			r := rand.New(rand.NewSource(seed))
			local := make([]time.Duration, 0, 4096)
			for ctx.Err() == nil {
				u := users[r.Intn(len(users))]
				var req *http.Request
				if r.Float64() < *writes {
					body := []byte(`{"price":0,"eta":0,"note":"load test"}`)
					req, _ = http.NewRequest("PUT", *base+"/v1/posts/"+posts[r.Intn(len(posts))]+"/offer", bytes.NewReader(body))
					req.Header.Set("Content-Type", "application/json")
				} else {
					req, _ = http.NewRequest("GET", *base+"/v1/feed", nil)
				}
				req.Header.Set("Authorization", "Bearer "+u.token)
				req.Header.Set("X-Requested-With", "neighbor")
				req.Header.Set("X-Forwarded-For", u.ip)
				t0 := time.Now()
				res, err := client.Do(req)
				d := time.Since(t0)
				if err != nil {
					atomic.AddInt64(&errN, 1)
					continue
				}
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
				switch {
				case res.StatusCode == 429:
					atomic.AddInt64(&rateN, 1)
				case res.StatusCode < 300 || res.StatusCode == 409 || res.StatusCode == 400 || res.StatusCode == 404:
					// 400/404/409 are expected business answers (own post, Market items take no offers, already taken)
					atomic.AddInt64(&okN, 1)
					local = append(local, d)
				default:
					atomic.AddInt64(&errN, 1)
				}
			}
			mu.Lock()
			lat = append(lat, local...)
			mu.Unlock()
		}(int64(i))
	}
	wg.Wait()
	el := time.Since(start).Seconds()
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	pct := func(p float64) time.Duration {
		if len(lat) == 0 {
			return 0
		}
		return lat[int(float64(len(lat)-1)*p)]
	}
	fmt.Printf("duration %.1fs, clients %d\n", el, *conc)
	fmt.Printf("ok %d (%.0f req/s), rate-limited %d, errors %d\n", okN, float64(okN)/el, rateN, errN)
	fmt.Printf("latency p50 %v  p95 %v  p99 %v  max %v\n", pct(.5).Round(time.Millisecond/10), pct(.95).Round(time.Millisecond/10), pct(.99).Round(time.Millisecond/10), pct(1).Round(time.Millisecond/10))
}

// seed creates users spread over ~25 km of Bengaluru with sessions, plus open posts near them.
func seed(db *sql.DB, nUsers, nPosts int) ([]vuser, []string) {
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `DELETE FROM users WHERE phone LIKE '+9170%'`)
	must(err)
	r := rand.New(rand.NewSource(42))
	users := make([]vuser, 0, nUsers)
	ids := make([]int64, 0, nUsers)
	tx, err := db.BeginTx(ctx, nil)
	must(err)
	for i := 0; i < nUsers; i++ {
		lat, lng := 12.97+(r.Float64()-0.5)*0.22, 77.62+(r.Float64()-0.5)*0.22
		var id int64
		must(tx.QueryRowContext(ctx, `INSERT INTO users (public_id, phone, name, area, loc) VALUES ($1, $2, $3, 'Load', ST_SetSRID(ST_MakePoint($5, $4), 4326)::geography) RETURNING id`,
			"u_lt"+code(i), fmt.Sprintf("+9170%08d", i), fmt.Sprintf("User %d", i), lat, lng).Scan(&id))
		tok := fmt.Sprintf("loadtoken-%d-%d", i, r.Int63())
		sum := sha256.Sum256([]byte(tok))
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 day')`, hex.EncodeToString(sum[:]), id)
		must(err)
		users = append(users, vuser{token: tok, ip: fmt.Sprintf("10.%d.%d.%d", i/65536%256, i/256%256, i%256)})
		ids = append(ids, id)
	}
	posts := make([]string, 0, nPosts)
	kinds := []string{"bike", "food", "rent", "sell"}
	for i := 0; i < nPosts; i++ {
		uid := ids[r.Intn(len(ids))]
		k := kinds[r.Intn(len(kinds))]
		pub := "p_lt" + code(i)
		extra := map[string]string{"bike": `{"toName":"MG Road","toLat":12.9756,"toLng":77.6066,"roadKm":6.4,"rapido":74,"when":"Now"}`,
			"food": `{"plates":1,"until":"Tonight"}`, "rent": `{"dur":"3 hours"}`, "sell": `{"cond":"Good"}`}[k]
		_, err := tx.ExecContext(ctx, `INSERT INTO posts (public_id, user_id, kind, loc, area, title, price, extra, expires_at)
			SELECT $1, $2, $3, loc, 'Load', 'Load test item', 100, $4, now() + interval '1 day' FROM users WHERE id = $2`, pub, uid, k, extra)
		must(err)
		posts = append(posts, pub)
	}
	must(tx.Commit())
	_, _ = db.ExecContext(ctx, `ANALYZE`)
	return users, posts
}

// code makes a 10-letter id in the same alphabet the API uses for public ids.
func code(i int) string {
	const a = "abcdefghijklmnopqrstuvwxyz234567"
	b := make([]byte, 10)
	for k := 9; k >= 0; k-- {
		b[k] = a[i%32]
		i /= 32
	}
	return string(b)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
