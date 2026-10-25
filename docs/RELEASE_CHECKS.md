# NeighborDoor checks before a release

Earlier fixes and the updater were merged in PR #1 at `38aed4a`; Render identifies that commit as live. The current Android 9+ production-signing and automatic-publication work must still be delivered and configured before it can publish updates. These changes do not buy or enable a map, notification, payment, or other service. See [APP_UPDATES.md](APP_UPDATES.md) for the one-time migration and publication setup.

## Automatic checks

`.github/workflows/checks.yml` runs on **every pull request, push, and manual run**, without path filters. Its **Quality gate** requires all four jobs to succeed; failures, cancellations and skipped jobs cannot produce a green gate.

| Job | What it verifies |
|---|---|
| Server | Go **1.24.7**, `go vet`, all packages with the race detector, a real PostgreSQL 16/PostGIS 3.5 database and fresh migrations. The report gate rejects skipped tests, a missing database, failed tests and incomplete results. Packages with no test files are allowed. |
| Web and tools | Node **22** parses every inline application script and `web/*.js`, and runs every `tools/test_*.cjs` file, including food-order, map and notification regressions. Python **3.12** parses the scripts and runs release-preflight tests. No app browser scripts are executed by the syntax parser. |
| Browser | Playwright **1.64.1** with Chromium, a separate disposable PostGIS database and local DEV_MODE server. Runs `e2e_payment_order.py`, `e2e_reliability.py` and `e2e_nearby.py` on real browser screens; screenshots and the local server log are retained. Geo responses/failures are mocked and no paid-provider credentials are used. |
| Android | Flutter **3.44.0**, Java **17**, the committed `pubspec.lock` with `--enforce-lockfile`, fatal analyzer warnings/infos, all Flutter tests, and a release-mode APK build. Ordinary runs require no private signing or provider credentials. |

Quality-check workflow tokens have `contents: read` only. The Android publication workflow runs on main pushes or manual recovery and gives only its final publish job `contents: write`. Checkout does not persist credentials. Jobs have time limits; a newer commit cancels older standalone checks on the same ref. Publication is serialized without cancelling an active release. The Android job receives no secrets when called by ordinary Quality checks. Go JSON results, browser evidence and APK build metadata/checksums are retained for 14 days. Native updater tests run with `:app:testReleaseUnitTest -Pandroid.onlyEnableUnitTestForTheTestedBuildType=false`, explicitly enabling the release test variant under AGP 9.

After these files are eventually pushed and the workflow has run, the repository owner should make **Quality gate** a required status check in the GitHub branch rule for `main` and require pull requests. Repository settings cannot be enforced by workflow YAML alone; that rule has **not** been changed here. Render auto-deploy settings also remain unchanged, so a green check must be required before merging into its deployment branch.

## Run the same checks locally

Use Go 1.24.7, Flutter 3.44.0, Java 17, Node 22, Python 3.12 and a working Android SDK. `make` commands run in a Bash-compatible shell, such as Linux, WSL or Git Bash.

**The Go tests drop and recreate the database's public schema. Only use a dedicated disposable test database; never use the live database URL.**

```bash
# Set TEST_DATABASE_URL to your disposable PostGIS database first.
make test-server
make test-web
make test-mobile
# Or run the three together:
make check
```

`make test-server` writes `.test-results/go-tests.json` by default. Override the path with `TEST_REPORT=/absolute/path/go-tests.json`. The command fails before testing if `TEST_DATABASE_URL` is absent; the JSON gate also detects accidental integration-test skips.

Direct commands (replace `python3` with `python` where appropriate):

```bash
python3 tools/check_release.py static
python3 -m unittest discover -s tools -p 'test_*.py' -v
python3 tools/check_release.py go-report /path/to/go-tests.json
python3 tools/check_release.py android --mode test --api-base https://neighbor-app.onrender.com
cd mobile
bash tool/prepare_android.sh
flutter pub get --enforce-lockfile
flutter analyze --fatal-infos --fatal-warnings
flutter test --concurrency=1
flutter build apk --release --no-pub --dart-define=API_BASE=https://neighbor-app.onrender.com
```

The preparation script saves and restores the committed lockfile around `flutter create --no-pub`, because Flutter's template can replace it even when dependency resolution is disabled. Enforced resolution then checks that lockfile. Shell scripts use LF line endings through `.gitattributes`. Update dependency versions and the lockfile deliberately in a reviewed change, then rerun all mobile checks.

## Test APK versus a production candidate

An ordinary CI APK is named **neighbordoor-android-TEST-ONLY-...** and includes `BUILD_INFO.txt` and `SHA256SUMS.txt`. It uses the existing **public bundled test key** so existing development installs can be updated. `--release` describes compiler optimization; it does **not** make that signing key suitable for a production release. Never distribute this artifact as a production release.

Only build a production candidate for a commit whose **Quality gate** has passed. **Publish Android update** does this automatically for main pushes before invoking the private-signed build and publication. A manual **NeighborDoor Android checks** run with `production` enabled produces an artifact only. Configure these GitHub Actions **secrets**, without committing or sharing their values in chat:

