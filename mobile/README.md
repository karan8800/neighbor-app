# NeighborDoor for Android (Flutter)

The same app as the website, as a native Android app. It talks to the same Go server
(`https://neighbor-app.onrender.com` by default).

## Get the APK (no computer setup needed)

Every push that changes `mobile/` builds the app on GitHub:

1. GitHub → your repo → **Actions** → **Android app** → the newest run (green tick).
2. Scroll to **Artifacts** → download **neighbordoor-android-apk** (a zip) → unzip → `neighbordoor-…apk`.
3. Send the APK to your phone (WhatsApp to yourself, Drive or USB), open it, allow
   "Install unknown apps" for that app when Android asks, and install.
   Newer builds install over the old one (same signing key).

## Google sign-in on Android (one time)

Google Cloud Console → the **Neighbor** project → Google Auth Platform → **Clients** → **Create client**:

- Application type: **Android**
- Package name: `com.aitainment.neighbor`
- SHA-1: `10:DF:29:5E:D5:01:F9:07:96:1C:F7:72:B9:A4:FD:BA:49:2F:10:40` (the test key in `android-keys/`)

Nothing else changes: the app uses the server's existing web client ID. Phone OTP login works even
without this step.

## Notifications (one time)

Pop-up notifications need Firebase: put `google-services.json` in `mobile/firebase/` (see the README there and
docs/deploy.md → Push notifications) and the Firebase service-account key in the server's environment
(`FCM_SERVICE_ACCOUNT`). Without them the app works the same, just without pop-ups. The code is in
`lib/features/notify/push.dart`; the Android channel, icon and permission are set by `tool/patch_android.py`.

## Build on your own computer (optional)

Install Flutter (stable) and Android Studio, then:

```
cd mobile
bash tool/prepare_android.sh   # creates android/ with NeighborDoor's settings
flutter pub get
flutter run                    # with a phone connected (USB debugging on)
flutter build apk --release    # build/app/outputs/flutter-apk/app-release.apk
```

Another server: `flutter build apk --dart-define=API_BASE=https://your-server`.

## Code map

- `lib/core` — API client, login session, data models, live updates (WebSocket), photos/PDF/voice.
- `lib/ui` — theme, shared widgets, the main screen with the bottom tabs.
- `lib/features` — one folder per section: auth, home, bike, food, rent, market, chats, deals, account, maps.
- `tool/` — Android project setup (`prepare_android.sh`, `patch_android.py`, icon, R8 rules).
