# Local map, notification and release reliability work

Scope: the three remaining reliability areas after the payment, ride and food-order fixes in `FIX_VALIDATION.md`. Android version: **1.2.3+6**. No GitHub push, remote configuration change or live deployment is part of this work.

## Changes

- Maps: stale search results disappear immediately; old reverse/GPS responses cannot overwrite a newer selection; Hindi queries remain intact; malformed coordinates/provider JSON are rejected; cached address lookups preserve the requested pin. The map failure fallback keeps search, GPS and coordinate entry usable. Flutter search results use an appropriate Material surface.
- Notifications: migration `0014_push_delivery.sql` records individual device/session deliveries, with leases, acknowledgements, bounded retry/backoff and provider Retry-After handling. Success for one device does not replay it when another fails. Offer, chosen-helper and cooking events queue inside the same database transaction as their state changes. Registration, opt-out and account changes are serialized; registration acknowledgement is required before showing On.
- Release checks: PR/push workflows cover real PostGIS/race tests, strict Flutter analysis, Flutter and browser regressions, JavaScript/Python checks and a test-signed APK. Missing/skipped backend tests cannot produce a green gate. Production candidates require an explicitly configured private signing key and HTTPS API. Dependencies are locked, and fresh Android generation preserves that lockfile.

## Verification record

Local checks completed on 25 October 2026 (Asia/Kolkata):

| Check | Result |
|---|---|
| Go vet and full PostGIS race suite | **52 tests and 15 subtests passed**; no failed or skipped tests. Three utility packages have no test files. |
| Flutter strict analyzer and tests | Clean analyzer; **44 tests passed** with enforced dependency lockfile. |
| JavaScript and static checks | **25 tests passed**; Python and web syntax checks passed. |
| Release safeguard tests | **16 Python tests passed**. |
| Local Chrome end-to-end checks | Payment/order recovery and reliability scripts passed at 360 px, including dark/light checks; no page errors. |
| Workflow and fresh-project checks | actionlint passed; fresh Android generation preserved the dependency lockfile. |
| Android APK | Release compilation succeeded; package `com.aitainment.neighbor`, version **1.2.3**, build **6**; test signature verified. |

Browser checks cover late map responses, Hindi search, GPS/manual-selection races, preserving saved destination names, failed-map fallback, map movement blocking confirmation, and notification retry state. Map drag uses a local Leaflet contract fixture; it does not establish real tile-provider behavior. Backend migration regressions replay the actual embedded migration on populated legacy test data, check session reassignment privacy and preserve compatibility with token-specific unsubscribe from older Android clients.

The structured code review completed and both actionable findings were fixed: obsolete-session notification cleanup could block the next login, and an unavailable reverse lookup could erase an existing destination name. Regression tests cover both fixes. The earlier payment, ride and duplicate-order fixes remain included in the full regression suite.

The **test-only** APK is `neighbordoor-1.2.3-6-TEST-ONLY.apk` in the evidence directory, SHA-256 `f629959f53c697b065aab5a95ca06b591d93728c4fb06c99e68d3181c169ef97`. It uses the bundled public test key and has no Firebase client configuration. It was built, not installed or published. The isolated local build used Flutter 3.44.0 / Dart 3.12.0 / JDK 21; the added CI workflow specifies Java 17 and has not run on GitHub yet. Native plugins emitted Java 8/deprecation and future Kotlin compatibility warnings; Dart analysis had no issues. Review those plugin migrations before a future toolchain upgrade.

The 103 mobile source/test/tool files in the build snapshot matched the final working copy by SHA-256. Before copying the reviewed source into the original application folder, the apply script checks every original baseline file, backs up changed existing files, and verifies the copied hashes. Its manifest records the exact files applied.

Local evidence is kept outside the application source in `neighbordoor-reliability-validation`, beside the working checkout. It contains test logs, browser screenshots, review/simplification evidence and the guarded source-copy manifest/backups.

## Provider and rollout boundaries

No paid map provider or Firebase project was purchased, configured or activated. Automated provider tests use local fakes. A successful device-registration response proves registration, not phone receipt. Provider acceptance followed by a lost response can cause a duplicate alert; an already accepted notification cannot be recalled on logout. The queue expires old events and bounds attempts rather than retrying forever.

Before a future rollout, apply the forward-only migration on staging with a backup. Every API instance runs a push worker: stop all old instances before starting the new version, rather than mixing worker versions during a rolling deployment. Measure migration lock/runtime on representative staging data; automated tests use small disposable fixtures. Reverting the application does not reverse the migration. Verify login/account changes, token refresh, permissions, foreground/background/closed-app delivery, map interactions, and the intended signing identity on real phones after provider setup. Browser PushManager integration and mobile notification-tap navigation still need device/browser integration checks. `RELEASE_CHECKS.md` has the executable commands and release sign-off checks.

Observe API error rates/latency and `push claim failed`, `push failed` and `push acknowledgement failed` logs, plus queue age and retries. Stop a rollout on cross-account notification exposure, growing queues, booking/payment inconsistencies or a marked latency/error regression. Assign a release owner before rollout. Load/capacity testing, real phone delivery and paid-provider behavior remain separate verification work; these local checks do not establish zero bugs or unlimited scale.
