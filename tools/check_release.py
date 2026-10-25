#!/usr/bin/env python3
"""Local/CI release safeguards. Standard library only; never prints secret values."""
from __future__ import annotations

import argparse
import ast
import base64
import hashlib
from html.parser import HTMLParser
import ipaddress
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[1]
APP_PACKAGE = "github.com/neighbor-app/server/internal/app"
ANDROID_PACKAGE = "com.aitainment.neighbor"


class CheckFailed(ValueError):
    pass


def need(condition: bool, message: str) -> None:
    if not condition:
        raise CheckFailed(message)


class InlineScripts(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=False)
        self.scripts: list[tuple[str, str]] = []
        self.current: list[str] | None = None
        self.kind = "commonjs"

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        attrs_map = dict(attrs)
        script_type = (attrs_map.get("type") or "").lower()
        if tag == "script" and "src" not in attrs_map and script_type in ("", "text/javascript", "application/javascript", "module"):
            self.current = []
            self.kind = "module" if script_type == "module" else "commonjs"

    def handle_data(self, data: str) -> None:
        if self.current is not None:
            self.current.append(data)

    def handle_endtag(self, tag: str) -> None:
        if tag == "script" and self.current is not None:
            self.scripts.append((self.kind, "".join(self.current)))
            self.current = None


def static_checks(root: Path) -> None:
    node = shutil.which("node")
    need(node is not None, "Node.js is required for web syntax and regression tests.")
    python_files = sorted((root / "tools").rglob("*.py")) + sorted((root / "mobile/tool").rglob("*.py"))
    for path in python_files:
        ast.parse(path.read_text(encoding="utf-8-sig"), filename=str(path))
    script_count = 0
    for path in sorted((root / "web").glob("*.html")):
        parser = InlineScripts()
        parser.feed(path.read_text(encoding="utf-8-sig"))
        parser.close()
        need(parser.current is None, f"Unclosed inline script in {path.name}.")
        if path.name == "index.html":
            need(bool(parser.scripts), "Expected application JavaScript in web/index.html.")
        for kind, script in parser.scripts:
            subprocess.run([node, "--check", f"--input-type={kind}"], input=script, encoding="utf-8", check=True, cwd=root)
            script_count += 1
    for path in sorted((root / "web").glob("*.js")):
        subprocess.run([node, "--check", str(path)], check=True, cwd=root)
        script_count += 1
    tests = sorted((root / "tools").glob("test_*.cjs"))
    need(bool(tests), "No web regression tests found in tools/test_*.cjs.")
    subprocess.run([node, "--test", *(str(path) for path in tests)], check=True, cwd=root)
    print(f"Static checks passed: {len(python_files)} Python files, {script_count} web scripts, {len(tests)} Node test files.")


def go_report(path: Path) -> tuple[int, int]:
    """Do not accept `go test` success caused by a missing DB and skipped tests."""
    started: set[tuple[str, str]] = set()
    passed: set[tuple[str, str]] = set()
    package_started: set[str] = set()
    package_finished: set[str] = set()
    app_passed = False
    for line_number, line in enumerate(path.read_text(encoding="utf-8-sig").splitlines(), 1):
        if not line.strip():
            continue
        try:
            record = json.loads(line)
        except json.JSONDecodeError as exc:
            raise CheckFailed(f"Invalid Go JSON report at line {line_number}.") from exc
        need(isinstance(record, dict), f"Invalid Go JSON record at line {line_number}.")
        action, package, test = record.get("Action"), record.get("Package"), record.get("Test")
        need(action != "fail", "Go report contains a failing package or test.")
        if test:
            key = (package, test)
            need(action != "skip", f"Go test was skipped: {test}. All integration tests must run.")
            if action == "run":
                started.add(key)
            if action == "pass":
                passed.add(key)
        else:
            if action == "start":
                package_started.add(package)
            if action in ("pass", "skip"):
                package_finished.add(package)
            if action == "pass" and package == APP_PACKAGE:
                app_passed = True
    need(bool(started), "Go report contains no executed tests.")
    need(started == passed, "Go report is incomplete: not every started test passed.")
    need(package_started <= package_finished, "Go report is incomplete: a package did not finish.")
    need(app_passed and any(package == APP_PACKAGE for package, _ in passed), "API integration test package did not pass.")
    top = sum("/" not in test for _, test in passed)
    sub = len(passed) - top
    print(f"Go gate passed: {top} tests and {sub} subtests, no skipped tests.")
    return top, sub


