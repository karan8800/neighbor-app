"""Release gates must reject skipped tests and accidental production test signing."""
import copy
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import check_release as checks


class ReleaseChecksTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.mobile = self.root / "mobile"
        (self.mobile / "android-keys").mkdir(parents=True)
        (self.mobile / "firebase").mkdir()
        (self.mobile / "pubspec.yaml").write_text("name: neighbor\nversion: 1.2.3+6\n", encoding="utf-8")
        (self.mobile / "pubspec.lock").write_text("packages: {}\nsdks:\n  dart: '>=3.12.0 <4.0.0'\n", encoding="utf-8")
        (self.mobile / "android-keys/neighbor-test.p12").write_bytes(b"public test key")
        self.firebase = {
            "project_info": {"project_number": "123456", "project_id": "neighbor-test"},
            "client": [{"client_info": {"mobilesdk_app_id": "1:123456:android:abc123", "android_client_info": {"package_name": "com.aitainment.neighbor"}}, "api_key": [{"current_key": "public-test-api-key"}]}],
        }

    def android(self, mode="test", env=None, require_push=False):
        checks.android_preflight(self.root, mode, "https://neighbor-app.onrender.com", require_push, env or {})

    def put_firebase(self, data):
        path = self.mobile / "firebase/google-services.json"
        path.write_text(json.dumps(data), encoding="utf-8")
        return path

    def private_key_env(self):
        key = self.root / "private-keystore.p12"
        key.write_bytes(b"private key placeholder")
        lineage = self.root / "release.lineage"
        lineage.write_bytes(b"persisted lineage placeholder")
        return {"NEIGHBOR_UPLOAD_KEYSTORE": str(key), "NEIGHBOR_UPLOAD_KEY_ALIAS": "upload", "NEIGHBOR_UPLOAD_STORE_PASSWORD": "store-secret", "NEIGHBOR_UPLOAD_KEY_PASSWORD": "key-secret", "NEIGHBOR_SIGNING_LINEAGE": str(lineage)}

    def test_ordinary_ci_needs_no_provider_or_signing_secrets(self):
        self.android()

    def test_missing_lockfile_blocks_unreproducible_build(self):
        (self.mobile / "pubspec.lock").unlink()
        with self.assertRaisesRegex(checks.CheckFailed, "pubspec.lock"):
            self.android()

    def test_invalid_version_without_build_number_is_rejected(self):
        (self.mobile / "pubspec.yaml").write_text("version: 1.2.3\n", encoding="utf-8")
        with self.assertRaisesRegex(checks.CheckFailed, "positive build"):
            self.android()

    def test_push_is_explicit_and_wrong_firebase_package_fails(self):
        with self.assertRaisesRegex(checks.CheckFailed, "missing"):
            self.android(require_push=True)
        self.put_firebase(self.firebase)
        self.android(require_push=True)
        wrong = copy.deepcopy(self.firebase)
        wrong["client"][0]["client_info"]["android_client_info"]["package_name"] = "another.app"
        self.put_firebase(wrong)
        with self.assertRaisesRegex(checks.CheckFailed, "com.aitainment.neighbor"):
            self.android()

    def test_invalid_firebase_shapes_or_project_are_rejected(self):
        for bad in ({}, [], {"project_info": {}}, {**self.firebase, "client": "bad"}):
            with self.subTest(bad=bad):
                with self.assertRaises(checks.CheckFailed):
                    checks.validate_firebase(self.put_firebase(bad), True)
        wrong = copy.deepcopy(self.firebase)
        wrong["client"][0]["api_key"] = ["malformed-key-entry"]
        with self.assertRaises(checks.CheckFailed):
            checks.validate_firebase(self.put_firebase(wrong), True)
        wrong = copy.deepcopy(self.firebase)
        wrong["project_info"]["project_number"] = "98765"
        with self.assertRaisesRegex(checks.CheckFailed, "does not match"):
            checks.validate_firebase(self.put_firebase(wrong), True)

    def test_production_requires_private_signing_and_never_falls_back(self):
        with self.assertRaisesRegex(checks.CheckFailed, "private upload"):
            self.android(mode="production")
        env = self.private_key_env()
        Path(env["NEIGHBOR_UPLOAD_KEYSTORE"]).unlink()
        with self.assertRaisesRegex(checks.CheckFailed, "existing private"):
            self.android(mode="production", env=env)

    def test_missing_signing_password_is_rejected_without_printing_values(self):
        env = self.private_key_env()
        del env["NEIGHBOR_UPLOAD_KEY_PASSWORD"]
        with self.assertRaisesRegex(checks.CheckFailed, "NEIGHBOR_UPLOAD_KEY_PASSWORD"):
            self.android(mode="production", env=env)

    def test_renamed_test_key_or_repacked_test_certificate_is_rejected(self):
        env = self.private_key_env()
        Path(env["NEIGHBOR_UPLOAD_KEYSTORE"]).write_bytes(b"public test key")
        with self.assertRaisesRegex(checks.CheckFailed, "public test key"):
            self.android(mode="production", env=env)
        Path(env["NEIGHBOR_UPLOAD_KEYSTORE"]).write_bytes(b"repacked key bytes")
        with patch.object(checks, "signing_certificate", return_value=b"same certificate"):
            with self.assertRaisesRegex(checks.CheckFailed, "public test certificate"):
                self.android(mode="production", env=env)

    def test_separate_private_certificate_passes_production_preflight(self):
        with patch.object(checks, "signing_certificate", side_effect=[b"private certificate", b"test certificate"]):
            self.android(mode="production", env=self.private_key_env())

    def test_production_requires_persisted_absolute_lineage(self):
        env = self.private_key_env()
        for value in ("", "release.lineage", str(self.root / "missing.lineage"), str(self.root)):
            with self.subTest(value=value):
                env["NEIGHBOR_SIGNING_LINEAGE"] = value
                with patch.object(checks, "signing_certificate", side_effect=[b"private certificate", b"test certificate"]):
                    with self.assertRaisesRegex(checks.CheckFailed, "NEIGHBOR_SIGNING_LINEAGE"):
                        self.android(mode="production", env=env)

    def test_production_api_rejects_http_credentials_and_local_targets(self):
        for url in ("http://neighbor-app.onrender.com", "https://localhost", "https://127.0.0.1", "https://10.0.0.1", "https://user:secret@api.company.com", "https://api.company.com/v1", "https://api.company.com?key=secret", "https://example.com", "https://api.company.com:0"):
            with self.subTest(url=url):
                with self.assertRaises(checks.CheckFailed):
                    checks.validate_api_base(url, production=True)
        checks.validate_api_base("http://127.0.0.1:8080", production=False)
        checks.validate_api_base("https://neighbor-app.onrender.com", production=True)

    def report(self, entries):
        path = self.root / "go-tests.json"
        path.write_text("\n".join(json.dumps(entry) for entry in entries), encoding="utf-8")
        return path

    def passing_report(self):
        return [
            {"Action": "start", "Package": checks.APP_PACKAGE},
            {"Action": "run", "Package": checks.APP_PACKAGE, "Test": "TestDatabase"},
            {"Action": "pass", "Package": checks.APP_PACKAGE, "Test": "TestDatabase"},
            {"Action": "pass", "Package": checks.APP_PACKAGE},
            {"Action": "start", "Package": "server/cmd/api"},
            {"Action": "skip", "Package": "server/cmd/api"},
        ]

    def test_go_report_accepts_no_test_files_but_requires_executed_api_tests(self):
        self.assertEqual(checks.go_report(self.report(self.passing_report())), (1, 0))

    def test_go_report_rejects_missing_database_skips(self):
        entries = self.passing_report()
        entries[2]["Action"] = "skip"
        with self.assertRaisesRegex(checks.CheckFailed, "skipped"):
            checks.go_report(self.report(entries))

    def test_go_report_rejects_empty_failed_or_incomplete_runs(self):
        failed = self.passing_report()
        failed[2]["Action"] = "fail"
        for entries in ([], failed, self.passing_report()[:2], self.passing_report()[:3]):
            with self.subTest(entries=entries):
                with self.assertRaises(checks.CheckFailed):
                    checks.go_report(self.report(entries))

    def test_inline_script_parser_ignores_external_and_json_data(self):
        parser = checks.InlineScripts()
        parser.feed('<script src="/outside.js"></script><script type="application/ld+json">{"a":1}</script><script>if (1 < 2) console.log("ok");</script><script type="module">export const x = 1;</script>')
        self.assertEqual(parser.scripts, [("commonjs", 'if (1 < 2) console.log("ok");'), ("module", "export const x = 1;")])


class AndroidPreparationTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.mobile = self.root / "mobile"
        self.app = self.mobile / "android/app"
        self.app.mkdir(parents=True)
        (self.mobile / "tool/android_res/drawable").mkdir(parents=True)
        (self.mobile / "firebase").mkdir()
        (self.root / "tools").mkdir()
        shutil.copyfile(checks.ROOT / "tools/check_release.py", self.root / "tools/check_release.py")
        shutil.copyfile(checks.ROOT / "mobile/tool/patch_android.py", self.mobile / "tool/patch_android.py")
        shutil.copytree(checks.ROOT / "mobile/tool/android_update", self.mobile / "tool/android_update")
        (self.mobile / "tool/android_proguard.pro").write_text("# test rules\n", encoding="utf-8")
        self.gradle = self.app / "build.gradle.kts"
        self.gradle.write_text('plugins {\n    id("com.android.application")\n}\nandroid {\n    defaultConfig {\n        minSdk = flutter.minSdkVersion\n    }\n    buildTypes {\n        release {\n            signingConfig = signingConfigs.getByName("debug")\n        }\n    }\n}\n', encoding="utf-8")
        self.settings = self.mobile / "android/settings.gradle.kts"
        self.settings.write_text('plugins {\n    id("com.android.application") version "8.11.1" apply false\n}\n', encoding="utf-8")
        main = self.app / "src/main"
        (main / "kotlin/com/aitainment/neighbor").mkdir(parents=True)
        (main / "kotlin/com/aitainment/neighbor/MainActivity.kt").write_text('package com.aitainment.neighbor\nimport io.flutter.embedding.android.FlutterActivity\nclass MainActivity : FlutterActivity()\n', encoding="utf-8")
        (main / "AndroidManifest.xml").write_text('<manifest xmlns:android="http://schemas.android.com/apk/res/android">\n    <application android:label="neighbor" android:icon="@mipmap/ic_launcher">\n        <activity android:name=".MainActivity">\n        </activity>\n    </application>\n    <queries>\n    </queries>\n</manifest>\n', encoding="utf-8")

    def prepare(self):
        return subprocess.run([sys.executable, str(self.mobile / "tool/patch_android.py")], capture_output=True, text=True, check=True)

    def test_preparation_is_idempotent_and_enforces_explicit_signing(self):
        self.prepare()
        first = self.gradle.read_text(encoding="utf-8")
        self.prepare()
        self.assertEqual(first, self.gradle.read_text(encoding="utf-8"))
        self.assertIn('if (production && upload.isNullOrEmpty())', first)
        self.assertIn('if (!uploadFile.isFile)', first)
        self.assertIn('minSdk = maxOf(28, flutter.minSdkVersion)', first)
        self.assertIn('NEIGHBOR_SIGNING_LINEAGE', first)
        self.assertEqual(first.count('import java.io.File\n'), 1)
        self.assertIn('!File(lineage).isAbsolute', first)
        self.assertNotIn('java.io.File(lineage)', first)
        self.assertEqual(first.count('create("neighbor")'), 1)

    def test_preparation_upgrades_previously_generated_android_7_project(self):
        self.prepare()
        self.gradle.write_text(self.gradle.read_text(encoding="utf-8").replace(
            'minSdk = maxOf(28, flutter.minSdkVersion)', 'minSdk = maxOf(24, flutter.minSdkVersion)'), encoding="utf-8")
        self.prepare()
        self.assertIn('minSdk = maxOf(28, flutter.minSdkVersion)', self.gradle.read_text(encoding="utf-8"))

    def test_updater_uses_private_cache_provider_and_registers_native_bridge_once(self):
        self.prepare()
        self.prepare()
        manifest = (self.app / 'src/main/AndroidManifest.xml').read_text(encoding='utf-8')
        self.assertEqual(manifest.count('android.permission.REQUEST_INSTALL_PACKAGES'), 1)
        self.assertEqual(manifest.count('android:name="androidx.core.content.FileProvider"'), 1)
        self.assertIn('android:exported="false"', manifest)
        paths = (self.app / 'src/main/res/xml/neighbor_update_paths.xml').read_text(encoding='utf-8')
        self.assertIn('path="updates/"', paths)
        self.assertNotIn('external-path', paths)
        activity = (self.app / 'src/main/kotlin/com/aitainment/neighbor/MainActivity.kt').read_text(encoding='utf-8')
        self.assertEqual(activity.count('NeighborUpdater(this,'), 1)
        self.assertIn('neighbor_alerts', activity)

    def test_unused_androidx_receiver_permission_is_removed_by_manifest_merger(self):
        import xml.etree.ElementTree as ET
        self.prepare()
        self.prepare()
        manifest = ET.parse(self.app / 'src/main/AndroidManifest.xml').getroot()
        android_name = '{http://schemas.android.com/apk/res/android}name'
        merger_node = '{http://schemas.android.com/tools}node'
        for element in ('permission', 'uses-permission'):
            markers = [node for node in manifest.findall(element)
                       if node.get(android_name) == '${applicationId}.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION']
            self.assertEqual(len(markers), 1)
            self.assertEqual(markers[0].get(merger_node), 'remove')

    def test_removing_firebase_source_clears_generated_configuration(self):
        firebase = {"project_info": {"project_number": "123456", "project_id": "neighbor-test"}, "client": [{"client_info": {"mobilesdk_app_id": "1:123456:android:abc123", "android_client_info": {"package_name": "com.aitainment.neighbor"}}, "api_key": [{"current_key": "public-test-api-key"}]}]}
        source = self.mobile / "firebase/google-services.json"
        source.write_text(json.dumps(firebase), encoding="utf-8")
        self.prepare()
        self.assertTrue((self.app / "google-services.json").is_file())
        self.assertIn('id("com.google.gms.google-services")', self.gradle.read_text(encoding="utf-8"))
        source.unlink()
        self.prepare()
        self.assertFalse((self.app / "google-services.json").exists())
        self.assertNotIn('com.google.gms.google-services', self.gradle.read_text(encoding="utf-8"))
        self.assertNotIn('com.google.gms.google-services', self.settings.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
