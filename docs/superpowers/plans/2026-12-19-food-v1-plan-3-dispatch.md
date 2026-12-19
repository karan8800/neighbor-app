# Food v1, plan 3: dispatch (riders and delivery)

**Goal:** an accepted order finds a rider, is handed over with two codes and a seal photo, is tracked to the
door, and every way a delivery can end leaves the right money with the right party.

**Spec:** [`docs/designs/food-delivery-v1.md`](../../designs/food-delivery-v1.md) §6 (delivery), §7.2, §7.4, §8.1–§8.4,
§9.3, §9.4, §11. Builds on plan 2 (`closeFoodOrderTx`, `settleFoodOrderTx`, the ledger, the refund outbox).

**Architecture:** the money rule for each ending is one pure function, `pricing.Close`; `settleFoodOrderTx` only
turns its result into ledger rows. Dispatch lives in `food_dispatch.go` (who is asked, when), the rider's actions in
`food_rider.go`, the kitchen's in `food_order_partner.go`. A rider is an approved row of the existing `captains`
table. A `dispatcher` goroutine runs every 5 seconds, because an offer lasts 30 seconds and the sweep runs every 30.

## Global constraints

- Locks are taken in one order everywhere: order row → its delivery task → one captain row claimed with
  `SKIP LOCKED`. No outside call is made while a row is locked.
- One rider is asked at a time, nearest to the restaurant first. A rider who declined or dropped an order is not
  asked about it again; one who did not answer is asked again in the next round.
- Each party sees only its own code: the rider the pickup code (reads it to the restaurant), the customer the
  delivery code (tells it to the rider). The kitchen sees neither. Three wrong codes lock entry for 2 minutes.
- Phone numbers, the address and the rider's position are returned only while the delivery is active.
- "I'm at the restaurant" and "I'm at the door" are checked against the rider's last position (300 m, 2 minutes
  fresh), so the wait bonus and the not-found clock cannot be started from elsewhere.
- Every ending goes through `closeFoodOrderTx`: settle once, ledger sums to zero, then the task is closed.

## Tasks (all done on `feat/food-dispatch`)

1. Migration `0031_food_dispatch.sql`: `delivery_tasks`, `delivery_offers`, `rider_track`, `order_photos`;
   rider columns on `captains`; `restaurants.phone`; seven new `food_settings` values; order timeline columns.
2. `pricing.Close(bill, lines, Closing, settings)`: delivered, refund-all, customer cancel, restaurant cancel,
   refused, no rider; three rider settings in the order's snapshot (cancel pay ₹20, wait bonus ₹10 after 10 minutes).
3. Dispatch: task on Accept, sequential offers with rounds and timeouts, "no rider in 10 minutes" alert to staff
   and the kitchen, release of an order held by a suspended or paused rider.
4. Rider endpoints: home, online (location + battery ≥ 15%), position ping (one row per rider, a sampled track
   during a delivery, the customer told at most every 5 s), break, offer accept/decline, task actions.
5. Kitchen: `ready` needs a seal photo taken by its own staff; `pickup` with the rider's code; promised time on Accept.
6. Customer view: delivery status, rider (name; phone and position while active), delivery code, seal photo,
   what a cancellation would refund right now.
7. Endings: `delivered`, `not_found` (two calls + 10 minutes at the door), `refused` (photo required), customer
   and restaurant cancel with a rider assigned (₹20 to the rider), wait bonus, tip, and "no rider found" (full refund).
8. Kitchen closes itself after three missed orders in a day and staff are alerted.
9. Realtime notice `{type: "food", food: <order id>}` to everyone on the order, and `food_loc` to its customer.

## Review focus

1. Two riders, two servers, one order: accept racing a timeout, a decline, a cancel.
2. A rider or kitchen reaching an order, a code or a photo that is not theirs.
3. Guessing a 4-digit code.
4. A rider paid twice, or not at all, after a drop and a second rider.
5. A delivery nobody can move: no rider nearby, a rider suspended mid-way.

## Found by the independent review and fixed on this branch

1. An order with no rider nearby never ended, and cancelling it cost the customer the food. Now: full refund on
   cancel once the alert time has passed, and the server gives up after three times that (`EndNoRider`).
2. A rider who went silent kept the order and earned the ₹20 cancel pay. Now released after 3 minutes without a
   position, counted as a drop, and cancel pay goes only to a rider actually holding the order.
3. "Customer not found" rested on the rider's own taps. Now: 2 minutes between counted calls, the rider must still
   be at the door, and staff are alerted.
4. The wait bonus was paid even when the kitchen was on time. It now counts from the later of the rider's arrival
   and the kitchen's own promised ready time; a seal problem can be raised only at the restaurant.
5. A seal or refusal photo could be reused. A photo must be new, the sender's own, taken during this order, and
   can be attached once (unique index).
6. The rider saw the flat and the customer's phone from assignment. Now only after pickup.
7. Paused staff could act on orders; a suspended rider carrying food could not send a position. Both fixed.
8. A rider who never answers was asked forever: three unanswered offers take them offline.
9. Unknown battery counted as full; a rider with a store job could accept; restaurant staff could deliver their
   own restaurant's order. All three closed.
10. Index for the dispatcher's scan of riders on the way (`delivery_tasks_coming_idx`).

## Deliberately left for later plans

- "One item is not available" (the customer's 3-minute choice and a partial refund), extend-time and busy mode:
  a small plan 3b before the partner app, because they change the bill of a placed order.
- Staff tools: cancel or fail an order after pickup, reassign a rider by hand, unlock a code, the review of a
  refused bag, SOS (plan 4, with the admin panel). Until then a refused order is settled by the default of §7.2
  (customer refunded, kitchen and rider paid, NeighborDoor bears it) and staff are notified.
- Collusion: caps and a held refund for repeated `refused` orders or restaurant cancels between the same people
  (plan 7, trust); until then staff are notified of every refused and not-found order.
- A sanity check on impossible jumps in a rider's position, and an overall cap on code guesses per order
  (today: three tries, then a 2-minute lock, each time).
- The promised time is set once on Accept and not recomputed when a rider is assigned late.
- Rider documents and their expiry (plan 4), daily bonus (built later, off by default).
- Road distance from a routing provider: straight line × 1.3 stays until a provider is chosen (plan 5, with maps).
- Masked calls: not in v1 (§9.4).
- Strikes for drops: only the daily rule (more than three drops pause offers for an hour) is applied to food;
  the strike ladder arrives with trust (plan 7).
