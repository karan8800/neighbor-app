"""Production signing preserves the input on failure and retires the public key."""
import hashlib
import io
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import check_release as checks
import sign_android_release as signer


PRIVATE_CERT = b"new private certificate"
OLD_CERT = b"bundled public test certificate"
PRIVATE_DIGEST = hashlib.sha256(PRIVATE_CERT).hexdigest()
OLD_DIGEST = hashlib.sha256(OLD_CERT).hexdigest()


def apk_bytes(marker=b'ordinary reachable code', *, second_dex=None):
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, 'w', compression=zipfile.ZIP_DEFLATED) as archive:
        archive.writestr('classes.dex', b'dex\n035\0' + marker)
        if second_dex is not None:
            archive.writestr('classes2.dex', b'dex\n035\0' + second_dex)
    return buffer.getvalue()


def lineage_output(old=OLD_DIGEST, current=PRIVATE_DIGEST):
    return (f"Signer #1 in lineage certificate DN: CN=Previous\n"
            f"Signer #1 in lineage certificate SHA-256 digest: {old}\n"
            "Has installed data capability: true\n"
            "Has shared UID capability : false\n"
            "Has permission capability : false\n"
            "Has rollback capability : false\n"
            "Has auth capability : false\n"
            f"Signer #2 in lineage certificate DN: CN=Current\n"
            f"Signer #2 in lineage certificate SHA-256 digest: {current}\n"
            "Has installed data capability: true\n"
            "Has shared UID capability : false\n"
            "Has permission capability : false\n"
            "Has rollback capability : false\n"
            "Has auth capability : false\n")


def verified_output(certificate=PRIVATE_DIGEST):
    return ("Verifies\nVerified using v1 scheme (JAR signing): false\n"
            "Verified using v2 scheme (APK Signature Scheme v2): false\n"
            "Verified using v3 scheme (APK Signature Scheme v3): true\n"
            "Number of signers: 1\n"
            f"Signer #1 certificate SHA-256 digest: {certificate}\n")


class SignAndroidReleaseTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        (self.root / 'mobile/android-keys').mkdir(parents=True)
        (self.root / 'mobile/pubspec.yaml').write_text('version: 1.5.0+1000\n', encoding='utf-8')
        (self.root / 'mobile/android-keys/neighbor-test.p12').write_bytes(b'public test key')
        self.key = self.root / 'private.p12'
        self.key.write_bytes(b'private keystore')
        self.lineage = self.root / 'release.lineage'
        self.lineage.write_bytes(b'persistent lineage')
        self.apk = self.root / 'app.apk'
        self.original = apk_bytes()
        self.signed_bytes = apk_bytes(b'private signed apk fixture')
        self.apk.write_bytes(self.original)
        self.env = dict(NEIGHBOR_UPLOAD_KEYSTORE=str(self.key),
                        NEIGHBOR_UPLOAD_KEY_ALIAS='production',
                        NEIGHBOR_UPLOAD_STORE_PASSWORD='never-log-store',
                        NEIGHBOR_UPLOAD_KEY_PASSWORD='never-log-key',
                        NEIGHBOR_SIGNING_LINEAGE=str(self.lineage),
                        NEIGHBOR_RELEASE_CERT_SHA256=PRIVATE_DIGEST)
        self.badging = "package: name='com.aitainment.neighbor' versionCode='1000' versionName='1.5.0'\nsdkVersion:'28'\ntargetSdkVersion:'36'\n"
        self.permissions = "package: com.aitainment.neighbor\nuses-permission: name='android.permission.INTERNET'\n"
        self.lineage_report = lineage_output()
        self.signature_report = verified_output()
        self.commands = []
        self.failure = None
        self.addCleanup(patch.stopall)
        patch.object(checks, 'signing_certificate', side_effect=lambda path, *args: PRIVATE_CERT if path == self.key else OLD_CERT).start()
        patch.object(signer.subprocess, 'run', side_effect=self.fake_run).start()

    def fake_run(self, argv, **kwargs):
        self.commands.append((argv, kwargs))
        operation = argv[1]
        if operation == self.failure:
            return subprocess.CompletedProcess(argv, 1, '', 'untrusted diagnostic never-log-store')
        if operation == 'dump':
            output = self.permissions if argv[2] == 'permissions' else self.badging
        elif operation == 'lineage':
            output = self.lineage_report
        elif operation == 'sign':
            Path(argv[argv.index('--out') + 1]).write_bytes(self.signed_bytes)
            output = ''
        elif operation == 'verify':
            output = self.signature_report
        else:
            raise AssertionError(argv)
        return subprocess.CompletedProcess(argv, 0, output, '')

    def sign(self, build_number=None):
        return signer.sign_release(root=self.root, apk=self.apk, apksigner='apksigner', aapt='aapt', env=self.env, build_number=build_number)

    def test_signed_artifact_replaces_input_only_after_two_signature_and_lineage_checks(self):
        self.sign()
        self.assertEqual(self.apk.read_bytes(), self.signed_bytes)
        commands = [cmd for cmd, _ in self.commands]
        signing = next(cmd for cmd in commands if cmd[1] == 'sign')
        self.assertEqual(signing.count('--ks'), 1)
        self.assertEqual(signing[signing.index('--ks') + 1], str(self.key))
        for option, value in {'--rotation-min-sdk-version': '28', '--v1-signing-enabled': 'false',
                              '--v2-signing-enabled': 'false', '--v3-signing-enabled': 'true',
                              '--v4-signing-enabled': 'false'}.items():
            self.assertEqual(signing[signing.index(option) + 1], value)
        self.assertNotIn('--next-signer', signing)
        self.assertNotIn('never-log-store', repr(commands))
        self.assertNotIn('never-log-key', repr(commands))
        self.assertIn('env:NEIGHBOR_UPLOAD_STORE_PASSWORD', signing)
        self.assertIn('env:NEIGHBOR_UPLOAD_KEY_PASSWORD', signing)
        verify = [cmd for cmd in commands if cmd[1] == 'verify']
        self.assertEqual(len(verify), 2)
        self.assertIn('--max-sdk-version', verify[0])
        self.assertEqual(verify[0][verify[0].index('--max-sdk-version') + 1], '28')
        self.assertNotIn('--max-sdk-version', verify[1])
        lineage = [cmd for cmd in commands if cmd[1] == 'lineage']
        self.assertEqual(len(lineage), 2)  # configured lineage and the resulting APK
        self.assertEqual(list(self.root.glob('*.idsig')), [])

    def test_public_key_repack_or_unpinned_private_identity_is_rejected(self):
        for digest in ('', OLD_DIGEST, '0' * 64):
            with self.subTest(digest=digest):
                self.env['NEIGHBOR_RELEASE_CERT_SHA256'] = digest
                with self.assertRaises(checks.CheckFailed):
                    self.sign()
                self.assertEqual(self.apk.read_bytes(), self.original)
        self.env['NEIGHBOR_RELEASE_CERT_SHA256'] = PRIVATE_DIGEST
        self.key.write_bytes(b'public test key')
        with self.assertRaisesRegex(checks.CheckFailed, 'public test key'):
            self.sign()

    def test_malformed_wrong_package_version_debuggable_or_sdk_cannot_be_signed(self):
        original = self.badging
        for bad in ('garbage', original.replace('com.aitainment.neighbor', 'wrong.app'),
                    original.replace("'1000'", "'999'"), original.replace("'1.5.0'", "'1.4.0'"),
                    original.replace("sdkVersion:'28'", "sdkVersion:'24'"),
                    original + 'application-debuggable\n'):
            with self.subTest(bad=bad):
                self.badging = bad
                with self.assertRaises(checks.CheckFailed):
                    self.sign()
                self.assertEqual(self.apk.read_bytes(), self.original)
        self.assertFalse(any(cmd[1] == 'sign' for cmd, _ in self.commands))

    def test_explicit_ci_build_number_must_match_the_real_apk(self):
        self.badging = self.badging.replace("'1000'", "'1042'")
        self.sign(build_number='1042')
        for invalid in ('0', '-1', '1.5', '2100000001', '1000'):
            with self.subTest(build_number=invalid):
                with self.assertRaises(checks.CheckFailed):
                    self.sign(build_number=invalid)

    def test_legacy_lineage_only_grants_installed_data_and_must_match_both_certificates(self):
        valid = lineage_output()
        for bad in (valid.replace(OLD_DIGEST, '0' * 64),
                    valid.replace(PRIVATE_DIGEST, '0' * 64),
                    valid.replace('installed data capability: true', 'installed data capability: false', 1),
                    *(valid.replace(f'{capability} capability : false', f'{capability} capability : true', 1)
                      for capability in ('shared UID', 'permission', 'rollback', 'auth')),
                    valid.replace('Has auth capability : false\n', '', 1),
                    valid + valid):
            with self.subTest(bad=bad):
                self.lineage_report = bad
                with self.assertRaises(checks.CheckFailed):
                    self.sign()
                self.assertEqual(self.apk.read_bytes(), self.original)

    def test_bad_signatures_or_old_signature_schemes_do_not_replace_the_input(self):
        good = verified_output()
        for bad in (verified_output(OLD_DIGEST), good.replace('v2): false', 'v2): true'),
                    good.replace('v3): true', 'v3): false'),
                    good + f'Signer #2 certificate SHA-256 digest: {PRIVATE_DIGEST}\n'):
            with self.subTest(bad=bad):
                self.signature_report = bad
                with self.assertRaises(checks.CheckFailed):
                    self.sign()
                self.assertEqual(self.apk.read_bytes(), self.original)

    def test_subprocess_failure_leaves_input_untouched_and_hides_diagnostics(self):
        for operation in ('dump', 'lineage', 'sign', 'verify'):
            with self.subTest(operation=operation):
                self.failure = operation
                with self.assertRaises(checks.CheckFailed) as error:
                    self.sign()
                self.assertNotIn('never-log-store', str(error.exception))
                self.assertEqual(self.apk.read_bytes(), self.original)
                self.assertEqual([p for p in self.root.iterdir() if p.name.startswith('.neighbor-sign-')], [])

    def test_current_platform_or_embedded_lineage_failure_cannot_replace_input(self):
        for failure in ('current-platform', 'embedded-lineage', 'signed-metadata'):
            with self.subTest(failure=failure):
                def tool(argv, **kwargs):
                    result = self.fake_run(argv, **kwargs)
                    if failure == 'current-platform' and argv[1] == 'verify' and '--max-sdk-version' not in argv:
                        result.returncode = 1
                    if failure == 'embedded-lineage' and argv[1] == 'lineage' and argv[3].endswith('release.apk'):
                        result.stdout = lineage_output(current='f' * 64)
                    if failure == 'signed-metadata' and argv[1] == 'dump' and argv[-1].endswith('release.apk'):
                        result.stdout += 'application-debuggable\n'
                    return result
                with patch.object(signer.subprocess, 'run', side_effect=tool):
                    with self.assertRaises(checks.CheckFailed):
                        self.sign()
                self.assertEqual(self.apk.read_bytes(), self.original)

    def test_timeout_and_startup_failure_are_sanitized(self):
        for failure in (subprocess.TimeoutExpired(['tool', 'never-log-store'], 180), OSError('never-log-key')):
            with self.subTest(failure=type(failure).__name__):
                with patch.object(signer.subprocess, 'run', side_effect=failure):
                    with self.assertRaises(checks.CheckFailed) as error:
                        self.sign()
                self.assertNotIn('never-log', str(error.exception))
                self.assertEqual(self.apk.read_bytes(), self.original)

    def test_receiver_permission_guard_rejects_retained_code_in_any_dex(self):
        markers = (b'DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION',
                   b'obtainAndCheckReceiverPermission',
                   b'is required by your application to receive broadcasts')
        for marker in markers:
            for secondary in (False, True):
                with self.subTest(marker=marker, secondary=secondary):
                    contents = apk_bytes(second_dex=marker) if secondary else apk_bytes(marker)
                    self.apk.write_bytes(contents)
                    with self.assertRaisesRegex(checks.CheckFailed, 'receiver'):
                        self.sign()
                    self.assertEqual(self.apk.read_bytes(), contents)
        self.assertFalse(any(cmd[1] == 'sign' for cmd, _ in self.commands))

    def test_receiver_permission_guard_catches_a_marker_crossing_read_chunks(self):
        contents = apk_bytes(b'x' * (1024 * 1024 - 12) + b'DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION')
        self.apk.write_bytes(contents)
        with self.assertRaisesRegex(checks.CheckFailed, 'receiver'):
            self.sign()
        self.assertEqual(self.apk.read_bytes(), contents)

    def test_receiver_permission_guard_rejects_declaration_and_request(self):
        for declaration in ('permission', 'uses-permission'):
            with self.subTest(declaration=declaration):
                self.permissions = f"package: com.aitainment.neighbor\n{declaration}: name='com.aitainment.neighbor.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION'\n"
                with self.assertRaisesRegex(checks.CheckFailed, 'receiver'):
                    self.sign()
                self.assertEqual(self.apk.read_bytes(), self.original)

    def test_signed_apk_must_also_pass_receiver_permission_guard(self):
        self.signed_bytes = apk_bytes(second_dex=b'DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION')
        with self.assertRaisesRegex(checks.CheckFailed, 'receiver'):
            self.sign()
        self.assertEqual(self.apk.read_bytes(), self.original)

    def test_guard_rejects_uninspectable_or_missing_dex(self):
        empty_zip = io.BytesIO()
        with zipfile.ZipFile(empty_zip, 'w'):
            pass
        for contents in (b'invalid zip', empty_zip.getvalue()):
            with self.subTest(contents=contents):
                self.apk.write_bytes(contents)
                with self.assertRaises(checks.CheckFailed):
                    self.sign()
                self.assertEqual(self.apk.read_bytes(), contents)


if __name__ == '__main__':
    unittest.main()
