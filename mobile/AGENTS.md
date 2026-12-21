# NeighborDoor Android app (Flutter) — guide for building features

You are porting the NeighborDoor **website** (`/home/claude/neighbor/web/index.html`, one big file of HTML/CSS/JS)
to a **Flutter Android app** in `/home/claude/neighbor/mobile`. The Go server (`/home/claude/neighbor/server`)
stays exactly as it is; the app calls the same JSON API the website calls. Features, wording and rules must
match the website. Read the website's JS for your feature carefully (grep the function names listed in your
task) and the Go handler for every endpoint you call, so request fields and response shapes are exact.

## Hard rules

1. **Only edit files inside your own feature folder(s)** given in your task. Never edit `lib/core/*`,
   `lib/ui/*`, `pubspec.yaml`, or another feature's folder. If you need something shared, write a private
   helper in your folder, and mention it in your final report.
2. **No new packages.** Allowed imports: Flutter SDK, `dart:*`, and what `pubspec.yaml` already lists
   (google_sign_in, flutter_secure_storage, geolocator, image_picker, file_selector, record, audioplayers,
   path_provider, url_launcher, flutter_map, latlong2, firebase_core, firebase_messaging). Prefer the app's wrappers (`core/media.dart`,
   `features/maps/*`) over using those packages directly.
