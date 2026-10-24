#!/usr/bin/env bash
# Creates the Android project files (if missing) and applies NeighborDoor's settings:
# app id, name, icon, permissions, signing key, minimum Android version.
# Run from anywhere: bash mobile/tool/prepare_android.sh
set -euo pipefail
cd "$(dirname "$0")/.."
if [ ! -f android/app/build.gradle.kts ]; then
  # Flutter's template replaces pubspec.lock even with --no-pub.
  lock_backup="$(mktemp)"
  cp pubspec.lock "$lock_backup"
  trap 'cp "$lock_backup" pubspec.lock; rm -f "$lock_backup"' EXIT
  flutter create --platforms=android --org com.aitainment --project-name neighbor --android-language kotlin --no-pub .
  cp "$lock_backup" pubspec.lock
  rm -f "$lock_backup"
  trap - EXIT
fi
python3 tool/patch_android.py
echo "Android project ready."
