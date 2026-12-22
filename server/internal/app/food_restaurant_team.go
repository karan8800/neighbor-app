package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// A restaurant's team (restaurant_staff): the people who may open it at /partner. The owner is set when the
// restaurant is added; NeighborDoor staff with manage_restaurants add or remove the others here, with a
// reason and an audit row. A team member is "part of" the restaurant's orders, so the same person cannot
// refund or decide them as NeighborDoor staff (errOwnOrder): staff who list a menu should be removed after.

const restaurantTeamMax = 10

// teamJSON lists a restaurant's team for staff: name, role and a masked contact.
func teamJSON(rows *sql.Rows) ([]map[string]any, error) {
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, role string
		var phone, email sql.NullString
		if err := rows.Scan(&id, &name, &role, &phone, &email); err != nil {
			return nil, err
		}
		contact := ""
		switch {
		case phone.String != "":
			contact = maskPhone(phone.String)
		case email.String != "":
			contact = maskEmail(email.String)
		}
		out = append(out, map[string]any{"id": id, "name": name, "role": role, "contact": contact})
	}
	return out, rows.Err()
}

const teamQuery = `SELECT u.public_id, u.name, s.role, u.phone, u.email FROM restaurant_staff s JOIN users u ON u.id = s.user_id
	WHERE s.restaurant_id = $1 ORDER BY (s.role = 'owner') DESC, s.created_at, u.id`

// GET /v1/admin/food/restaurants/{id}/team
func (a *App) adminRestaurantTeam(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	ctx := r.Context()
	x, err := loadRestaurant(ctx, a.db, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	rows, err := a.db.QueryContext(ctx, teamQuery, x.ID)
	if err != nil {
		return err
	}
	items, err := teamJSON(rows)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

// POST /v1/admin/food/restaurants/{id}/team {action: add|remove, phone|email (add), userId (remove), reason}
func (a *App) adminRestaurantTeamChange(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_restaurants"); err != nil {
		return err
	}
	var in struct {
		Action string `json:"action"`
		Phone  string `json:"phone"`
		Email  string `json:"email"`
		UserID string `json:"userId"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	if in.Action != "add" && in.Action != "remove" {
		return badRequest("Unknown action.")
	}
	phone, okPhone := normPhone(in.Phone)
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if in.Action == "add" {
		switch {
		case strings.TrimSpace(in.Phone) != "" && !okPhone:
			return badRequest("That phone number doesn't look right.")
		case !okPhone && email == "":
			return badRequest("Add the person's phone number or Google email.")
		case !okPhone:
			phone = ""
		}
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_restaurants")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	x, err := loadRestaurant(ctx, tx, chi.URLParam(r, "id"), true) // the lock makes the team count exact
	if err != nil {
		return err
	}
	var userID int64
	var userPID string
	if in.Action == "add" {
		if err := tx.QueryRowContext(ctx, `SELECT id, public_id FROM users WHERE ($1 <> '' AND phone = $1) OR ($2 <> '' AND lower(email) = $2)
			ORDER BY (phone IS NOT DISTINCT FROM NULLIF($1, '')) DESC, id LIMIT 1`, phone, email).Scan(&userID, &userPID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return badRequest("This person must first sign up in the app with this phone number or Google account.")
			}
			return err
		}
		var n int
		var already bool
		if err := tx.QueryRowContext(ctx, `SELECT count(*), COALESCE(bool_or(user_id = $2), false) FROM restaurant_staff WHERE restaurant_id = $1`, x.ID, userID).Scan(&n, &already); err != nil {
			return err
		}
		if already {
			return conflict("on_team", "This person is already on the team.")
		}
		if n >= restaurantTeamMax {
			return conflict("too_many", "A restaurant's team can have up to 10 people.")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO restaurant_staff (restaurant_id, user_id, role) VALUES ($1, $2, 'staff')`, x.ID, userID); err != nil {
			return err
		}
	} else {
		var role string
		if err := tx.QueryRowContext(ctx, `SELECT u.id, u.public_id, s.role FROM restaurant_staff s JOIN users u ON u.id = s.user_id
			WHERE s.restaurant_id = $1 AND u.public_id = $2`, x.ID, in.UserID).Scan(&userID, &userPID, &role); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errNotFound
			}
			return err
		}
		if role == "owner" {
			return conflict("is_owner", "The owner can't be removed from the team.")
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM restaurant_staff WHERE restaurant_id = $1 AND user_id = $2`, x.ID, userID); err != nil {
			return err
		}
	}
	if err := a.auditTx(r, tx, "food.restaurant.team."+in.Action, x.PublicID, map[string]any{"user": userPID, "reason": reason}); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, teamQuery, x.ID)
	if err != nil {
		return err
	}
	items, err := teamJSON(rows)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}