3. **Analyzer must be clean** for your files: run
   `/tmp/claude-0/tool/bin/fanalyze /home/claude/neighbor/mobile` (takes ~15 s; it is an offline
   `flutter analyze`). Fix every error, warning AND info in your files (other agents work in parallel; ignore
   issues in files that aren't yours). There is no device or emulator: correctness comes from reading the
   code carefully. Don't leave TODOs or placeholder screens.
4. Keep the public signatures of the shared stubs you implement exactly as they are (others call them).
5. Plain, friendly English UI text, same as the website. Indian rupees via `inr()`. No emoji overload.
6. No `print`. No `dynamic` where a type is known. Use `const` constructors. Check `context.mounted` after
   every `await` before using the context.
7. Every server call that changes something goes through a button that shows progress and can't be
   double-tapped (`AsyncButton`), and errors are shown as toasts (`runAction` or `showToast(e.message)`).
8. Respect `store.canWrite` (a paused account can browse but not post/offer/message): disable those buttons.

## What already exists (use it)

- `lib/core/config.dart` — `AppConfig.api(path)`, `AppConfig.upload(fileId)`, `AppConfig.web(path)`,
  `AppConfig.radiusKm` (3), `AppConfig.maxOpen` (5), `AppConfig.helpEmail`.
- `lib/core/api.dart` — `Api.instance.get/post/put/patch/delete(path, body)` → `Map<String, dynamic>`;
  paths start after `/v1` (e.g. `'/posts/$id/actions'`). Throws `ApiException(code, message, status)`;
  `message` is already human-friendly. Auth errors log the person out automatically.
  `Api.instance.upload(bytes, kind:, query:, contentType:)`, `Api.instance.download(fileId)`.
- `lib/core/json.dart` — safe readers: `asMap`, `asList`, `asStr(v, max)`, `asInt(v, def, lo, hi)`,
  `asDouble`, `asLat`, `asLng`, `asBool`, `okId`, `okFileId`, `okUpi`, `fileIds`.
- `lib/core/models.dart` — `Post` (all fields of the feed, already validated; see the class), `Person`,
  `Me`, `SiteConfig`, `Earnings`, `Offer`, `ThreadSummary`, `TrackStep`, `Pay`, `Drop`, `DishItem`,
  `SegInfo`, `Attachment`, `ChatMessage`, `Place`; option lists `whenOptions`, `untilOptions`,
  `durOptions`, `condOptions`, `rentNeedOptions`, `ageOptions`, `condHint`, `vegLabels`, `etaOptions`,
  `stages`/`stageOf()`, `marketCats`/`marketCat()`, `kindInfo` (labels, auto chat messages).
  `post.raw` holds the original JSON if you need a field that isn't modelled.
- `lib/core/store.dart` — `AppStore` (singleton `AppStore.instance`). In `build()` use `context.store`
  (rebuilds on change). It has: `me`, `config`, `earnings`, `posts` (Map id→Post), `people`, `admins`,
  `nowMs` (server clock), `canWrite`, `nameOf(id)`, `isAdminId(id)`, `reservedName()`, `distTo(post)`,
  `distToPoint(lat,lng)`, `expired(post)`, `timeLeft(post)`, `recentDone(post)`, `doneAt(post)`,
  `visibleOthers([kind])`, `myPosts(kind)`, `post(id)`, `feeDue`, `conversations()`, `unreadCount`,
  `markSeen(postId, helperId)`, `scheduleRefresh()` (call after every change; `runAction` does it),
  `refresh()`, `notice(text, go:)`, streams `messages` (live chat events `{type:'message', post, hid, msg}`)
  and `ridesChanged`, `logout()`. The store already shows "something changed" toasts (port of
  `notifyChanges`), so don't duplicate those.
- `lib/core/format.dart` — `inr`, `priceText`, `plural`, `ago`, `clock`, `dateTime`, `dateOnly`, `fmtKm`,
  `fmtSize`, `fmtDur`, `etaLabel`, `timeLeftText`.
- `lib/core/geo.dart` — `kmBetween`, `roadKmFor`, `fareFor(roadKm)` (rapido + friend price, same as web
  `fare()`), `rideMinutes`, `currentLocation()` (asks permission; throws `GpsException(message)`),
  `Geo.reverse(lat,lng)`, `Geo.search(q, nearLat:, nearLng:)`.
- `lib/core/media.dart` — `Media.pickPhoto(context)` (camera/gallery, resized), `Media.pickPhotos`,
  `Media.pickPdf`, `Media.uploadPhoto/uploadPdf/uploadVoice` → `Uploaded(id, kind, name, size, dur)`,
  `Media.openPdf(context, fileId)`, `VoiceRecorder` (start/stop/cancel → m4a bytes + seconds),
  `VoicePlayer.instance.toggle(fileId)` + `.state` (ValueNotifier for play/pause/progress).
- `lib/core/prefs.dart` — `Prefs.instance` small local JSON settings (`stringSet`, `setStringSet`, `get`, `set`).
- `lib/ui/theme.dart` — colours `context.c` (`bg, surface, sunk, ink, muted, line, accent, warn, bike,
  food, rent, sell, ok, danger`, `c.kind(kind)`), text theme `context.tt`. Material 3.
- `lib/ui/widgets.dart` — `context.store`, `showToast`, `runAction(context, fn, success:)`, `confirm(...)`,
  `showAppSheet(context, builder:)` + `SheetBody(title:, subtitle:, kind:, children:)`, `AsyncButton`,
  `KindBadge`, `kindIcon`, `Avatar(personId)`, `Pill`, `StatusPill(post)`, `EmptyState`,
  `SectionHeader(kind:, title:, subtitle:)`, `CopyRow(text)`, `AuthImage(fileId)` (server photos need the
  token — never use Image.network directly for uploads), `openPhoto(context, fileId)`, `openLink(context,
  uri)`, `googleMapsDirections(lat,lng)`, `ChoiceChips`, `FieldLabel`, `Hint`, `Banner2`, `Ticker`
  (rebuild every 30 s for countdowns), `gap8/12/16/24`, `navigatorKey`, `messengerKey`.
- `lib/ui/nav.dart` — `AppNav.instance.go('food', sub: 'ask')`; inner tabs: food `ready|ask|sell`,
  bike `direct|seg`, sell `buy|sell`, home `offer|need`. A section screen should read
  `AppNav.instance.sub('food')` (listen to `AppNav.instance`) so other screens can open a specific inner tab.
- `lib/features/maps/` — `pickPlace(context, title:, startLat:, startLng:, needName:, maxKm:)` → full-screen
  map picker (`PickedPlace(lat,lng,name,full)`); `PlaceSearchField(onPick:, nearLat:, nearLng:, actions:)`
  type-ahead (recent places, "choose on map" via `PlaceAction`); `myPlace()`; `RouteMap(stops: [MapStop])`
  small read-only map; `osmTiles()`.
- Shared contracts (stubs now, implemented by the "deals/chats" agent; call them freely):
  - `features/chats/chat_screen.dart`: `openChat(context, postId:, helperId:)`.
  - `features/deals/pay_panel.dart`: `PayPanel(post: p)`, `RatePanel(post: p)`.
  - `features/deals/offers.dart`: `acceptRequest(context, post)`, `withdrawOffer(context, post)`,
    `chooseHelper(context, post, helperId)`, `OffersList(post: p)`.
  - `features/account/person_sheet.dart`: `showPersonSheet(context, personId)`.

## Screen structure

`ui/shell.dart` shows the top bar (logo, area, account avatar) and the bottom tabs; each tab body is a
section screen (`HomeScreen`, `BikeScreen`, `FoodScreen`, `RentScreen`, `MarketScreen`, `ChatsScreen`).
Section screens are **bodies without their own Scaffold app bar** (return a `RefreshIndicator` +
`CustomScrollView`/`ListView`, pull-to-refresh calls `store.refresh()`); they may use their own `Scaffold`
only for a floating action button. Detail views open as bottom sheets (`showAppSheet`) or pushed pages.
The website's bottom sheets map to `showAppSheet`, its tabs (`.seg`) to `SegmentedButton`, its chips to
`ChoiceChip`/`FilterChip`, its toasts to `showToast`.

## Food v1 customer app (`lib/food/`)

Shown instead of `Shell` when the feed says `config.food` (see `foodCustomer` in `app.dart`); the theme is
`foodTheme`, not `buildTheme`. Everything for it lives in `lib/food/`:

- `models.dart` (server JSON, `rupees(paise)`; money is integer paise and always from the server), `api.dart`
  (`FoodApi`, the only place that knows the paths), `cart.dart` (`FoodCart`, one restaurant, saved in Prefs,
  `attemptKey()` for idempotent checkout), `session.dart` (`FoodSession`: delivery point, addresses, the order
  in progress, live events from `AppStore.foodEvents` plus a slow poll; `foodTab`).
- `theme.dart` (`Sp` spacing, `Rd` radii, `context.fc` food colours), `widgets.dart` (`CtaButton`, `DishCard`,
  `BillCard`, `FoodCard`, `Tag`, `LoadState`, `FoodEmpty`, `CartBar`), `shell.dart` (tabs), `screens/`.
- Profile → Personal Details is `screens/personal_screen.dart` (edit profile, PIN, appearance) and nothing more;
  do not open the old `showAccountSheet` from the food app.
- Screens take optional `api` / `cart` / `session` so tests pass fakes (`test/food_v1_test.dart`).
- Never compute a bill or decide that a payment worked in the app. Open only a `payUrl` that
  `FoodCheckout.parse` accepted.

## Server API (all under /v1, JSON)

Feed: `GET /feed` (the store loads it). Posts: `POST /posts` (create; fields in `createPost` in
`server/internal/app/posts.go`), `POST /posts/{id}/actions` `{action: close|done|reopen|choose|rate|drop|
price|renew|decline, helper, stars, drop, left, price}`, `PUT/DELETE /posts/{id}/offer` `{price, eta, note}`,
`POST /posts/{id}/track` `{stage, note, eta, photo}`, `POST /posts/{id}/pay` `{role: payer|payee, method,
ref, state}`, `POST /posts/{id}/fee` `{ref}`, `POST /posts/{id}/order` (home food), `POST
/posts/{id}/cancel-order`, `POST /posts/{id}/repost`, `GET/POST /posts/{id}/messages` (`?with=` for the
poster; body `{with, body, att}`), uploads `POST /uploads?kind=photo|pdf|voice`, `POST
/uploads/{id}/link`. Rides: `GET /rides`, `POST /rides/plan`, `POST /rides/book`, `DELETE /rides/want`,
`POST /trips`, `DELETE /trips/{id}`, `POST /trips/{id}/offer`, `POST /posts/{id}/respond` `{accept}`,
`POST /posts/{id}/cancel-ride`. Me: `PATCH /me`, `PUT /me/pin`, `POST /me/dues`, `GET /me/history`,
`GET/PUT /me/careers`, `GET /people/{id}`. Geo: `/geo/search`, `/geo/reverse` (use `Geo`).
Routes are in `server/internal/app/app.go`; read the handler before calling it.

## Review checklist (runtime problems the analyzer can't see)

There is no device, so read for these specifically:
- Layout: `ListView`/`GridView`/`Column` with flexible children inside another scrollable or an unbounded
  `Column` (needs `shrinkWrap` + `NeverScrollableScrollPhysics`, or `Expanded`); `Expanded`/`Flexible`/
  `Spacer` inside a scroll view or inside a `Row`/`Column` with unbounded size; `TextField` (or `ListTile`,
  `DropdownButtonFormField`) directly inside a `Row` without `Expanded` (throws); long `Text` in a `Row`
  without `Expanded`/`Flexible` (overflow); `Wrap`/`Row` overflow on a 360 dp wide phone; images without size.
- Bottom sheets: content must scroll (`SheetBody` does) and must not use `Expanded` inside it; close a sheet
  with `Navigator.pop(sheetContext)` only while it's still open.
- Hero tags: the shell keeps all six tab screens alive in an `IndexedStack`; every `FloatingActionButton`
  needs a unique `heroTag` (or `heroTag: null`), otherwise pushing any page crashes.
- `DropdownButton` value must be one of the items; `SegmentedButton` needs a non-empty selection unless
  `emptySelectionAllowed`; `ChoiceChip`/`Slider` values in range.
- State: `setState` after `dispose` (check `mounted` after awaits), controllers/focus nodes/timers/stream
  subscriptions/listeners disposed, no work started in `build()`, no infinite rebuild loops (calling
  `setState`/`notifyListeners`/network from `build`), `AppNav`/store listeners removed in `dispose`.
- Data: every request field name and response field matches the Go handler; null/empty cases; ids that may be
  missing; numbers parsed with `asInt`/`asDouble`; lists from the server may be empty.
- Behaviour matches the website (texts, rules, which buttons show for whom and in which state).
