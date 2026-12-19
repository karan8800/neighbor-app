# Food v1, plan 2: ordering and money

**Goal:** a customer can order from a live restaurant, pay online, and every way the order can end before a
rider exists leaves the right money with the right party.

**Spec:** [`docs/designs/food-delivery-v1.md`](../../designs/food-delivery-v1.md) §6 (cart and orders, money),
§7.3–§7.5, §8.1–§8.2. Builds on plan 1 (`priceCart`, service switch, restaurants, menu).

**Architecture:** handlers and SQL in `server/internal/app/food_order*.go` and `food_addresses.go`; money
rules stay in `internal/food/pricing`. One transition = one transaction with the order row locked first.
Refunds are decided in that transaction as `pending` rows and sent to Razorpay afterwards (outbox).

## Global constraints

- Amounts come from the server. A payment counts only after signature check + re-fetch; finishing is idempotent.
- Money in paise; the bill columns carry a `CHECK` that they add up; ledger rows of an order sum to zero.
- Ledger sign: positive = NeighborDoor owes the party (or keeps it, for `platform`); the customer's payment is negative.
- No cash on delivery. No card/UPI/bank details stored.
- Customer cancel: free before Accept; after Accept only delivery fee + tip come back (§7.4).

## Tasks (all done on `feat/food-orders`)

1. Migration `0030_food_orders.sql`: `addresses`, `food_orders`, `food_order_items`, `food_order_events`
   (trigger), `food_payments`, `food_refunds`, `food_ledger`; `food_settings.pay_minutes`, `accept_minutes`.
2. Addresses: list, add (flat + pin required, 10 max), remove (archive).
3. Place order: `POST /v1/food/orders` with `idempotencyKey` → `pending_payment` + Razorpay order.
4. Payment: `POST /v1/food/orders/{id}/pay` and the webhook → `finishFoodPayment` → `placed`, or a full
   refund when the order can no longer be made.
5. Restaurant: list by tab; accept, reject, ready, cancel.
6. Customer: list, detail, cancel.
7. Settlement: `settleFoodOrderTx` (refund-all, customer-cancel-after-accept) + balance check.
8. Sweep: expire unpaid orders, mark unanswered orders missed, send refunds with retry.

## Review focus

1. A payment answer arriving twice, late, or for a dead order (callback and webhook in any order).
2. Pay and cancel at the same moment.
3. Same idempotency key from parallel requests.
4. Another restaurant or customer reaching an order by id.
5. Razorpay down while a refund is due.

## Deliberately left for later plans

- Server-side cart (`carts`): the order request carries its lines; the cart arrives with the customer app (plan 5).
- "One item unavailable" choice, extend-time and busy mode, promised time (plan 3, with dispatch timers).
- Rider pay (₹20 when a rider was assigned), delivered/not-found/refused/failed outcomes, OTPs, seal photo (plan 3).
- Staff cancel, refund queue for `failed` refunds, refund webhooks (`refund.processed`) (plan 4).
- Realtime updates for food orders over the hub (plan 3/5); push notifications are already sent.
- Counting a restaurant's misses and rejections, and closing the kitchen after three misses in a day (plan 3).
- A second captured payment on one Razorpay order, or a captured payment whose amount differs from the order's:
  refused and logged, not auto-refunded (Razorpay allows one successful payment per order for the order's
  amount). The admin panel gets a payment-review queue for these (plan 4).
- The gateway fee is read when the payment is recorded; if Razorpay has not filled it in yet it is stored as 0
  and is not refreshed (settlement reports in plan 9 read the fee again).
- A nightly job asserting every settled order's ledger sums to zero (plan 9); today the sum is enforced inside
  each settling transaction.

## Found by the independent review and fixed before the first push

- A captured payment whose answer never reached the server could end as an expired order with no refund:
  the sweep now asks Razorpay about every unpaid order before expiring it, and keeps the order open while
  Razorpay cannot be reached. Food ordering also requires the webhook secret.
- A refund re-sent after a lost answer could be paid twice: from the second try the server first looks for a
  Razorpay refund carrying the row's id as receipt and adopts it. Nothing relies on header de-duplication.
- One order that cannot be closed no longer blocks the sweep for the orders behind it.
- With the `food` switch off, a waiting order is offered no checkout and a payment that still arrives is refunded.
- A failed capture call is re-checked (auto-capture accounts, lost answers) before the customer sees an error.
- Rate limits on payment confirmation and order detail; the kitchen is not notified about orders it never saw;
  the key of a closed order answers 409 `order_closed`.
