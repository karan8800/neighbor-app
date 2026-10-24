package app

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

type histPerson struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type histPay struct {
	Method      string `json:"method"`
	State       string `json:"state"`
	Amount      int    `json:"amount"`
	Ref         string `json:"ref,omitempty"`
	PaidAt      int64  `json:"paidAt,omitempty"`
	ConfirmedAt int64  `json:"confirmedAt,omitempty"`
	// app fee details are shown only to the person who earned the order
	Fee       *int  `json:"fee,omitempty"`
	FeePaid   bool  `json:"feePaid,omitempty"`
	FeePaidAt int64 `json:"feePaidAt,omitempty"`
}

type histItem struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Title       string     `json:"title"`
	ToName      string     `json:"toName,omitempty"`
	Area        string     `json:"area"`
	Price       int        `json:"price"`
	Status      string     `json:"status"`
	CreatedAt   int64      `json:"createdAt"`
	DealAt      int64      `json:"dealAt,omitempty"`
	DeliveredAt int64      `json:"deliveredAt,omitempty"`
	DoneAt      int64      `json:"doneAt,omitempty"`
	By          histPerson `json:"by"`
	Helper      histPerson `json:"helper"`
	Rating      *int64     `json:"rating,omitempty"`
	Pay         *histPay   `json:"pay,omitempty"`
}

func msOpt(t sql.NullTime) int64 {
	if !t.Valid {
		return 0
	}
	return ms(t.Time)
}