def validate_firebase(path: Path, required: bool) -> bool:
    if not path.is_file():
        need(not required, "Android push was requested but mobile/firebase/google-services.json is missing.")
        return False
    try:
        data = json.loads(path.read_text(encoding="utf-8-sig"))
        project = data["project_info"]
        number = str(project["project_number"])
        need(number.isdigit() and bool(project["project_id"]), "Firebase project metadata is incomplete.")
        clients = data["client"]
        matching = [client for client in clients if client["client_info"]["android_client_info"]["package_name"] == ANDROID_PACKAGE]
        need(len(matching) == 1, "Firebase must contain one Android client for com.aitainment.neighbor.")
        client = matching[0]
        need(bool(re.fullmatch(rf"1:{re.escape(number)}:android:[a-fA-F0-9]+", client["client_info"]["mobilesdk_app_id"])), "Firebase Android app ID does not match its project.")
        need(any(bool(key.get("current_key")) for key in client.get("api_key", [])), "Firebase Android API key is missing.")
    except (AttributeError, KeyError, TypeError, ValueError) as exc:
        if isinstance(exc, CheckFailed):
            raise
        raise CheckFailed("Invalid Firebase Android configuration; download the correct google-services.json from Firebase.") from exc
    return True


def validate_api_base(value: str, production: bool) -> None:
    try:
        parsed = urlsplit(value)
        host = parsed.hostname or ""
        port = parsed.port
    except ValueError as exc:
        raise CheckFailed("API base URL is invalid.") from exc
    need(bool(host) and parsed.scheme in ("https", "http"), "API base must be an absolute HTTP(S) URL.")
    need(not parsed.username and not parsed.password and not parsed.query and not parsed.fragment and parsed.path in ("", "/"), "API base must be an origin without credentials, a path, query or fragment.")
    need(port is None or 0 < port <= 65535, "API base has an invalid port.")
    if production:
        need(parsed.scheme == "https", "Production API base must use HTTPS.")
        need(host not in ("localhost", "example.com", "example.org", "example.net") and not host.endswith((".localhost", ".local", ".invalid", ".example")), "Production API base must identify the deployed server.")
        try:
            address = ipaddress.ip_address(host)
        except ValueError:
            need("." in host, "Production API base must use a full hostname.")
        else:
            need(address.is_global, "Production API base cannot use a private or loopback address.")


def signing_certificate(path: Path, alias: str, password_env: str, env: dict[str, str]) -> bytes:
    keytool = shutil.which("keytool")
    need(keytool is not None, "Java keytool is required to verify a private signing key.")
    result = subprocess.run([keytool, "-list", "-rfc", "-keystore", str(path), "-alias", alias, "-storepass:env", password_env], env=env, capture_output=True, text=True, timeout=30)
    need(result.returncode == 0, "Could not open the signing certificate. Check the keystore, alias and store password.")
    certificate = re.search(r"-----BEGIN CERTIFICATE-----\s*(.*?)\s*-----END CERTIFICATE-----", result.stdout, re.S)
    need(certificate is not None, "Signing keystore did not return a certificate.")
    return base64.b64decode(re.sub(r"\s+", "", certificate.group(1)), validate=True)


