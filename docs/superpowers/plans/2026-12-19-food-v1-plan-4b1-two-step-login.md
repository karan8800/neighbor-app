# Food v1, plan 4b part 1: staff two-step login

**Goal:** the admin panel and the care desk open only with the PIN and a 6-digit code from an authenticator
app, so a leaked PIN alone opens nothing.

**Spec:** [`docs/designs/food-delivery-v1.md`](../../designs/food-delivery-v1.md) §9.5 ("mandatory TOTP with
recovery codes"). Builds on plan 4a (`feat/food-staff-tools`).

**Architecture:** `admin_totp.go` holds the whole second step: RFC 6238 codes (standard library only), the
encrypted secret, backup codes, setup, confirm and reset. `pinUnlock` asks it for the staff member's state and
either unlocks, asks for a code, or opens a 10-minute window in which only the setup calls work. Everything
else in the server still looks at one thing, `sessions.admin_unlocked_until`, so no other handler changes.

## Rules

- **Off without the key.** `ADMIN_SECRET_KEY` unset: PIN only, exactly as before. A deploy can never lock the
  Owner out. With the key, two-step login is mandatory for every staff member.
- **First time:** after the right PIN the panel stays locked and the website shows the setup: scan the QR code
  (or type the key), enter the first code, save 8 one-time backup codes. Then the panel opens.
- **Every time after:** PIN and a code. A code works once (the accepted 30-second step is remembered) and is
  accepted one step early or late for clock drift. A backup code works in its place, once.
- Wrong codes count on the same counter as wrong PINs: five lock the panel for 15 minutes.
- Logging in no longer opens the panel by itself when two-step login is on.
- **Secrets** are stored encrypted (AES-256-GCM, key derived from `ADMIN_SECRET_KEY`, bound to the staff
  member's id, so a row copied to another account cannot be read). Backup codes are stored as keyed hashes.
- **Resets:** a staff member moves to a new phone from the panel with a fresh code. The Owner resets another
  staff member (`reset_2fa`, audited); nobody resets the Owner through the panel. Staff who are removed lose
  their authenticator.
- **Break-glass:** the Owner lost the phone and the backup codes → change `ADMIN_SECRET_KEY` in Render. No
  stored secret can be read any more, so everybody sets up again after their PIN. Whoever can change Render
  settings already controls the server, so this opens no new door.

## My calls (not written in the design)

- Off until the key is set, instead of on from the first deploy. The Owner switches it on when ready.
- TOTP sits on top of today's PIN unlock instead of replacing it now. The design's `admin_users` tables,
  levels, invites and approvals are plan 4b-2, and that plan removes `users.role` / `admin_scope` in one release.
- "Fresh code for high-risk actions" comes with approvals in plan 4b-2.

## Tasks (all done on `feat/staff-two-step-login`)

1. Migration `0034_admin_totp.sql`: `admin_totp`, `admin_backup_codes`, `sessions.admin_setup_until`.
2. Config `ADMIN_SECRET_KEY` (32+ characters or unset); `.env.example`, `docs/HANDOFF.md`.
3. `admin_totp.go`: `totpAt`, seal/open, `totpState`, `secondFactorTx`, `POST /v1/admin/totp/setup`,
   `/confirm`, `/reset`.
4. `pinUnlock` / `pinStatus` (`totp` field, `code`, `backupCode`, the setup window); `loginPin` stops opening
   the panel when two-step login is on; `adminUserAction` gains `reset_2fa` and clears the authenticator of
   removed staff.
5. Web: `web/index.html` (code field on the lock sheet, setup sheet with QR code, backup codes sheet, "Move
   authenticator to a new phone") and `web/crm.html` (code field). No Android change: no admin screens there.
6. Tests in `admin_totp_test.go`: `TestTOTPMatchesRFC6238`, `TestStaffTwoStepLogin`, `TestStaffTwoStepKeyChange`.

## Review focus (each has a test)

- The PIN alone never opens the panel once the key is set, on this device or after a fresh login on another.
- A code or a backup code cannot be used twice; another person's backup code does not work.
- A secret copied from another account's row is refused; the secret is never stored in plain text.
- Only the Owner resets a staff member; support staff cannot reset the Owner.
- After the key changes, an old code opens nothing.

## Checked by hand

A local DEV_MODE server with the key set, driven in a real browser at 360 px in light and dark: lock sheet →
setup sheet (QR code and key, no sideways scroll) → backup codes → locked again → wrong code stays locked →
right code opens → care desk asks for the code and opens.

## What the Owner does to switch it on (after the merge)

1. Install Google Authenticator on the phone.
2. Render → the service → **Environment** → **Add Environment Variable** → name `ADMIN_SECRET_KEY` → click
   **Generate** for the value → **Save Changes**.
3. After the deploy, open the website → **Admin** → enter the PIN → follow "Set up two-step login" → save
   the backup codes.