// history lists every deal the viewer took part in (as the one who asked or the one who helped),
// newest first, with the times and payment needed for a bill.
func (a *App) history(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	rows, err := a.db.QueryContext(ctx, `
		SELECT p.public_id, p.kind, p.title, COALESCE(p.extra->>'toName', ''), p.area, p.price, p.status, p.created_at, p.deal_at,
		  (SELECT MIN(t.created_at) FROM track_updates t WHERE t.post_id = p.id AND t.stage = 'delivered'),
		  COALESCE(p.done_at, CASE WHEN p.status = 'done' THEN p.updated_at END),
		  ou.public_id, ou.name, ou.role, hu.public_id, hu.name, hu.role, p.rating,
		  pay.method, pay.state, pay.amount, pay.ref, pay.paid_at, pay.confirmed_at, pay.fee, pay.fee_paid_at, pay.payee_id
		FROM posts p
		JOIN users ou ON ou.id = p.user_id
		JOIN users hu ON hu.id = p.helper_id
		LEFT JOIN payments pay ON pay.post_id = p.id
		WHERE p.helper_id IS NOT NULL AND p.status IN ('accepted', 'done') AND (p.user_id = $1 OR p.helper_id = $1)
		ORDER BY COALESCE(p.done_at, p.deal_at, p.created_at) DESC
		LIMIT 300`, u.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	cfg, err := a.config(ctx)
	if err != nil {
		return err
	}
	name := func(n, role string) string {
		if role == "admin" {
			return cfg.AdminName
		}
		return n
	}
	items := []histItem{}
	for rows.Next() {
		var it histItem
		var created time.Time
		var deal, delivered, done, paidAt, confAt, feePaidAt sql.NullTime
		var oName, oRole, hName, hRole string
		var rating sql.NullInt64
		var method, state, ref sql.NullString
		var amount, fee, payee sql.NullInt64
		if err := rows.Scan(&it.ID, &it.Kind, &it.Title, &it.ToName, &it.Area, &it.Price, &it.Status, &created, &deal, &delivered, &done,
			&it.By.ID, &oName, &oRole, &it.Helper.ID, &hName, &hRole, &rating,
			&method, &state, &amount, &ref, &paidAt, &confAt, &fee, &feePaidAt, &payee); err != nil {
			return err
		}
		it.By.Name, it.Helper.Name = name(oName, oRole), name(hName, hRole)
		it.CreatedAt, it.DealAt, it.DeliveredAt, it.DoneAt = ms(created), msOpt(deal), msOpt(delivered), msOpt(done)
		if rating.Valid {
			v := rating.Int64
			it.Rating = &v
		}
		if method.Valid {
			hp := &histPay{Method: method.String, State: state.String, Amount: int(amount.Int64), Ref: ref.String, PaidAt: msOpt(paidAt), ConfirmedAt: msOpt(confAt)}
			if payee.Int64 == u.ID {
				f := int(fee.Int64)
				hp.Fee, hp.FeePaid, hp.FeePaidAt = &f, feePaidAt.Valid, msOpt(feePaidAt)
			}
			it.Pay = hp
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// requests nobody took in time (kept for the person who asked; deleted after 90 days)
	type expiredItem struct {
		ID        string `json:"id"`
		Kind      string `json:"kind"`
		Title     string `json:"title"`
		ToName    string `json:"toName,omitempty"`
		Area      string `json:"area"`
		Price     int    `json:"price"`
		CreatedAt int64  `json:"createdAt"`
		ExpiredAt int64  `json:"expiredAt"`
	}
	expired := []expiredItem{}
	erows, err := a.db.QueryContext(ctx, `SELECT public_id, kind, title, COALESCE(extra->>'toName', ''), area, price, created_at, expired_at
		FROM posts WHERE user_id = $1 AND expired_at IS NOT NULL AND NOT (extra ? 'seg') ORDER BY expired_at DESC LIMIT 50`, u.ID)
	if err != nil {
		return err
	}
	defer erows.Close()
	for erows.Next() {
		var e expiredItem
		var c, x time.Time
		if err := erows.Scan(&e.ID, &e.Kind, &e.Title, &e.ToName, &e.Area, &e.Price, &c, &x); err != nil {
			return err
		}
		e.CreatedAt, e.ExpiredAt = ms(c), ms(x)
		expired = append(expired, e)
	}
	if err := erows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items, "expired": expired})
}

// person returns a small public profile. You can open it for yourself, for anyone you've had a
// deal or a chat with, and as an admin; that keeps random profile lookups out.
func (a *App) person(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	pub := chi.URLParam(r, "id")
	if !publicIDRe.MatchString(pub) {
		return errNotFound
	}
	var id int64
	var nameS, area, role string
	var joined time.Time
	if err := a.db.QueryRowContext(ctx, `SELECT id, name, area, role, created_at FROM users WHERE public_id = $1`, pub).Scan(&id, &nameS, &area, &role, &joined); err != nil {
		if err == sql.ErrNoRows {
			return errNotFound
		}
		return err
	}
	if id != u.ID && !u.isAdmin() {
		near := effectiveNearby(u)
		var linked bool
		if err := a.db.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM posts WHERE (user_id = $1 AND helper_id = $2) OR (user_id = $2 AND helper_id = $1)
			UNION ALL SELECT 1 FROM messages m JOIN posts p ON p.id = m.post_id
			  WHERE (p.user_id = $1 AND m.helper_id = $2) OR (p.user_id = $2 AND m.helper_id = $1)
			UNION ALL SELECT 1 FROM posts p -- a seller or cook with a live listing near your current discovery area
			  WHERE p.user_id = $2 AND p.kind IN ('sell', 'dish') AND p.status = 'open' AND NOT p.hidden AND p.expires_at > now()
			    AND $3::float8 IS NOT NULL AND ST_DWithin(p.loc, ST_SetSRID(ST_MakePoint($4::float8,$3::float8),4326)::geography, 3500, false))`, u.ID, id, near.Lat, near.Lng).Scan(&linked); err != nil {
			return err
		}
		if !linked {
			return errNotFound
		}
	}
	if role == "admin" {
		cfg, err := a.config(ctx)
		if err != nil {
			return err
		}
		nameS = cfg.AdminName
	}
	type kindStat struct {
		N   int      `json:"n"`
		Avg *float64 `json:"avg"`
	}
	helped := map[string]kindStat{}
	rows, err := a.db.QueryContext(ctx, `SELECT kind, COUNT(*), AVG(rating) FROM posts WHERE status = 'done' AND helper_id = $1 GROUP BY kind`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k string
		var n int
		var avg sql.NullFloat64
		if err := rows.Scan(&k, &n, &avg); err != nil {
			rows.Close()
			return err
		}
		s := kindStat{N: n}
		if avg.Valid {
			v := avg.Float64
			s.Avg = &v
		}
		helped[k] = s
	}
	rows.Close()
	var ordered, sold, selling int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE status = 'done'), COUNT(*) FILTER (WHERE kind = 'sell' AND status = 'done'),
		COUNT(*) FILTER (WHERE kind = 'sell' AND status = 'open' AND NOT hidden AND expires_at > now()) FROM posts WHERE user_id = $1`, id).Scan(&ordered, &sold, &selling); err != nil {
		return err
	}
	return ok(w, map[string]any{"id": pub, "name": nameS, "area": area, "isAdmin": role == "admin", "joinedAt": ms(joined), "helped": helped,
		"ordersDone": ordered, "itemsSold": sold, "forSale": selling})
}