def android_preflight(root: Path, mode: str, api_base: str, require_push: bool, env: dict[str, str]) -> None:
    mobile = root / "mobile"
    version = re.search(r"^version:\s*([0-9]+\.[0-9]+\.[0-9]+)\+([0-9]+)\s*$", (mobile / "pubspec.yaml").read_text(encoding="utf-8-sig"), re.M)
    need(version is not None and int(version.group(2)) > 0, "Android version must include a positive build number (for example 1.2.3+6).")
    lock = mobile / "pubspec.lock"
    need(lock.is_file() and "packages:" in lock.read_text(encoding="utf-8-sig") and "sdks:" in lock.read_text(encoding="utf-8-sig"), "Commit mobile/pubspec.lock, then run flutter pub get --enforce-lockfile.")
    validate_api_base(api_base, production=mode == "production")
    firebase = validate_firebase(mobile / "firebase/google-services.json", require_push)
    validate_signing_key(root, env, production=mode == "production")
    if mode == "production":
        signing_lineage(env)
    print(f"Android preflight passed: version {version.group(0).split(':', 1)[1].strip()}, mode {mode}, Firebase {'configured' if firebase else 'not configured (push unavailable)' }.")


def signing_lineage(env: dict[str, str]) -> Path:
    lineage = Path(env.get("NEIGHBOR_SIGNING_LINEAGE", "").strip()).expanduser()
    need(lineage.is_absolute() and lineage.is_file() and lineage.stat().st_size > 0,
         "NEIGHBOR_SIGNING_LINEAGE must be an absolute path to the existing persisted signing lineage.")
    return lineage


def validate_signing_key(root: Path, env: dict[str, str], *, production: bool) -> tuple[Path | None, bytes | None, bytes | None]:
    """Return verified certificate bytes without exposing any keystore passwords."""
    bundled = root / "mobile/android-keys/neighbor-test.p12"
    need(bundled.is_file(), "Bundled test keystore is missing.")
    upload = env.get("NEIGHBOR_UPLOAD_KEYSTORE", "").strip()
    if upload:
        key = Path(upload).expanduser()
        need(key.is_absolute() and key.is_file(), "NEIGHBOR_UPLOAD_KEYSTORE must be an absolute path to an existing private keystore.")
        for name in ("NEIGHBOR_UPLOAD_STORE_PASSWORD", "NEIGHBOR_UPLOAD_KEY_ALIAS", "NEIGHBOR_UPLOAD_KEY_PASSWORD"):
            need(bool(env.get(name, "").strip()), f"Missing signing setting: {name}.")
        if production:
            need(hashlib.sha256(key.read_bytes()).digest() != hashlib.sha256(bundled.read_bytes()).digest(), "The bundled public test key cannot sign a production build.")
            cert_env = {**env, "NEIGHBOR_TEST_STORE_PASSWORD": "neighbor-test-key"}
            private_cert = signing_certificate(key, env["NEIGHBOR_UPLOAD_KEY_ALIAS"], "NEIGHBOR_UPLOAD_STORE_PASSWORD", cert_env)
            test_cert = signing_certificate(bundled, "neighbor", "NEIGHBOR_TEST_STORE_PASSWORD", cert_env)
            need(private_cert != test_cert, "The bundled public test certificate cannot sign a production build, even in a renamed keystore.")
            return key, private_cert, test_cert
        return key, None, None
    else:
        need(not production, "Production build requires a private upload keystore; test-key fallback is forbidden.")
    return None, None, None


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("static", help="Check Python/web syntax and run every tools/test_*.cjs regression")
    go = sub.add_parser("go-report", help="Reject failing, empty, incomplete or skipped Go test results")
    go.add_argument("report", type=Path)
    android = sub.add_parser("android", help="Validate test or production Android build prerequisites")
    android.add_argument("--mode", choices=("test", "production"), default="test")
    android.add_argument("--api-base", required=True)
    android.add_argument("--require-push", action="store_true")
    args = parser.parse_args()
    try:
        if args.command == "static":
            static_checks(ROOT)
        elif args.command == "go-report":
            go_report(args.report)
        else:
            android_preflight(ROOT, args.mode, args.api_base, args.require_push, dict(os.environ))
    except (CheckFailed, OSError, SyntaxError, subprocess.SubprocessError) as exc:
        print(f"Release check failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
