#!/usr/bin/env python3
"""Applies NeighborDoor's Android settings to the files `flutter create` made. Safe to run again."""
import os, re, shutil, sys

root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
app = os.path.join(root, "android", "app")
gradle = os.path.join(app, "build.gradle.kts")
manifest = os.path.join(app, "src", "main", "AndroidManifest.xml")

def read(p): return open(p, encoding="utf-8").read()
def write(p, s): open(p, "w", encoding="utf-8").write(s)
def need(cond, what):
    if not cond:
        sys.exit(f"patch_android: couldn't apply '{what}'. The Flutter template changed; update tool/patch_android.py.")

# ---- build.gradle.kts: minimum Android 7 (API 24), fixed signing key for every build
g = read(gradle)
if "signingConfigs.getByName(\"neighbor\")" not in g:
    g, n = re.subn(r"minSdk\s*=\s*flutter\.minSdkVersion", "minSdk = maxOf(24, flutter.minSdkVersion)", g)
    need(n == 1, "minSdk")
    signing = '''    signingConfigs {
        // Upload key for the Play Store when the CI provides one; otherwise the test key in mobile/android-keys.
        create("neighbor") {
            val upload = System.getenv("NEIGHBOR_UPLOAD_KEYSTORE")
            if (upload != null && file(upload).exists()) {
                storeFile = file(upload)
                storePassword = System.getenv("NEIGHBOR_UPLOAD_STORE_PASSWORD")
                keyAlias = System.getenv("NEIGHBOR_UPLOAD_KEY_ALIAS")
                keyPassword = System.getenv("NEIGHBOR_UPLOAD_KEY_PASSWORD")
            } else {
                storeFile = file("../../android-keys/neighbor-test.p12")
                storePassword = "neighbor-test-key"
                keyAlias = "neighbor"
                keyPassword = "neighbor-test-key"
                storeType = "pkcs12"
            }
        }
    }

    buildTypes {
        debug {
            signingConfig = signingConfigs.getByName("neighbor")
        }
'''
    g, n = re.subn(r"    buildTypes \{\n", signing, g, count=1)
    need(n == 1, "signingConfigs")
    g, n = re.subn(r'signingConfig = signingConfigs\.getByName\("debug"\)',
                   'signingConfig = signingConfigs.getByName("neighbor")\n'
                   '            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")', g)
    need(n == 1, "release signing")
    write(gradle, g)

# ---- AndroidManifest.xml: name, icon, permissions, no cloud backup of the login, links the app opens
m = read(manifest)
if "android.permission.RECORD_AUDIO" not in m:
    perms = '''    <uses-permission android:name="android.permission.INTERNET"/>
    <uses-permission android:name="android.permission.ACCESS_NETWORK_STATE"/>
    <uses-permission android:name="android.permission.ACCESS_FINE_LOCATION"/>
    <uses-permission android:name="android.permission.ACCESS_COARSE_LOCATION"/>
    <uses-permission android:name="android.permission.RECORD_AUDIO"/>
    <application'''
    m, n = re.subn(r"    <application", perms, m, count=1)
    need(n == 1, "permissions")
    m, n = re.subn(r'android:label="[^"]*"', 'android:label="NeighborDoor"', m, count=1)
    need(n == 1, "label")
    m = m.replace('android:icon="@mipmap/ic_launcher">',
                  'android:icon="@mipmap/ic_launcher"\n        android:roundIcon="@mipmap/ic_launcher_round"\n        android:allowBackup="false"\n        android:fullBackupContent="false">', 1)
    need('android:allowBackup="false"' in m, "backup")
    queries = '''    <queries>
        <intent>
            <action android:name="android.intent.action.VIEW"/>
            <data android:scheme="https"/>
        </intent>
        <intent>
            <action android:name="android.intent.action.VIEW"/>
            <data android:scheme="upi"/>
        </intent>
        <intent>
            <action android:name="android.intent.action.SENDTO"/>
            <data android:scheme="mailto"/>
        </intent>
        <intent>
            <action android:name="android.intent.action.DIAL"/>
            <data android:scheme="tel"/>
        </intent>'''
    m, n = re.subn(r"    <queries>", queries, m, count=1)
    need(n == 1, "queries")
    write(manifest, m)

