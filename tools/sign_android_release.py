#!/usr/bin/env python3
"""Apply and verify the persisted Android 9+ private signing lineage, then replace the APK."""
from __future__ import annotations

import argparse
import hashlib
import os
from pathlib import Path
import re
import subprocess
import tempfile
import zipfile

from check_release import ANDROID_PACKAGE, ROOT, CheckFailed, need, signing_lineage, validate_signing_key


def run_tool(argv: list[str], env: dict[str, str], operation: str) -> str:
    # SDK failures can echo user-supplied inputs. Do not forward diagnostics or passwords.
    try:
        result = subprocess.run(argv, env=env, capture_output=True, text=True, encoding='utf-8',
                                errors='replace', timeout=180, stdin=subprocess.DEVNULL)
    except (OSError, subprocess.SubprocessError):
        raise CheckFailed(f'{operation} could not run; check the Android SDK and signing configuration.') from None
    need(result.returncode == 0, f'{operation} failed; the original APK was not replaced.')
    return result.stdout


def validate_apk(badging: str, version: str, build_number: str | None, package_name: str = ANDROID_PACKAGE) -> None:
    source = re.fullmatch(r'([0-9]+\.[0-9]+\.[0-9]+)\+([0-9]+)', version)
    package = re.search(r"^package: name='([^']+)' versionCode='([0-9]+)' versionName='([^']+)'", badging, re.M)
    sdk = re.search(r"^sdkVersion:'([0-9]+)'$", badging, re.M)
    need(source is not None and package is not None and sdk is not None, 'APK/source version metadata is incomplete.')
    code = str(build_number) if build_number is not None else source[2]
    need(bool(re.fullmatch(r'[1-9][0-9]*', code)) and int(code) <= 2100000000, 'Invalid release build number.')
    need(package[1] == package_name, 'APK belongs to a different application.')
    need(package[2] == code and package[3] == source[1], 'APK version does not match the requested release.')
    need(int(sdk[1]) == 28, 'Production APK must have minSdk 28 for the approved Android 9+ migration.')
    need(not re.search(r'^application-debuggable(?:\s|$)', badging, re.M), 'Debuggable APKs cannot be published.')


def validate_lineage(report: str, legacy_digest: str, private_digest: str) -> None:
    certificates = re.findall(r'^Signer #(\d+) in lineage certificate SHA-256 digest: ([0-9a-fA-F]{64})$', report, re.M)
    need([(index, digest.lower()) for index, digest in certificates] == [('1', legacy_digest), ('2', private_digest)],
         'Signing lineage must contain exactly the installed legacy certificate followed by the private release certificate.')
    # The legacy public key grants only the right for the private signer to retain installed data.
    # It cannot reclaim the app through rollback or gain shared UID, permission or auth access.
    legacy_section = report.split('Signer #2 in lineage certificate', 1)[0]
    capabilities = re.findall(r'^Has (installed data|shared UID|permission|rollback|auth) capability\s*:\s*(true|false)$',
                              legacy_section, re.M)
    expected = {'installed data': 'true', 'shared UID': 'false', 'permission': 'false', 'rollback': 'false', 'auth': 'false'}
    need(len(capabilities) == len(expected) and dict(capabilities) == expected,
         'Legacy signing lineage must retain installed data and revoke shared UID, permission, rollback and auth capabilities.')


def validate_signature(report: str, private_digest: str) -> None:
    certificates = re.findall(r'^Signer #[0-9]+ certificate SHA-256 digest: ([0-9a-fA-F]{64})$', report, re.M)
    need([digest.lower() for digest in certificates] == [private_digest],
         'APK must have exactly one current signer matching the private release identity.')
    schemes = dict(re.findall(r'^Verified using (v[123]) scheme \([^\n]+\): (true|false)$', report, re.M))
    need(schemes == {'v1': 'false', 'v2': 'false', 'v3': 'true'},
         'Production APK must verify with v3 signing only; old v1/v2 signatures are forbidden.')


def validate_unused_receiver_permission(apk: Path, permissions: str) -> None:
    """Only remove AndroidX's signature permission when the optimized APK cannot use it."""
    markers = (b'DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION', b'obtainAndCheckReceiverPermission',
               b'is required by your application to receive broadcasts')
    need(markers[0].decode('ascii') not in permissions,
         'The removed AndroidX receiver permission is still declared or requested in the APK.')
    overlap = max(map(len, markers)) - 1
    maximum_bytes = 256 * 1024 * 1024
    inspected_bytes = 0
    try:
        with zipfile.ZipFile(apk) as archive:
            dex_files = [item for item in archive.infolist() if re.fullmatch(r'classes[0-9]*\.dex', item.filename)]
            need(bool(dex_files) and len({item.filename for item in dex_files}) == len(dex_files),
                 'APK receiver verification requires a unique, inspectable classes*.dex set.')
            need(sum(item.file_size for item in dex_files) <= maximum_bytes,
                 'APK DEX files exceed the receiver verification size limit.')
            for item in dex_files:
                tail = b''
                with archive.open(item) as stream:
                    while block := stream.read(1024 * 1024):
                        inspected_bytes += len(block)
                        need(inspected_bytes <= maximum_bytes, 'APK DEX files exceed the receiver verification size limit.')
                        data = tail + block
                        need(not any(marker in data for marker in markers),
                             'AndroidX private receiver code is present. Review its required signature permission and migration '
                             'before releasing; refusing an APK whose receiver permission was removed.')
                        tail = data[-overlap:]
    except (zipfile.BadZipFile, OSError, RuntimeError, NotImplementedError):
        raise CheckFailed('Could not inspect every APK DEX for AndroidX receiver permission usage.') from None


