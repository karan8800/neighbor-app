#!/usr/bin/env bash
# Creates the Android project files (if missing) and applies NeighborDoor's settings:
# app id, name, icon, permissions, signing key, minimum Android version.
# Run from anywhere: bash mobile/tool/prepare_android.sh
set -euo pipefail
cd "$(dirname "$0")/.."
if [ ! -f android/app/build.gradle.kts ]; then
  flutter create --platforms=android --org com.aitainment --project-name neighbor --android-language kotlin .
fi
python3 tool/patch_android.py
echo "Android project ready."