- `NEIGHBOR_UPLOAD_KEYSTORE_BASE64` — base64 encoding of a private upload keystore.
- `NEIGHBOR_UPLOAD_STORE_PASSWORD`.
- `NEIGHBOR_UPLOAD_KEY_ALIAS`.
- `NEIGHBOR_UPLOAD_KEY_PASSWORD`.
- `NEIGHBOR_SIGNING_LINEAGE_BASE64` — the persisted old-test-to-private signing lineage, never a newly regenerated lineage per build.

Set repository **variables** `NEIGHBOR_API_BASE` to the deployed HTTPS origin and `NEIGHBOR_RELEASE_CERT_SHA256` to the private signing certificate fingerprint. Production preflight rejects HTTP, credentials in URLs, paths/query strings, local/private IP addresses, a missing key/lineage, a copy of the bundled test key, and a repacked keystore containing its public test certificate. Gradle refuses to fall back to the bundled key when the configured private keystore is missing. Final signing verifies minimum SDK 28, the exact lineage/capabilities, actual package/version and private signer, then creates a v3-only APK. Temporary CI key and lineage files are removed after the job.

For a local production candidate, set `NEIGHBOR_BUILD_MODE=production`, absolute `NEIGHBOR_UPLOAD_KEYSTORE` and `NEIGHBOR_SIGNING_LINEAGE` paths, `NEIGHBOR_RELEASE_CERT_SHA256`, and the three password/alias environment variables. Run production preflight before building, then run `tools/sign_android_release.py` against the APK with the pinned SDK tools, as the workflow does:

```bash
python3 tools/check_release.py android --mode production --api-base https://your-real-api-host
```

Do not switch the signing identity of already distributed installs without an upgrade/signing plan. Google sign-in and Play App Signing require the appropriate signing-certificate registrations; this change does not reconfigure those accounts.

## Notification and map service readiness

No paid service is required for ordinary CI. Provider calls in backend tests use local fake services. Firebase Android configuration is optional for a test build; the preflight explicitly reports when Android push is unavailable.

When Android push is intended for a release, enable `require_push` in the manual Android workflow, or add `--require-push` to Android preflight. The gate requires a valid `mobile/firebase/google-services.json` for `com.aitainment.neighbor`, checks its project/app IDs and API key shape, and rejects the wrong package. This client configuration is distinct from the secret Firebase service-account key, which belongs in the backend environment. If the source Firebase client file is removed, Android preparation removes the stale generated copy and Google services plugin declarations, so a previous Firebase project cannot remain silently active.

A valid client file does not prove that a phone received a notification. Backend credentials, provider permissions, device permission, connectivity, token registration and the phone's power-management behavior still require a real delivery test. Map-provider credentials, billing/quota, attribution and production network behavior likewise need verification when that service is selected. No setup or payment for those services has been performed by this change.

## Release sign-off (record evidence, do not assume a green build proves these)

Before customer rollout, record the tested commit, app version/build number, APK checksum, environment, tester, date and results:

- Install/update the APK on a real Android phone using the intended signing identity. Verify startup, login/logout/account switch, permissions, and reopening after process death. Check a narrow screen, dark/light themes and a low-memory/slow-network device.
- On maps, check search with local-language names, no results, denied GPS permission, GPS timeout, selecting/dragging a pin, confirming the displayed place, and closing the picker while requests are in flight. Use local fixtures first, then verify the chosen real provider and quota.
- For automatic nearby area, grant permission using **Use my current location**, move between two areas, and verify header/listings and booking eligibility agree. Background the app/browser and confirm its location watch stops; resume and verify a fresh sample. Check approximate permission, GPS disabled, permission revoked, airplane mode/reconnect, a manual choice while GPS/geocoding is pending, and logout/account switch. Saved home, published posts and existing order/ride locations must stay unchanged. Record real-phone battery use and movement accuracy separately from simulated browser/controller tests.
- For notifications, check permission allowed/denied, token refresh, sign-out/account change, reconnect, duplicate/retried events, notification taps, and foreground/background/closed app behavior. Check that messages for a previous login do not appear for the next account. Record real phone delivery separately from provider-accepted delivery.
- Rerun the local Playwright scripts on a disposable development server at 360 px in dark/light themes. Check actual forms and recovery screens as well as the isolated JavaScript tests. Never point scripts that create users/deals at production.
- On a staging database with a recent sanitized schema/data shape, apply new forward-only migrations, restart the server, and verify data/notification outbox behavior. Keep a tested database backup/restore and code rollback plan; rolling back code does not reverse migrations.
- Verify online checkout with the provider's test mode, including changed deals, duplicate callbacks and interrupted responses. Verify food retries create one order and paid rides keep their seats/chat until the passenger marks completion.
- Before any live rollout, verify secure backend environment settings, HTTPS, credentials kept outside Git, monitoring of API errors/latency and notification failures, and support handling for unresolved captured payments. Set an owner and stop/rollback criteria for observed failures.

Automated checks reduce regressions. They do not establish zero bugs, production capacity, successful paid-provider configuration, live payment settlement or physical-device delivery. This checklist intentionally keeps those claims separate from local/CI test results.
