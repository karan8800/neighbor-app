# Payment, ride and food-order fixes

Validated locally on 24 October 2026. No GitHub push or live deployment was performed.
Android source version: **1.2.2+5**. This report covers the local changes after v29.

## Resulting behavior

- **Online payments:** a checkout is bound to the exact accepted deal, payer, receiver and
  amount. Reopening a deal requires a new checkout, even when the same helper is chosen
  again. Concurrent starts reuse one valid provider order. Verification re-fetches the
  provider payment and validates its identity, amount and state.
- **Conflicting captures:** a captured payment for an obsolete or already-paid deal is
  stored in `rzp_payment_reviews`. It cannot replace the current payment or complete a
  replacement deal. An unresolved review blocks new payment and cancellation/reopen
  operations on that post. Refunds/reconciliation remain manual; see HANDOFF section 8.
- **Paid rides:** cash, UPI and Razorpay confirmation keep a ride accepted. Its seat stays
  reserved and its chat stays open until the passenger explicitly selects **Mark done**.
  Payment labels and help text match this behavior on web and Android.
- **Ready-food orders:** web and Android save an immutable request with a random
  `requestId` before POST. A lost response, retry or restart reuses it. The server saves
  the receipt, order, stock deduction and chat message in one transaction. A repeated
  key with different contents is rejected. Pending orders remain recoverable even when
  the original listing is missing from the nearby feed.
- **Multiple browser tabs:** journal save, send snapshot and conditional cleanup share
  a Web Lock for the buyer/listing. A late response cannot erase a newer pending order.
  Browser storage and Web Locks must be available; otherwise ordering stops with a
  friendly message before POST. Android similarly stops if its journal cannot be saved.

## Verification performed

| Check | Result |
|---|---|
| Go vet, all server packages | Passed |
| Go suite with race detector and real PostgreSQL/PostGIS | 36 top-level tests and 8 subtests passed; no failures, skipped tests or reported races |
| Flutter analyzer | No issues found |
| Flutter unit/widget suite | 18 tests passed |
| Node tests using the website's actual extracted JavaScript | 11 tests passed |
| Website JavaScript syntax and Git whitespace checks | Passed |
| Local Chrome end-to-end test, 360px viewport | Passed in light/dark payment views; no page errors or horizontal page overflow |

Backend regressions cover changed helpers (including choosing the same helper again),
legacy checkout invalidation, cash/online conflicts, stale captures and review retention,
concurrent checkout starts, signed webhook/provider mismatches, paid-ride state and seats,
blocked cancellation during review, single-connection database transactions, and eight
concurrent identical food-order requests.

Mobile tests cover persisted immutable requests, restart recovery, account separation,
missing-listing recovery, failure retention/cleanup, and payment panels in both themes.
Browser-journal tests include two tabs sharing storage and locks, lost responses,
unavailable storage/locks, delayed old cleanup, and stale retry dialogs.

The Chrome scenario used synthetic local accounts and a disposable database. It committed
a food order on the server and deliberately discarded two HTTP responses, then reloaded
and retried. It observed exactly one order and one stock deduction. It also booked a real
local ride, confirmed cash receipt, sent a chat message while paid, and completed the ride
through the passenger's Mark done action.

## Reproducing the checks

Server checks ran in Linux containers using Go 1.24.7 and PostGIS 16-3.5. Set
`TEST_DATABASE_URL` to a **disposable test database** first: the integration suite resets
its public schema. From `server/`:

```sh
go vet -mod=readonly -p=1 ./...
go test -mod=readonly -p=1 -race -json ./... -count=1
```

Mobile checks ran using Flutter 3.44.0 / Dart 3.12.0. From `mobile/`:

```sh
flutter pub get
flutter analyze
flutter test --concurrency=1 --reporter expanded
```

From the repository root:

```sh
node tools/test_order_retry.cjs
python tools/e2e_payment_order.py /path/to/screenshots
```

The Python check requires Playwright, Chrome, and a disposable `DEV_MODE` server at
`http://localhost:8089` (or a local `NEIGHBOR_TEST_URL`). It refuses non-local hostnames.

This workstation's raw Go/Flutter logs and browser screenshots are retained in
`C:\Users\karan\OneDrive\Documents\chat project\neighbordoor-fix-validation`.
The isolated source/review copy is in the adjacent `neighbordoor-fixes` folder.

## Review and limits

The code review covered correctness, security, architecture, consistency, performance,
testing, observability and release concerns. Four actionable issues were fixed during
review: a nested database connection acquisition, cancellation during payment review,
Android recovery for a missing listing, and the cross-tab browser journal race. Focused
regressions and the final suites passed after those fixes.

Razorpay behavior was tested against a controlled fake provider API, including HMAC
verification and webhook paths. No real money was moved and no live Razorpay/Route
account was exercised. No APK/AAB was built, signed or installed on a physical phone.
These checks do not establish live provider credentials, payout setup or device behavior.
There is no Android end-to-end run that drops an HTTP response inside the live order
sheet; mobile recovery is covered by journal and widget tests. The payment suite checks
conflicting outcomes and concurrent starts but does not pause provider capture while a
cash confirmation or reopen races for the same post lock.

Existing cleanup can delete old posts and their provider-order rows before a late payment
callback arrives. The new review table preserves incidents already recorded, but a
callback for a completely deleted/unrecognized order still needs provider reconciliation.
That wider retention redesign is outside these changes. There is no automatic refund
worker or review dashboard in this release.

## Handoff for a future release

No release action was performed. The changes include append-only migrations
`0012_food_order_requests.sql` and `0013_payment_deal_binding.sql`. The backend migration
runner applies them at startup. Release the backend before clients that rely on the new
retry receipt. Older installed clients remain compatible but must update to gain safe
retry recovery. Existing unpaid Razorpay links without a deal snapshot must be replaced
with a fresh checkout. No new environment variables are required.

Before a later release, designate the operator responsible for payment review/refunds and
follow HANDOFF section 8. After release, verify one food retry and each supported ride
payment method in the deployment's test environment. Check that food stock is deducted
once, paid rides retain seats/chat, and payment-review cases do not overwrite the ledger.
Monitor checkout errors and the `online payment needs reconciliation` log, and query
unresolved `rzp_payment_reviews`. Resolve an incident only after checking its provider
payment/transfer and documenting the manual outcome. Do not clear a review merely to
unblock another payment.
