# Admin control centre: implementation and validation

25 October 2026. Local branch `feat/admin-control-centre`, based on main `a5f3c47`. Nothing from this admin task has been pushed, merged or deployed. The production Android app remains the previously published 1.5.0+1001 release.

**Release status: not ready.** Functional implementation and regression testing are complete, but the independent break-it review reproduced three defects. They are intentionally reported without fixes, following the user's instruction for the review phase. Verified Owner identity configuration is also still required; no real account was guessed or promoted.

## Implemented behavior

- Overview, Customers, Orders, Payments, Staff, Activity and Settings tabs, with server-side search, filters, pagination and global totals.
- Explicit Owner login configuration; full phone/email in Owner customer views when the customer supplied them. Operations, Support and Finance have distinct intended permissions. Individual staff names remain visible.
- Mandatory panel unlock, optional separate panel PIN, persistent attempt lockout, and session revocation when staff access or credentials change.
- Reason and confirmation for privileged actions. Changes and before/after audit records commit together; audit failure rolls the mutation back. Sensitive contact/finance reads are logged without copying raw contact values into audit details.
- Safe order handling: no permanent deletion, no cancellation/rewrite of paid or reconciliation-pending deals, and single stock restoration for unpaid food cancellation. Multi-leg journey cancellation remains in the existing passenger/rider flow.
- Payment ledger, fee confirmation and unresolved provider-payment queue. No simulated refund or unsupported provider-resolution button.
- Web panel link opens the intended admin view after login. Existing mobile/browser single-session behavior remains: browser login can sign the mobile session out.
- New admin browser coverage in CI; project guidance records TDD, unit/integration coverage and independent failure/security review.

## Regression evidence

Failing tests were observed before fixes: legacy admin close/delete could mutate paid bookings, food cancellation did not restore stock, panel PIN changed the account PIN, missing PIN bypassed panel lock, pagination endpoints were missing, and Flutter replaced the staff name with the business label. The legacy behavior was reproduced in an isolated snapshot of `2539dfe`, not against production.

| Check | Result |
|---|---|
| Full Windows Go suite | 102 top-level tests + 104 subtests passed; no skips. One subsequently added active-listing-count regression also passed. |
| Pinned Go 1.24.7 vet and full race suite | Passed: 103 top-level tests + 104 subtests, no skips, no race-detector failures. Release-report gate passed. |
| Flutter 3.44 strict analyzer and locked dependencies | Passed; no analyzer issues. |
| Flutter tests | 123 passed. |
| JavaScript regressions and web/Python syntax | 55 tests passed; static checks passed. |
| Python release safeguards | 63 passed. |
| Admin browser journeys | Passed: Owner contacts, 26-record pagination/history, search reset, reason/confirmation, audit, reconciliation queue, Support API denial, PIN lock/unlock, 360px dark mode and desktop. |
| Existing payment/order browser journey | Passed: two lost-response requests produced one food order; paid active ride chat/completion remained usable. |
| Existing map/notification browser journey | Passed: stale response/GPS races, selection validation, map failure fallback and notification retry. |
| Existing nearby-location browser journey | Passed: movement, lifecycle pause/resume, manual selection priority, saved-area fallback and account/session recovery. No application page errors; Playwright emitted cancellation messages while closing deliberately held requests. |
| Local Android compile | Release-mode compile passed using the test configuration. No APK was published or offered for customer installation; production signing keys were not read. |

Tests used separate disposable local PostGIS databases and fake accounts/providers. No customer data or real payment was used. Local evidence is in the sibling `neighbordoor-updater-validation` directory; the baseline red proof is in sibling `neighbordoor-admin-baseline/admin-legacy-red.log`.

## Unapplied independent review findings

These are reproduced defects, not successful security checks. The independent review used source analysis, separate reviewers and isolated HTTP/database proofs. It did not attack production or certify the whole application.

1. **P2 — Restricted staff can receive raw UPI identifiers in order payloads.** The customer-profile response masks values, but the shared privileged post builder still fills `people[*].upi`. Support/Operations can recover a payout identity through Orders or customer history. Enforce the intended data capability across the entire response and add complete-payload permission tests.
2. **P2 — Private file access still uses a blanket admin exemption.** Scoped staff can access private attachments and generate download links, including after panel lock. File access must distinguish an ordinary participant's legitimate access from privileged admin access and enforce scope plus active panel unlock for the latter.
3. **P2 — Payment ledger can show a different checkout's provider references.** The ledger joins the newest checkout for a post rather than the checkout that produced the recorded payment. An abandoned checkout followed by cash settlement, or an older delayed online capture, can show misleading reconciliation IDs. Associate the actual settlement and show unrelated checkout attempts separately.

The read-only review receipt and its isolated proof source/output are stored locally under `docs/reviews/20261025-admin-independent/`. Pre-existing release review files are preserved separately and are not part of this implementation.

Additional coverage limits: the review identified a possible actor/target row-lock inversion between concurrent staff changes and finance confirmations; it was not reproduced and is not counted among the three validated findings. Dedicated signed-Google-token integration tests for Owner email promotion and re-login of removed email-allowlisted staff remain desirable; helper-level identity tests do not exercise that whole path.

## Remaining release work

Resolve and retest the three findings before release. Set `OWNER_EMAILS` to the owner's actual verified Google login or `OWNER_PHONES` to the OTP-verified login number; legacy `ADMIN_*` membership alone never grants Owner access. Re-run the quality gate for the final patch. Back up the production database before forward migration `0016_admin_security.sql`, then validate Owner unlock, harmless customer search, staff denial and existing order flows. Details and rollback/monitoring triggers are in [ADMIN_CONTROL_CENTRE.md](ADMIN_CONTROL_CENTRE.md).

This task has not changed GitHub, Render configuration, live records, Android signing secrets or the APK download/update channel. Production deployment and an updated APK require a separate approved release of the reviewed fixes.
