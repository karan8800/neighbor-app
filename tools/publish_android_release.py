#!/usr/bin/env python3
"""Publish verified APKs through resumable drafts without changing distributed assets."""
import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import tempfile
from urllib.error import HTTPError
from urllib.parse import quote, urlsplit
from urllib.request import build_opener, HTTPRedirectHandler, Request

from android_release import check_previous, require

MAX_APK = 250 * 1024 * 1024
MAX_METADATA = 16 * 1024
FIELDS = {'schema_version', 'package_name', 'version_code', 'version_name', 'min_sdk',
          'apk_sha256', 'apk_size', 'certificate_sha256', 'notes'}


class ApiError(RuntimeError):
    def __init__(self, status, method, path):
        self.status = status
        super().__init__(f'GitHub HTTP {status}: {method} {path}')


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class GitHub:
    def __init__(self, repository, token):
        require(re.fullmatch(r'[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+', repository), 'Invalid GitHub repository.')
        require(token, 'GH_TOKEN is required.')
        self.base = f'/repos/{repository}'
        self.headers = {'Authorization': f'Bearer {token}', 'User-Agent': 'NeighborDoor-release',
                        'X-GitHub-Api-Version': '2022-11-28', 'Accept': 'application/vnd.github+json'}
        self.opener = build_opener(NoRedirect())

    def request(self, method, path, data=None):
        body = None if data is None else json.dumps(data).encode()
        headers = {**self.headers, 'Content-Type': 'application/json'}
        request = Request('https://api.github.com' + self.base + path, data=body, headers=headers, method=method)
        try:
            with self.opener.open(request, timeout=60) as response:
                payload = response.read(4 * 1024 * 1024 + 1)
                require(len(payload) <= 4 * 1024 * 1024, 'GitHub response exceeds the size limit.')
                if method == 'DELETE' and response.status == 204:
                    require(not payload, 'GitHub DELETE returned an unexpected response body.')
                    return None
                return json.loads(payload)
        except HTTPError as error:
            raise ApiError(error.code, method, path) from None

    def download(self, asset, path, limit):
        asset_id = positive_id(asset.get('id'))
        request = Request(f'https://api.github.com{self.base}/releases/assets/{asset_id}',
                          headers={**self.headers, 'Accept': 'application/octet-stream'})
        try:
            response = self.opener.open(request, timeout=120)
        except HTTPError as error:
            if error.code not in (301, 302, 303, 307, 308):
                raise ApiError(error.code, 'GET', f'/releases/assets/{asset_id}') from None
            location = error.headers.get('Location', '')
            parsed = urlsplit(location)
            require(parsed.scheme == 'https' and parsed.hostname in
                    ('release-assets.githubusercontent.com', 'objects.githubusercontent.com')
                    and not parsed.username and not parsed.password and parsed.port in (None, 443),
                    'GitHub asset redirected to an unexpected host.')
            # Never forward GitHub credentials to asset/CDN hosts or follow a second redirect.
            response = self.opener.open(Request(location, headers={'User-Agent': 'NeighborDoor-release'}), timeout=120)
        size = 0
        with response, path.open('wb') as output:
            while chunk := response.read(1024 * 1024):
                size += len(chunk)
                require(size <= limit, 'Downloaded asset exceeds the size limit.')
                output.write(chunk)
        require(size == asset.get('size'), 'Downloaded asset size differs from GitHub metadata.')

    def upload(self, release_id, name, path):
        release_id = positive_id(release_id)
        target = f'{self.base}/releases/{release_id}/assets?name={quote(name, safe="")}'
        headers = {**self.headers, 'Content-Type': 'application/octet-stream',
                   'Content-Length': str(path.stat().st_size)}
        connection = http.client.HTTPSConnection('uploads.github.com', timeout=120)
        try:
            with path.open('rb') as stream:
                connection.request('POST', target, body=stream, headers=headers)
                response = connection.getresponse()
                payload = response.read(1024 * 1024 + 1)
            if response.status != 201:
                raise ApiError(response.status, 'POST', '/release-asset')
            require(len(payload) <= 1024 * 1024, 'GitHub upload response exceeds the size limit.')
            return json.loads(payload)
        finally:
            connection.close()


def positive_id(value):
    require(type(value) is int and value > 0, 'GitHub object ID is invalid.')
    return value


