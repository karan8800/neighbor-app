# NeighborDoor Food v1: roadmap of plans

Spec: [`docs/designs/food-delivery-v1.md`](../../designs/food-delivery-v1.md) (approved by the owner on 2026-12-19).

The spec covers several subsystems, so it is built as a series of plans. Each plan ends with working, tested
software behind the `food` service switch (off in production until the closed beta) and gets its own PR.
A plan is written in detail only when the one before it is merged, so it can use the real names and files.

| # | Plan | Delivers | Depends on |
|---|---|---|---|
| 0 | Safety first | Docker test setup on the owner's PC; phase 1 security and phase 2 reliability fixes from the 2026-12-03 review (DEV_MODE OTP, PIN oracle, DB timeouts, idempotent POSTs, loadtest guard) | – |
| **1** | **Foundation** ([plan](2026-12-19-food-v1-plan-1-foundation.md)) | Pricing engine, service switches, food settings, restaurants and menu, customer browse + price quote | – |
| **2** | **Ordering and money** ([plan](2026-12-19-food-v1-plan-2-ordering.md)) | Addresses, server cart, orders state machine, Razorpay payment and refunds, ledger, every row of spec 7.4 | 1 |
| **3** | **Dispatch** ([plan](2026-12-19-food-v1-plan-3-dispatch.md)) | Rider offers, pickup/delivery codes, seal photo, tracking, timers, rider pay and every delivery ending | 2 |
| **3b** | **Kitchen controls** ([plan](2026-12-19-food-v1-plan-3b-kitchen-controls.md)) | A dish that cannot be made (customer chooses, partial refund), more time once, busy mode | 3 |
| **4a** | **Staff tools for orders** ([plan](2026-12-19-food-v1-plan-4a-staff-tools.md)) | Staff see every order, the ones that need a person, refunds, riders and kitchen health; cancel, fail, move to another rider, unlock a code, refund within a role limit, retry a stuck refund | 3b |
| **4b-1** | **Staff two-step login** ([plan](2026-12-19-food-v1-plan-4b1-two-step-login.md)) | TOTP after the PIN for the admin panel and care desk, backup codes, resets; off until `ADMIN_SECRET_KEY` is set | 4a |
| **4b-2** | **Staff accounts** ([plan](2026-12-19-food-v1-plan-4b2-staff-accounts.md)) | Invitation-only staff, the `support_lead` role and levels, refund approval by a second person, contact reveal with a reason, fresh code for high-risk actions. Staff stay in `users.role` / `admin_scope` | 4b-1 |
| **4c** | **Food desk page** ([plan](2026-12-20-food-v1-plan-4c-food-desk-page.md)) | `/ops`: the web page for 4a and 4b (orders, approvals, refunds, riders, kitchens, team invites) with its own strict CSP. A separate admin domain comes later | 4a, 4b |
| **5a** | **Customer app, part 1** ([plan](2026-12-20-food-v1-plan-5a-customer-app.md)) | Gallery and payment page on the server; the Android food app behind the `food` switch: home, gallery, menu, cart, addresses, payment, tracking, history, profile | 2, 3 |
| 5b | Customer app, part 2 | Moods and banners, ratings and reviews, kitchen photo updates, account deletion | 5a |
| 6 | Partner app and rider app | Restaurant and rider apps to their Penpot wiring | 3, 5 |
| 7 | Trust | Ratings, reviews, complaints, flags, strikes, appeals | 2 |
| 8 | Reels, sharing, Refer & Earn | Media storage, reels, creator commission, share links + App Links, credits | 5, 7 |
| 8a | Reels storage and server (done early, 20 December 2026) | Cloudflare R2 bucket, presigned upload and play links, staff review, feed, migration 0036 | 5a |
| 9 | Payouts and launch | Payout runs, reports, load test, independent break-it review, closed beta | all |

Plans 0 and 1 do not touch each other's files and can run in either order; plan 0 must be merged before the
closed beta.
