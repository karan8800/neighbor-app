package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"net/http"
	"time"

	"github.com/lib/pq"
)

type postRow struct {
	ID          int64
	PublicID    string
	UserID      int64
	OwnerPub    string
	Kind        string
	Status      string
	Lat, Lng    float64
	Area        string
	Title       string
	Details     string
	Price       int
	Extra       postExtra
	HelperID    sql.NullInt64
	HelperPub   sql.NullString
	DealAt      sql.NullTime
	Drop        json.RawMessage
	Rating      sql.NullInt64
	Hidden      bool
	AdminEdited bool
	ExpiresAt   time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (p *postRow) payerID() int64 {
	if p.Kind == "sell" {
		return p.HelperID.Int64
	}
	return p.UserID
}

func (p *postRow) payeeID() int64 {
	if p.Kind == "sell" {
		return p.UserID
	}
	return p.HelperID.Int64
}

func (p *postRow) inDeal() bool {
	return (p.Status == "accepted" || p.Status == "done") && p.HelperID.Valid
}

const postCols = `p.id, p.public_id, p.user_id, o.public_id, p.kind, p.status, ST_Y(p.loc::geometry), ST_X(p.loc::geometry), p.area, p.title, p.details,
	p.price, p.extra, p.helper_id, hu.public_id, p.deal_at, p.drop_info, p.rating, p.hidden, p.admin_edited, p.expires_at, p.created_at, p.updated_at`

const postFrom = ` FROM posts p JOIN users o ON o.id = p.user_id LEFT JOIN users hu ON hu.id = p.helper_id `

func scanPost(sc interface{ Scan(...any) error }) (*postRow, error) {
	p := &postRow{}
	var extra, drop []byte
	err := sc.Scan(&p.ID, &p.PublicID, &p.UserID, &p.OwnerPub, &p.Kind, &p.Status, &p.Lat, &p.Lng, &p.Area, &p.Title, &p.Details,
		&p.Price, &extra, &p.HelperID, &p.HelperPub, &p.DealAt, &drop, &p.Rating, &p.Hidden, &p.AdminEdited, &p.ExpiresAt, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(extra, &p.Extra)
	if len(drop) > 0 && string(drop) != "null" {
		p.Drop = json.RawMessage(drop) // validated when it was written
	}
	return p, nil
}

// loadPost fetches one post by public id; FOR UPDATE locks it inside a transaction.
func loadPost(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, publicID string, forUpdate bool) (*postRow, error) {
	if !publicIDRe.MatchString(publicID) {
		return nil, errNotFound
	}
	sqlq := `SELECT ` + postCols + postFrom + ` WHERE p.public_id = $1`
	if forUpdate {
		sqlq += ` FOR UPDATE OF p`
	}
	p, err := scanPost(q.QueryRowContext(ctx, sqlq, publicID))
	if err == sql.ErrNoRows {
		return nil, errNotFound
	}
	return p, err
}

func loadPostByID(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64) (*postRow, error) {
	p, err := scanPost(q.QueryRowContext(ctx, `SELECT `+postCols+postFrom+` WHERE p.id = $1 FOR UPDATE OF p`, id))
	if err == sql.ErrNoRows {
		return nil, errNotFound
	}
	return p, err
}

// Typed JSON shapes: much faster to encode than maps, and the contract is explicit.
type postExtra struct {
	ToName string   `json:"toName,omitempty"`
	ToLat  *float64 `json:"toLat,omitempty"`
	ToLng  *float64 `json:"toLng,omitempty"`
	RoadKm *float64 `json:"roadKm,omitempty"`
	Rapido *int     `json:"rapido,omitempty"`
	When   string   `json:"when,omitempty"`
	Plates *int     `json:"plates,omitempty"`
	Until  string   `json:"until,omitempty"`
	Dur    string   `json:"dur,omitempty"`
	Need   string   `json:"need,omitempty"`
	Cond   string   `json:"cond,omitempty"`
	// home food listing ("dish") and orders placed from one
	Items    []dishItem `json:"items,omitempty"`
	Photos   []string   `json:"photos,omitempty"`
	CookedAt int64      `json:"cookedAt,omitempty"`
	Veg      string     `json:"veg,omitempty"`
	Pickup   *bool      `json:"pickup,omitempty"`
	Delivery *bool      `json:"delivery,omitempty"`
	Avail    string     `json:"avail,omitempty"`
	FromDish string     `json:"fromDish,omitempty"`
	Mode     string     `json:"mode,omitempty"`
	// marketplace listing ("sell")
	Cat       string   `json:"cat,omitempty"`
	Age       string   `json:"age,omitempty"`
	Neg       *bool    `json:"neg,omitempty"`
	Thumbs    []string `json:"thumbs,omitempty"`
	Bill      string   `json:"bill,omitempty"`    // shown only to the seller, the buyer and neighbors who asked
	BillPDF   bool     `json:"billPdf,omitempty"` // the bill is a PDF (otherwise a photo)
	Was       int      `json:"was,omitempty"`     // the price before a price drop
	RenewedAt int64    `json:"renewedAt,omitempty"`
	// segmented ride leg (a bike post): the plan it belongs to, and who still has to say yes
	Seg    *segInfo `json:"seg,omitempty"`
	Invite string   `json:"invite,omitempty"`
}

type dishItem struct {
	Name  string `json:"name"`
	Price int    `json:"price"`
	Left  int    `json:"left"`          // portions still available (listing)
	Qty   int    `json:"qty,omitempty"` // portions ordered (order)
}

type offerJSON struct {
	Price int    `json:"price"`
	Eta   int    `json:"eta"`
	Note  string `json:"note"`
	At    int64  `json:"at"`
}

type threadJSON struct {
	T  string `json:"t"`
	At int64  `json:"at"`
	By string `json:"by"`
}

type trackJSON struct {
	S    string `json:"s"`
	Note string `json:"note"`
	Eta  int    `json:"eta"`
	Img  string `json:"img"`
	At   int64  `json:"at"`
}

type payJSON struct {
	Method string `json:"method"`
	State  string `json:"state"`
	Amount int    `json:"amount"`
	Ref    string `json:"ref"`
	Fee    int    `json:"fee"`
	At     int64  `json:"at"`
	// FeePaid: the earner says they paid the app fee for this order
	FeePaid bool `json:"feePaid"`
}

type ratingJSON struct {
	Stars int64 `json:"stars"`
}

type postJSON struct {
	internalID  int64                 // database id, never serialised; search uses it to restore its ranking
	ID          string                `json:"id"`
	Kind        string                `json:"kind"`
	By          string                `json:"by"`
	Lat         float64               `json:"lat"`
	Lng         float64               `json:"lng"`
	At          int64                 `json:"at"`
	Status      string                `json:"status"`
	Area        string                `json:"area"`
	Title       string                `json:"title"`
	Details     string                `json:"details"`
	Price       int                   `json:"price"`
	AdminEdited bool                  `json:"adminEdited"`
	DealAt      int64                 `json:"dealAt"`
	Helper      *string               `json:"helper"`
	Offers      map[string]offerJSON  `json:"offers"`
	OfferCount  int                   `json:"offerCount"`
	Threads     map[string]threadJSON `json:"threads"`
	Track       []trackJSON           `json:"track"`
	Pay         *payJSON              `json:"pay"`
	Rating      *ratingJSON           `json:"rating"`
	Drop        json.RawMessage       `json:"drop"`
	MyDrop      json.RawMessage       `json:"myDrop,omitempty"`
	ExpiresAt   int64                 `json:"expiresAt"`
	Hidden      *bool                 `json:"hidden,omitempty"`
	HasBill     bool                  `json:"hasBill,omitempty"`
	postExtra
}

type repJSON struct {
	N   int      `json:"n"`
	Avg *float64 `json:"avg"`
}

type personJSON struct {
	Nick   string             `json:"nick"`
	Area   string             `json:"area"`
	Lat    *float64           `json:"lat"`
	Lng    *float64           `json:"lng"`
	UPI    string             `json:"upi"`
	Rep    map[string]repJSON `json:"rep"`
	Paused *bool              `json:"paused,omitempty"`
	// PayOnline: this person can be paid online (Razorpay payout account is ready)
	PayOnline bool `json:"payOnline,omitempty"`
}

type msgJSON struct {
	ID   int64    `json:"id"`
	By   string   `json:"by"`
	T    string   `json:"t"`
	At   int64    `json:"at"`
	Post string   `json:"post,omitempty"`
	A    *attJSON `json:"a,omitempty"` // a photo, PDF or voice note sent with the message
}

type earningsJSON struct {
	Online   int `json:"online"`
	Cash     int `json:"cash"`
	Fees     int `json:"fees"`
	Count    int `json:"count"`
	Claimed  int `json:"claimed"`
	Verified int `json:"verified"`
}

func (a *App) earnings(ctx context.Context, uid int64) (earningsJSON, error) {
	var e earningsJSON
	err := a.queryRow(ctx, `
		SELECT COALESCE(SUM(amount) FILTER (WHERE method IN ('upi', 'razorpay')), 0), COALESCE(SUM(amount) FILTER (WHERE method = 'cash'), 0),
		       COALESCE(SUM(fee), 0), COUNT(*),
		       (SELECT dues_claimed FROM users WHERE id = $1), (SELECT dues_verified FROM users WHERE id = $1)
		FROM payments WHERE payee_id = $1 AND state = 'confirmed'`, uid).Scan(&e.Online, &e.Cash, &e.Fees, &e.Count, &e.Claimed, &e.Verified)
	return e, err
}

type appConfig struct {
	AdminName string
	Notice    string
	FeePct    float64
	AdminUPI  string
}

// config is read on every feed; it changes rarely, so it is cached for a few seconds.
// Payment fees read it fresh (configFresh) so a changed commission applies immediately.
func (a *App) config(ctx context.Context) (appConfig, error) {
	a.cache.Lock()
	defer a.cache.Unlock()
	if time.Since(a.cache.at) < 5*time.Second {
		return a.cache.cfg, nil
	}
	c, err := a.configFresh(ctx)
	if err != nil {
		return c, err
	}
	admins, err := a.adminPublicIDsFresh(ctx)
	if err != nil {
		return c, err
	}
	a.cache.cfg, a.cache.admins, a.cache.at = c, admins, time.Now()
	return c, nil
}

func (a *App) configFresh(ctx context.Context) (appConfig, error) {
	return readConfig(ctx, a.db)
}

// Payment transactions must reuse their connection when reading commission settings.
func readConfig(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (appConfig, error) {
	var c appConfig
	err := q.QueryRowContext(ctx, `SELECT admin_name, notice, fee_pct, admin_upi FROM app_config WHERE id = 1`).Scan(&c.AdminName, &c.Notice, &c.FeePct, &c.AdminUPI)
	return c, err
}

func (a *App) invalidateConfig() { a.cache.Lock(); a.cache.at = time.Time{}; a.cache.Unlock() }

func (a *App) adminPublicIDs(ctx context.Context) ([]string, error) {
	if _, err := a.config(ctx); err != nil {
		return nil, err
	}
	a.cache.Lock()
	defer a.cache.Unlock()
	return a.cache.admins, nil
}

// feePctNow: commission applies only while the admin has a UPI ID saved.
func (c appConfig) feePctNow() float64 {
	if c.AdminUPI == "" {
		return 0
	}
	return c.FeePct
}

func (a *App) adminPublicIDsFresh(ctx context.Context) ([]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT public_id FROM users WHERE role = 'admin'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		ids = append(ids, s)
	}
	return ids, rows.Err()
}

// GET /v1/feed: everything one person needs, already filtered to what they may see.
func (a *App) feed(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	near := effectiveNearby(u)
	var lat, lng any
	if near.Lat.Valid && near.Lng.Valid {
		lat, lng = near.Lat.Float64, near.Lng.Float64
	}
	rows, err := a.query(ctx, `
		(SELECT p.id FROM posts p JOIN users o ON o.id = p.user_id
		  WHERE $2::float8 IS NOT NULL AND p.status = 'open' AND NOT p.hidden AND p.expires_at > now() AND p.user_id <> $1 AND NOT o.paused AND NOT (p.extra ? 'seg')
		    AND ST_DWithin(p.loc, ST_SetSRID(ST_MakePoint($3::float8, $2::float8), 4326)::geography, 3000, false)
		  ORDER BY p.created_at DESC LIMIT 300)
		UNION (SELECT id FROM posts WHERE user_id = $1 AND status <> 'closed' AND (status <> 'done' OR updated_at > now() - interval '7 days') ORDER BY created_at DESC LIMIT 100)
		UNION (SELECT id FROM posts WHERE helper_id = $1 AND status IN ('accepted', 'done') AND updated_at > now() - interval '7 days' LIMIT 100)
		UNION (SELECT o.post_id FROM offers o JOIN posts p ON p.id = o.post_id WHERE o.user_id = $1 AND p.status = 'open' LIMIT 100)
		UNION (SELECT DISTINCT post_id FROM messages WHERE helper_id = $1 AND created_at > now() - interval '30 days' LIMIT 100)
		UNION (SELECT id FROM posts WHERE status = 'open' AND extra ? 'invite' AND extra->>'invite' = $4 LIMIT 50)`,
		u.ID, lat, lng, u.PublicID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	out, err := a.buildPosts(ctx, u, ids, false)
	if err != nil {
		return err
	}
	cfg, err := a.config(ctx)
	if err != nil {
		return err
	}
	e, err := a.earnings(ctx, u.ID)
	if err != nil {
		return err
	}
	admins, err := a.adminPublicIDs(ctx)
	if err != nil {
		return err
	}
	// the viewer's requests that just ran out of time, so the page can say so
	recent := []string{}
	erows, err := a.query(ctx, `SELECT public_id FROM posts WHERE user_id = $1 AND expired_at > now() - interval '10 minutes' ORDER BY expired_at DESC LIMIT 10`, u.ID)
	if err != nil {
		return err
	}
	for erows.Next() {
		var id string
		if erows.Scan(&id) == nil {
			recent = append(recent, id)
		}
	}
	erows.Close()
	out["expiredRecent"] = recent
	out["me"] = meJSON(u)
	out["earnings"] = e
	out["admins"] = admins
	out["config"] = map[string]any{"adminName": cfg.AdminName, "notice": cfg.Notice, "feeNow": cfg.feePctNow(), "fee": cfg.FeePct, "adminUpi": cfg.AdminUPI, "online": a.rzpOn(),
		"food": a.serviceOn(r.Context(), "food")} // the app shows the food screens only while the switch is on
	out["serverTime"] = time.Now().UnixMilli()
	return ok(w, out)
}

// buildPosts loads posts plus offers, cooking steps, payments, chat summaries and the people in them,
// then strips whatever the viewer isn't allowed to see. Admin UPI disclosure
// requires the contact capability; ordinary feeds use the payment relationship.
func (a *App) buildPosts(ctx context.Context, viewer *user, ids []int64, adminView bool) (map[string]any, error) {
	result := map[string]any{"posts": []postJSON{}, "people": map[string]*personJSON{}}
	if len(ids) == 0 {
		return result, nil
	}
	arr := pq.Array(ids)
	rows, err := a.query(ctx, `SELECT `+postCols+postFrom+` WHERE p.id = ANY($1) AND ($2 OR NOT p.hidden) ORDER BY p.created_at DESC`, arr, adminView)
	if err != nil {
		return nil, err
	}
	posts := []*postRow{}
	var extraPubs []string
	byID := map[int64]*postRow{}
	people := map[int64]string{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		posts = append(posts, p)
		byID[p.ID] = p
		people[p.UserID] = p.OwnerPub
		if p.HelperID.Valid {
			people[p.HelperID.Int64] = p.HelperPub.String
		}
		if p.Extra.Seg != nil {
			extraPubs = append(extraPubs, p.Extra.Seg.Driver, p.Extra.Invite)
		}
	}
	rows.Close()
	if len(extraPubs) > 0 { // riders and passengers named on segmented-ride legs
		rows, err = a.query(ctx, `SELECT id, public_id FROM users WHERE public_id = ANY($1)`, pq.Array(extraPubs))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var pub string
			if rows.Scan(&id, &pub) == nil {
				people[id] = pub
			}
		}
		rows.Close()
	}

	type offer struct {
		uid   int64
		pub   string
		price int
		eta   int
		note  string
		at    time.Time
	}
	offers := map[int64][]offer{}
	rows, err = a.query(ctx, `SELECT o.post_id, o.user_id, u.public_id, o.price, o.eta_min, o.note, o.created_at FROM offers o JOIN users u ON u.id = o.user_id WHERE o.post_id = ANY($1) AND NOT u.paused`, arr)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pid int64
		var o offer
		if err := rows.Scan(&pid, &o.uid, &o.pub, &o.price, &o.eta, &o.note, &o.at); err != nil {
			rows.Close()
			return nil, err
		}
		offers[pid] = append(offers[pid], o)
	}
	rows.Close()

	tracks := map[int64][]trackJSON{}
	rows, err = a.query(ctx, `SELECT post_id, stage, note, eta_min, photo, created_at FROM track_updates WHERE post_id = ANY($1) ORDER BY created_at`, arr)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pid int64
		var stage, note, photo string
		var eta int
		var at time.Time
		if err := rows.Scan(&pid, &stage, &note, &eta, &photo, &at); err != nil {
			rows.Close()
			return nil, err
		}
		tracks[pid] = append(tracks[pid], trackJSON{S: stage, Note: note, Eta: eta, Img: photo, At: ms(at)})
	}
	rows.Close()

	pays := map[int64]*payJSON{}
	rows, err = a.query(ctx, `SELECT post_id, method, state, amount, ref, fee, COALESCE(confirmed_at, paid_at, updated_at), fee_paid_at IS NOT NULL FROM payments WHERE post_id = ANY($1)`, arr)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pid int64
		var method, state, ref string
		var amount, fee int
		var at time.Time
		var feePaid bool
		if err := rows.Scan(&pid, &method, &state, &amount, &ref, &fee, &at, &feePaid); err != nil {
			rows.Close()
			return nil, err
		}
		pays[pid] = &payJSON{Method: method, State: state, Amount: amount, Ref: ref, Fee: fee, At: ms(at), FeePaid: feePaid}
	}
	rows.Close()

	threads := map[int64]map[string]threadJSON{}
	tq := `SELECT DISTINCT ON (m.post_id, m.helper_id) m.post_id, m.helper_id, hu.public_id, su.public_id, m.body, m.created_at, COALESCE(up.mime, ''), COALESCE(up.dur_s, 0)
		FROM messages m JOIN users hu ON hu.id = m.helper_id JOIN users su ON su.id = m.sender_id JOIN posts p ON p.id = m.post_id LEFT JOIN uploads up ON up.id = m.att
		WHERE m.post_id = ANY($1) AND ($3 OR p.user_id = $2 OR m.helper_id = $2) ORDER BY m.post_id, m.helper_id, m.id DESC`
	rows, err = a.query(ctx, tq, arr, viewer.ID, adminView)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pid, hid int64
		var hpub, spub, body, attMime string
		var at time.Time
		var dur int
		if err := rows.Scan(&pid, &hid, &hpub, &spub, &body, &at, &attMime, &dur); err != nil {
			rows.Close()
			return nil, err
		}
		if threads[pid] == nil {
			threads[pid] = map[string]threadJSON{}
		}
		t := body
		if attMime != "" {
			t = attLabel(attMime, dur, body)
		}
		if r := []rune(t); len(r) > 140 {
			t = string(r[:140])
		}
		threads[pid][hpub] = threadJSON{T: t, At: ms(at), By: spub}
		people[hid] = hpub
	}
	rows.Close()

	list := make([]postJSON, 0, len(posts))
	upiFor := map[int64]bool{} // whose UPI ID the viewer needs (people they have to pay)
	for _, p := range posts {
		mine, isHelper := p.UserID == viewer.ID, p.HelperID.Valid && p.HelperID.Int64 == viewer.ID
		party := mine || isHelper || adminView
		j := postJSON{internalID: p.ID, ID: p.PublicID, Kind: p.Kind, By: p.OwnerPub, Lat: round5(p.Lat), Lng: round5(p.Lng), At: ms(p.CreatedAt),
			Status: p.Status, Area: p.Area, Title: p.Title, Details: p.Details, Price: p.Price, AdminEdited: p.AdminEdited,
			Offers: map[string]offerJSON{}, Threads: map[string]threadJSON{}, Track: []trackJSON{}, ExpiresAt: ms(p.ExpiresAt),
			Drop: json.RawMessage("null"), postExtra: p.Extra}
		if adminView {
			h := p.Hidden
			j.Hidden = &h
		}
		if p.HelperID.Valid {
			hp := p.HelperPub.String
			j.Helper = &hp
		}
		if p.DealAt.Valid {
			j.DealAt = ms(p.DealAt.Time)
		}
		if p.Rating.Valid {
			j.Rating = &ratingJSON{Stars: p.Rating.Int64}
		}
		for _, o := range offers[p.ID] {
			j.OfferCount++
			if mine || adminView || o.uid == viewer.ID || (p.HelperID.Valid && o.uid == p.HelperID.Int64 && party) {
				j.Offers[o.pub] = offerJSON{Price: o.price, Eta: o.eta, Note: o.note, At: ms(o.at)}
				people[o.uid] = o.pub
			}
		}
		if t := threads[p.ID]; t != nil {
			j.Threads = t
		}
		if p.Extra.Bill != "" { // the bill opens for people who already asked about the item
			j.HasBill = true
			asked := party
			for _, o := range offers[p.ID] {
				asked = asked || o.uid == viewer.ID
			}
			if _, talked := threads[p.ID][viewer.PublicID]; talked {
				asked = true
			}
			if !asked {
				j.Bill, j.BillPDF = "", false
			}
		}
		if party && tracks[p.ID] != nil {
			j.Track = tracks[p.ID]
		}
		if party && p.Drop != nil && (mine || adminView || p.inDeal()) {
			if p.inDeal() {
				j.Drop = p.Drop
			} else {
				j.MyDrop = p.Drop // the poster's private delivery details before a cook is chosen
			}
		}
		if p.inDeal() && (viewer.ID == p.payerID() || viewer.ID == p.payeeID() || adminView) {
			j.Pay = pays[p.ID]
			if viewer.ID == p.payerID() {
				upiFor[p.payeeID()] = true
			}
		}
		list = append(list, j)
	}
	result["posts"] = list

	// people: names, coarse areas, reputation; UPI only for people the viewer must pay
	pids := make([]int64, 0, len(people))
	for id := range people {
		pids = append(pids, id)
	}
	rows, err = a.query(ctx, `SELECT id, public_id, name, area, ST_Y(loc::geometry), ST_X(loc::geometry), upi, role, paused, rzp_account, rzp_status FROM users WHERE id = ANY($1)`, pq.Array(pids))
	if err != nil {
		return nil, err
	}
	pm := map[string]*personJSON{}
	pubByID := map[int64]string{}
	for rows.Next() {
		var id int64
		var pub, name, area, upi, role, rzpAcc, rzpStatus string
		var la, ln sql.NullFloat64
		var paused bool
		if err := rows.Scan(&id, &pub, &name, &area, &la, &ln, &upi, &role, &paused, &rzpAcc, &rzpStatus); err != nil {
			rows.Close()
			return nil, err
		}
		pj := &personJSON{Nick: name, Area: area, Rep: map[string]repJSON{}, PayOnline: a.rzpOn() && rzpReady(rzpAcc, rzpStatus)}
		if la.Valid && ln.Valid {
			lt, lg := math.Round(la.Float64*1000)/1000, math.Round(ln.Float64*1000)/1000
			pj.Lat, pj.Lng = &lt, &lg
		}
		if (!adminView && upiFor[id]) || (adminView && a.hasAdminPermission(viewer, "view_contacts")) {
			pj.UPI = upi
		}
		if adminView {
			pz := paused
			pj.Paused = &pz
		}
		pm[pub] = pj
		pubByID[id] = pub
	}
	rows.Close()
	rows, err = a.query(ctx, `SELECT helper_id, kind, COUNT(*), AVG(rating) FROM posts WHERE status = 'done' AND helper_id = ANY($1) GROUP BY helper_id, kind`, pq.Array(pids))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var kind string
		var n int
		var avg sql.NullFloat64
		if err := rows.Scan(&id, &kind, &n, &avg); err != nil {
			rows.Close()
			return nil, err
		}
		if pj, ok := pm[pubByID[id]]; ok {
			entry := repJSON{N: n}
			if avg.Valid {
				v := math.Round(avg.Float64*10) / 10
				entry.Avg = &v
			}
			pj.Rep[kind] = entry
		}
	}
	rows.Close()
	result["people"] = pm
	return result, nil
}

func round5(f float64) float64 { return math.Round(f*1e5) / 1e5 }
