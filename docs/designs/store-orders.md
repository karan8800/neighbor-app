# Design: store orders (Phase 2, steps 3–5)

Status: building on `feat/phase2` (2026-11-12). Owner decisions are in `.claude/README.md` ("Phase 2 answers").
Builds on shop codes (0024), stores "SP1" (0025), the master catalogue (0026) and Captains part 1 (0027).

## What the customer gets

- When `SHOP_HOME=true` and an **active store serves the customer's point** (`ST_DWithin(store.loc, point,
  serve_m)`, nearest store first), Home is a Blinkit-style store: search, category tiles and product cards.
  No shop is shown. The customer sees only catalogue products that **at least one open shop of that store
  has in stock**, at the one catalogue price.
- No store serves the point → the existing bazaar home (shops near you) as before. Nothing breaks.
- The store cart holds catalogue ids (`c_…`) for one store. Delivery only (a rider brings everything).
  Payment: **cash to the rider** or **UPI to NeighborDoor** (the admin UPI id in Settings). The customer pays
  NeighborDoor, never a shop.

## Tables (migration 0028_store_orders)

Store orders live in their own tables, so the live one-shop orders (`orders`, 0022) don't change at all.

- `store_orders`: `number` from the same `order_no` sequence (refs stay `ND-…`, unique across both kinds),
  store, customer, status `placed → packing → ready → picked → delivered` or `cancelled`. The money breakdown:
  `subtotal`, `delivery_fee`, `total`, `shops_share` (what the shops earn), `margin` (NeighborDoor's part),
  `rider_fee`. Plus payment method/state, the drop address and point, note, OTP and the timeline.
- `store_order_items`: append-only price snapshots per line: the catalogue item, name, unit, photo, price,
  the shop's share, qty, and which bag (shop) packs it.
- `store_bags`: one per shop in the order, with status `placed → packed → picked`, or `rejected` (the shop
  can't supply). Each bag has a 4-digit pickup code that only the shop sees, and its lines. A bag is labelled
  `ND-100234 · G-1001`.
- `store_order_events`: append-only history by trigger, same as `order_events`.
- `delivery_jobs`: one per store order, status `offered → assigned → picked → delivered`, or `cancelled`.
  It records the captain, the fee, the captain's payout, tries/locks for wrong codes, and the timeline.
- `store_ledger`: **append-only money ledger** between NeighborDoor and the people it works with.
  - Each row: party (shop | captain) and an `amount` in rupees. Positive means NeighborDoor owes the party;
    negative means the party owes NeighborDoor.
  - Row kinds: `shop_share` (+, at delivery, per bag), `rider_fee` (+, at delivery), `cash_collected`
    (−total, the rider holds the cash), `settlement` (a payment either way, entered by finance staff with
    a reference).
  - Balance = the sum of the rows. A correction is a new row.

## Rules (the server decides)

1. **Placing** (`POST /v1/store/orders`), in one transaction:
   - The catalogue items are locked; each line is given to a shop of the store that is open, live and has
     the item in stock. Lines are assigned greedily (the shop that covers the most remaining lines first,
     then the shop nearest the store centre), so an order touches as few shops as possible.
   - The product copies are locked in id order and stock is reserved.
   - Prices come from the catalogue. `expectSubtotal` is refused with 409 `cart_changed` when the price
     differs.
   - The delivery point must be within the store's serve range.
   - One bag is created per shop. Every shop is pushed "New NeighborDoor order to pack".
2. **Shops** (shop side): `packed` or `cant_supply {reason}` on their own bag.
   - `cant_supply`: the bag's lines move to another shop of the store that has them (a new bag, or added to
     an existing one), all in the same transaction. Lines nobody can supply are dropped; the customer isn't
     charged for them and is told.
   - If every line drops, the order is cancelled ("Nothing could be supplied").
   - When every live bag is packed, the order becomes `ready` and a delivery job is offered.
3. **Captain** (captain side; reuses Captains part 1):
   - Job offers go to approved, online captains within 3 km of the store centre, excluding the customer.
     First accept wins (409 `taken`), with at most one active job per captain (409 `busy`).
   - The captain collects every bag by typing the bag's pickup code that the shop reads out. A wrong code
     counts towards a durable 5-tries/10-minutes lock.
   - When all live bags are picked, the order is `picked`, the customer is pushed, and the captain sees the
     drop address.
   - Delivered with the customer's 4-digit OTP (same lock rule). The ledger rows are written in the same
     transaction.
4. **Customer cancel**: allowed while no bag is packed. **Admin cancel**: allowed before `picked`
   (`manage_orders`, audited). Cancelling gives the stock back and cancels the job.
5. **No captain**: the job stays offered. The sweep re-offers it every 5 minutes, and the admin sees "Waiting
   for a rider". The customer can't cancel after packing; staff can.
6. **Money**:
   - Rider fee = `round(fee × CAPTAIN_SHARE / 100)` (default 100%).
   - Cash: the rider collects the total, so the ledger gets `cash_collected −total` and `rider_fee +fee`.
   - UPI to NeighborDoor: finance staff mark it received (`view_finance`/`manage_finance`, audited), and the
     ledger gets `rider_fee +fee`.
   - Every packed and delivered bag adds `shop_share +sum(shop_price × qty)`. Shops and riders see their
     balance; finance staff settle with a reference (audited).
7. **Privacy**: the customer never sees shops. A shop sees only its own bag's lines (names, units, qty), the
   order ref and the bag code: no customer address, no other shops. The rider sees shop names, codes and
   addresses for pickup; the drop address only after pickup; never the customer's phone.

## Not in this phase

Online card/Razorpay payment for store orders, surge, multi-order batching per rider, live map tracking,
automatic payouts (settlement is recorded by staff), substitutions offered to the customer.
