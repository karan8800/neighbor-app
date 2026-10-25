package app

import (
	"context"
	"math"
	"net/http"
	"strings"
)

func (a *App) adminConfig(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	var in struct {
		Reason    string  `json:"reason"`
		AdminName string  `json:"adminName"`
		Notice    string  `json:"notice"`
		Fee       float64 `json:"fee"`
		AdminUPI  string  `json:"adminUpi"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	name, notice, upi := clean(in.AdminName, 30), clean(in.Notice, 200), strings.TrimSpace(in.AdminUPI)
	if name == "" {
		return badRequest("Admin name can't be empty.")
	}
	if math.IsNaN(in.Fee) || in.Fee < 0 || in.Fee > 20 {
		return badRequest("Commission must be between 0 and 20%.")
	}
	if upi != "" && !upiRe.MatchString(upi) {
		return badRequest("That UPI ID doesn't look right. It should look like name@bank.")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_settings"); err != nil {
		return err
	}
	var before appConfig
	if err := tx.QueryRowContext(ctx, `SELECT admin_name,notice,fee_pct,admin_upi FROM app_config WHERE id=1 FOR UPDATE`).Scan(&before.AdminName, &before.Notice, &before.FeePct, &before.AdminUPI); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE app_config SET admin_name = $1, notice = $2, fee_pct = $3, admin_upi = $4, updated_at = now() WHERE id = 1`,
		name, notice, math.Round(in.Fee*10)/10, upi); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.config", "", map[string]any{"reason": reason, "before": map[string]any{"adminName": before.AdminName, "notice": before.Notice, "fee": before.FeePct, "adminUpi": before.AdminUPI}, "after": map[string]any{"adminName": name, "notice": notice, "fee": math.Round(in.Fee*10) / 10, "adminUpi": upi}}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.invalidateConfig()
	a.publish(context.WithoutCancel(ctx), event{Type: "changed"})
	return ok(w, nil)
}
