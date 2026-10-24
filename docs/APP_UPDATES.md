# Android updates outside the Play Store

The Android app checks `/v1/app-update` at startup and on resume (at most once every 15 minutes). A newer compatible version produces a bottom banner with **Update Now** and **Later**, including before login. Later snoozes that version for 24 hours; a newer version bypasses the snooze. Account -> Check for updates checks immediately. Ordinary failures do not block use of the app.

Update Now refreshes release metadata, streams the APK to private cache with progress/cancel/retry, then verifies exact size, SHA-256, package, increasing version and the installed signing identity. Android displays the installation confirmation. On Android 8+, users explicitly enable this app as an installation source when necessary, return and tap Install update. No silent installation or background tracking is added. Android 7 uses its system install/Unknown sources flow. These permission/installer flows still need real-device validation.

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

## Signing prerequisite discovered on 25 October 2026

The owner's existing `neighbordoor-1.2.1-build5.apk` actually declares version **1.2.1+4**, package `com.aitainment.neighbor`. Its verified signing certificate is:

```
a39db4a85a58fe58792c6881e7cfb29663daeac37c78055705e56630933b46ad
```

This is the repository's **bundled public test certificate**. Local TEST-ONLY builds retain it for compatibility testing. It is not acceptable for a secure customer release; anyone possessing the bundled key can sign another APK with that identity. Existing production preflight deliberately refuses to use it for production. Do not bypass that guard or label a test APK production-ready.

Before customer distribution, establish a private signing identity and a migration plan. Changing the key does not normally install over the old app. A reviewed Android signing-lineage migration may support newer devices; older devices may require a reinstall and local-only settings/data can be lost. Signing-key migration is **not implemented or verified by this updater**. Do not tell users to uninstall until their data and migration steps have been checked. The updater intentionally rejects a different signer.

Even after the release prerequisites are complete, users with an old APK that contains no updater must install the **first updater-enabled APK manually**. GitHub/backend changes cannot add controls to an already-installed binary.

## Publish a customer update after prerequisites are ready

1. Keep the established private keystore backed up securely. Configure the four `NEIGHBOR_UPLOAD_*` secrets documented in `RELEASE_CHECKS.md`, the explicit `NEIGHBOR_API_BASE` repository variable, and `NEIGHBOR_RELEASE_CERT_SHA256` (private certificate fingerprint, lowercase hex without colons).
2. Increase `mobile/pubspec.yaml`'s version and build number; code alone is not a distributable update. Keep the Android package and signing identity stable.
3. Merge the reviewed change only after Quality gate succeeds. Verify backend deployment separately. A normal source push runs checks and produces TEST-ONLY artifacts; it does not publish an update.
4. GitHub -> Actions -> **Publish Android update** -> Run workflow on **main**. Enter short release notes. This runs all quality checks, builds with the private key, runs native updater tests and validates the actual APK against the source version and pinned certificate. First-release setup and device sign-off are still required before invoking it.
5. The workflow uploads both assets to a draft first, then publishes it as latest. It refuses to overwrite an existing version or publish a downgrade/different signing identity. A failed draft stays non-public to the updater; inspect it before retrying. The server ignores drafts/prereleases.
6. Check `/v1/app-update`, then test an older compatible signed device: Update Now -> download -> permission if needed -> Android confirmation -> reopen and verify the version. Test Later, offline retry, cancellation and limited storage. Keep a second device on the previous version for validation.

Release metadata schema (generated, not hand-authored): `schema_version`, `package_name`, `version_code`, `version_name`, `min_sdk`, `apk_sha256`, `apk_size`, `certificate_sha256`, `notes`. The backend adds only the relative `download_path`.

## Post-deploy validation

Owner: repository owner/release maintainer. During the first release and the following 24 hours, check metadata status, download 429/503 responses, backend bandwidth and Android install outcomes on supported devices. A healthy `/healthz` alone does not identify the deployed commit or prove updater availability. If metadata is wrong, a signer mismatch appears or unexpected download failures affect users, unpublish the offending release or disable `ANDROID_RELEASE_REPO`; the app continues normally and caches expire within two minutes. APK installation is not a rollback mechanism: ship a corrected APK with a higher build number. No monitoring provider or automated production rollback is configured here.
