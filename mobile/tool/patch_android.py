#!/usr/bin/env python3
"""Applies NeighborDoor's Android settings to the files `flutter create` made. Safe to run again."""
import os, re, shutil, sys
from pathlib import Path
from urllib.parse import urlparse

root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
app = os.path.join(root, "android", "app")
gradle = os.path.join(app, "build.gradle.kts")
manifest = os.path.join(app, "src", "main", "AndroidManifest.xml")
app_mode = os.environ.get("NEIGHBOR_APP", "customer").strip().lower()
if app_mode not in ("customer", "rider"):
    sys.exit(f"patch_android: unknown NEIGHBOR_APP={app_mode!r}; expected 'customer' or 'rider'")
is_rider = app_mode == "rider"
app_label = "NeighborDoor Rider" if is_rider else "NeighborDoor"

def read(p): return open(p, encoding="utf-8").read()
def write(p, s): open(p, "w", encoding="utf-8").write(s)
def need(cond, what):
    if not cond:
        sys.exit(f"patch_android: couldn't apply '{what}'. The Flutter template changed; update tool/patch_android.py.")

# ---- build.gradle.kts: Android 9+ (API 28) supports the release signing lineage.
# Update this block on every run, including already-generated projects.
g = read(gradle)
if not re.search(r'^import java\.io\.File\s*$', g, re.M):
    g = 'import java.io.File\n\n' + g
g, n = re.subn(r"minSdk\s*=\s*(?:flutter\.minSdkVersion|maxOf\(\d+,\s*flutter\.minSdkVersion\))",
               "minSdk = maxOf(28, flutter.minSdkVersion)", g)
need(n == 1, "minSdk")
if is_rider:
    g, n = re.subn(r'applicationId\s*=\s*"com\.aitainment\.neighbor(?:\.rider)?"',
                   'applicationId = "com.aitainment.neighbor.rider"', g, count=1)
    need(n == 1, "rider applicationId")
if 'signingConfigs.getByName("neighbor")' not in g:
    g, n = re.subn(r"    buildTypes \{\n", '    signingConfigs {\n    }\n\n    buildTypes {\n        debug {\n            signingConfig = signingConfigs.getByName("neighbor")\n        }\n', g, count=1)
    need(n == 1, "signingConfigs")
    g, n = re.subn(r'signingConfig = signingConfigs\.getByName\("debug"\)',
                   'signingConfig = signingConfigs.getByName("neighbor")\n'
                   '            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")', g)
    need(n == 1, "release signing")
signing = '''    signingConfigs {
        // CI test APKs use the bundled public key. Production mode never falls back to it.
        create("neighbor") {
            val upload = System.getenv("NEIGHBOR_UPLOAD_KEYSTORE")?.trim()
            val production = System.getenv("NEIGHBOR_BUILD_MODE") == "production"
            if (production && upload.isNullOrEmpty()) {
                throw GradleException("Production signing requires NEIGHBOR_UPLOAD_KEYSTORE")
            }
            if (production) {
                val lineage = System.getenv("NEIGHBOR_SIGNING_LINEAGE")?.trim()
                if (lineage.isNullOrEmpty() || !File(lineage).isAbsolute || !file(lineage).isFile) {
                    throw GradleException("Production signing requires the persisted NEIGHBOR_SIGNING_LINEAGE file")
                }
                // The verified v3 lineage is applied after the Flutter build by sign_android_release.py.
            }
            if (!upload.isNullOrEmpty()) {
                val uploadFile = file(upload)
                if (!uploadFile.isFile) {
                    throw GradleException("Configured upload keystore does not exist; refusing test-key fallback")
                }
                fun signingEnv(name: String): String = System.getenv(name)?.takeIf { it.isNotBlank() }
                    ?: throw GradleException("Missing signing setting: $name")
                storeFile = uploadFile
                storePassword = signingEnv("NEIGHBOR_UPLOAD_STORE_PASSWORD")
                keyAlias = signingEnv("NEIGHBOR_UPLOAD_KEY_ALIAS")
                keyPassword = signingEnv("NEIGHBOR_UPLOAD_KEY_PASSWORD")
            } else {
                storeFile = file("../../android-keys/neighbor-test.p12")
                storePassword = "neighbor-test-key"
                keyAlias = "neighbor"
                keyPassword = "neighbor-test-key"
                storeType = "pkcs12"
            }
        }
    }

'''
start = g.find("    signingConfigs {")
end = g.find("    buildTypes {", start)
need(start >= 0 and end > start, "replace signing configuration")
g = g[:start] + signing + g[end:]
if 'implementation("androidx.core:core:' not in g:
    g += '\n// Private APK sharing with the Android installer, plus native validation tests.\ndependencies {\n    implementation("androidx.core:core:1.16.0")\n    testImplementation("junit:junit:4.13.2")\n}\n'
if not is_rider and 'implementation("androidx.media3:media3-exoplayer:' not in g:
    g += (
        '\n// Customer app Reels streaming via Media3 ExoPlayer with temp LRU disk cache.\n'
        'dependencies {\n'
        '    implementation("androidx.media3:media3-exoplayer:1.8.0")\n'
        '    implementation("androidx.media3:media3-datasource:1.8.0")\n'
        '    implementation("androidx.media3:media3-database:1.8.0")\n'
        '}\n'
    )
