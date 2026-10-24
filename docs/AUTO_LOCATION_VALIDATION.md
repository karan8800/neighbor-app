# Automatic nearby area: local implementation and validation

Date: 25 October 2026. Android target: **1.3.0+7**. Base: `5691e4ee6ae39c1676508ace700311e1f5621f56`.
Local work only: no GitHub push, live deployment, provider purchase or remote account change.

## Behavior

- Saved home/profile stays separate from the private current nearby area.
- With permission already granted, the foreground app/browser samples on startup/resume and watches movement.
  Automatic work does not open a permission prompt. **Use my current location** requests permission explicitly.
- Updates are filtered for movement, accuracy and freshness. Flutter uses balanced accuracy, a 250-metre watch
  filter, a 60-second automatic upload cap, a 5-minute heartbeat and a 2-minute retry/sample timer. Web uses the
  same movement/heartbeat policy and bounded transient retries. Explicit actions can request a fresh location.
- Both clients require movement beyond the greater of 250 metres and the two observations' combined accuracy
  uncertainty. Nearby web requests have a 15-second deadline through response-body reading, and changing
  intent/session cancels owned requests so a stalled connection cannot block manual selection.
- Backgrounding/logging out stops watches and timers. Pending callbacks cannot adopt another session's result
  or supersede a newer manual selection. There is no background location service.
- **Use saved area** and manual search remain available. GPS/geocoder/network failures are shown without
  pretending an unacknowledged point was saved.
- The server locks and checks session context/revision, rejects old/inaccurate samples, stores coarse points,
  and falls back to home after 30 minutes without a fresh automatic observation. Existing posts/orders/rides
  retain their original locations. Public profiles continue to use saved coordinates.
- Feed discovery and new food/marketplace/ride eligibility use the same effective point. Food-order idempotent
  retry lookup still precedes current-location validation.
- Accepted helper jobs and recently completed participant jobs remain visible when the user moves outside the
  discovery radius. A deliberate current-location refresh preserves the acknowledged area if GPS fails.
- Temporary nearby searches do not enter persistent recent-place history; ordinary destination pickers retain
  that feature. A changed shared browser login/session safely restarts local state once without logging out
  the replacement session or adopting old GPS callbacks.

Migration `0015_session_nearby_location.sql` is additive and forward-only. It adds private session state and a
partial spatial index without replacing home coordinates. No new environment variable is required. See `api.md`.

## Local evidence

Evidence folder beside the working copy: `neighbordoor-location-validation/`.

| Check | Result |
|---|---|
| Go vet and full race-enabled PostGIS suite | Passed: 63 tests and 30 subtests; no skipped tests. |
| Backend rerun after query simplification | Focused `TestNearby` race/integration tests and vet passed. |
| Locked Flutter dependencies | Passed; committed lockfile preserved. |
| Strict Flutter analyzer | Passed with no issues. |
| Full Flutter suite | Passed: 67 tests, including 23 new location/privacy tests. |
| Android test-only APK | Built 1.3.0+7; signature and SHA256 recorded in evidence. Public test signing key; not a production release. |
| Python release safeguards | Passed: 16 tests. |
| Existing payment/order browser flow | Passed at 360 px dark/light: lost-response retry creates one food order; paid ride stays active until completion. |
| Existing map/notification browser flow | Passed: stale search/GPS, dragging/confirmation, fallback, Hindi search and notification retry state; no page errors. |
| Web syntax and Node suite | Passed: 49 tests, including 24 location regressions. |
| Nearby browser flow | Passed at 360px dark/light: movement/header/feed, saved-home preservation, manual/GPS races, pause/resume, private history, shared-cookie account/session replacement, held-request cancellation and response-body timeout/recovery; no page errors. |
| Independent code review | Complete: 11 review lenses; all six reported defects resolved and independently revalidated; zero remaining actionable findings. Run `20261025-011050-da1bce67` (review evidence retained locally). |

The initial Flutter controller fixture queued futures outside the widget test's fake clock. Moving fixtures
inside that clock fixed the harness without removing assertions. Regression tests cover manual-to-automatic
reacquisition, stale callbacks, permission loss and background acknowledgements. The simplification pass retained
safety checks and replaced one redundant locked database read with `UPDATE ... RETURNING`.

Six review corrections: participant jobs bypass the discovery radius; changed browser sessions stop the
stale-feed retry loop; private nearby selectors opt out of recent-history writes; explicit Flutter refresh
does not clear a valid GPS area or wait for the automatic throttle; web and Flutter share the same
accuracy-aware movement rule; nearby web requests have bounded deadlines and cancellation. A real Flutter
AppStore/API regression also verifies delayed old-area feeds, replacement refetches, obsolete acknowledgements
and logout guards. Browser testing also reproduced transient
GPS-error recovery and a lost GPS-update acknowledgement before manual selection; both have regression coverage.
The final browser run printed two Playwright cancellation warnings while tearing down intentionally held
requests; all assertions passed, exit status was zero, and the application recorded no page errors.
Review used a local adversarial pass because no different-provider review CLI was installed. Runtime checks
are recorded separately above; static review is not proof of physical-device or production behavior.

## Product rationale

Uber documents foreground location permission and manual pickup entry, with additional active-trip behavior.
Its pickup is a suggestion the rider can confirm/edit. Food services treat an active delivery address as an
explicit change. These public product principles inform NeighborDoor; they do not establish another company's
internal implementation:

- [Uber rider location](https://help.uber.com/riders/article/how-uber-uses-rider-location-information?nodeId=741744cb-125c-4efc-ab3f-4a977940ac87)
- [Uber pickup selection](https://help.uber.com/en-GB/riders/article/how-to-request-a-ride?nodeId=e9862b49-81c6-4c6a-a9d3-3c05bf42e82e)
- [DoorDash delivery-address changes](https://help.doordash.com/en-ca/consumers/article/how-do-i-change-my-delivery-address)
- [Android location/battery guidance](https://developer.android.com/develop/sensors-and-location/location/battery/scenarios)

## Remaining validation and later rollout

Location is simulated in browser/controller tests. A real Android phone must still verify permission dialogs,
approximate location, GPS off/on, travel between areas, pause/resume/process death and battery use. Tests do not
prove physical GPS accuracy, live provider availability or production capacity. Follow `RELEASE_CHECKS.md`.

When rollout is separately authorized, first apply migration 0015 and the backend in staging, then verify web
and Flutter together. Older clients retain saved-area behavior; newer clients tolerate missing nearby metadata.
The test APK targets the existing API origin; it cannot enable this server feature on the live service by itself.

Before rollout assign a monitoring owner; no production dashboard/owner is configured here. Compare nearby-write
errors (especially repeated 409/429), feed latency, update success and phone battery use against staging evidence,
immediately after rollout and through the first day. Wrong-account adoption, overwritten manual selection or an
existing order's location changing is unintended harm and a rollback trigger. Stop rollout/revert application
code while preserving the additive migration/data for investigation; do not blindly reverse a live migration.