def sign_release(*, root: Path, apk: Path, apksigner: str, aapt: str, env: dict[str, str], build_number: str | None = None, package_name: str = ANDROID_PACKAGE) -> None:
    need(apk.is_file() and not apk.is_symlink() and 0 < apk.stat().st_size <= 250 * 1024 * 1024,
         'APK must be an existing regular file between 1 byte and 250 MiB.')
    apk = apk.resolve()
    key, private_cert, legacy_cert = validate_signing_key(root, env, production=True)
    lineage = signing_lineage(env)
    private_digest = hashlib.sha256(private_cert).hexdigest()
    legacy_digest = hashlib.sha256(legacy_cert).hexdigest()
    expected = env.get('NEIGHBOR_RELEASE_CERT_SHA256', '').strip()
    need(bool(re.fullmatch(r'[0-9a-f]{64}', expected)) and expected == private_digest,
         'NEIGHBOR_RELEASE_CERT_SHA256 must pin the private release certificate (lowercase SHA-256 without colons).')
    match = re.search(r'^version:\s*(\S+)\s*$', (root / 'mobile/pubspec.yaml').read_text(encoding='utf-8-sig'), re.M)
    need(match is not None, 'Source Android version is missing.')
    version = match[1]
    validate_apk(run_tool([aapt, 'dump', 'badging', str(apk)], env, 'APK metadata validation'), version, build_number, package_name)
    validate_unused_receiver_permission(apk, run_tool([aapt, 'dump', 'permissions', str(apk)], env, 'APK receiver permission validation'))
    validate_lineage(run_tool([apksigner, 'lineage', '--in', str(lineage), '--print-certs'], env,
                             'Signing lineage validation'), legacy_digest, private_digest)
    # A sibling temporary directory keeps replacement atomic and leaves the original unchanged on every failure.
    with tempfile.TemporaryDirectory(prefix='.neighbor-sign-', dir=apk.parent) as temporary:
        signed = Path(temporary) / 'release.apk'
        command = [apksigner, 'sign', '--ks', str(key), '--ks-key-alias', env['NEIGHBOR_UPLOAD_KEY_ALIAS'],
                   '--ks-pass', 'env:NEIGHBOR_UPLOAD_STORE_PASSWORD', '--key-pass', 'env:NEIGHBOR_UPLOAD_KEY_PASSWORD',
                   '--lineage', str(lineage), '--rotation-min-sdk-version', '28',
                   '--v1-signing-enabled', 'false', '--v2-signing-enabled', 'false', '--v3-signing-enabled', 'true',
                   '--v4-signing-enabled', 'false', '--debuggable-apk-permitted', 'false',
                   '--out', str(signed), str(apk)]
        run_tool(command, env, 'Private release signing')
        need(signed.is_file() and 0 < signed.stat().st_size <= 250 * 1024 * 1024, 'Signed APK output is missing or invalid.')
        validate_apk(run_tool([aapt, 'dump', 'badging', str(signed)], env, 'Signed APK metadata validation'), version, build_number, package_name)
        validate_unused_receiver_permission(signed, run_tool([aapt, 'dump', 'permissions', str(signed)], env, 'Signed APK receiver permission validation'))
        verify = [apksigner, 'verify', '--verbose', '--print-certs', '--min-sdk-version', '28']
        for limits in (['--max-sdk-version', '28'], []):
            validate_signature(run_tool([*verify, *limits, str(signed)], env, 'APK cryptographic verification'), private_digest)
        validate_lineage(run_tool([apksigner, 'lineage', '--in', str(signed), '--print-certs'], env,
                                 'Embedded APK lineage validation'), legacy_digest, private_digest)
        os.replace(signed, apk)
    print(f'Private release signature verified for Android 9+: {version.split("+")[0]}+{build_number or version.split("+")[1]}')


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--apk', type=Path, required=True)
    parser.add_argument('--apksigner', required=True)
    parser.add_argument('--aapt', required=True)
    parser.add_argument('--root', type=Path, default=ROOT)
    parser.add_argument('--build-number', help='Exact CI versionCode override passed to flutter build apk')
    parser.add_argument('--package-name', default=ANDROID_PACKAGE, help='Expected Android applicationId')
    args = parser.parse_args()
    try:
        sign_release(root=args.root, apk=args.apk, apksigner=args.apksigner, aapt=args.aapt,
                     env=dict(os.environ), build_number=args.build_number, package_name=args.package_name)
    except CheckFailed as error:
        parser.exit(1, f'Production signing rejected: {error}\n')
    except (OSError, ValueError, subprocess.SubprocessError):
        parser.exit(1, 'Production signing failed; check local signing files and Android SDK tools.\n')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
