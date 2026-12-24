#!/usr/bin/env python3
"""Build public update metadata from a verified APK, never from a hand-entered version."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess


def require(value, message):
    if not value:
        raise ValueError(message)


def valid_build_number(value):
    require(isinstance(value, str) and re.fullmatch(r'[1-9][0-9]{0,9}', value)
            and int(value) <= 2100000000, 'Build number must be between 1 and 2100000000.')
    return value


def automatic_build_number(run_number):
    # GITHUB_RUN_NUMBER stays the same when retrying a workflow; run_attempt does not.
    return valid_build_number(str(1000 + int(valid_build_number(run_number))))


def make_manifest(*, apk, badging, signers, version, expected_certificate, notes, build_number=None, package_name='com.aitainment.neighbor'):
    package = re.search(r"^package: name='([^']+)' versionCode='([0-9]+)' versionName='([^']+)'", badging, re.M)
    sdk = re.search(r"^sdkVersion:'([0-9]+)'", badging, re.M)
    source_version = re.fullmatch(r'([0-9]+\.[0-9]+\.[0-9]+)\+([0-9]+)', version)
    certificates = re.findall(r'^Signer #[0-9]+ certificate SHA-256 digest: ([0-9a-fA-F]{64})$', signers, re.M)
    require(package and sdk and source_version, 'APK/version metadata is incomplete.')
    require(package[1] == package_name, 'APK belongs to a different application.')
    expected_build = source_version[2] if build_number is None else valid_build_number(build_number)
    require(package[2] == expected_build and package[3] == source_version[1], 'APK version does not match this source commit/build number.')
    require(0 < int(package[2]) <= 2100000000 and 24 <= int(sdk[1]) <= 100, 'Invalid Android version or minimum SDK.')
    require(re.fullmatch(r'[0-9a-f]{64}', expected_certificate), 'Set NEIGHBOR_RELEASE_CERT_SHA256 to the existing app signing certificate (lowercase, no colons).')
    require(len(certificates) == 1 and certificates[0].lower() == expected_certificate, 'APK certificate does not match the established release identity.')
    require(isinstance(notes, str) and len(notes) <= 2000, 'Release notes must be at most 2000 characters.')
    size = apk.stat().st_size
    require(0 < size <= 250 * 1024 * 1024, 'APK must be between 1 byte and 250 MiB.')
    with apk.open('rb') as stream:
        digest = hashlib.file_digest(stream, 'sha256').hexdigest()
    return dict(schema_version=1, package_name=package[1], version_code=int(package[2]),
                version_name=package[3], min_sdk=int(sdk[1]), apk_sha256=digest, apk_size=size,
                certificate_sha256=expected_certificate, notes=notes)


def check_previous(current, previous):
    require(isinstance(previous, dict) and previous.get('schema_version') == 1, 'Previous release metadata is invalid; review it before publishing.')
    require(type(previous.get('version_code')) is int and previous['version_code'] < current['version_code'], 'New version_code must exceed the latest published version.')
    require(previous.get('package_name') == current['package_name'] and previous.get('certificate_sha256') == current['certificate_sha256'], 'Release signing identity changed; do not publish an incompatible update.')


def encode_manifest(manifest):
    data = (json.dumps(manifest, ensure_ascii=False, indent=2) + '\n').encode('utf-8')
    require(len(data) <= 16 * 1024, 'Release metadata exceeds the server 16 KiB limit.')
    return data


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--apk', type=Path, required=True)
    parser.add_argument('--apksigner', required=True)
    parser.add_argument('--aapt', required=True)
    parser.add_argument('--expected-certificate', required=True)
    parser.add_argument('--notes-file', type=Path, required=True)
    parser.add_argument('--previous', type=Path)
    parser.add_argument('--build-number', help='Verified CI build number override; version name still comes from pubspec.')
    parser.add_argument('--package-name', default='com.aitainment.neighbor', help='Expected Android applicationId.')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    try:
        version = re.search(r'^version:\s*(\S+)\s*$', (root / 'mobile/pubspec.yaml').read_text(encoding='utf-8'), re.M)[1]
        signers = subprocess.check_output([args.apksigner, 'verify', '--verbose', '--print-certs', str(args.apk)], text=True, timeout=120)
        badging = subprocess.check_output([args.aapt, 'dump', 'badging', str(args.apk)], text=True, timeout=60)
        manifest = make_manifest(apk=args.apk, badging=badging, signers=signers, version=version,
                                 expected_certificate=args.expected_certificate, notes=args.notes_file.read_text(encoding='utf-8'),
                                 build_number=args.build_number, package_name=args.package_name)
        if args.previous:
            check_previous(manifest, json.loads(args.previous.read_text(encoding='utf-8')))
        args.output.write_bytes(encode_manifest(manifest))
        print(f"Verified release metadata: {manifest['version_name']}+{manifest['version_code']}")
    except (ValueError, OSError, TypeError, subprocess.SubprocessError) as error:
        parser.exit(1, f'Release metadata rejected: {error}\n')


if __name__ == '__main__':
    main()
