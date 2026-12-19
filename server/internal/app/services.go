package app

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
)

// Service switches (docs/designs/food-delivery-v1.md §5): each section of NeighborDoor can be turned off
// without deleting its code or data. The `services` table is the source of truth; reads go through a short
// in-memory cache because every request of a switched section asks. Each server instance has its own cache,
// so with more than one instance a change reaches the others within serviceCacheTTL.
//
// A switch is only offered once the server enforces it (enforcedServices); the other rows are already seeded
// so that wiring a section later needs no migration.

const serviceCacheTTL = 5 * time.Second

var errServiceOff = errf(http.StatusServiceUnavailable, "service_off", "This service is not available right now.")

// enforcedServices are the sections whose routes sit behind requireService.
var enforcedServices = map[string]bool{"food": true}

type serviceCache struct {
	sync.Mutex
	at   time.Time
	on   map[string]bool // nil = read the table again
	last map[string]bool // the last switches that were read, kept for the login screen when the database blips
}

// loadServices returns the switches, from the cache while it is fresh. The query runs outside the lock so
// a slow database never queues every request behind one mutex. On an error it also returns the last known
// switches (nil when there are none): callers that must fail closed ignore them.
func (a *App) loadServices(ctx context.Context) (map[string]bool, error) {
	a.services.Lock()
	last, fresh := a.services.last, a.services.on != nil && time.Since(a.services.at) < serviceCacheTTL
	a.services.Unlock()
	if fresh {
		return last, nil
	}
	rows, err := a.db.QueryContext(ctx, `SELECT key, enabled FROM services`)
	if err != nil {
		return last, err
	}
	defer rows.Close()
	on := map[string]bool{}
	for rows.Next() {
		var key string
		var enabled bool
		if err := rows.Scan(&key, &enabled); err != nil {
			return last, err
		}
		on[key] = enabled
	}
	if err := rows.Err(); err != nil {
		return last, err
	}
	a.services.Lock()
	a.services.on, a.services.last, a.services.at = on, on, time.Now()
	a.services.Unlock()
	return on, nil
}

func (a *App) forgetServices() {
	a.services.Lock()
	a.services.on = nil
	a.services.Unlock()
}

// serviceOn reports whether a section is switched on. It fails closed: an unknown key or a database error
// counts as off.
func (a *App) serviceOn(ctx context.Context, key string) bool {
	on, err := a.loadServices(ctx)
	if err != nil {
		slog.Error("service switches unavailable", "err", err)
		return false // never the last known value: a section must not stay open on a guess
	}
	return on[key]
}

// requireService refuses every request of a section that is switched off.
func (a *App) requireService(key string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !a.serviceOn(r.Context(), key) {
				h(func(http.ResponseWriter, *http.Request) error { return errServiceOff })(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// GET /v1/admin/services
func (a *App) adminServices(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	a.forgetServices() // the panel always shows the stored truth
	on, err := a.loadServices(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"services": on})
}

// PUT /v1/admin/services/{key} {enabled, reason}
func (a *App) adminSetService(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	var in struct {
		Enabled *bool  `json:"enabled"`
		Reason  string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Enabled == nil {
		return badRequest("Say whether the service should be on or off.")
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx, key := r.Context(), chi.URLParam(r, "key")
	tx, err := a.begin(ctx, "admin")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_settings"); err != nil {
		return err
	}
	var before bool
	if err := tx.QueryRowContext(ctx, `SELECT enabled FROM services WHERE key = $1 FOR UPDATE`, key).Scan(&before); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	if !enforcedServices[key] {
		return conflict("not_ready", "This section can't be switched from here yet.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE services SET enabled = $2, updated_by = $3, updated_at = now() WHERE key = $1`,
		key, *in.Enabled, currentUser(r).ID); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "service.set", key, map[string]any{"before": before, "after": *in.Enabled, "reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.forgetServices()
	return ok(w, map[string]any{"key": key, "enabled": *in.Enabled})
}
