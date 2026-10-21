package app

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ---------- Marketplace: secondhand things within 3 km ----------
//
// A listing ("sell" post) has 1-6 photos (plus small thumbnails for the grid), a category,
// condition, age, price (0 = free) and optionally a bill/invoice (photo or PDF). The bill is
// private: only the seller, the buyer, and neighbors who sent a request or messaged can open it.
// Buyers send a request with the price they want to pay; the seller accepts one, and the deal
// then follows the normal payment flow.

const (
	marketMaxPhotos = 6
	marketMaxOpen   = 20 // live listings per person
	marketTTL       = 30 * 24 * time.Hour
	marketRenewIn   = 7 * 24 * time.Hour // renew becomes possible this close to expiry
)

var (
	marketCats = set("mobile", "electronics", "vehicle", "furniture", "home", "fashion", "books", "kids", "other")
	marketAges = set("Under 6 months", "6-12 months", "1-2 years", "2-5 years", "Over 5 years")
)

type listingIn struct {
	Cat    string
	Cond   string
	Age    string
	Neg    bool
	Photos []string
	Thumbs []string
	Bill   string
}

// buildListing validates a new marketplace listing and returns its extra fields and the files to keep.
func (a *App) buildListing(ctx context.Context, u *user, title string, price int, in listingIn) (map[string]any, []string, []string, error) {
	if len([]rune(title)) < 3 {
		return nil, nil, nil, badRequest("Add the item name (at least 3 letters).")
	}
	if price < 0 || price > 100000 {
		return nil, nil, nil, badRequest("The price must be between ₹0 (free) and ₹1,00,000.")
	}
	if !marketCats[in.Cat] {
		return nil, nil, nil, badRequest("Pick a category.")
	}
	if !condOpts[in.Cond] {
		return nil, nil, nil, badRequest("Pick the condition.")
	}
	if !marketAges[in.Age] {
		return nil, nil, nil, badRequest("Pick how old it is.")
	}
	if len(in.Photos) < 1 || len(in.Photos) > marketMaxPhotos {
		return nil, nil, nil, badRequest(fmt.Sprintf("Add 1 to %d photos of the item.", marketMaxPhotos))
	}
	if len(in.Thumbs) == 0 {
		in.Thumbs = in.Photos
	}
	if len(in.Thumbs) != len(in.Photos) {
		return nil, nil, nil, badRequest("Add the photos again.")
	}
	if err := a.ownPhotos(ctx, u.ID, in.Photos); err != nil {
		return nil, nil, nil, err
	}
	if err := a.ownPhotos(ctx, u.ID, uniq(in.Thumbs)); err != nil {
		return nil, nil, nil, err
	}
	extra := map[string]any{"cond": in.Cond, "cat": in.Cat, "age": in.Age, "neg": in.Neg && price > 0, "photos": in.Photos, "thumbs": in.Thumbs}
	public := append(append([]string{}, in.Photos...), in.Thumbs...)
	var private []string
	if in.Bill != "" {
		f, err := a.ownFile(ctx, u.ID, in.Bill, "img", "pdf")
		if err != nil {
			return nil, nil, nil, badRequest("Add the bill again (a photo or a PDF).")
		}
		extra["bill"], extra["billPdf"] = f.ID, f.K == "pdf"
		private = []string{f.ID}
	}
	return extra, public, private, nil
}