write(gradle, g)

# ---- AndroidManifest.xml: name, icon, permissions, no cloud backup of the login, links the app opens
m = read(manifest)
# AndroidX contributes this signature permission even when its private-receiver
# compatibility code is unused. Retaining it blocks migration from the old public
# certificate on Android 9 unless that certificate keeps permission capability.
# Release signing checks every built DEX and the merged APK permissions before
# allowing this removal; a future dependency that needs it must fail the release.
if 'xmlns:tools=' not in m:
    m, n = re.subn(r'<manifest\b', '<manifest xmlns:tools="http://schemas.android.com/tools"', m, count=1)
    need(n == 1, 'manifest merger namespace')
receiver_permission = '${applicationId}.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION'
for element in ('permission', 'uses-permission'):
    marker = f'    <{element} android:name="{receiver_permission}" tools:node="remove"/>\n'
    if marker.strip() not in m:
        m, n = re.subn(r'    <application', marker + '    <application', m, count=1)
        need(n == 1, 'unused AndroidX receiver permission removal')
write(manifest, m)
if "android.permission.ACCESS_FINE_LOCATION" not in m:
    audio_perm = "" if is_rider else '    <uses-permission android:name="android.permission.RECORD_AUDIO"/>\n'
    perms = (
        '    <uses-permission android:name="android.permission.INTERNET"/>\n'
        '    <uses-permission android:name="android.permission.ACCESS_NETWORK_STATE"/>\n'
        '    <uses-permission android:name="android.permission.ACCESS_FINE_LOCATION"/>\n'
        '    <uses-permission android:name="android.permission.ACCESS_COARSE_LOCATION"/>\n'
        + audio_perm
        + '    <application'
    )
    m, n = re.subn(r"    <application", perms, m, count=1)
    need(n == 1, "permissions")
    m, n = re.subn(r'android:label="[^"]*"', f'android:label="{app_label}"', m, count=1)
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
    m, n = re.subn(r'(    <uses-permission android:name="android\.permission\.ACCESS_COARSE_LOCATION"/>\n)',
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

# ---- Sideload updates: private FileProvider and native bridge (updates + battery reader).
m = read(manifest)
if 'android.permission.REQUEST_INSTALL_PACKAGES' not in m:
    m = m.replace('    <application', '    <uses-permission android:name="android.permission.REQUEST_INSTALL_PACKAGES"/>\n    <application', 1)
if 'android:name="androidx.core.content.FileProvider"' not in m:
    provider = '''        <provider android:name="androidx.core.content.FileProvider"
            android:authorities="${applicationId}.updates"
            android:exported="false" android:grantUriPermissions="true">
            <meta-data android:name="android.support.FILE_PROVIDER_PATHS" android:resource="@xml/neighbor_update_paths"/>
        </provider>
    </application>'''
    m = m.replace('    </application>', provider, 1)
write(manifest, m)
xml_dir = Path(app) / 'src/main/res/xml'
xml_dir.mkdir(parents=True, exist_ok=True)
write(xml_dir / 'neighbor_update_paths.xml', '<?xml version="1.0" encoding="utf-8"?>\n<paths xmlns:android="http://schemas.android.com/apk/res/android">\n    <cache-path name="updates" path="updates/"/>\n</paths>\n')
native_dir = Path(main_kt).parent
test_dir = Path(app) / 'src/test/kotlin/com/aitainment/neighbor'
test_dir.mkdir(parents=True, exist_ok=True)
native_files = ['NeighborUpdater.kt', 'UpdatePolicy.kt', 'NeighborShare.kt']
if not is_rider:
    native_files.extend(['NeighborReels.kt', 'NeighborLinks.kt'])
for name in native_files:
    shutil.copyfile(Path(root) / 'tool/android_update' / name, native_dir / name)
if is_rider:
    for removed in ('NeighborReels.kt', 'NeighborLinks.kt'):
        if (native_dir / removed).is_file():
            (native_dir / removed).unlink()
shutil.copyfile(Path(root) / 'tool/android_update/UpdatePolicyTest.kt', test_dir / 'UpdatePolicyTest.kt')
k = read(main_kt)
if 'NeighborUpdater(this,' not in k:
    k = k.replace('import io.flutter.embedding.android.FlutterActivity', 'import io.flutter.embedding.android.FlutterActivity\nimport io.flutter.embedding.engine.FlutterEngine', 1)
    k, n = re.subn(r'class MainActivity : FlutterActivity\(\) \{', '''class MainActivity : FlutterActivity() {
    private var neighborUpdater: NeighborUpdater? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        neighborUpdater?.close()
        neighborUpdater = NeighborUpdater(this, flutterEngine.dartExecutor.binaryMessenger)
    }

    override fun cleanUpFlutterEngine(flutterEngine: FlutterEngine) {
        neighborUpdater?.close()
        neighborUpdater = null
        super.cleanUpFlutterEngine(flutterEngine)
    }
''', k, count=1)
    need(n == 1, 'register updater bridge')
    write(main_kt, k)
k = read(main_kt)
if 'NeighborShare(this,' not in k:
    extra_field = '' if is_rider else '\n    private var neighborReelPlayers: NeighborReelPlayerManager? = null\n    private var neighborLinks: NeighborLinks? = null'
    extra_init = '' if is_rider else '\n        neighborReelPlayers?.close()\n        neighborReelPlayers = NeighborReelPlayerManager(applicationContext, flutterEngine.renderer, flutterEngine.dartExecutor.binaryMessenger)\n        neighborLinks?.close()\n        neighborLinks = NeighborLinks(this, flutterEngine.dartExecutor.binaryMessenger)'
    extra_clean = '' if is_rider else '\n        neighborReelPlayers?.close()\n        neighborReelPlayers = null\n        neighborLinks?.close()\n        neighborLinks = null'
    if not is_rider and 'import android.content.Intent' not in k:
        k = k.replace('import android.os.Bundle', 'import android.content.Intent\nimport android.os.Bundle', 1)
    k, n = re.subn(r'private var neighborUpdater: NeighborUpdater\? = null',
                   'private var neighborUpdater: NeighborUpdater? = null\n'
                   '    private var neighborShare: NeighborShare? = null' + extra_field, k, count=1)
    need(n == 1, 'declare share and reel bridges')
    k, n = re.subn(r'neighborUpdater = NeighborUpdater\(this, flutterEngine\.dartExecutor\.binaryMessenger\)',
                   'neighborUpdater = NeighborUpdater(this, flutterEngine.dartExecutor.binaryMessenger)\n'
                   '        neighborShare?.close()\n'
                   '        neighborShare = NeighborShare(this, flutterEngine.dartExecutor.binaryMessenger)' + extra_init,
                   k, count=1)
    need(n == 1, 'register reels and share bridge')
    k, n = re.subn(r'neighborUpdater = null',
                   'neighborUpdater = null\n'
                   '        neighborShare?.close()\n'
                   '        neighborShare = null' + extra_clean, k, count=1)
    need(n == 1, 'cleanup share and reel bridges')
    if not is_rider and 'override fun onNewIntent(' not in k:
        k, n = re.subn(r'(\n\}\s*)$', '''

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        neighborLinks?.handleIntent(intent)
    }
}
''', k, count=1)
        need(n == 1, 'register onNewIntent for deep links')
    write(main_kt, k)

# ---- Android App Links for customer share URLs (/f/d/* and /f/r/*)
if not is_rider:
    m = read(manifest)
    if 'android:pathPrefix="/f/d/"' not in m:
        api_base = os.environ.get('NEIGHBOR_API_BASE', 'https://neighbor-app.onrender.com').strip()
        host = (urlparse(api_base).hostname or 'neighbor-app.onrender.com').lower()
        if not re.fullmatch(r'[a-z0-9.-]+', host):
            host = 'neighbor-app.onrender.com'
        link_filter = f'''            <intent-filter android:autoVerify="true">
                <action android:name="android.intent.action.VIEW"/>
                <category android:name="android.intent.category.DEFAULT"/>
                <category android:name="android.intent.category.BROWSABLE"/>
                <data android:scheme="https" android:host="{host}" android:pathPrefix="/f/d/"/>
                <data android:scheme="https" android:host="{host}" android:pathPrefix="/f/r/"/>
            </intent-filter>
        </activity>'''
        m, n = re.subn(r'        </activity>', link_filter, m, count=1)
        if n == 0:
            m, n = re.subn(r'</activity>', link_filter, m, count=1)
        need(n == 1, 'app links intent filter')
        write(manifest, m)

# Firebase settings: customer uses google-services.json; rider uses google-services-rider.json
# once com.aitainment.neighbor.rider is registered in Firebase (no broken build before then).
services_name = "google-services-rider.json" if is_rider else "google-services.json"
services = os.path.join(root, "firebase", services_name)
sys.path.insert(0, os.path.join(root, "..", "tools"))
from check_release import CheckFailed, validate_firebase
try:
    if not is_rider:
        validate_firebase(Path(services), required=False)
except CheckFailed as error:
    sys.exit(f"patch_android: {error}")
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
    # Do not keep using an old Firebase project after its source config was removed.
    generated_services = os.path.join(app, "google-services.json")
    if os.path.isfile(generated_services):
        os.remove(generated_services)
    for plugin_file in (os.path.join(root, "android", "settings.gradle.kts"), gradle):
        content = read(plugin_file)
        content = re.sub(r'^.*id\("com\.google\.gms\.google-services"\).*(?:\n|$)', '', content, flags=re.M)
        write(plugin_file, content)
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

# ---- rider offer sound (bundled in Android res/raw for Phase 2 background notifications)
rider_sound = os.path.join(root, "assets", "audio", "rider_offer.mp3")
if is_rider and os.path.isfile(rider_sound):
    raw_dir = os.path.join(res_dst, "raw")
    os.makedirs(raw_dir, exist_ok=True)
    shutil.copyfile(rider_sound, os.path.join(raw_dir, "rider_offer.mp3"))

print("patch_android: done")
