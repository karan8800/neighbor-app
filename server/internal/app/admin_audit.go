package app

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"unicode/utf8"
)

func adminReason(raw string) (string, error) {
	// control characters (a NUL can't be stored in the audit's JSON) become spaces
	reason := clean(raw, 400)
	if n := utf8.RuneCountInString(reason); n < 3 || n > 300 {
		return "", badRequest("Add a reason between 3 and 300 characters.")
	}
	return reason, nil
}

// Admin writes fail together with their audit receipt. Never put credentials in detail.
func (a *App) auditTx(r *http.Request, tx *sql.Tx, action, target string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	detail["requestId"] = requestID(r)
	b, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(r.Context(), `INSERT INTO audit_log(actor_id,action,target,detail,ip) VALUES($1,$2,$3,$4,$5)`, currentUser(r).ID, action, target, string(b), a.clientIP(r))
	return err
}

func (a *App) auditAdminRead(r *http.Request, action, target string, count int) error {
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = a.auditTx(r, tx, action, target, map[string]any{"records": count}); err != nil {
		return err
	}
	return tx.Commit()
}
