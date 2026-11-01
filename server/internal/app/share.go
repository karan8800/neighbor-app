package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Sharing: a public preview page at /s/{id} that WhatsApp and other apps show as a card, with a link
// into the website and the Android app download. Market items and ready home food can be shared by
// anyone; requests (food, ride, rent) and driver trips only by their owner, through a link with a key.
// The page never shows a phone number, exact location, delivery details or full name.

var shareIST = time.FixedZone("IST", 5*3600+1800)

// shareMode says whether a post can be shared at all, and whether only its owner may share it.
func shareMode(p *postRow) (shareable, ownerOnly bool) {
	if p.Extra.FromDish != "" || p.Extra.Seg != nil { // a food order or a booked ride leg is private
		return false, false
	}
	switch p.Kind {
	case "sell", "dish":
		return true, false
	case "food", "rent", "bike":
		return true, true
	}
	return false, false
}

func (a *App) shareKey(publicID string) string {
	m := hmac.New(sha256.New, []byte(a.cfg.OTPPepper))
	fmt.Fprintf(m, "share|%s", publicID)
	return hex.EncodeToString(m.Sum(nil))[:20]
}

func (a *App) shareKeyOK(publicID, k string) bool {
	return k != "" && subtle.ConstantTimeCompare([]byte(k), []byte(a.shareKey(publicID))) == 1
}

func postLive(p *postRow) bool {
	return p.Status == "open" && !p.Hidden && p.ExpiresAt.After(time.Now())
}

type shareTrip struct {
	ID       int64
	PublicID string
	UserID   int64
	Vehicle  string
	Seats    int
	FromName string
	ToName   string
	Depart   time.Time
	Note     string
	Status   string
}

