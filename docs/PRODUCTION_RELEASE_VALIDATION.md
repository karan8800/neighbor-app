# Private Android release validation — 25 October 2026

## Scope and current release state

This change prepares a private-signed Android 9+ release and automatic APK publication after reviewed changes reach `main`. It is based on main `38aed4a049eb0e55f004893e9c83e35b6850d13a`, which already contains the earlier payment, ride, food-order, map, notification, location and updater changes. Those earlier changes are not being replaced by a separate application.

At this validation checkpoint the release source is local. GitHub signing secrets, the Render release-read token, the new main commit and customer APK publication have **not** been activated. Firebase and Google Android certificate registration are complete with owner approval. Publication and a live `/v1/app-update` check remain required before claiming customer updates are active.

## Validated APK

| Property | Verified value |
|---|---|
| File | `NeighborDoor-1.5.0-1000.apk` |
| Package | `com.aitainment.neighbor` |
| Version | `1.5.0+1000` |
| Minimum Android | Android 9 / API 28 |
| Size | 61,728,964 bytes |
| SHA-256 | `52a5fe706a7d1acd600da68ecc1358ac950603641d82aacdfd7d967e1c60f3a3` |
| Current signing certificate SHA-256 | `2b4179cea5c013305d7c166968dc24dcc6330f19eb0cf2f3f8142801ba165ba1` |
| Signature | Android v3, persisted test-to-private lineage; old signer has installed-data capability only |

Automatic publication builds from its exact main commit and assigns `1000 + GITHUB_RUN_NUMBER`. The published APK's checksum and version must be checked separately; this local candidate's checksum must never be substituted for a later build.

## Automated checks

| Check | Result |
|---|---|
| Full Python release/preflight/publisher suite after final fixes | **63 passed** |
| Flutter locked dependencies and strict analyzer | **Passed; no analyzer findings** |
| Flutter tests | **122 passed** |
| Native Android updater release unit tests | **Passed** |
| Web/tool static checks and Node regression tests | **49 Node tests passed; syntax checks passed** |
| GitHub workflow actionlint 1.7.7 | **Passed** |
| Private production APK build, package/version/signature/lineage checks | **Passed** |
| Final APK permission and all-DEX compatibility guard | **Passed** |

The earlier backend/browser checks are documented in `APP_UPDATE_VALIDATION.md`, `AUTO_LOCATION_VALIDATION.md` and `RELIABILITY_VALIDATION.md`. This release change does not modify backend business logic. CI runs the complete quality gate again before publication.

## Actual Android 9 installation tests

Tests used an isolated API 28 software emulator with network blocked before app launch. They did not access customer accounts or perform live payments, orders or bookings.

1. Installed the exact previously distributed **1.4.0+8 TEST-ONLY** APK, then seeded a synthetic internal file and shared preference.
2. Installed the corrected private **1.5.0+1000** APK over it without uninstalling. Installation succeeded, UID **10067** remained unchanged and both exact data markers were retained.
3. Launched the upgraded app: activity start returned **OK**, the welcome screen rendered and no fatal AndroidRuntime app crash was recorded.
4. Attempted a higher-version **1001** APK signed with the old public key. Android rejected it with `INSTALL_FAILED_UPDATE_INCOMPATIBLE`; installed version 1000 and the data markers remained unchanged.
5. Installed a synthetic next-version **1001** fixture signed with the permanent private key and original lineage. Installation succeeded and the same UID and exact data markers were retained. This fixture is test evidence and must not be distributed.

The first candidate exposed an AndroidX duplicate signature-permission migration failure. That rejected APK was retained separately and is not the candidate above. The corrected manifest removes the unused generated receiver permission; signing now rejects APKs that declare/request it or retain its compatibility receiver implementation in any DEX. This avoids granting the public old signing key additional capabilities.

The slow software emulator recorded a System UI wallpaper ANR, not a NeighborDoor fatal crash. These tests establish installation and synthetic-data preservation on API 28. They do not prove physical-device performance, retained real-account login, Google sign-in, notification delivery, paid-provider behavior or every supported Android version.

## Review and account configuration

The initial structured review completed eight lenses and validated one P2 issue: a failed GitHub asset upload could leave an empty `starter` asset and prevent recovery. The fix rechecks the exact draft/tag/commit and asset identity before deleting only the expected zero-byte placeholder. Published/uploaded assets remain immutable. Three regression failures were reproduced before the fix; the final publisher suite has **21 passing tests**, included in the 63 above. A focused independent security/correctness review covers the final permission/DEX safeguard and publisher fix.

With owner approval, Firebase project `neighbor-59693` now contains the private certificate's SHA-1 and SHA-256. Google Cloud project `neighbor-512300` has a separate Android OAuth client for `com.aitainment.neighbor` and the new SHA-1; existing web and old Android clients were retained. Console state was verified. Real-account phone login after provider propagation remains a separate check.

Local raw evidence is retained in the workspace's `neighbordoor-updater-validation` directory, including `production-emulator-corrected-migration.json`, `production-emulator-private-next-migration.json`, build/test logs, exact updater metadata and screenshots. Private signing material is outside the repository in the owner's protected local store and must be securely backed up. No private credentials belong in these reports.

## Activation and customer handoff

- Save the approved private signing identity and original lineage in this repository's encrypted Actions secrets, and pin the certificate variable.
- Configure a repository-scoped read-only token on the existing Render service, together with `ANDROID_RELEASE_REPO`.
- Push the reviewed source, require green checks before merging, then verify automatic private APK publication and live metadata/download checksums.
- Give customers one final APK download link. Existing TEST-ONLY users install it once over the old app without uninstalling. Subsequent successfully published higher versions offer **Update Now / Later** in the privately signed app. Merely pushing a feature branch does not publish an update.
