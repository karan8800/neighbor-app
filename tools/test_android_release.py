import hashlib
import json
from pathlib import Path
import tempfile
import unittest

import android_release as release


class AndroidReleaseTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.apk = Path(self.tmp.name) / 'app.apk'
        self.apk.write_bytes(b'fake apk fixture')
        self.cert = 'a' * 64
        self.badging = "package: name='com.aitainment.neighbor' versionCode='8' versionName='1.4.0'\nsdkVersion:'24'\n"
        self.signers = 'Signer #1 certificate SHA-256 digest: ' + self.cert

    def build(self, **kwargs):
        args = dict(apk=self.apk, badging=self.badging, signers=self.signers,
                    version='1.4.0+8', expected_certificate=self.cert, notes='Fixes and in-app updates.')
        args.update(kwargs)
        return release.make_manifest(**args)

    def test_manifest_matches_actual_apk_and_known_signing_identity(self):
        manifest = self.build()
        self.assertEqual(manifest['apk_sha256'], hashlib.sha256(self.apk.read_bytes()).hexdigest())
        self.assertEqual(manifest['apk_size'], self.apk.stat().st_size)
        self.assertEqual(manifest['version_code'], 8)
        self.assertEqual(manifest['min_sdk'], 24)
        self.assertEqual(manifest['certificate_sha256'], self.cert)

    def test_wrong_package_version_missing_sdk_or_certificate_fail(self):
        invalid = [dict(badging=self.badging.replace('com.aitainment.neighbor', 'wrong.app')),
                   dict(version='1.4.0+9'), dict(expected_certificate='b' * 64),
                   dict(signers='Signer #1 certificate SHA-256 digest: ' + 'b' * 64),
                   dict(badging=self.badging.replace("sdkVersion:'24'", '')),
                   dict(signers=self.signers + '\nSigner #2 certificate SHA-256 digest: ' + self.cert),
                   dict(notes='a' * 2001)]
        for args in invalid:
            with self.subTest(args=args), self.assertRaises(ValueError):
                self.build(**args)

    def test_empty_apk_is_rejected(self):
        self.apk.write_bytes(b'')
        with self.assertRaises(ValueError): self.build()

    def test_unicode_release_notes_fit_the_backend_wire_limit(self):
        for notes in ('🚀' * 2000, 'अ' * 2000, 'a' * 1900 + '🚀' * 60, '\x00' * 2000):
            with self.subTest(notes_prefix=notes[:10]):
                encoded = release.encode_manifest(self.build(notes=notes))
                self.assertLessEqual(len(encoded), 16 * 1024)
                self.assertEqual(json.loads(encoded)['notes'], notes)
        with self.assertRaises(ValueError):
            self.build(notes='🚀' * 2001)

    def test_oversized_serialized_manifest_cannot_be_published(self):
        with self.assertRaises(ValueError):
            release.encode_manifest({**self.build(), 'notes': 'x' * (16 * 1024)})

    def test_existing_release_must_increase_and_keep_identity(self):
        current = self.build()
        previous = {**current, 'version_code': 7}
        release.check_previous(current, previous)
        for old in (current, {**previous, 'version_code': 9}, {**previous, 'certificate_sha256': 'b' * 64}, {}, []):
            with self.subTest(previous=old), self.assertRaises(ValueError):
                release.check_previous(current, old)

    def test_ci_build_number_overrides_only_source_build_number(self):
        badging = self.badging.replace("versionCode='8'", "versionCode='1007'")
        self.assertEqual(self.build(badging=badging, build_number='1007')['version_code'], 1007)
        for args in (dict(build_number='1007'), dict(badging=badging, build_number='1008'),
                     dict(badging=badging.replace('1.4.0', '1.4.1'), build_number='1007')):
            with self.subTest(args=args), self.assertRaises(ValueError):
                self.build(**args)

    def test_build_numbers_are_positive_bounded_and_stable_across_retries(self):
        self.assertEqual(release.automatic_build_number('7'), '1007')
        self.assertEqual(release.automatic_build_number('7'), '1007')
        self.assertEqual(release.automatic_build_number('2099999000'), '2100000000')
        for number in ('', '0', '-1', '1.0', 'true', '2099999001'):
            with self.subTest(number=number), self.assertRaises(ValueError):
                release.automatic_build_number(number)
        for number in ('', '0', '-1', '1.0', '2100000001'):
            with self.subTest(number=number), self.assertRaises(ValueError):
                self.build(build_number=number)


if __name__ == '__main__': unittest.main()
