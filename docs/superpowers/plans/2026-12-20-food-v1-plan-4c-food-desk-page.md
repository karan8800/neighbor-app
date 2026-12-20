# Food v1, plan 4c: the food desk page

**Goal:** give staff screens for the food tools built in plans 4a, 4b-1 and 4b-2, which until now were API only.

**Spec:** `docs/designs/food-delivery-v1.md` (§9 staff use the web admin panel) and the API in `docs/api.md`
("Food staff tools", "Staff accounts").

## What was built

One new self-contained page, `web/ops.html`, served at **`/ops`** ("NeighborDoor Food desk"). It follows the care desk
page (`web/crm.html`): one file, inline CSS and JavaScript, system fonts, no outside resource, light and dark, phone
width first. No new endpoint, table or environment variable: the page only calls what plans 4a–4b already check.

| Tab | Needs | What staff do |
|---|---|---|
| Overview | `view_orders` | Counts: orders that need a person, going on, refunds refused or on their way, riders, kitchens, today. A banner when orders are paused |
| Orders | `view_orders` | Views (need a person, going on, closed, all), search, paging; one order with bill, people, times, delivery, payment, refunds, ledger, notes and history |
| Approvals | `refund_orders` | Waiting and decided refund requests; approve, reject or withdraw with a reason |
| Refunds | `view_orders` (retry: `refund_orders`) | Refused, on their way, all; send a refused refund again |
| Riders | `view_orders` | Who is online, the order in hand, battery, today's count |
| Kitchens | `view_orders` | Health for 7, 30 or 90 days |
| Team | `manage_staff` (Owner) | Create an invite (code shown once), list invites, cancel an open one |

Order actions come from the server's `actions` list for that order and that staff member: note, reviewed, cancel (with
whose doing), fail, find another rider, unlock a code, refund. The refund form reads `refundablePaise` and
`refundLimitPaise`: an amount above the staff member's own limit becomes "Ask for approval" (`requestApproval`), so
nothing is refunded until a second person approves. A masked phone number has **Show number** for staff with
`reveal_contacts`; it asks for a reason and the number stays on screen only until the order is closed or refreshed.

## Decisions

- **Own page, own policy.** `/ops` is served with `opsPagePolicy` (`default-src 'none'`, inline script and style of the
  page itself, `connect-src 'self'`, no frames, forms or base). The main site's policy has to allow Google sign-in,
  fonts and map tiles; the desk needs none of them. A separate admin domain is still a later step (needs Karan's
  domain decision); the page works unchanged on one.
- **Same lock as the admin panel.** PIN, then the authenticator code when two-step login is on. First-time setup of
  two-step login stays on the main site; the desk says so. **Lock** locks the login for both pages.
- **New code only when the server asks.** A form shows the 6-digit field after `fresh_code_required`, sends it to
  `POST /admin/fresh`, then repeats the action.
- **Nothing kept in the browser.** No storage; the order link is `#order=<id>` and only an order id is accepted.
- **Refresh by polling** every 20 s while the tab is visible and no form is open; a failed background refresh keeps
  the screen. The staff food endpoints have no realtime channel yet.
- **Changing or ending a staff member's access** stays in Admin → Customers on the main site (already built in 4b-2).

## Tests

- `tools/test_ops.cjs`: the page's helper block (money, statuses, tabs by permission, order links, refund plan, errors)
  and that the page loads nothing from outside and stores nothing.
- `TestOpsPageIsServed` (`server/internal/app/support_test.go`): `/ops` is served with the strict policy and `/crm` is not changed.
- `tools/e2e_admin.py`: Owner opens `/ops`, creates and cancels an invite, locks; Support sees no Team tab.
- By hand in Chrome at 360 px, light and dark, on a seeded disposable database: note, refund above the limit →
  approval by the Owner, show number, refunds, riders, kitchens, invite, lock, signed-out and customer screens.

## Not in this plan

- Restaurant and menu management screens, delivery areas and food settings (API exists since plan 1; screens come with
  onboarding in plan 6).
- Opening proof photos (needs signed short-lived links; plan 7).
- Realtime updates for the desk; exports; a separate admin domain.
