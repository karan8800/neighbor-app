package app

import (
	"net/http"
)

// Account switching. One login has a customer side and, once registered, business sides (a shop now;
// a kitchen and a captain/rider later). Each session is on one side; the clients show only that side's
// interface, and the server allows customer actions only on the customer side and a business's actions
// only on that business's side.

var errWrongSideCustomer = errf(http.StatusForbidden, "switch_to_customer",
	"Switch to your customer account to do this.")

func errWrongSide(mode string) error {
	switch mode {
	case "shop":
		return errf(http.StatusForbidden, "switch_to_shop", "Switch to your shop account to do this.")
	case "captain":
		return errf(http.StatusForbidden, "switch_to_captain", "Switch to your captain account to do this.")
	default:
		return errf(http.StatusForbidden, "switch_account", "Switch to the right account to do this.")
	}
}

func sessionMode(r *http.Request) string {
	if s := currentSession(r); s != nil && s.Mode != "" {
		return s.Mode
	}
	return "customer"
}

// customerSide guards customer actions (requests, rides, ordering, browsing the bazaar).
func (a *App) customerSide(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sessionMode(r) != "customer" {
			h(func(http.ResponseWriter, *http.Request) error { return errWrongSideCustomer })(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// businessSide guards one business's own tools (for example, managing a shop's products).
func (a *App) businessSide(mode string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if sessionMode(r) != mode {
				h(func(http.ResponseWriter, *http.Request) error { return errWrongSide(mode) })(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// myAccounts: GET /v1/me/accounts — the sides this login can switch between, and the current one.
func (a *App) myAccounts(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	accounts := []map[string]any{{"mode": "customer", "name": firstOf(me.Name, "Me"), "ready": true}}
	s, err := a.myShop(ctx, a.db, me.ID)
	if err != nil {
		return err
	}
	if s != nil {
		accounts = append(accounts, map[string]any{"mode": "shop", "name": s.Name, "id": s.PublicID, "ready": true,
			"status": s.Status, "logo": s.Logo})
	}
	// a captain (delivery partner) account appears once approved; a pending application shows in Start
	c, err := a.myCaptain(ctx, a.db, me.ID)
	if err != nil {
		return err
	}
	if c != nil && c.Status != "pending" {
		accounts = append(accounts, map[string]any{"mode": "captain", "name": "Captain " + c.ref(), "id": c.ref(), "ready": c.Status == "approved",
			"status": c.Status, "online": c.Online})
	}
	// what can still be started from the "Start a business" screen
	start := []map[string]any{
		{"mode": "shop", "available": s == nil},
		{"mode": "kitchen", "available": false, "soon": true},
		{"mode": "captain", "available": c == nil, "pending": c != nil && c.Status == "pending"},
	}
	return ok(w, map[string]any{"mode": sessionMode(r), "accounts": accounts, "start": start})
}

// switchMode: PUT /v1/me/mode {mode} — move this session to another side of the app.
func (a *App) switchMode(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	switch in.Mode {
	case "customer":
	case "shop":
		s, err := a.myShop(ctx, a.db, me.ID)
		if err != nil {
			return err
		}
		if s == nil {
			return conflict("not_registered", "Open your shop first.")
		}
	case "captain":
		if _, err := a.approvedCaptain(ctx, a.db, me); err != nil {
			return err // not_registered (never applied / still pending) or suspended, with a plain message
		}
	case "kitchen":
		return conflict("not_registered", "This is coming soon.")
	default:
		return badRequest("Pick an account.")
	}
	if !a.rl.allow("mode:"+me.PublicID, 10, 20) {
		return errRate
	}
	if _, err := a.db.ExecContext(ctx, `UPDATE sessions SET mode = $2 WHERE token_hash = $1`, currentSession(r).TokenHash, in.Mode); err != nil {
		return err
	}
	me.Mode = in.Mode
	currentSession(r).Mode = in.Mode
	return ok(w, meJSON(me))
}
