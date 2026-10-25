# Android updates outside the Play Store

The Android app checks `/v1/app-update` at startup and on resume (at most once every 15 minutes). A newer compatible version produces a bottom banner with **Update Now** and **Later**, including before login. Later snoozes that version for 24 hours; a newer version bypasses the snooze. Account -> Check for updates checks immediately. Ordinary failures do not block use of the app.

Update Now refreshes release metadata, streams the APK to private cache with progress/cancel/retry, then verifies exact size, SHA-256, package, increasing version and the installed signing identity. Android displays the installation confirmation. The production app supports Android 9 and newer. Users explicitly enable this app as an installation source when necessary, return and tap Install update. No silent installation or background tracking is added. Record device results separately from automated checks.

## Private GitHub distribution

The source repository remains private. A stable GitHub Release contains only two updater assets:

- `neighbordoor.apk`
- `android-update.json`, generated from the actual APK by `tools/android_release.py`

The Go backend fetches and proxies those assets. GitHub credentials stay on the server and are never embedded in Flutter, returned as metadata, or forwarded to redirected asset hosts. Phones need no GitHub login. Only the latest validated release's APK is downloadable through the public route. Metadata is coalesced and briefly cached; failure clears stale release information. Downloads have limits, timeouts and bounded concurrency. For a large rollout, measure bandwidth/concurrency and move distribution to a dedicated CDN; the current proxy is not a capacity guarantee.

Set these in the backend host's environment (never commit real credentials):

| Setting | Value |
|---|---|
| `ANDROID_RELEASE_REPO` | `karan8800/neighbor-app` |
| `ANDROID_RELEASE_TOKEN` | A fine-grained GitHub token limited to this repository with Contents read permission |

Both settings empty disable updates cleanly. A configured repository requires its token; incomplete configuration fails startup validation. GitHub's ambiguous latest-release 404 is checked against the releases-list permission before reporting no published update. Denied access or provider failure produces a retryable unavailable response, while leaving the installed app usable. Token expiration must be monitored.

## Private signing and the first production installation

The owner's existing `neighbordoor-1.2.1-build5.apk` actually declares version **1.2.1+4**, package `com.aitainment.neighbor`. Its verified signing certificate is:

```
a39db4a85a58fe58792c6881e7cfb29663daeac37c78055705e56630933b46ad
```

This is the repository's **bundled public test certificate**. Local TEST-ONLY builds retain it for compatibility testing. It is not acceptable for a secure customer release; anyone possessing the bundled key can sign another APK with that identity. Existing production preflight deliberately refuses to use it for production. Do not bypass that guard or label a test APK production-ready.

Version **1.5.0+1000** introduces a private signing identity and a persisted Android v3 proof of rotation from that test certificate. Production requires Android 9/API 28 or newer, as approved by the owner. `tools/sign_android_release.py` verifies the package, minimum SDK, version, current certificate and exact lineage before replacing the build output. The old signer retains only the capability needed to preserve installed app data; rollback, shared UID, permission and authentication capabilities are disabled.

Android 9 installation testing caught a duplicate-permission failure caused by AndroidX's generated `DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION`. The optimized app contains no code using that compatibility permission. Android preparation removes its declaration/request through manifest merger rules; production signing checks actual APK permissions and every DEX before and after signing. If a dependency or feature introduces that receiver implementation, publication fails until its permission and migration are reviewed. Do not enable the public old signer's permission capability to bypass this gate.

Users on **1.4.0+8 TEST-ONLY** must install this first production APK manually over their existing app, without uninstalling. That old updater deliberately accepts only its current signer and cannot perform this one-time migration. Android validates the rotation during installation. Future releases use the same private key and lineage, so the production app can offer **Update Now / Later** normally. Android 7/8 is outside this production migration's support range. Do not promise successful installation on an untested device.

Keep the private keystore, password and original lineage securely backed up outside Git. The locally provisioned password is Windows DPAPI protected; copying that encrypted password alone to another computer is not a portable backup. On 25 October 2026 the owner authorized and completed certificate registration: Firebase project `neighbor-59693` has the new SHA-1 and SHA-256, and Google Cloud project `neighbor-512300` has a separate **NeighborDoor Android Release** OAuth client for the unchanged package and new SHA-1. The existing web and old Android clients were retained. Console registration is verified; a real-account phone sign-in remains a separate check after provider propagation.

Even after the release prerequisites are complete, users with an old APK that contains no updater must install the **first updater-enabled APK manually**. GitHub/backend changes cannot add controls to an already-installed binary.

## Automatic customer updates after one-time setup

1. Configure the four `NEIGHBOR_UPLOAD_*` secrets and `NEIGHBOR_SIGNING_LINEAGE_BASE64` documented in `RELEASE_CHECKS.md`, plus repository variables `NEIGHBOR_API_BASE` and `NEIGHBOR_RELEASE_CERT_SHA256` (private certificate fingerprint, lowercase hex without colons). Configure the backend's repository and read-only token above.
2. Update the user-visible version in `mobile/pubspec.yaml` when appropriate. The publication workflow allocates Android version codes as **1000 + its workflow run number**, stable across reruns. Keep the package, private signing identity and lineage unchanged. Manually distributed builds must not get ahead of this sequence.
3. Merge reviewed code into **main**. **Publish Android update** automatically runs quality checks, builds and verifies the private-signed APK, then publishes it. Feature-branch pushes run checks but do not publish. Render's backend deployment is separate; maintain compatibility with already installed clients.
4. For recovery, rerun the failed publication or run **Publish Android update** manually on **main**, optionally entering release notes. Every job checks out the triggering commit. A stale run skips publication if main has moved ahead.
5. Both updater assets are uploaded to a draft before publishing. A retry resumes an identical incomplete draft; conflicting bytes, another signer, a downgrade or a different tag target are rejected. An already published identical release is left unchanged. Drafts/prereleases are invisible to the updater. Provider authorization errors are not treated as an empty release history.
6. Check `/v1/app-update`, then test an older compatible signed device: Update Now -> download -> permission if needed -> Android confirmation -> reopen and verify the version. Test Later, offline retry, cancellation and limited storage. Keep a second device on the previous version for validation.

Release metadata schema (generated, not hand-authored): `schema_version`, `package_name`, `version_code`, `version_name`, `min_sdk`, `apk_sha256`, `apk_size`, `certificate_sha256`, `notes`. The backend adds only the relative `download_path`.

## Post-deploy validation

Owner: repository owner/release maintainer. During the first release and the following 24 hours, check metadata status, download 429/503 responses, backend bandwidth and Android install outcomes on supported devices. A healthy `/healthz` alone does not identify the deployed commit or prove updater availability. If metadata is wrong, a signer mismatch appears or unexpected download failures affect users, unpublish the offending release or disable `ANDROID_RELEASE_REPO`; the app continues normally and caches expire within two minutes. APK installation is not a rollback mechanism: ship a corrected APK with a higher build number. No monitoring provider or automated production rollback is configured here.
