# Food v1, plan 3b: kitchen controls (missing dish, more time, busy mode)

**Goal:** a kitchen can say one dish cannot be made, ask for a little more time, or slow its promises for an
hour, and the customer's money follows each of those exactly.

**Spec:** [`docs/designs/food-delivery-v1.md`](../../designs/food-delivery-v1.md) §7.4 ("One item unavailable"), §8.1,
§8.2, §8.3 (promised time). Builds on plan 3 (`feat/food-dispatch`).

**Architecture:** the money rule is one pure function, `pricing.Remove(bill, removedLines)`, which returns the
smaller bill and the refund. `food_order_changes.go` holds the three controls; `acceptFoodOrderTx` is the one
place an order becomes `accepted`. Order lines stay append-only: a removed line is a row in
`food_order_item_removals`.

## Rules

- **A dish cannot be made.** Before accepting, once per order, the kitchen names the dishes. At least one must
  remain (otherwise: reject). The order stays `placed` with `hold_until`; the kitchen's own answer timer stops
  and it cannot accept until the customer answers. The dishes are switched off on the menu.
- **The customer chooses** within `itemChoiceMinutes` (3): `send_rest` or `cancel`. No answer: cancelled by the
  system with a full refund, and it is not counted as a missed order for the kitchen.
- **Send the rest:** the dish and its tax are refunded at once; the order's bill columns become the smaller
  bill; `removed_paise` records what came off. The order is accepted in the same transaction, even when what
  is left is below the restaurant's minimum. Every later ending settles on the smaller bill, so the ledger
  (payment, the early refund, the final split) sums to zero and no more than what was paid can ever go back.
- **More time:** while cooking, once, 5 or 10 minutes. The customer's promised time moves and they are told.
  The rider's wait bonus is still counted from the kitchen's first promise.
- **Busy mode:** 10 or 20 extra minutes for one hour, or off. The customer sees the longer cooking time in the
  restaurant list, and an order accepted while busy is promised later. It ends by itself.

## My calls (not written in the design)

- "Send the rest" accepts the order for the kitchen. Reporting a missing dish is the promise to cook the
  others; a second Accept tap would only add a way for the order to be missed after the customer already waited.
- The missing dish is switched off on the menu until the kitchen switches it on again.

## Tasks (all done on `feat/food-kitchen-controls`)

1. Migration `0032_food_kitchen_controls.sql`: `food_settings.item_choice_minutes`; `food_orders.hold_until`,
   `removed_paise`, `extended_min`; the refund ceiling becomes `to_pay_paise + removed_paise`;
   `food_order_item_removals` (append-only).
2. `pricing.Remove` with `TestRemoveLines`.
3. Kitchen actions `unavailable {itemIds}` and `extend {minutes}`; `PUT …/busy {extraMinutes}`.
4. Customer `POST /v1/food/orders/{id}/choice {choice}`; the sweep cancels unanswered choices.
5. Views: `holdUntil`, `removedPaise`, `extendedMin`, `removed` on each line; the rider's item count leaves
   removed lines out.
6. Tests `TestFoodItemUnavailable`, `TestFoodBusyMode`.

## Review focus

1. Refunding more than was paid: a dish removed, then the kitchen cancels (tested).
2. The kitchen's timer and the customer's timer acting on the same order (the missed sweep skips held orders).
3. Someone else choosing for the customer, or the customer acting as the kitchen (404 in both, tested).
4. A kitchen using "unavailable" on every order to stop its answer timer: possible once per order for 3
   minutes; the count of such orders per kitchen belongs on the staff dashboard (plan 4).

## Left for later

- Removing part of a line (2 of 3 portions): whole lines only in v1.
- Recomputing the promised time when a rider is assigned late (still set once on Accept, plus the extension).
