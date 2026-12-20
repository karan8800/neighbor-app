# Food v1, plan 5a: customer app, part 1

**Goal:** a customer can find a dish, pay for it and follow the order to the door in the Android app.

**Spec:** `docs/designs/food-delivery-v1.md` (customer flow, section 9 for the web/Android split). Screens
follow the owner's design (Home, Food Gallery, restaurant, dish, cart, payment, order placed, Waiting, Profile).

## Decisions

1. **Behind the switch.** `GET /v1/feed` sends `config.food`. Off: the app is exactly as before. On: customers
   get `FoodShell`; shops and captains keep their sides.
2. **Payment in the browser.** The server builds a payment page per order (`/pay/food/{id}?k=`), opened from
   the app. No Razorpay SDK in the APK for now: no new native dependency, the same HMAC check and Razorpay
   re-fetch on the server, and the app only asks the server for the order's status. An in-app SDK can replace
   the browser later without a server change.
3. **One module.** All new Dart code is in `mobile/lib/food/` with its own theme; old screens are untouched.
4. **Three flavors wait for plan 6** (partner and rider apps); one customer APK today.
5. **Tabs:** Home, Waiting, Profile. Reels arrive with plan 8.

## Built

| Part | Where |
|---|---|
| Gallery endpoint | `server/internal/app/food_gallery.go` |
| Payment page and key-verified confirm | `server/internal/app/food_pay_page.go`, `food_order_money.go` |
| Feed switch | `server/internal/app/feed.go` |
| Models, API, cart, session | `mobile/lib/food/{models,api,cart,session}.dart` |
| Look | `mobile/lib/food/{theme,widgets}.dart`, `mobile/assets/fonts/DMSans.ttf` |
| Screens | `mobile/lib/food/shell.dart`, `mobile/lib/food/screens/*.dart` |
| Tests | `server/internal/app/food_customer_app_test.go`, `mobile/test/food_v1_test.dart` |

## Rules the tests pin

- Two restaurants never mix in a cart; quantity, tip and note limits; a damaged saved cart gives an empty cart.
- One idempotency key per checkout attempt; changing the cart starts a new one; the note does not.
- The bill on screen is the server's quote, never the cart's sum.
- `payUrl` must start with `/pay/food/` and always resolves to this server's host.
- The cart is emptied only after the server says the order is paid.
- The delivery code shows only while the rider has the food; cancel names the exact refund first.
- Payment page: bad or old key 403, paid order shows "Payment done", closed order 409; verify needs the key.

## Left for 5b and later

Moods and banners, ratings and reviews, kitchen photo updates, account deletion in the app, reels, Refer & Earn,
flavors. Before the switch goes on: one real Razorpay test-mode order on a phone.
