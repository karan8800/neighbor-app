# Android updater validation — 25 October 2026

This phase adds Android **1.4.0+8**, based on the owner's pushed fix commit `d7f68970db3faf718dd3fdf04473c9f3bf90be3b`. It preserves the earlier payment, ride, duplicate-order, map, notification and nearby-location fixes. Updater code is local; no source was pushed, release published, backend environment changed or live deployment performed by this phase.

## Implemented behavior

- Startup/resume version checks across login, onboarding and normal app routes; bottom **Update Now / Later** controls and **Account → Check for updates**.
- Per-version 24-hour snooze stored across app restarts, with newer versions and manual checks bypassing it. A manual request during an automatic check joins the same request and receives its result.
- Anonymous HTTPS downloads through the Go server, progress, cancellation, retry and isolated partial files. The GitHub repository stays private and its credential remains server-side.
- Native exact size/hash, package, increasing version, SDK and installed signer checks before opening Android's installation confirmation. No silent installation or claim that opening the installer proves success.
- An explicit production release workflow that runs quality checks, builds with a private key, validates actual APK metadata, uploads both assets to a draft and only then publishes. Ordinary source pushes do not publish an update.
- Invalid metadata, denied GitHub access, missing credentials, withdrawn assets, interrupted downloads and incompatible APKs fail safely. Hindi/emoji notes use the same Unicode limit throughout publication, server and client.

## Automated evidence

Evidence is stored alongside the local checkout in `../neighbordoor-updater-validation/`.

| Check | Result |
|---|---|
| Go vet and full race-enabled suite on disposable PostgreSQL 16/PostGIS | Passed: **78 tests + 88 subtests**, no skips; `go-vet.txt`, `go-tests.json` |
| Locked Flutter package resolution | Passed; committed lockfile retained |
| Strict Flutter analyzer | Passed, no warnings/infos; `flutter-analyze.txt` |
| Complete Flutter suite | Passed: **122 tests**; controller, HTTP/file transport, persisted snooze, narrow-screen/light-dark banner, Unicode and manual/resume races included; `flutter-tests.txt` |
| Native updater policy tests | Passed: **2 JUnit tests**, zero failures/errors/skips; `native-unit-results.xml`, `android-unit-tests.txt` |
| Python release/preparation safeguards | Passed: **23 tests**; `python-tests.txt` |
| Web/static regression gate | Passed: **49 Node tests**, syntax checks; `web-static.txt` |
| GitHub Actions syntax/expressions | `actionlint` passed for updated workflows |
| Final optimized Android APK | Built successfully; `apksigner verify` passed; actual-APK release metadata generation passed |

Local Android validation used Flutter **3.44.0**, OpenJDK **21.0.9**, Android build tools **36.0.0**, and the generated Gradle project. CI selects Java 17; the new workflow has not yet run remotely. Native tests ran with `-Pandroid.onlyEnableUnitTestForTheTestedBuildType=false` so AGP enables release unit tests. Their source was byte-compared unchanged before retaining that result for the final Dart-only rebuild. Existing Gradle/Kotlin migration warnings remain; no dependency upgrade was included.

The earlier pushed commit's full GitHub Quality checks run **40132295174** passed, including browser scenarios. This updater does not change web code; browser scenarios were not repeated locally in this phase. Public updater routes and surrounding backend behavior were covered by the full server suite.

## Review

Completed `ce-code-review` run **20261025-updater-full-8c2f1a46**, ten review lenses and one independent validation batch. Three findings were fixed and independently verified: inconsistent Unicode note limits, private GitHub access failures misreported as no update, and manual checks dropped during an automatic check. Persistence coverage was also added. No actionable review findings remain. Preliminary native review also led to the private download-subdirectory and Android archive-signature flag fixes. The simplification pass consolidated repeated download cleanup.

The review receipt and source snapshot remain local under `docs/reviews/20261025-updater-full-8c2f1a46/` and are excluded from the source commit. Code-review completion does not replace device or production sign-off.

## Old APK and rollout status

The supplied `neighbordoor-1.2.1-build5.apk` actually reports **1.2.1+4**, package `com.aitainment.neighbor`. Its signing certificate matches the repository's public test key:

`a39db4a85a58fe58792c6881e7cfb29663daeac37c78055705e56630933b46ad`

The local APK uses that same key for compatibility testing and is **TEST ONLY**. Production preflight rejects this public key. A private signing identity and migration plan are required before customer distribution; a different key is intentionally rejected by the current same-signer updater. Signing migration is not implemented or verified here. Do not uninstall users' old app without checking data recovery. Users whose APK has no updater need one first manual installation of an updater-enabled build.

Read-only remote verification at **25 October 2026, 02:56 IST** confirmed:

- `fix/verified-app-fixes` is pushed at `d7f68970`; [Quality checks succeeded](https://github.com/karan8800/neighbor-app/actions/runs/40132295174).
- Main remains `3e3f18b9efc9228971c7dea21b28151d8c71bd11`, with no pull request from the fix branch.
- Live web content exactly matches old main. `/healthz` is healthy, but does not identify the deployed backend commit.
- Live `/v1/app-update` returns **404**: the updater endpoint is not deployed.

Before customer activation, complete the signing migration decision, configure backend release access, merge/deploy the reviewed code, publish the actual signed APK and manifest, and verify on real supported Android devices. Permission grant/denial, PackageManager certificate extraction, FileProvider/installer behavior, cancellation, old-app replacement, login/data retention, representative download sizes and rollout capacity remain **unverified on physical devices**. The current four-download server limit has not been load-tested for a customer rollout. See [APP_UPDATES.md](APP_UPDATES.md) for exact setup and post-deploy validation.

## Final artifact

Artifact: `neighbordoor-1.4.0-8-TEST-ONLY.apk` (60,815,068 bytes), package `com.aitainment.neighbor`, version **1.4.0+8**, minimum SDK 24, target SDK 36.

SHA-256: `f5645d50879b7e67cde568dead8c9c2a57e0b009cadfb543b126055518a9c900`.

`apksigner verify` confirmed APK v2 signing with the same public test certificate as the old APK. `tools/android_release.py` generated a valid TEST-ONLY manifest from the actual APK, including Hindi/emoji release notes. `source-snapshot-check.json` confirms all 215 recorded source files match the reviewed working tree, including all 143 mobile/tool files in the final Android build snapshot. Logs and the APK stay in the local evidence directory; no customer release has been published.
