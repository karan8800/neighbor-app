# NeighborDoor for Android (Flutter)

The Android app calls the same API as the website (`https://neighbor-app.onrender.com` by default).
The current local app version is **1.2.3+6**. The local map, notification and release-check changes have not been pushed or deployed.

## Download a test APK after the checks are pushed

Every pull request and push runs **Quality checks**, including Android analysis, tests and an APK build.
The workflows only produce artifacts; they do not publish to the Play Store.

1. GitHub → your repo → **Actions** → **Quality checks** → a completed green run.
2. Under **Artifacts**, download **neighbordoor-android-TEST-ONLY-...** and unzip it.
3. The archive contains `app-release.apk`, `BUILD_INFO.txt` and `SHA256SUMS.txt`.
4. For development testing, copy the APK to your phone, open it, and allow **Install unknown apps** if requested.

**TEST ONLY** means the APK is signed with the existing public bundled test key. A release-mode compiler build is not a production-signed release. Updates install over existing test builds only when their package/signing identity is compatible and the build number increases. Do not distribute the test artifact as a production release.

A production candidate requires an explicit manual run of **NeighborDoor Android checks**, with `production` enabled, the private upload-key secrets and an explicit HTTPS `NEIGHBOR_API_BASE` repository variable. Preflight refuses the bundled test key and missing-key fallback. Use Play App Signing and an appropriate private upload key for Play distribution. See [release checks](../docs/RELEASE_CHECKS.md) for the exact settings and remaining device/provider sign-offs; no private signing key has been configured by this change.

## Google sign-in on Android

The Android OAuth client must match the application package and signing certificate:

- Package: `com.aitainment.neighbor`.
- Existing **test** certificate SHA-1: `10:DF:29:5E:D5:01:F9:07:96:1C:F7:72:B9:A4:FD:BA:49:2F:10:40`.

The app also uses the server's public web client ID. A production signing identity needs its own correct certificate registration; the test SHA-1 is not sufficient for a different signing key. Phone OTP login is separate from this setup.

## Notifications

Android push needs both the correct `mobile/firebase/google-services.json` and the backend Firebase service-account setting (`FCM_SERVICE_ACCOUNT` or its file alternative). The client JSON is different from the secret backend service-account key. Never commit that private key or paste it into chat.

Without the client configuration, the app still builds but reports notifications unavailable. With client configuration but no backend FCM setup, the app reports server setup unavailable instead of claiming notifications are on. A release that promises Android push must enable `require_push` in the manual build or run preflight with `--require-push`.

`lib/features/notify/push_registration.dart` serializes registration and cleanup, retries failures on a timer, handles token refresh/account changes, and reports **On** only after the server acknowledges registration for the current login. App resume rechecks registration. Notification taps check the recipient before opening a chat or section. Failed opt-out cleanup remains visible and retries; it is not silently reported complete.

The Android permission, icon and channel are prepared by `tool/patch_android.py`. Removing the source Firebase client JSON also removes stale generated Firebase configuration on the next preparation. Real foreground/background/closed-app delivery still needs testing on a phone after Firebase is set up. A provider-accepted notification can already be in flight when a user logs out or switches notifications off.

## Build and test locally

Use **Flutter 3.44.0**, **Java 17** and a working Android SDK. Keep `pubspec.lock` committed; update it deliberately together with dependency changes.

From the repository root:

```bash
python3 tools/check_release.py android --mode test --api-base https://neighbor-app.onrender.com
cd mobile
bash tool/prepare_android.sh
flutter pub get --enforce-lockfile
flutter analyze --fatal-infos --fatal-warnings
flutter test --concurrency=1
flutter build apk --release --no-pub --dart-define=API_BASE=https://neighbor-app.onrender.com
```

The APK is `build/app/outputs/flutter-apk/app-release.apk`. These commands use the public test key unless a different signing configuration is explicitly supplied. `prepare_android.sh` preserves and restores the committed lockfile around Android generation: Flutter can replace it even with `--no-pub`. Locked dependency resolution then verifies it. Use `flutter run` with a connected development phone for interactive testing.

For another server, set `--dart-define=API_BASE=https://your-real-api-host` when building. For production signing, run the separate production preflight described in [release checks](../docs/RELEASE_CHECKS.md). A successful build does not replace install/update, permissions, poor-network, map or notification checks on a real phone.

## Code map

- `lib/core`: API, login/session, data models, store, live updates, media and geo helpers.
- `lib/ui`: theme, navigation, shell and shared widgets.
- `lib/features`: auth, home, bike, food, rent, market, chats, deals, account, maps and notify.
- `tool`: generated Android project preparation, signing, permissions, notification channel/icon and R8 rules.
- `test`: regression tests, including map selection/search and notification-registration state transitions.