# ---- notifications: permission (Android 13+), status-bar icon, colour and the pop-up channel
m = read(manifest)
if "android.permission.POST_NOTIFICATIONS" not in m:
    m, n = re.subn(r'(    <uses-permission android:name="android.permission.RECORD_AUDIO"/>\n)',
                   r'\1    <uses-permission android:name="android.permission.POST_NOTIFICATIONS"/>\n', m, count=1)
    need(n == 1, "notification permission")
if "default_notification_channel_id" not in m:
    meta = '''        <meta-data android:name="com.google.firebase.messaging.default_notification_icon" android:resource="@drawable/ic_stat_neighbor"/>
        <meta-data android:name="com.google.firebase.messaging.default_notification_color" android:resource="@color/neighbor_notification"/>
        <meta-data android:name="com.google.firebase.messaging.default_notification_channel_id" android:value="neighbor_alerts"/>
    </application>'''
    m, n = re.subn(r"    </application>", meta, m, count=1)
    need(n == 1, "notification settings")
write(manifest, m)

# MainActivity creates the "Messages and deals" channel with high importance, so notifications pop up.
main_kt = None
for dp, _, fns in os.walk(os.path.join(app, "src", "main", "kotlin")):
    if "MainActivity.kt" in fns:
        main_kt = os.path.join(dp, "MainActivity.kt")
need(main_kt is not None, "MainActivity.kt")
k = read(main_kt)
if "neighbor_alerts" not in k:
    pkg = re.search(r"^package\s+([\w.]+)", k, re.M)
    need(pkg is not None, "MainActivity package")
    write(main_kt, f'''package {pkg.group(1)}

import android.app.NotificationChannel
import android.app.NotificationManager
import android.os.Build
import android.os.Bundle
import io.flutter.embedding.android.FlutterActivity

class MainActivity : FlutterActivity() {{
    override fun onCreate(savedInstanceState: Bundle?) {{
        super.onCreate(savedInstanceState)
        // Pop-up notifications for messages and deals need a channel with high importance (Android 8+).
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {{
            val manager = getSystemService(NotificationManager::class.java)
            if (manager != null && manager.getNotificationChannel("neighbor_alerts") == null) {{
                val channel = NotificationChannel("neighbor_alerts", "Messages and deals", NotificationManager.IMPORTANCE_HIGH)
                channel.description = "New messages, offers and updates on your requests"
                manager.createNotificationChannel(channel)
            }}
        }}
    }}
}}
''')

# Firebase settings (mobile/firebase/google-services.json, downloaded from the Firebase console).
# Without the file the app builds and works as before, just without notifications.
services = os.path.join(root, "firebase", "google-services.json")
if os.path.isfile(services):
    shutil.copyfile(services, os.path.join(app, "google-services.json"))
    settings = os.path.join(root, "android", "settings.gradle.kts")
    st = read(settings)
    if "com.google.gms.google-services" not in st:
        st, n = re.subn(r'(\n(\s*)id\("com\.android\.application"\) version "[^"]+" apply false\n)',
                        r'\1\2id("com.google.gms.google-services") version "4.4.4" apply false\n', st, count=1)
        need(n == 1, "google-services plugin (settings)")
        write(settings, st)
    g = read(gradle)
    if "com.google.gms.google-services" not in g:
        g, n = re.subn(r'(\n(\s*)id\("com\.android\.application"\)\n)', r'\1\2id("com.google.gms.google-services")\n', g, count=1)
        need(n == 1, "google-services plugin (app)")
        write(gradle, g)
    print("patch_android: Firebase notifications on")
else:
    print("patch_android: no mobile/firebase/google-services.json, building without notifications")

# ---- R8 rules for the release build
shutil.copyfile(os.path.join(root, "tool", "android_proguard.pro"), os.path.join(app, "proguard-rules.pro"))

# ---- launcher icon
res_src = os.path.join(root, "tool", "android_res")
res_dst = os.path.join(app, "src", "main", "res")
for d in os.listdir(res_src):
    os.makedirs(os.path.join(res_dst, d), exist_ok=True)
    for f in os.listdir(os.path.join(res_src, d)):
        shutil.copyfile(os.path.join(res_src, d, f), os.path.join(res_dst, d, f))

print("patch_android: done")
