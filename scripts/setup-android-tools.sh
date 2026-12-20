#!/usr/bin/env bash
# One-time setup of everything needed to build the Android app, installed
# under your home folder (no root):
#   JDK 17            -> ~/.local/jdk-17
#   Android SDK + NDK -> ~/Android/Sdk
#   gomobile          -> ~/go/bin
# Download size is roughly 2 GB (the NDK is most of it).
set -euo pipefail

JDK_URL="https://api.adoptium.net/v3/binary/latest/17/ga/linux/x64/jdk/hotspot/normal/eclipse"
CMDLINE_TOOLS_URL="https://dl.google.com/android/repository/commandlinetools-linux-13114758_latest.zip"
ANDROID_HOME="${ANDROID_HOME:-$HOME/Android/Sdk}"
JAVA_HOME_DIR="$HOME/.local/jdk-17"
NDK_VERSION="27.2.12479018"
PLATFORM="android-35"
BUILD_TOOLS="35.0.0"

say() { printf '\n\033[1;34m==> %s\033[0m\n' "$*"; }

# Require independently verified vendor digests before extracting executable tools.
verified_download() {
  local url="$1" file="$2" digest="$3"
  [[ "$digest" =~ ^[[:xdigit:]]{64}$ ]] || { echo "Invalid SHA-256 digest" >&2; return 1; }
  curl --proto '=https' --proto-redir '=https' -fL --retry 3 -o "$file" "$url"
  printf '%s  %s\n' "$digest" "$file" | sha256sum --check --status
}

if [[ ! -x "$JAVA_HOME_DIR/bin/java" ]]; then
  say "Installing JDK 17 to $JAVA_HOME_DIR"
  tmp="$(mktemp -d)"
  verified_download "$JDK_URL" "$tmp/jdk.tar.gz" "${JDK_SHA256:?Supply the official Temurin archive SHA-256}"
  mkdir -p "$JAVA_HOME_DIR"
  tar -xzf "$tmp/jdk.tar.gz" -C "$JAVA_HOME_DIR" --strip-components=1
  rm -f "$tmp/jdk.tar.gz"
  rmdir "$tmp"
fi
export JAVA_HOME="$JAVA_HOME_DIR" PATH="$JAVA_HOME_DIR/bin:$PATH"

if [[ ! -x "$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager" ]]; then
  say "Installing Android command-line tools to $ANDROID_HOME"
  tmp="$(mktemp -d)"
  verified_download "$CMDLINE_TOOLS_URL" "$tmp/tools.zip" "${CMDLINE_TOOLS_SHA256:?Supply the official Android command-line tools archive SHA-256}"
  python3 -c "import zipfile,sys; zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])" "$tmp/tools.zip" "$tmp"
  mkdir -p "$ANDROID_HOME/cmdline-tools"
  rm -rf "$ANDROID_HOME/cmdline-tools/latest"
  mv "$tmp/cmdline-tools" "$ANDROID_HOME/cmdline-tools/latest"
  chmod +x "$ANDROID_HOME/cmdline-tools/latest/bin/"*
  rm -rf "$tmp"
fi
sdkmanager="$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager"

say "Accepting Android SDK licenses"
yes | "$sdkmanager" --sdk_root="$ANDROID_HOME" --licenses >/dev/null || true

say "Installing platform $PLATFORM, build-tools $BUILD_TOOLS, NDK $NDK_VERSION (large)"
"$sdkmanager" --sdk_root="$ANDROID_HOME" \
  "platform-tools" "platforms;$PLATFORM" "build-tools;$BUILD_TOOLS" "ndk;$NDK_VERSION"

say "Installing gomobile"
export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH"
cd "$(dirname "$0")/.."
go install -mod=readonly golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
ANDROID_NDK_HOME="$ANDROID_HOME/ndk/$NDK_VERSION" gomobile init

cat > "$HOME/.adm-android-env" <<ENV
export JAVA_HOME="$JAVA_HOME_DIR"
export ANDROID_HOME="$ANDROID_HOME"
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/$NDK_VERSION"
export PATH="\$JAVA_HOME/bin:\$ANDROID_HOME/platform-tools:\$HOME/.local/go/bin:\$HOME/go/bin:\$PATH"
ENV

say "Done. Environment saved to ~/.adm-android-env; next: scripts/build-android.sh"