def file_hash(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def read_manifest(path, expected_package='com.aitainment.neighbor'):
    require(path.stat().st_size <= MAX_METADATA, 'Release metadata is too large.')
    def unique_fields(pairs):
        result = {}
        for key, value in pairs:
            require(key not in result, 'Release metadata contains duplicate fields.')
            result[key] = value
        return result
    value = json.loads(path.read_text(encoding='utf-8'), object_pairs_hook=unique_fields)
    require(isinstance(value, dict) and set(value) == FIELDS, 'Release metadata fields are invalid.')
    require(type(value['schema_version']) is int and value['schema_version'] == 1
            and value['package_name'] == expected_package, 'Release metadata identity is invalid.')
    for key, low, high in (('version_code', 1, 2100000000), ('min_sdk', 24, 100), ('apk_size', 1, MAX_APK)):
        require(type(value[key]) is int and low <= value[key] <= high, f'Invalid metadata {key}.')
    for key in ('apk_sha256', 'certificate_sha256'):
        require(isinstance(value[key], str) and re.fullmatch(r'[0-9a-f]{64}', value[key]), f'Invalid metadata {key}.')
    require(isinstance(value['version_name'], str) and re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+', value['version_name']), 'Invalid version name.')
    require(isinstance(value['notes'], str) and len(value['notes']) <= 2000, 'Invalid release notes.')
    return value


def optional(api, path):
    try:
        return api.request('GET', path)
    except ApiError as error:
        if error.status != 404:
            raise
        return None


def find_release(api, tag):
    # The tag endpoint excludes drafts; listing also proves Contents access before a 404 is accepted.
    for page in range(1, 101):
        releases = api.request('GET', f'/releases?per_page=100&page={page}')
        require(isinstance(releases, list), 'GitHub release list is invalid.')
        matches = [release for release in releases if release.get('tag_name') == tag]
        require(len(matches) <= 1, 'Conflicting releases use the same tag.')
        if matches:
            return matches[0]
        if len(releases) < 100:
            return None
    raise ValueError('Release history exceeds the bounded lookup limit; inspect the candidate manually.')


def check_target(api, tag, sha, release=None):
    if release is not None:
        require(release.get('tag_name') == tag and release.get('prerelease') is False,
                'Release tag or stable status changed during publication.')
    ref = optional(api, '/git/ref/tags/' + quote(tag, safe=''))
    if ref is None:
        require(release is None or (release.get('draft') is True and release.get('target_commitish') == sha),
                'Release tag is missing or draft targets a different commit.')
        return
    obj = ref.get('object', {})
    for _ in range(6):
        if obj.get('type') == 'commit':
            require(obj.get('sha') == sha, 'Existing release tag targets a different commit.')
            return
        require(obj.get('type') == 'tag' and re.fullmatch(r'[0-9a-f]{40}', obj.get('sha', '')), 'Release tag object is invalid.')
        obj = api.request('GET', '/git/tags/' + obj['sha']).get('object', {})
    raise ValueError('Annotated release tag exceeds the resolution limit.')


def asset_map(release, *, allowed=('neighbordoor.apk', 'android-update.json'), allow_starters=False):
    assets = release.get('assets')
    require(isinstance(assets, list), 'Release assets are invalid.')
    mapped = {}
    ids = set()
    for asset in assets:
        name = asset.get('name')
        starter = (allow_starters and release.get('draft') is True and asset.get('state') == 'starter'
                   and type(asset.get('size')) is int and asset['size'] == 0)
        require(name in allowed and name not in mapped
                and (asset.get('state') == 'uploaded' or starter), 'Unexpected, duplicate or incomplete release asset.')
        asset_id = positive_id(asset.get('id'))
        require(asset_id not in ids, 'Duplicate release asset ID.')
        ids.add(asset_id)
        mapped[name] = asset
    return mapped


def verify_assets(api, release, paths, *, allow_starters=False):
    assets = asset_map(release, allowed=tuple(paths), allow_starters=allow_starters)
    with tempfile.TemporaryDirectory() as directory:
        for name, asset in assets.items():
            if asset['state'] == 'starter':
                continue
            candidate = paths[name]
            require(asset.get('size') == candidate.stat().st_size, f'Existing {name} differs from this immutable candidate.')
            downloaded = Path(directory) / name
            api.download(asset, downloaded, candidate.stat().st_size)
            require(file_hash(downloaded) == file_hash(candidate), f'Existing {name} differs from this immutable candidate.')
    return assets


def read_draft(api, release_id, tag, sha):
    release = api.request('GET', f'/releases/{release_id}')
    require(release.get('id') == release_id and release.get('draft') is True
            and release.get('target_commitish') == sha,
            'Candidate draft state or target changed; retry only after inspecting it.')
    check_target(api, tag, sha, release)
    return release


def recover_starters(api, release_id, tag, sha, paths):
    # A GitHub 502 may leave an empty starter asset. Uploaded assets remain immutable.
    release = read_draft(api, release_id, tag, sha)
    assets = verify_assets(api, release, paths, allow_starters=True)
    for name, original in assets.items():
        if original['state'] != 'starter':
            continue
        release = read_draft(api, release_id, tag, sha)
        current = verify_assets(api, release, paths, allow_starters=True).get(name)
        require(current is not None and current['id'] == original['id'] and current['state'] == 'starter'
                and type(current.get('size')) is int and current['size'] == 0,
                'Incomplete asset changed; refusing to delete it.')
        api.request('DELETE', f"/releases/assets/{current['id']}")
    release = read_draft(api, release_id, tag, sha)
    verify_assets(api, release, paths)
    return release


def check_latest(api, current, *, tag_prefix='android-v', apk_name='neighbordoor.apk',
                 manifest_name='android-update.json', expected_package='com.aitainment.neighbor', make_latest=True):
    if make_latest:
        latest = optional(api, '/releases/latest')
        if latest is None:
            # A private repository returns 404 for denied access too. Fail closed on list access failure.
            require(isinstance(api.request('GET', '/releases?per_page=1'), list), 'GitHub releases access is unavailable.')
            return
    else:
        releases = api.request('GET', '/releases?per_page=50')
        require(isinstance(releases, list), 'GitHub release list is invalid.')
        latest = next((r for r in releases if r.get('draft') is False and r.get('prerelease') is False
                       and str(r.get('tag_name', '')).startswith(tag_prefix)), None)
        if latest is None:
            return
    require(latest.get('draft') is False and latest.get('prerelease') is False, 'Latest release is not stable.')
    assets = asset_map(latest, allowed=(apk_name, manifest_name))
    require(set(assets) == {apk_name, manifest_name}, 'Latest release assets are incomplete.')
    with tempfile.TemporaryDirectory() as directory:
        path = Path(directory) / manifest_name
        api.download(assets[manifest_name], path, MAX_METADATA)
        check_previous(current, read_manifest(path, expected_package))


def current_main(api, sha):
    return api.request('GET', '/git/ref/heads/main').get('object', {}).get('sha') == sha


def publish(api, apk, manifest_path, sha, *, expected_package='com.aitainment.neighbor', tag_prefix='android-v',
            apk_name='neighbordoor.apk', manifest_name='android-update.json', release_name='NeighborDoor', make_latest=True):
    require(re.fullmatch(r'[0-9a-f]{40}', sha), 'An exact source commit SHA is required.')
    manifest = read_manifest(manifest_path, expected_package)
    require(apk.stat().st_size == manifest['apk_size'] and file_hash(apk) == manifest['apk_sha256'],
            'Local APK differs from verified release metadata.')
    paths = {apk_name: apk, manifest_name: manifest_path}
    tag = f"{tag_prefix}{manifest['version_name']}-{manifest['version_code']}"
    release = find_release(api, tag)
    check_target(api, tag, sha, release)
    if release:
        require(release.get('prerelease') is False and type(release.get('draft')) is bool, 'Candidate release is not stable.')
        assets = verify_assets(api, release, paths, allow_starters=release['draft'])
        if not release['draft']:
            require(set(assets) == set(paths), 'Published release is incomplete; never overwrite distributed assets.')
            return 'already published'  # Do not reset latest when retrying an old successful run.
    if not current_main(api, sha):
        return 'skipped stale commit'
    check_latest(api, manifest, tag_prefix=tag_prefix, apk_name=apk_name, manifest_name=manifest_name,
                 expected_package=expected_package, make_latest=make_latest)
    if release is None:
        release = api.request('POST', '/releases', dict(tag_name=tag, target_commitish=sha,
                              name=f"{release_name} {manifest['version_name']}", body=manifest['notes'],
                              draft=True, prerelease=False, make_latest='false'))
    release_id = positive_id(release.get('id'))
    recover_starters(api, release_id, tag, sha, paths)
    for name, path in paths.items():
        release = read_draft(api, release_id, tag, sha)
        if name not in asset_map(release, allowed=tuple(paths)):
            api.upload(release_id, name, path)
    release = read_draft(api, release_id, tag, sha)
    require(set(verify_assets(api, release, paths)) == set(paths), 'Draft release is incomplete.')
    check_latest(api, manifest, tag_prefix=tag_prefix, apk_name=apk_name, manifest_name=manifest_name,
                 expected_package=expected_package, make_latest=make_latest)
    if not current_main(api, sha):
        return 'skipped stale commit'
    api.request('PATCH', f'/releases/{release_id}', {'draft': False, 'make_latest': 'true' if make_latest else 'false'})
    return 'published'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--apk', type=Path, required=True)
    parser.add_argument('--manifest', type=Path, required=True)
    parser.add_argument('--sha', required=True)
    parser.add_argument('--package-name', default='com.aitainment.neighbor')
    parser.add_argument('--tag-prefix', default='android-v')
    parser.add_argument('--apk-name', default='neighbordoor.apk')
    parser.add_argument('--manifest-name', default='android-update.json')
    parser.add_argument('--release-name', default='NeighborDoor')
    parser.add_argument('--no-make-latest', action='store_true')
    args = parser.parse_args()
    try:
        api = GitHub(os.environ.get('GH_REPO', ''), os.environ.get('GH_TOKEN', ''))
        print('Android update: ' + publish(api, args.apk, args.manifest, args.sha,
              expected_package=args.package_name, tag_prefix=args.tag_prefix, apk_name=args.apk_name,
              manifest_name=args.manifest_name, release_name=args.release_name, make_latest=not args.no_make_latest))
    except (ValueError, OSError, RuntimeError, http.client.HTTPException) as error:
        parser.exit(1, f'Android release rejected: {error}\n')


if __name__ == '__main__': main()
