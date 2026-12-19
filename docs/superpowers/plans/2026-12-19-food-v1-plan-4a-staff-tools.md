# Food v1, plan 4a: staff tools for orders

**Goal:** NeighborDoor staff can see every food order, find the ones that need a person, and end, move or
refund an order with the money following the design's table exactly.

**Spec:** [`docs/designs/food-delivery-v1.md`](../../designs/food-delivery-v1.md) §7.4 (staff refund limits,
accident row), §8.1 ("staff at any point before a final state", `failed`), §8.3 ("staff can unlock"), §9.5
(Orders, Refunds, Riders modules). Builds on plan 3b (`feat/food-kitchen-controls`).

**Why plan 4 is split.** The roadmap's plan 4 was three different things. They are now:

| Plan | What | Why separate |
|---|---|---|
| **4a (this)** | The order tools themselves, on today's staff login | Plans 3 and 3b left orders that only staff can resolve. Server only, behind the `food` switch |
| 4b | New staff accounts: `admin_users`, levels, roles with limits, invites, TOTP, approvals, reveal log | It replaces the live admin login in one release, and the Owner must enrol an authenticator app. It deserves its own PR and its own test on the real site |
| 4c | The admin web pages | Needs 4a and 4b, and the owner's screen design |

Every handler here asks for a permission key (`view_orders`, `manage_orders`, `refund_orders`) through
`adminFoodTx`, so plan 4b changes where permissions come from, not these handlers.

**Architecture:** `food_admin_orders.go` is what staff see, `food_admin_actions.go` is what staff do. An action
is one transaction: the staff member's row is locked and the permission checked again, then the order row,
then its delivery task; the audit row with the reason and before/after is written in the same transaction.
Ending an order goes through `closeFoodOrderTx` like every other ending. The money rules are pure functions
in `pricing`.

## Rules

- **Seeing.** `view_orders`. Phones are masked unless the staff member has `view_contacts`, and an unmasked
  read is audited. The two hand-over codes are never returned to staff.
- **Needs a person** (`flags`): no rider after the alert; more than 10 minutes past the promised time; a code
  locked; ended refused / not found / failed in the last 7 days and not marked reviewed; a refund Razorpay
  would not take.
- **Nobody acts on their own order**: not its customer, its rider, or the restaurant's staff (403 `own_order`).
- **Cancel** (before pickup). Before Accept: full refund. After Accept the fault decides:
  `customer` = the same terms as cancelling in the app; `restaurant` = it earns nothing, full refund;
  `platform` = the kitchen is paid for the food, an assigned rider gets the cancel pay, full refund.
  The customer reads "Cancelled by NeighborDoor support.", never the staff member's own words.
- **Fail** (after pickup). Full refund, the kitchen is paid. `platform`: the rider is paid for the ride;
  `rider`: not paid.
- **Reassign** (before pickup): the order goes back to the search with a new pickup code; it is not counted
  as the rider's drop.
- **Unlock**: clears the wrong-try lock of the pickup or delivery code. The right code must still be entered.
- **Refund** (closed, paid orders): an amount up to what is left of what the customer paid, borne by
  NeighborDoor or deducted from the restaurant (operations and Owner only, never more than the restaurant
  earned on the order). Two ledger rows that cancel out, tied to the refund's id.
  Limit per order, all of a role's refunds together: support ₹500, operations ₹1,000, Owner none.
- **Retry a failed refund**: back to `pending` with `tries = 1`, so the sender first asks Razorpay whether
  an earlier try got through.

## My calls (not written in the design)

- The fault choices for a staff cancel after Accept, and "the rider is paid unless it was the rider's fault"
  for `fail` (the design's accident row says the rider is "not charged").
- The refund limit counts per order, not per refund, so it cannot be split into smaller refunds. Above the
  limit the answer is "ask the Owner" until plan 4b adds approvals.
- A restaurant-borne refund needs `manage_orders`: a support agent cannot take money from a kitchen.
- Staff notes and the `reviewed` mark live in a new append-only table `food_order_notes`.
- The older care-desk note in `.claude/README.md` says an agent may refund up to ₹200. The food design
  (approved later) says ₹500 / ₹1,000, and that is what is built.

## Tasks (all done on `feat/food-staff-tools`)

1. `pricing`: `EndPlatformCancel`, `EndFailed`, `EndFailedRider`, with unit tests for each split and the
   "always balances" test extended to them.
2. Migration `0033_food_staff_tools.sql`: `food_order_notes` and four partial indexes.
3. `settleFoodOrderTx`: ledger kinds `platform/staff_cancel_cost` and `platform/failed_cost`.
4. Permission `refund_orders` (Owner, operations, support) and `staffRefundLimit`.
5. `food_admin_orders.go`: overview, orders list (keyset, flags, search), order detail, refunds list, riders,
   kitchen health.
6. `food_admin_actions.go`: `note`, `reviewed`, `cancel`, `fail`, `reassign`, `unlock`, `refund`, refund retry.
7. Tests in `food_admin_test.go`: `TestFoodStaffSeesOrders`, `TestFoodStaffCancelAndFail`,
   `TestFoodStaffReassignAndUnlock`, `TestFoodStaffRefund`.
8. Docs: `docs/api.md`, `docs/HANDOFF.md`, `CLAUDE.md` (latest migration), roadmap.

## Review focus (each has a test)

- A hand-over code must never reach staff (the detail JSON is searched for both codes).
- Unlock must not skip the code (a wrong code after unlock is still refused).
- Two refund taps at once cannot give back more than was paid (parallel requests: one 200, one 409).
- The per-order limit cannot be split, and a restaurant is never charged more than it earned.
- Staff who are part of an order cannot act on it; customers, kitchens and finance staff get 403 everywhere.

## Left for later

- Approval above the refund limit, invites, TOTP, reveal log: plan 4b.
- Charging the restaurant or rider after a `refused` order is reviewed; a strike for a rider-fault `fail`;
  complaints with photos: plan 7.
- A free replacement order after an accident (design §7.4 "new order free"): with remakes, plan 7.
- GST treatment of a refund deducted from a restaurant: a question for the CA.
- The web pages: plan 4c.