func (a *App) loadShareTrip(ctx context.Context, publicID string) (*shareTrip, error) {
	var t shareTrip
	err := a.db.QueryRowContext(ctx, `SELECT id, public_id, user_id, vehicle, seats, from_name, to_name, depart_at, note, status
		FROM trips WHERE public_id = $1`, publicID).Scan(&t.ID, &t.PublicID, &t.UserID, &t.Vehicle, &t.Seats, &t.FromName, &t.ToName, &t.Depart, &t.Note, &t.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return &t, err
}

func tripLive(t *shareTrip) bool { return t.Status == "open" && t.Depart.After(time.Now()) }

// POST /v1/share {post} or {trip}: the link to send, plus a short text for the message.
func (a *App) share(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Post string `json:"post"`
		Trip string `json:"trip"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if !a.rl.allow(fmt.Sprintf("share:%d", u.ID), 20, 30) {
		return errRate
	}
	if in.Trip != "" {
		t, err := a.loadShareTrip(ctx, in.Trip)
		if err != nil || t.UserID != u.ID { // someone else's trip doesn't exist for this purpose
			return errNotFound
		}
		if !tripLive(t) {
			return conflict("closed", "This ride has already left or was cancelled.")
		}
		text := fmt.Sprintf("I'm riding to %s on NeighborDoor. Need a lift?", t.ToName)
		return ok(w, map[string]string{"url": "/s/" + t.PublicID + "?k=" + a.shareKey(t.PublicID), "title": "Ride to " + t.ToName, "text": text})
	}
	p, err := loadPost(ctx, a.db, in.Post, false)
	if err != nil {
		return err
	}
	shareable, ownerOnly := shareMode(p)
	if !shareable || (p.Hidden && p.UserID != u.ID) {
		return errNotFound
	}
	if ownerOnly && p.UserID != u.ID {
		return errf(http.StatusForbidden, "owner_only", "Only the person who posted this request can share it.")
	}
	if !postLive(p) {
		return conflict("closed", "This is no longer available to share.")
	}
	card := sharePostCard(p, "")
	url := "/s/" + p.PublicID
	if ownerOnly {
		url += "?k=" + a.shareKey(p.PublicID)
	}
	return ok(w, map[string]string{"url": url, "title": card.Title, "text": card.Title + " · " + card.Price + " on NeighborDoor"})
}

type shareCard struct {
	Label, Title, Price, Was, Area, Owner, Details string
	Facts                                          []string
	Image, OpenURL, PageURL                        string
	Live                                           bool
}

// firstName keeps only the first word of a name for public pages.
func firstName(name string) string {
	if f := strings.Fields(name); len(f) > 0 {
		return f[0]
	}
	return "A neighbor"
}

func sharePrice(n int) string {
	if n == 0 {
		return "Free"
	}
	return rupees(n)
}

func sharePostCard(p *postRow, owner string) shareCard {
	c := shareCard{Title: p.Title, Price: sharePrice(p.Price), Area: p.Area, Owner: firstName(owner), Live: postLive(p),
		OpenURL: "/#p=" + p.PublicID}
	ex := p.Extra
	switch p.Kind {
	case "sell":
		c.Label, c.Details = "For sale", p.Details
		if ex.Was > p.Price {
			c.Was = rupees(ex.Was)
		}
		for _, f := range []string{ex.Cond, ex.Age} {
			if f != "" {
				c.Facts = append(c.Facts, f)
			}
		}
		if ex.Neg != nil && *ex.Neg {
			c.Facts = append(c.Facts, "Price negotiable")
		}
	case "dish":
		c.Label, c.Details = "Home food", p.Details
		low := 0
		for _, it := range ex.Items {
			c.Facts = append(c.Facts, it.Name+" · "+rupees(it.Price))
			if low == 0 || it.Price < low {
				low = it.Price
			}
		}
		if low > 0 {
			c.Price = "From " + rupees(low)
		}
		if ex.Veg == "veg" {
			c.Facts = append(c.Facts, "Veg")
		} else if ex.Veg == "nonveg" {
			c.Facts = append(c.Facts, "Non-veg")
		}
		if ex.Pickup != nil && *ex.Pickup {
			c.Facts = append(c.Facts, "Pickup")
		}
		if ex.Delivery != nil && *ex.Delivery {
			c.Facts = append(c.Facts, "Delivery")
		}
	case "food":
		c.Label, c.Details = "Looking for home food", p.Details
		if ex.Plates != nil {
			c.Facts = append(c.Facts, fmt.Sprintf("%d plates", *ex.Plates))
		}
		if ex.Until != "" {
			c.Facts = append(c.Facts, ex.Until)
		}
	case "rent":
		c.Label, c.Details = "Wants to borrow", p.Details
		if ex.Dur != "" {
			c.Facts = append(c.Facts, "For "+ex.Dur)
		}
	case "bike":
		c.Label = "Needs a ride"
		if ex.ToName != "" {
			c.Title = "Ride to " + ex.ToName
		}
		if ex.When != "" {
			c.Facts = append(c.Facts, ex.When)
		}
	}
	return c
}

func shareTripCard(t *shareTrip, owner string) shareCard {
	c := shareCard{Label: "Offering a ride", Title: "Ride to " + t.ToName, Price: "", Area: t.FromName, Owner: firstName(owner),
		Details: t.Note, Live: tripLive(t), OpenURL: "/"}
	vehicle := "Bike"
	if t.Vehicle == "car" {
		vehicle = "Car"
	}
	c.Facts = []string{vehicle, fmt.Sprintf("%d seat(s)", t.Seats), "Leaves " + t.Depart.In(shareIST).Format("Mon 2 Jan, 3:04 PM")}
	if t.FromName != "" {
		c.Facts = append([]string{"From " + t.FromName}, c.Facts...)
	}
	return c
}

func (a *App) ownerName(ctx context.Context, uid int64) string {
	var name string
	_ = a.db.QueryRowContext(ctx, `SELECT name FROM users WHERE id = $1`, uid).Scan(&name)
	return name
}

func shareOrigin(r *http.Request) string {
	scheme := "https"
	if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" && (strings.HasPrefix(r.Host, "127.0.0.1") || strings.HasPrefix(r.Host, "localhost")) {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

// GET /s/{id}: the public preview page.
func (a *App) sharePage(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "no-store")
	if !a.rl.allow("sharepage:"+a.clientIP(r), 60, 60) {
		http.Error(w, "Too many requests. Try again in a minute.", http.StatusTooManyRequests)
		return
	}
	ctx, id, k := r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("k")
	var card shareCard
	found := false
	switch {
	case strings.HasPrefix(id, "t_"):
		if t, err := a.loadShareTrip(ctx, id); err == nil && a.shareKeyOK(t.PublicID, k) {
			card, found = shareTripCard(t, a.ownerName(ctx, t.UserID)), true
		}
	case strings.HasPrefix(id, "p_"):
		if p, err := loadPost(ctx, a.db, id, false); err == nil && !p.Hidden {
			if shareable, ownerOnly := shareMode(p); shareable && (!ownerOnly || a.shareKeyOK(p.PublicID, k)) {
				card, found = sharePostCard(p, a.ownerName(ctx, p.UserID)), true
				if p.Kind == "sell" || p.Kind == "dish" {
					if _, err := a.sharePhoto(ctx, p); err == nil {
						card.Image = "/s/" + p.PublicID + "/image"
					}
				}
			}
		}
	}
	origin := shareOrigin(r)
	if !found {
		h.Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_ = sharePageTmpl.Execute(w, map[string]any{"Missing": true, "Origin": origin})
		return
	}
	if card.Image == "" {
		card.Image = "/icon-192.png"
	}
	card.PageURL = origin + r.URL.RequestURI()
	if !card.Live { // keep the link working, but stop advertising what's gone
		card.Details, card.Facts = "", nil
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	_ = sharePageTmpl.Execute(w, map[string]any{"C": card, "Origin": origin})
}

// sharePhoto returns the first public photo of a live market or home-food listing.
func (a *App) sharePhoto(ctx context.Context, p *postRow) (string, error) {
	if (p.Kind != "sell" && p.Kind != "dish") || !postLive(p) {
		return "", errNotFound
	}
	ids := append(append([]string{}, p.Extra.Thumbs...), p.Extra.Photos...)
	for _, id := range ids {
		if !uploadIDRe.MatchString(id) {
			continue
		}
		var public bool
		if err := a.db.QueryRowContext(ctx, `SELECT public FROM uploads WHERE id = $1`, id).Scan(&public); err == nil && public {
			return id, nil
		}
	}
	return "", errNotFound
}

// GET /s/{id}/image: the preview photo that chat apps show on the card.
func (a *App) shareImage(w http.ResponseWriter, r *http.Request) {
	if !a.rl.allow("shareimg:"+a.clientIP(r), 60, 60) {
		http.Error(w, "Too many requests.", http.StatusTooManyRequests)
		return
	}
	ctx := r.Context()
	p, err := loadPost(ctx, a.db, chi.URLParam(r, "id"), false)
	if err != nil || p.Hidden {
		http.NotFound(w, r)
		return
	}
	id, err := a.sharePhoto(ctx, p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var mime, name string
	var at time.Time
	if err := a.db.QueryRowContext(ctx, `SELECT mime, name, created_at FROM uploads WHERE id = $1`, id).Scan(&mime, &name, &at); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	if err := a.serveUpload(w, r, id, mime, name, at); err != nil {
		http.Error(w, "Not available.", http.StatusNotFound)
	}
}

// GET /download: the latest Android app, or the website when no release is published.
func (a *App) downloadApp(w http.ResponseWriter, r *http.Request) {
	if a.updates != nil {
		if release, err := a.updates.current(r.Context()); err == nil && release != nil && release.DownloadPath != "" {
			http.Redirect(w, r, release.DownloadPath, http.StatusFound)
			return
		}
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

var sharePageTmpl = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
{{if .Missing}}<title>NeighborDoor</title>{{else}}{{with .C}}<title>{{.Title}} · NeighborDoor</title>
<meta property="og:site_name" content="NeighborDoor">
<meta property="og:type" content="website">
<meta property="og:title" content="{{.Title}}{{if .Price}} · {{.Price}}{{end}}">
<meta property="og:description" content="{{.Label}}{{if .Area}} in {{.Area}}{{end}}, on NeighborDoor: neighbors within 3 km helping each other.">
<meta property="og:image" content="{{$.Origin}}{{.Image}}">
<meta property="og:url" content="{{.PageURL}}">
<meta name="twitter:card" content="summary_large_image">{{end}}{{end}}
<link rel="icon" href="/icon-192.png">
<style>
:root{--bg:#f4f6f3;--card:#fff;--fg:#1b211e;--muted:#5d6862;--line:#dde3de;--accent:#1f7a5a;--on:#fff}
@media (prefers-color-scheme:dark){:root{--bg:#111513;--card:#1a201d;--fg:#e7ece8;--muted:#9ba69f;--line:#2b3430;--accent:#5cc79c;--on:#0d1411}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:16px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
main{max-width:520px;margin:0 auto;padding:24px 16px 40px;display:grid;gap:16px}
.brand{font-weight:700;color:var(--accent);text-decoration:none}
.card{background:var(--card);border:1px solid var(--line);border-radius:14px;overflow:hidden}
.card img{display:block;width:100%;max-height:340px;object-fit:cover;background:var(--line)}
.body{padding:16px;display:grid;gap:8px}
.label{font-size:13px;font-weight:600;letter-spacing:.04em;text-transform:uppercase;color:var(--accent)}
h1{margin:0;font-size:22px;line-height:1.25}
.price{font-size:22px;font-weight:700}.was{color:var(--muted);text-decoration:line-through;font-weight:400;font-size:16px;margin-left:6px}
.meta{color:var(--muted);font-size:14px}.facts{display:flex;flex-wrap:wrap;gap:6px;margin:0;padding:0;list-style:none}
.facts li{border:1px solid var(--line);border-radius:999px;padding:2px 10px;font-size:14px}
.gone{background:var(--line);border-radius:10px;padding:10px 12px;font-weight:600}
.actions{display:grid;gap:10px}
.btn{display:block;text-align:center;padding:13px 16px;border-radius:10px;font-weight:600;text-decoration:none;border:1px solid var(--accent);color:var(--accent)}
.btn.main{background:var(--accent);color:var(--on)}
.note{color:var(--muted);font-size:14px;text-align:center;margin:0}
</style></head><body><main>
<a class="brand" href="/">NeighborDoor</a>
{{if .Missing}}
<div class="card"><div class="body"><h1>This link isn't available</h1>
<p class="meta">It may have been removed, or the link is incomplete. NeighborDoor connects neighbors within 3 km for rides, home food, renting and second-hand items.</p></div></div>
{{else}}{{with .C}}
<article class="card">
{{if .Live}}<img src="{{.Image}}" alt="">{{end}}
<div class="body">
<div class="label">{{.Label}}</div>
<h1>{{.Title}}</h1>
{{if .Price}}<div class="price">{{.Price}}{{if .Was}}<span class="was">{{.Was}}</span>{{end}}</div>{{end}}
<div class="meta">{{if .Area}}{{.Area}} · {{end}}Posted by {{.Owner}}</div>
{{if .Live}}{{if .Facts}}<ul class="facts">{{range .Facts}}<li>{{.}}</li>{{end}}</ul>{{end}}
{{if .Details}}<p class="meta">{{.Details}}</p>{{end}}
{{else}}<div class="gone">This is no longer available.</div>{{end}}
</div></article>
{{end}}{{end}}
<div class="actions">
{{if not .Missing}}{{with .C}}<a class="btn main" href="{{.OpenURL}}">Open in NeighborDoor</a>{{end}}{{end}}
<a class="btn" href="/download">Get the Android app</a>
</div>
<p class="note">Neighbors within 3 km can respond. Android 9 or newer.</p>
</main></body></html>`))
