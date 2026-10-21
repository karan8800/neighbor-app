# Firebase settings for Android notifications

Put **`google-services.json`** in this folder (download it from the Firebase console: Project settings →
Your apps → Android app `com.aitainment.neighbor` → `google-services.json`). The GitHub build then turns on
pop-up notifications in the app. Without the file the app still builds and works, just without notifications.

`google-services.json` is not a password (it ships inside every APK), but keep the repository private anyway.

**Never put the service-account key here** (the file named like `…-firebase-adminsdk-….json`). That one is a
secret and goes only into Render → Environment → `FCM_SERVICE_ACCOUNT`.
