import copy
import hashlib
from io import BytesIO
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock
from urllib.error import HTTPError

import publish_android_release as publisher


class FakeGitHub:
    def __init__(self, sha):
        self.sha = sha
        self.releases = []
        self.tags = {}
        self.tag_objects = {}
        self.blobs = {}
        self.writes = []
        self.fail = None
        self.fail_upload = None
        self.main_reads = 0
        self.stale_at = None
        self.latest = None
        self.before_release_read = None
        self.release_reads = 0

    def request(self, method, path, data=None):
        if self.fail and path.startswith(self.fail[0]):
            raise publisher.ApiError(self.fail[1], method, path)
        if method == 'GET':
            if path.startswith('/releases?'):
                return copy.deepcopy(self.releases)
            if path == '/git/ref/heads/main':
                self.main_reads += 1
                sha = 'b' * 40 if self.stale_at and self.main_reads >= self.stale_at else self.sha
                return {'object': {'type': 'commit', 'sha': sha}}
            if path.startswith('/git/ref/tags/'):
                if path[14:] in self.tags:
                    return {'object': copy.deepcopy(self.tags[path[14:]])}
            if path.startswith('/git/tags/') and path[10:] in self.tag_objects:
                return {'object': copy.deepcopy(self.tag_objects[path[10:]])}
            if path == '/releases/latest' and self.latest:
                return copy.deepcopy(self.latest)
            if path.startswith('/releases/') and path[10:].isdigit():
                release = next(r for r in self.releases if r['id'] == int(path[10:]))
                self.release_reads += 1
                if self.before_release_read:
                    self.before_release_read(release, self.release_reads)
                return copy.deepcopy(release)
            raise publisher.ApiError(404, method, path)
        self.writes.append((method, path, data))
        if method == 'POST' and path == '/releases':
            release = dict(data, id=len(self.releases) + 1, assets=[])
            self.releases.append(release)
            return copy.deepcopy(release)
        if method == 'DELETE' and path.startswith('/releases/assets/'):
            asset_id = int(path.rsplit('/', 1)[1])
            for release in self.releases:
                release['assets'] = [a for a in release['assets'] if a['id'] != asset_id]
            self.blobs.pop(asset_id)
            return None
        if method == 'PATCH':
            release = next(r for r in self.releases if r['id'] == int(path[10:]))
            release.update(data)
            self.tags[release['tag_name']] = {'type': 'commit', 'sha': release['target_commitish']}
            self.latest = release
            return copy.deepcopy(release)
        raise AssertionError((method, path, data))

    def upload(self, release_id, name, path):
        release = next(r for r in self.releases if r['id'] == release_id)
        if self.fail_upload == name:
            asset = dict(id=len(self.blobs) + 1, name=name, size=0, state='starter')
            self.blobs[asset['id']] = b''
            release['assets'].append(asset)
            raise publisher.ApiError(502, 'POST', '/upload')
        asset = dict(id=len(self.blobs) + 1, name=name, size=path.stat().st_size, state='uploaded')
        self.blobs[asset['id']] = path.read_bytes()
        release['assets'].append(asset)
        self.writes.append(('UPLOAD', name, None))
        return copy.deepcopy(asset)

    def download(self, asset, path, limit):
        data = self.blobs[asset['id']]
        if len(data) > limit:
            raise ValueError('Asset exceeds limit')
        path.write_bytes(data)


class PublishAndroidReleaseTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.apk = self.root / 'neighbordoor.apk'
        self.apk.write_bytes(b'candidate APK')
        self.manifest = self.root / 'android-update.json'
        self.metadata = dict(schema_version=1, package_name='com.aitainment.neighbor',
                             version_code=1007, version_name='1.5.0', min_sdk=28,
                             apk_sha256=hashlib.sha256(self.apk.read_bytes()).hexdigest(),
                             apk_size=self.apk.stat().st_size, certificate_sha256='a' * 64,
                             notes='Verified improvements.')
        self.manifest.write_text(json.dumps(self.metadata), encoding='utf-8')
        self.sha = 'a' * 40
        self.api = FakeGitHub(self.sha)

    def publish(self):
        return publisher.publish(self.api, self.apk, self.manifest, self.sha)

    def test_first_release_uploads_only_a_draft_then_publishes_exact_commit(self):
        self.assertEqual(self.publish(), 'published')
        release = self.api.releases[0]
        self.assertFalse(release['draft'])
        self.assertEqual(release['target_commitish'], self.sha)
        self.assertEqual([w[0] for w in self.api.writes], ['POST', 'UPLOAD', 'UPLOAD', 'PATCH'])
        self.assertTrue(self.api.writes[0][2]['draft'])
        self.assertEqual(self.api.writes[-1][2]['make_latest'], 'true')

    def test_upload_failure_resumes_draft_without_overwriting_existing_asset(self):
        self.api.fail_upload = 'android-update.json'
        with self.assertRaises(publisher.ApiError): self.publish()
        self.assertTrue(self.api.releases[0]['draft'])
        self.assertEqual(self.api.releases[0]['assets'][1]['state'], 'starter')
        self.api.fail_upload = None
        self.assertEqual(self.publish(), 'published')
        self.assertEqual(sum(w[:2] == ('UPLOAD', 'neighbordoor.apk') for w in self.api.writes), 1)
        self.assertEqual([w[1] for w in self.api.writes if w[0] == 'DELETE'], ['/releases/assets/2'])

    def failed_draft(self, name='android-update.json'):
        self.api = FakeGitHub(self.sha)
        self.api.fail_upload = name
        with self.assertRaises(publisher.ApiError): self.publish()
        self.api.fail_upload = None
        self.api.writes.clear()
        self.api.release_reads = 0
        return self.api.releases[0]

    def test_failed_apk_starter_is_also_recovered(self):
        self.failed_draft('neighbordoor.apk')
        self.assertEqual(self.publish(), 'published')
        self.assertEqual([w[1] for w in self.api.writes if w[0] == 'DELETE'], ['/releases/assets/1'])

    def test_unsafe_or_mismatched_assets_are_never_deleted(self):
        for mutation in ('published', 'nonzero', 'unexpected', 'duplicate', 'duplicate_id', 'uploaded', 'wrong_target', 'wrong_bytes'):
            with self.subTest(mutation=mutation):
                release = self.failed_draft()
                starter = release['assets'][1]
                if mutation == 'published': release['draft'] = False
                if mutation == 'nonzero': starter['size'] = 1
                if mutation == 'unexpected': starter['name'] = 'unrelated.txt'
                if mutation == 'duplicate': release['assets'].append(copy.deepcopy(starter))
                if mutation == 'duplicate_id': starter['id'] = release['assets'][0]['id']
                if mutation == 'uploaded': starter['state'] = 'uploaded'
                if mutation == 'wrong_target': release['target_commitish'] = 'b' * 40
                if mutation == 'wrong_bytes': self.api.blobs[1] = b'x' * self.apk.stat().st_size
                before = copy.deepcopy(release['assets'])
                with self.assertRaises(ValueError): self.publish()
                self.assertEqual(self.api.writes, [])
                self.assertEqual(release['assets'], before)

    def test_draft_is_rechecked_after_cleanup_before_any_upload(self):
        self.failed_draft()
        def change(release, reads):
            if reads == 3:
                release['draft'] = False
        self.api.before_release_read = change
        with self.assertRaises(ValueError): self.publish()
        self.assertEqual([w[0] for w in self.api.writes], ['DELETE'])

    def test_failed_cleanup_keeps_placeholder_and_stops_before_upload(self):
        release = self.failed_draft()
        before = copy.deepcopy(release['assets'])
        self.api.fail = ('/releases/assets/', 503)
        with self.assertRaises(publisher.ApiError): self.publish()
        self.assertEqual(release['assets'], before)
        self.assertEqual(self.api.writes, [])

    def test_recheck_before_cleanup_rejects_concurrent_draft_changes(self):
        for mutation in ('published', 'target', 'tag', 'uploaded', 'asset_id'):
            with self.subTest(mutation=mutation):
                self.failed_draft()
                def change(release, reads):
                    if reads != 2:
                        return
                    if mutation == 'published': release['draft'] = False
                    if mutation == 'target': release['target_commitish'] = 'b' * 40
                    if mutation == 'tag': release['tag_name'] = 'other-tag'
                    if mutation == 'uploaded':
                        release['assets'][1].update(state='uploaded', size=self.manifest.stat().st_size)
                        self.api.blobs[2] = self.manifest.read_bytes()
                    if mutation == 'asset_id': release['assets'][1]['id'] = 99
                self.api.before_release_read = change
                with self.assertRaises(ValueError): self.publish()
                self.assertGreaterEqual(self.api.release_reads, 2)
                self.assertEqual(self.api.writes, [])

    def test_second_stable_update_keeps_signer_and_preserves_first_release(self):
        self.publish()
        first = copy.deepcopy(self.api.releases[0])
        self.metadata['version_code'] += 1
        self.manifest.write_text(json.dumps(self.metadata), encoding='utf-8')
        self.sha = self.api.sha = 'b' * 40
        self.api.writes.clear()
        self.assertEqual(self.publish(), 'published')
        self.assertEqual(self.api.releases[0], first)
        self.assertEqual(self.api.latest['target_commitish'], self.sha)
        self.assertEqual(self.api.latest['tag_name'], 'android-v1.5.0-1008')
        self.assertNotIn('DELETE', [w[0] for w in self.api.writes])

    def test_published_identical_retry_does_not_reset_latest_or_modify_assets(self):
        self.publish()
        self.api.writes.clear()
        self.api.stale_at = 1
        self.assertEqual(self.publish(), 'already published')
        self.assertEqual(self.api.writes, [])

    def test_conflicting_existing_asset_or_target_fails_without_mutation(self):
        self.publish()
        self.api.writes.clear()
        self.api.blobs[1] = b'conflicting APK'
        with self.assertRaises(ValueError): self.publish()
        self.assertEqual(self.api.writes, [])
        self.api.blobs[1] = self.apk.read_bytes()
        self.api.tags[self.api.releases[0]['tag_name']]['sha'] = 'c' * 40
        with self.assertRaises(ValueError): self.publish()
        self.assertEqual(self.api.writes, [])

    def test_annotated_release_tag_resolves_to_exact_commit(self):
        self.publish()
        tag = self.api.releases[0]['tag_name']
        self.api.tags[tag] = {'type': 'tag', 'sha': 'd' * 40}
        self.api.tag_objects['d' * 40] = {'type': 'commit', 'sha': self.sha}
        self.api.writes.clear()
        self.assertEqual(self.publish(), 'already published')
        self.api.tag_objects['d' * 40]['sha'] = 'e' * 40
        with self.assertRaises(ValueError): self.publish()
        self.assertEqual(self.api.writes, [])

    def test_published_missing_asset_fails_without_attempting_repair(self):
        self.publish()
        self.api.releases[0]['assets'].pop()
        self.api.writes.clear()
        with self.assertRaises(ValueError): self.publish()
        self.assertEqual(self.api.writes, [])

    def test_stale_main_skips_before_creation_and_immediately_before_publish(self):
        self.api.stale_at = 1
        self.assertEqual(self.publish(), 'skipped stale commit')
        self.assertEqual(self.api.writes, [])
        self.api.stale_at = self.api.main_reads + 2
        self.assertEqual(self.publish(), 'skipped stale commit')
        self.assertTrue(self.api.releases[0]['draft'])
        self.assertNotIn('PATCH', [w[0] for w in self.api.writes])

    def test_api_failure_is_not_treated_as_first_release(self):
        for path, status in (('/releases?', 404), ('/releases?', 403), ('/releases/latest', 500)):
            with self.subTest(path=path, status=status):
                self.api.fail = (path, status)
                with self.assertRaises(publisher.ApiError): self.publish()
                self.assertEqual(self.api.writes, [])

    def test_latest_must_have_lower_version_and_same_certificate(self):
        self.publish()
        previous = copy.deepcopy(self.api.releases[0])
        previous['tag_name'] = 'older-tag'
        self.api.releases.clear()
        self.api.latest = previous
        self.api.writes.clear()
        with self.assertRaises(ValueError): self.publish()
        old = {**self.metadata, 'version_code': 1006, 'certificate_sha256': 'b' * 64}
        self.api.blobs[2] = json.dumps(old).encode()
        previous['assets'][1]['size'] = len(self.api.blobs[2])
        with self.assertRaises(ValueError): self.publish()
        self.assertEqual(self.api.writes, [])

    def test_local_apk_manifest_mismatch_and_unknown_metadata_are_rejected(self):
        self.apk.write_bytes(b'changed APK')
        with self.assertRaises(ValueError): self.publish()
        self.assertEqual(self.api.writes, [])
        self.apk.write_bytes(b'candidate APK')
        self.manifest.write_text(json.dumps({**self.metadata, 'unknown': True}), encoding='utf-8')
        with self.assertRaises(ValueError): self.publish()

    def test_duplicate_metadata_fields_are_rejected(self):
        self.manifest.write_text(json.dumps(self.metadata)[:-1] + ', "version_code": 1008}', encoding='utf-8')
        with self.assertRaises(ValueError): self.publish()
        self.assertEqual(self.api.writes, [])


class GitHubTransportTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.destination = Path(self.tmp.name) / 'asset'
        self.api = publisher.GitHub('owner/repo', 'private-token-fixture')
        self.api.opener = Mock()

    def redirect(self, location):
        return HTTPError('https://api.github.com/asset', 302, 'redirect', {'Location': location}, None)

    def test_cdn_download_never_receives_the_github_token(self):
        self.api.opener.open.side_effect = [self.redirect('https://release-assets.githubusercontent.com/asset'), BytesIO(b'apk')]
        self.api.download({'id': 1, 'size': 3}, self.destination, 3)
        first, second = [call.args[0] for call in self.api.opener.open.call_args_list]
        self.assertEqual(first.get_header('Authorization'), 'Bearer private-token-fixture')
        self.assertIsNone(second.get_header('Authorization'))
        self.assertEqual(self.destination.read_bytes(), b'apk')

    def test_redirect_and_download_size_limits_fail_closed(self):
        for location in ('http://release-assets.githubusercontent.com/a', 'https://evil.example/a',
                         'https://token@release-assets.githubusercontent.com/a'):
            with self.subTest(location=location):
                self.api.opener.open.side_effect = [self.redirect(location)]
                with self.assertRaises(ValueError):
                    self.api.download({'id': 1, 'size': 3}, self.destination, 3)
        self.api.opener.open.side_effect = [BytesIO(b'too big')]
        with self.assertRaises(ValueError):
            self.api.download({'id': 1, 'size': 3}, self.destination, 3)

    def test_api_status_is_preserved_without_error_body_or_token(self):
        self.api.opener.open.side_effect = HTTPError('https://api.github.com/asset', 403, 'private response', {}, None)
        with self.assertRaises(publisher.ApiError) as failure:
            self.api.request('GET', '/releases/latest')
        self.assertEqual(failure.exception.status, 403)
        self.assertNotIn('private', str(failure.exception))

    def test_asset_delete_accepts_empty_204(self):
        response = BytesIO(b'')
        response.status = 204
        self.api.opener.open.return_value = response
        self.assertIsNone(self.api.request('DELETE', '/releases/assets/17'))


if __name__ == '__main__': unittest.main()
