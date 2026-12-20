#!/usr/bin/env bash
# Builds the Android app:
#   1. the Svelte UI              (frontend/dist)
#   2. the Go engine as an .aar   (gomobile bind ./mobile)
#   3. the APKs                   (Gradle)
# Output: build/bin/adm-android-*.apk
#
# Usage: scripts/build-android.sh [debug|release]      (default: debug)
#   VERSION=1.2.3 stamps the version (default: 1.0.0).
# Needs the tools from scripts/setup-android-tools.sh.
set -euo pipefail

variant="${1:-debug}"
version="${VERSION:-1.0.0}"
[[ "$version" =~ ^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]?)\.(0|[1-9][0-9]?)(-[a-zA-Z0-9][a-zA-Z0-9.-]*)?$ ]] || { echo "Invalid Android version" >&2; exit 1; }
IFS=. read -r vmaj vmin vpat <<<"${version%%-*}"
version_code=$(( ${vmaj:-0} * 10000 + ${vmin:-0} * 100 + ${vpat:-0} ))
(( version_code > 0 )) || version_code=1
root="$(cd "$(dirname "$0")/.." && pwd)"
[[ -f "$HOME/.adm-android-env" ]] && source "$HOME/.adm-android-env"
: "${ANDROID_HOME:?Android SDK not found; run scripts/setup-android-tools.sh first}"
command -v gomobile >/dev/null || { echo "gomobile not found; run scripts/setup-android-tools.sh" >&2; exit 1; }

echo "==> UI"
(cd "$root/frontend" && npm run build --silent)
find "$root/mobile/dist" -mindepth 1 ! -name .gitkeep -delete
cp -r "$root/frontend/dist/." "$root/mobile/dist/"

echo "==> Go engine (.aar)"
mkdir -p "$root/android/app/libs"
(cd "$root" && gomobile bind \
  -target=android/arm64,android/arm,android/amd64 \
  -androidapi 26 \
  -ldflags="-s -w -X github.com/StrStark/advance-download-manager/internal/version.Version=$version" -trimpath \
  -o android/app/libs/admmobile.aar ./mobile)

echo "==> APK ($variant)"
cd "$root/android"
[[ -x ./gradlew && -f gradle/wrapper/gradle-wrapper.jar ]] || { echo "Tracked Gradle wrapper required" >&2; exit 1; }
echo "sdk.dir=$ANDROID_HOME" > local.properties
task="assemble${variant^}"
./gradlew "$task" --no-daemon -PfluxlinkVersionName="$version" -PfluxlinkVersionCode="$version_code"

mkdir -p "$root/build/bin"
for apk in app/build/outputs/apk/"$variant"/*.apk; do
  name="$(basename "$apk" | sed "s/^app-/adm-android-/")"
  cp "$apk" "$root/build/bin/$name"
  echo "   $root/build/bin/$name"
done
echo "Install on a phone with USB debugging:  adb install -r build/bin/adm-android-universal-$variant.apk"
