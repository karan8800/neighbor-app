#!/usr/bin/env python3
"""Applies Neighbor's Android settings to the files `flutter create` made. Safe to run again."""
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
    m, n = re.subn(r'android:label="[^"]*"', 'android:label="Neighbor"', m, count=1)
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
