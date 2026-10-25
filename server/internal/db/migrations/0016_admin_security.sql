-- Operational staff do not inherit owner access. Owners are an explicit,
-- verified login identity allowlist in server configuration.
ALTER TABLE users ADD COLUMN IF NOT EXISTS admin_scope TEXT NOT NULL DEFAULT 'operations'
  CHECK (admin_scope IN ('operations', 'support', 'finance'));
-- A deliberate staff removal must survive future ADMIN_* allowlist logins.
ALTER TABLE users ADD COLUMN IF NOT EXISTS admin_access_revoked BOOLEAN NOT NULL DEFAULT FALSE;

-- Panel credentials are separate from the account login PIN. Existing panel
-- recovery codes identify accounts that had explicitly configured a panel PIN.
ALTER TABLE users ADD COLUMN IF NOT EXISTS admin_pin_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS admin_recovery_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS admin_pin_fails INTEGER NOT NULL DEFAULT 0 CHECK (admin_pin_fails >= 0);
ALTER TABLE users ADD COLUMN IF NOT EXISTS admin_pin_locked_until TIMESTAMPTZ;
UPDATE users SET admin_pin_hash=pin_hash, admin_recovery_hash=recovery_hash
WHERE role='admin' AND recovery_hash<>'' AND admin_pin_hash='';

CREATE INDEX IF NOT EXISTS audit_log_target_created_idx ON audit_log (target, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS audit_log_created_idx ON audit_log (created_at DESC, id DESC);
