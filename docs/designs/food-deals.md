# Design: Deals (food at a lower price)

Status: **draft for the Owner's yes** (21 December 2026). Nothing here is built except the empty Deals tab.
Parent design: [`food-delivery-v1.md`](food-delivery-v1.md). Where the two differ on deals, this file wins.

## 1. Intent

Good food should not be thrown away, and a restaurant should be able to sell what is left before it closes.
The Deals tab shows such food at a lower price to customers nearby.

This replaces the earlier "no offers" line only for real food that exists right now. Coupons, promo codes and
invented "was ₹X" prices stay out. Every deal shows the dish's real menu price and the price to pay.

## 2. Goals, non-goals, anti-goals

- Goals: sell cancelled food while it is still good; let a restaurant post closing-time offers; one model that
  takes new kinds of deals later without a rewrite.
- Non-goals (now): coupons, deals paid for by NeighborDoor, bidding, scheduled deals for another day.
- Anti-goals: a customer who cancels to buy the same food cheaper (alone or with a friend); a customer who
  waits because the price is falling; food that reaches someone after it stopped being good; fake discounts.

## 3. One model, many kinds

A deal is one row: what food, from which restaurant, which kind, how many are left, when it ends, and how
its price is worked out. Kinds now: `cancelled` and `closing`. A new kind adds a way to create the row and,
if needed, a price rule. Listing, buying, paying, delivery and the ledger are shared.

Buying a deal makes a normal food order (same states, seal, codes, rider, refunds), marked with the deal.
The server works out the price inside the order transaction, with the deal row locked.

## 4. Cancelled food (`cancelled`)

**When it appears.** A customer cancels after the restaurant accepted and before the rider picked up
(`accepted` or `ready`). The restaurant finishes and packs the food as usual; it is already paid for it
(7.4 of the parent design). The whole order is sold as one bag to one buyer. Orders cancelled by the
restaurant or by staff do not become deals (there may be no food), and a bag with any dish that does not
keep (below) does not either.

**How long food keeps.** Each dish has a "keeps for" time, counted from when the bag is ready (or from the
cancel time plus the remaining cooking time):

| Kind of food | Keeps for |
|---|---|
| Ice cream, cold drinks and shakes, chaat, cut fruit and salads | not sold as a deal |
| Fried and crisp food, pizza, burgers, dosa, noodles, momos | 40 min |
| Roti, sabzi, dal, thali, rice and curry (and anything not recognised) | 60 min |
| Biryani and pulao | 75 min |
| Sweets, bakery and dry snacks | 180 min |

The server guesses the kind from the dish and category names; staff (and later the restaurant, in the
partner panel) can correct it on the dish. A bag keeps as long as its shortest dish. The times are settings.

**The price falls with time, and nobody is told.** The discount on the food's menu price depends on how much
of the keeping time has passed:

| Time passed | 0–25% | 25–50% | 50–75% | 75–100% |
|---|---|---|---|---|
| Off the menu price | 30% | 40% | 50% | 60% |

Only the server knows the clock. The app gets the menu price and the price now, with no timer, no end time
and no "price drops soon". The price is fixed for the buyer from the moment the payment page opens until it
expires (the existing payment window), so it cannot change while paying.

**When it disappears.** For each customer the server estimates the time to their door (rider reaching the
restaurant plus the ride). A bag is shown only if it will still be good on arrival with 5 minutes to spare,
and never with less than 20 minutes of keeping time left. So it leaves the list by itself: first for people
far away, then for everyone. It also leaves when someone buys it. If the buyer's payment fails it comes back.

**Who can see it.**

- Never the customer who cancelled, and never any account that has ordered to an address within **1 km** of
  the cancelled order's address in the last 90 days.
- Never a customer whose delivery address for this purchase is within 1 km of it (checked again at buying).
- Of the customers who remain and whom the restaurant can deliver to, each one sees a given bag only by
  chance (start: 1 in 2, decided by the server from the bag and the account, so refreshing does not change
  it). A friend outside 1 km therefore cannot count on finding it.
- The list never says why the food is a deal or where the first order was going.

**Money.**

- The buyer pays the deal price for the food, tax on it, the platform fee and the delivery fee, as on any
  order. The rider is paid as on any order.
- The restaurant gets nothing more for the food: it was paid when the first order was cancelled.
- The first customer's refund does not change (7.4). Giving them the resale money would make cancelling
  cheaper, which is the opposite of what we want.
- **Owner's call:** the food money from the buyer goes to NeighborDoor. It first covers the ₹20 paid to a
  rider who was already assigned and the gateway fee of the first order.
- If the bag is not sold, nothing changes for anyone.

## 5. Closing-time offers (`closing`)

- The restaurant picks a dish, the offer price, how many plates, and until when (not after its closing time;
  at most 3 hours). It is the restaurant's own choice how low to go.
- The server's guards: the offer price must be below the menu price; the "menu price" shown is the lowest
  the dish had in the last 7 days, so a price cannot be raised just to look like a big discount; the plates
  count down as orders are paid; the offer ends at its time, when plates run out, or when the restaurant
  stops it.
- Everything else is a normal order at the offer price: commission on what the customer paid, normal refund
  rules, shown to everyone the restaurant delivers to.
- It needs the partner panel, so it is built together with it.

## 6. The Deals tab

A list of cards: dish photo, dish names, restaurant, menu price struck through, the price to pay, and for
closing offers "3 left". No timers. Tap opens the bag or dish, then the normal cart bill and payment page.
Empty state: "No deals near you right now. Deals come and go, so look again later."

## 7. Abuse and edge cases to test

- Canceller, same address, an account with an old address inside 1 km: cannot see or buy (buying by a
  guessed id is refused too).
- Two buyers at once: one gets it, the other sees "Someone just took this deal".
- Price asked at a stage boundary and paid after it: the quoted price holds.
- A bag whose time runs out while a buyer is paying: the payment window is shorter than the 5-minute spare.
- The restaurant marks a deal bag "cannot be made": the buyer gets the normal full refund.
- Settings changed mid-deal apply to new bags only (the bag keeps its snapshot).

## 8. Order of work

1. Server: `deals` table, keeping times on dishes, creating a bag on cancel, the price clock, the list and
   buying, ledger rows, sweep. With tests for every rule in section 7.
2. Customer app: the Deals tab, bag page, buying.
3. Staff page: see live deals, correct a dish's keeping time, change the settings.
4. Closing-time offers, with the partner panel.