// marketAction handles the seller's marketplace-only actions inside postAction's transaction.
// It returns messages to post into chats after the commit.
func (a *App) marketAction(ctx context.Context, tx *sql.Tx, u *user, p *postRow, action, helper string, price *int) ([]autoMsg, error) {
	if p.Kind != "sell" {
		return nil, badRequest("That only applies to marketplace listings.")
	}
	switch action {
	case "price": // change the asking price; a lower price shows as a price drop
		if p.Status != "open" {
			return nil, conflict("state", "You can change the price only while the item is for sale.")
		}
		if price == nil || *price < 0 || *price > 100000 {
			return nil, badRequest("The price must be between ₹0 (free) and ₹1,00,000.")
		}
		np := *price
		if np == p.Price {
			return nil, nil
		}
		ex := p.Extra
		was := ex.Was
		if was == 0 {
			was = p.Price
		}
		if np < was {
			ex.Was = was
		} else {
			ex.Was = 0
		}
		if np == 0 {
			f := false
			ex.Neg = &f
		}
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET price = $2, extra = $3, updated_at = now() WHERE id = $1`, p.ID, np, jsonb(ex)); err != nil {
			return nil, err
		}
		if np >= p.Price {
			return nil, nil
		}
		// tell the people already talking about it
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT helper_id FROM messages WHERE post_id = $1 UNION SELECT user_id FROM offers WHERE post_id = $1 LIMIT 100`, p.ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []autoMsg
		for rows.Next() {
			var hid int64
			if rows.Scan(&hid) == nil {
				body := fmt.Sprintf("📉 Price dropped to %s for \"%s\".", rupees(np), p.Title)
				if np == 0 {
					body = fmt.Sprintf("🎁 \"%s\" is now free.", p.Title)
				}
				out = append(out, autoMsg{hid: hid, from: u.ID, body: body})
			}
		}
		return out, rows.Err()
	case "renew": // keep a listing for another 30 days
		if p.Status != "open" {
			return nil, conflict("state", "Only items that are still for sale can be renewed.")
		}
		if left := time.Until(p.ExpiresAt); left > marketRenewIn {
			return nil, conflict("early", fmt.Sprintf("Your listing is live for %d more days. Renew it in the last week.", int(left.Hours()/24)))
		}
		ex := p.Extra
		ex.RenewedAt = time.Now().UnixMilli()
		_, err := tx.ExecContext(ctx, `UPDATE posts SET expires_at = now() + $2::interval, extra = $3, updated_at = now() WHERE id = $1`,
			p.ID, fmt.Sprintf("%d seconds", int(marketTTL.Seconds())), jsonb(ex))
		return nil, err
	case "decline": // turn down one buyer's request
		if p.Status != "open" {
			return nil, conflict("state", "This item isn't for sale any more.")
		}
		var hid int64
		var offer int
		err := tx.QueryRowContext(ctx, `DELETE FROM offers o USING users b WHERE o.post_id = $1 AND o.user_id = b.id AND b.public_id = $2 RETURNING b.id, o.price`, p.ID, helper).Scan(&hid, &offer)
		if err == sql.ErrNoRows {
			return nil, conflict("nooffer", "This request was already withdrawn.")
		}
		if err != nil {
			return nil, err
		}
		return []autoMsg{{hid: hid, from: u.ID, body: fmt.Sprintf("Sorry, I can't accept %s for this. You can send a new offer.", rupees(offer))}}, nil
	}
	return nil, badRequest("Unknown action.")
}

// autoMsg is a chat message the app writes on someone's behalf (price drop, declined request).
type autoMsg struct {
	hid, from int64
	body      string
}

// sendAuto writes automatic chat messages and pushes them to both people.
func (a *App) sendAuto(ctx context.Context, p *postRow, msgs []autoMsg) {
	for _, m := range msgs {
		var id int64
		var at time.Time
		var fromPub, hidPub string
		err := a.db.QueryRowContext(ctx, `
			WITH ins AS (INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4) RETURNING id, created_at)
			SELECT ins.id, ins.created_at, (SELECT public_id FROM users WHERE id = $3), (SELECT public_id FROM users WHERE id = $2) FROM ins`,
			p.ID, m.hid, m.from, clean(m.body, MsgMaxLen)).Scan(&id, &at, &fromPub, &hidPub)
		if err != nil {
			continue
		}
		other := m.hid
		if m.from == m.hid {
			other = p.UserID
		}
		a.publish(ctx, event{Type: "message", Post: p.PublicID, Hid: hidPub, Msg: &msgJSON{ID: id, By: fromPub, T: clean(m.body, MsgMaxLen), At: ms(at), Post: p.PublicID}, Users: []int64{m.from, other}})
	}
}

// rupees formats ₹1,23,456 the Indian way.
func rupees(n int) string {
	s := fmt.Sprint(n)
	if len(s) <= 3 {
		return "₹" + s
	}
	head, tail := s[:len(s)-3], s[len(s)-3:]
	out := ""
	for len(head) > 2 {
		out = "," + head[len(head)-2:] + out
		head = head[:len(head)-2]
	}
	return "₹" + head + out + "," + tail
}
