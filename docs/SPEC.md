# NeighborDoor: complete feature and algorithm reference

This is the **detailed** reference of everything built so far (up to v29, 21 October 2026). It was written by
reading the code, with the exact rules, limits, formulas, API fields and screens. Read it together with:

- [`CLAUDE.md`](../CLAUDE.md): the working rules (read first).
- [`docs/HANDOFF.md`](HANDOFF.md): the project story, hosting, accounts, status, version history and Karan's steps.

The code is the source of truth. If this reference and the code disagree, trust the code and fix this file.

## Parts

| Part | Covers |
|---|---|
| [01 · Accounts, login and admin](spec/01-accounts.md) | phone OTP, Google sign-in, account PIN (two-step login), sessions and the one-device rule, profile, history, earnings and app-fee dues, people, admin PIN, admin panel actions, audit log |
| [02 · Requests, deals, feed and realtime](spec/02-requests.md) | posts (bike/food/rent), offers, owner actions, cooking steps, private delivery spot, cash/UPI payments and commission, ratings, chats, expiry and sweeps, the `/feed`, WebSocket events, every rate limit |
| [03 · Rides, fares and maps](spec/03-rides.md) | **segmented-ride planning algorithm** (beam search, detours, timing, fares, ranking), trips, saved searches, bookings, direct-ride fare estimate, distances, Photon place search, maps |
| [04 · Home food, marketplace and files](spec/04-food-market-files.md) | ready home-food listings and orders (portions), secondhand listings, buy requests, private bills, saved items, uploads (photos, PDF, voice), file access rules, signed links, clean-up |
| [05 · Payments, notifications and platform](spec/05-payments-push-platform.md) | Razorpay Route (payout accounts, orders, checkout page, verify, webhook), push notifications (outbox, trigger, FCM, Web Push/VAPID/RFC 8291), **every environment variable**, **every route**, middleware and CSP, database and migrations, deployment, CI, tests |
| [06 · Website and Android app architecture](spec/06-frontends.md) | `web/index.html` structure, state, constants, networking, views and sheets, data cleaning; Flutter app packages, startup, core/ui/features, every screen file; how the two stay in sync |
| [07 · Known issues and backlog](spec/07-known-issues.md) | bugs and inconsistencies found while documenting, ordered by importance (none fixed yet) |

## The product in one page

People within **3 km** of each other help each other for a fair price. The app was called "Neighbor" until v27.

| Section | In short |
|---|---|
| Bike Friend: direct | Ask for a ride now; neighbors offer; you choose one; fare estimate vs bike-taxi price |
| Bike Friend: segmented | Riders publish trips they're taking anyway; the planner joins 1–3 of them into one journey with transfers; per-leg share fare |
| Food Friend: ask | Ask for food; cooks offer a price and a ready time; you choose; live cooking steps with photos; private delivery spot |
| Food Friend: ready | Cooks list today's dishes with portions; neighbors order; each order becomes a normal food deal |
| Rent Friend | Borrow things for a few hours |
| Secondhand Friend | Marketplace: photos, category, condition, private bill, buy requests at your price |
| Chats | Per deal, between the poster and one helper: text, photos, PDF, voice notes, automatic deal messages |
| Payments | Cash, UPI to the receiver, or online through Razorpay Route (automatic split); the commission goes to the admin |
| Notifications | Android (FCM) and browser (Web Push) pop-ups for messages, offers, being chosen, cooking steps, announcements |
| Account | Google or phone login, then the PIN; one device at a time; profile, history, earnings, payout setup, help, About, Careers |
| Admin | PIN-locked panel: stats, every post and user, pause, dues, PIN reset, admins, notice, commission, announcements |

## Glossary

| Word | Meaning in the code |
|---|---|
| post | Any request or listing: `posts.kind` is `bike`, `food`, `rent`, `sell` or `dish` |
| poster / owner | Who created the post (`posts.user_id`) |
| helper | The person chosen for a deal (`posts.helper_id`): rider, cook, lender, buyer |
| offer | A helper's "I can do it" on a post (`offers`); for `sell`, a buy request with a price |
| deal | A post with a chosen helper (`status = accepted`, then `done`) |
| payer / payee | Who pays and who receives in a deal (`postRow.payerID()`) |
| app fee / commission / dues | The admin's percentage (`app_config.fee_pct`); for cash/UPI it is owed as dues, for Razorpay it is deducted |
| trip / want / leg | Segmented rides: a rider's journey (`trips`), a passenger's saved search (`ride_wants`), one booked part of a journey (a `bike` post with `extra.seg`) |
| dish / order | A home-food listing (`kind = dish`) / a `food` post created from it (`from_dish`) |
| drop | The private delivery spot of a food request |
| ticket | The 10-minute login step between Google/OTP and the PIN (`login_tickets`) |
| outbox | Notifications waiting to be sent (`push_outbox`) |
| public id | The id shown to clients: `p_…` posts, `u_…` users, `t_…` trips, `w_…` ride wants (`validate.go: newPublicID`); internal numeric ids never leave the server |
