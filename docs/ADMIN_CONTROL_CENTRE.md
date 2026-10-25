# Admin control centre

Local implementation, 25 October 2026. This document does not certify a live deployment. The three findings in the earlier [ADMIN_VALIDATION.md](ADMIN_VALIDATION.md) checkpoint have follow-up fixes for UPI serialization, private-file authorization and payment references. The latest verification/release status is recorded in [HANDOFF.md](HANDOFF.md).

## Access and owner setup

The web panel opens at `/#admin`, including after login. Android's existing Admin panel link opens this same panel. Browser login currently follows the app's existing single-session policy and can sign the mobile session out.

Set `OWNER_EMAILS` to the existing owner's verified Google login email, or `OWNER_PHONES` to their OTP-verified E.164 mobile number. These are comma-separated deployment settings, not passwords. Do not guess the identity from a public contact email. No owner is inferred from legacy staff membership. Existing `ADMIN_EMAILS` / `ADMIN_PHONES` administrators retain operational access; an explicitly removed staff member is not silently promoted again on login. Owner assignment is configuration-only.

| Role | Access |
|---|---|
| Owner | Full phone/email when supplied, customers, orders, finance, staff, settings, activity |
| Operations | Masked contacts; customer name/area corrections, pause/unpause, safe order management |
| Support | Masked customer profiles and read-only orders; no raw UPI in admin order/history responses and no unrelated private-file access |
| Finance | Ledger, payment references, reconciliation queue, fee-receipt confirmation |

The admin endpoints check their permissions, including UPI serialization through order/history responses. Panel unlock is mandatory, expires after 15 minutes idle, and PIN attempts have a persistent lockout. An optional separate admin PIN does not change the account login PIN. Before that PIN is configured, the recently entered account PIN provides the unlock. PIN reset and staff changes revoke sessions, pending login challenges and push registrations. PIN/OTP/password secrets are never exposed.

Ordinary uploaders, chat/order participants and eligible marketplace buyers retain their existing file access. Only an authenticated Owner with `view_private_files` and an active panel unlock can additionally read unrelated private files; that read is audited before bytes are served. Private responses use `no-store`. Signed external-viewer links carry ordinary file access only, including previously issued links: Owner access to unrelated files stays in the authenticated web panel. Public listing photos retain caching.

## Daily operations

- Overview uses database-wide aggregates, with active, visible listings counted as open.
- Customers and Orders have server search, filters and pagination. Customer history is paginated without the former 50-record cap. A missing phone/email is shown as unavailable.
- Customer corrections change name/area only. Verified login identities and payout destinations use the customer's own verification flow.
- Staff assignment, PIN reset, commission, collection UPI and announcements are limited to the Owner.
- Actions require a reason and show confirmation. The change and its audit entry commit together. Full-contact reads and finance views are audited; credentials are excluded from logs.
- Permanent deletion is disabled. Finished requests can be archived while retaining payment and order records. Paid/pending-payment requests cannot be cancelled, closed or rewritten. Unpaid food cancellation restores stock once through shared customer/admin logic.
- Admin cancellation of multi-leg journeys is blocked to avoid partial itinerary changes; the passenger/rider uses the existing cancellation flow.
- Payments show provider references from a paid Razorpay checkout matching the recorded payment's method, post, payer, payee and canonical reference. Unrelated/abandoned checkouts are not displayed as settlements, and full matched provider IDs are searchable. A separate pending reconciliation queue remains read-only. This panel does not issue refunds or mark provider problems resolved.

## Verification and release

New tests cover role boundaries, raw contact access, missing PIN lock bypass, separate PIN/recovery behavior, session revocation, audit rollback, old-record pagination, global totals, paid-seat preservation, stock restoration and cancellation/payment races. Browser automation covers real local API flows, desktop and 360px dark mode. Flutter retains individual staff names rather than replacing all staff with the business label.

Run `make test-server` with a disposable PostGIS database, `make test-web`, `make test-mobile` and `tools/e2e_admin.py` against a local DEV_MODE server. The browser CI job now includes admin journeys. Never point these tests at production; the Go suite recreates its schema.

Before release: set and verify the explicit owner identity, back up the database, run quality checks, deploy forward migration `0016_admin_security.sql`, then verify owner login/unlock and a harmless customer search. Roll back application code if login or core order flows regress; do not reverse/delete the migration or transaction history. Watch admin 401/403/423/5xx rates, audit-write failures and cancellation errors for the first release day. No production behavior is claimed from local tests alone.

Deployment remains pending approval. Hardware MFA/SSO, provider refunds and a dedicated browser session separate from the mobile login are outside this implementation.
