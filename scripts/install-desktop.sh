#!/usr/bin/env bash
# Installs or updates the PodGents desktop app on macOS without Gatekeeper prompts.
#
# The script downloads the signed or unsigned zip from a release feed, verifies its checksum,
# installs PodGents.app, removes the quarantine attribute, and offers to launch it. Use it when
# the build has no Developer ID/notarization, or when a normal browser download was blocked.
#
# Usage:
#   scripts/install-desktop.sh
#   scripts/install-desktop.sh --version 0.1.0 --feed https://example.com/desktop
#   scripts/install-desktop.sh --zip https://example.com/PodGents-0.1.0-mac-arm64.zip --sha256 <hex>
#
# Environment equivalents:
#   PODGENTS_DESKTOP_VERSION, PODGENTS_DESKTOP_FEED_URL, PODGENTS_DESKTOP_ZIP_URL,
#   PODGENTS_DESKTOP_SHA256, PODGENTS_DESKTOP_INSTALL_DIR, PODGENTS_DESKTOP_NO_LAUNCH=1,
#   PODGENTS_DESKTOP_FORCE_INSTALL=1
#
# The feed may contain either electron-updater metadata (latest-mac.yml) or a SHA256SUMS file
# next to versioned zips. No prompt is used: when this script is piped from curl, stdin is the
# script itself.
set -euo pipefail

usage() {
  awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
}

FEED="${PODGENTS_DESKTOP_FEED_URL:-https://github.com/podgents/podgents/releases/latest/download}"
VERSION="${PODGENTS_DESKTOP_VERSION:-}"
ZIP_URL="${PODGENTS_DESKTOP_ZIP_URL:-}"
SHA256="${PODGENTS_DESKTOP_SHA256:-}"
INSTALL_DIR="${PODGENTS_DESKTOP_INSTALL_DIR:-}"
INSTALL_DIR_EXPLICIT=0
[ -n "$INSTALL_DIR" ] && INSTALL_DIR_EXPLICIT=1
NO_LAUNCH="${PODGENTS_DESKTOP_NO_LAUNCH:-}"
STEP_MARKERS="${PODGENTS_DESKTOP_STEP_MARKERS:-0}"

die() { printf '\033[31m✗ %s\033[0m\n' "$*" >&2; exit 1; }
# Builds a file:// URL for a local path. curl does not percent-decode file URLs, so local
# paths are copied instead of downloaded and can contain spaces.
file_url() {
  printf 'file://%s' "$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
}

step() { printf '\033[36m==>\033[0m %s\n' "$*"; }
step_marker() { [ "$STEP_MARKERS" = "1" ] && printf '##step %s\n' "$1" || true; }
ok() { printf '\033[32m✓\033[0m %s\n' "$*"; }
warn() { printf '\033[33m!\033[0m %s\n' "$*"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION=${2:-}; shift 2 ;;
    --feed) FEED=${2:-}; shift 2 ;;
    --zip) ZIP_URL=${2:-}; shift 2 ;;
    --sha256) SHA256=${2:-}; shift 2 ;;
    --install-dir) INSTALL_DIR=${2:-}; INSTALL_DIR_EXPLICIT=1; shift 2 ;;
    --no-launch) NO_LAUNCH=1; shift ;;
    --step-markers) STEP_MARKERS=1; shift ;;
    -h | --help) usage; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

if [ "$INSTALL_DIR_EXPLICIT" -eq 0 ]; then
  if [ ! -d "/Applications/PodGents.app" ] && [ -d "$HOME/Applications/PodGents.app" ]; then
    INSTALL_DIR="$HOME/Applications"
  else
    INSTALL_DIR="/Applications"
  fi
fi

case "$FEED" in
  http://* | https://* | file://*) ;;
  *) [ -d "$FEED" ] || die "feed directory not found: $FEED"; FEED=$(file_url "$FEED") ;;
esac
FEED="${FEED%/}"
case "$FEED" in
  https://github.com/*/releases) FEED="${FEED}/latest/download" ;;
  https://github.com/*/releases/latest) FEED="${FEED}/download" ;;
esac

if [ -n "$ZIP_URL" ]; then
  case "$ZIP_URL" in
    http://* | https://* | file://*) ;;
    *) ZIP_URL=$(file_url "$ZIP_URL") ;;
  esac
fi

[ "$(uname -s)" = "Darwin" ] || die "this installer supports macOS only; use the installer for your platform elsewhere."

case "$(uname -m)" in
  arm64) ARCH=arm64 ;;
  x86_64 | amd64) ARCH=x64 ;;
  *) die "unsupported architecture: $(uname -m)" ;;
esac

for bin in curl ditto plutil shasum openssl codesign xattr; do
  command -v "$bin" >/dev/null 2>&1 || die "missing required command: $bin"
done

WORK=$(mktemp -d "${TMPDIR:-/tmp}/podgents-install.XXXXXX")
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT INT TERM

fetch() { # fetch <url> <output>
  case "$1" in
    file://*) cp -f "${1#file://}" "$2" 2>/dev/null ;;
    *) curl -fsSL --http1.1 --connect-timeout 15 --max-time 600 --retry 2 -o "$2" "$1" ;;
  esac
}

download() { # download <url> <output>, with the progress bar curl gives for interactive runs
  case "$1" in
    file://*) cp -f "${1#file://}" "$2" 2>/dev/null ;;
    *)
      if [ "$STEP_MARKERS" = "1" ]; then
        curl -fsSL --http1.1 --connect-timeout 15 --max-time 900 -o "$2" "$1"
      else
        curl -fL --http1.1 --connect-timeout 15 --max-time 900 --progress-bar -o "$2" "$1"
      fi
      ;;
  esac
}

sha256_of() {
  shasum -a 256 "$1" | awk '{print $1}'
}

sha512_of() {
  openssl dgst -sha512 -binary "$1" | openssl base64 -A
}

EXPECTED_ALGO=""
EXPECTED_DIGEST=""
EXPECTED_SIZE=""

resolve_sums() {
  fetch "$FEED/SHA256SUMS" "$WORK/SHA256SUMS" || return 1
  if [ -z "$VERSION" ]; then
    # Desktop versions are <product>-<rev>; older feeds still carry the bare <product>.
    VERSION=$(awk -v suffix="-mac-${ARCH}.zip" '$2 ~ suffix"$" {print $2}' "$WORK/SHA256SUMS" |
      sed -nE 's/^PodGents-([0-9]+\.[0-9]+\.[0-9]+(-[0-9]+)?)-mac-.*$/\1/p' | sort -V | tail -1)
  fi
  [ -n "$VERSION" ] || return 1
  local name
  name=$(awk -v want="PodGents-${VERSION}-mac-${ARCH}.zip" '$2 == want {print $2; exit}' "$WORK/SHA256SUMS")
  [ -n "$name" ] || name=$(awk -v want="PodGents-mac-${ARCH}.zip" '$2 == want {print $2; exit}' "$WORK/SHA256SUMS")
  [ -n "$name" ] || name="PodGents-${VERSION}-mac-${ARCH}.zip"
  local digest
  digest=$(awk -v want="$name" '$2 == want {print $1; exit}' "$WORK/SHA256SUMS")
  [ -n "$digest" ] || return 1
  ZIP_NAME=$name
  EXPECTED_ALGO=sha256
  EXPECTED_DIGEST=$digest
  ZIP_URL="$FEED/$ZIP_NAME"
  return 0
}

resolve_latest_yml() {
  fetch "$FEED/latest-mac.yml" "$WORK/latest-mac.yml" || return 1
  local feed_version name
  feed_version=$(sed -n 's/^version:[[:space:]]*//p' "$WORK/latest-mac.yml" | head -1 | tr -d '\r')
  [ -n "$feed_version" ] || return 1
  if [ -n "$VERSION" ] && [ "$VERSION" != "$feed_version" ]; then
    return 1
  fi
  VERSION=$feed_version
  name=$(awk '/^[[:space:]]*- url:.*\.zip[[:space:]]*$/{sub(/.*url:[[:space:]]*/, ""); print; exit}' "$WORK/latest-mac.yml" | tr -d '\r')
  [ -n "$name" ] || return 1
  ZIP_NAME=$name
  EXPECTED_DIGEST=$(awk -v name="$name" '
    /^[[:space:]]*- url:/ { hit = (index($0, name) > 0) }
    hit && /sha512:/ { sub(/.*sha512:[[:space:]]*/, ""); print; exit }
  ' "$WORK/latest-mac.yml" | tr -d '\r')
  [ -n "$EXPECTED_DIGEST" ] || return 1
  EXPECTED_ALGO=sha512
  EXPECTED_SIZE=$(awk -v name="$name" '
    /^[[:space:]]*- url:/ { hit = (index($0, name) > 0) }
    hit && /size:/ { sub(/.*size:[[:space:]]*/, ""); print; exit }
  ' "$WORK/latest-mac.yml" | tr -d '\r')
  ZIP_URL="$FEED/$ZIP_NAME"
  return 0
}

step_marker download
if [ -n "$ZIP_URL" ]; then
  ZIP_NAME=$(basename "${ZIP_URL%%\?*}")
  if [ -z "$VERSION" ]; then
    VERSION=$(printf '%s' "$ZIP_NAME" | sed -nE 's/^PodGents-([0-9]+\.[0-9]+\.[0-9]+-[0-9]+)-mac-.*/\1/p')
  fi
  if [ -n "$SHA256" ]; then
    EXPECTED_ALGO=sha256
    EXPECTED_DIGEST=$SHA256
  else
    fetch "$FEED/SHA256SUMS" "$WORK/SHA256SUMS" || die "no --sha256 given and no SHA256SUMS found at $FEED"
    EXPECTED_ALGO=sha256
    EXPECTED_DIGEST=$(awk -v want="$ZIP_NAME" '$2 == want || $2 == "./" want {print $1; exit}' "$WORK/SHA256SUMS")
    [ -n "$EXPECTED_DIGEST" ] || die "no checksum for $ZIP_NAME in $FEED/SHA256SUMS"
  fi
elif [ -n "$VERSION" ]; then
  resolve_sums || resolve_latest_yml || die "no artifact for version $VERSION at $FEED"
elif ! resolve_latest_yml; then
  step "No latest-mac.yml; trying SHA256SUMS"
  resolve_sums || die "no installable macOS archive found at $FEED"
fi

[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+-[0-9]+$ ]] || die "invalid version: $VERSION"
[ -n "${ZIP_URL:-}" ] || die "no download URL resolved"

CURRENT=""
if [ -f "$INSTALL_DIR/PodGents.app/Contents/Info.plist" ]; then
  CURRENT=$(plutil -extract CFBundleShortVersionString raw "$INSTALL_DIR/PodGents.app/Contents/Info.plist" 2>/dev/null || true)
fi
if [ "$CURRENT" = "$VERSION" ] && [ -z "${PODGENTS_DESKTOP_FORCE_INSTALL:-}" ]; then
  ok "PodGents $CURRENT is already installed."
  if [ -z "$NO_LAUNCH" ] && ! pgrep -qf "PodGents.app/Contents/MacOS/PodGents"; then
    open -a "$INSTALL_DIR/PodGents.app" 2>/dev/null || true
  fi
  exit 0
fi

ZIP="$WORK/$ZIP_NAME"
step "Downloading $ZIP_NAME ($([ -n "$CURRENT" ] && printf '%s -> %s' "$CURRENT" "$VERSION" || printf '%s' "$VERSION"))"
attempt=1
while :; do
  rm -f "$ZIP"
  if download "$ZIP_URL" "$ZIP"; then
    if [ "$EXPECTED_ALGO" = "sha256" ]; then
      digest=$(sha256_of "$ZIP")
    else
      digest=$(sha512_of "$ZIP")
    fi
    if [ "$digest" = "$EXPECTED_DIGEST" ]; then
      break
    fi
    warn "checksum mismatch (attempt $attempt/3)"
  else
    warn "download failed (attempt $attempt/3)"
  fi
  [ "$attempt" -lt 3 ] || die "could not download a verified archive from $ZIP_URL"
  attempt=$((attempt + 1))
  sleep 2
done

if [ -n "$EXPECTED_SIZE" ]; then
  actual=$(wc -c <"$ZIP" | tr -d ' ')
  [ "$actual" = "$EXPECTED_SIZE" ] || die "downloaded size $actual does not match $EXPECTED_SIZE"
fi
ok "checksum verified"

step_marker install
step "Unpacking"
ditto -xk "$ZIP" "$WORK/unpacked" || die "could not unpack $ZIP_NAME"
NEW_APP="$WORK/unpacked/PodGents.app"
[ -d "$NEW_APP" ] || die "archive does not contain PodGents.app"

PLIST="$NEW_APP/Contents/Info.plist"
NEW_ID=$(plutil -extract CFBundleIdentifier raw "$PLIST" 2>/dev/null || true)
NEW_VERSION=$(plutil -extract CFBundleShortVersionString raw "$PLIST" 2>/dev/null || true)
[ "$NEW_ID" = "ai.podgents.desktop" ] || die "bundle identifier is ${NEW_ID:-unknown}, not ai.podgents.desktop"
[ "$NEW_VERSION" = "$VERSION" ] || die "bundle version is ${NEW_VERSION:-unknown}, expected $VERSION"

if pgrep -qf "PodGents.app/Contents/MacOS/PodGents"; then
  step "Closing the running PodGents"
  osascript -e 'tell application "PodGents" to quit' >/dev/null 2>&1 || true
  for _ in $(seq 1 30); do
    pgrep -qf "PodGents.app/Contents/MacOS/PodGents" || break
    sleep 0.5
  done
  if pgrep -qf "PodGents.app/Contents/MacOS/PodGents"; then
    pkill -f "PodGents.app/Contents/MacOS/PodGents" 2>/dev/null || true
    sleep 1
  fi
fi

if [ -d "$INSTALL_DIR" ] && [ ! -w "$INSTALL_DIR" ]; then
  INSTALL_DIR="$HOME/Applications"
  step "Install directory is not writable; using $INSTALL_DIR"
fi
mkdir -p "$INSTALL_DIR"
TARGET="$INSTALL_DIR/PodGents.app"

step "Installing to $TARGET"
rm -rf "$TARGET"
ditto "$NEW_APP" "$TARGET" || die "could not copy to $TARGET"
xattr -dr com.apple.quarantine "$TARGET" 2>/dev/null || true

CODESIGN_INFO=$(codesign -dv --verbose=4 "$TARGET" 2>&1 || true)
IDENTITY=$(printf '%s\n' "$CODESIGN_INFO" | sed -n 's/^Authority=//p' | head -1)
if [ -n "$IDENTITY" ]; then
  if xcrun stapler validate "$TARGET" >/dev/null 2>&1; then
    ok "Signed and notarized: $IDENTITY"
  else
    warn "Signed with $IDENTITY but not notarized; quarantine removed."
  fi
else
  SIGN_ID=$(printf '%s\n' "$CODESIGN_INFO" | sed -n 's/^Identifier=//p' | head -1)
  if [ "$SIGN_ID" != "ai.podgents.desktop" ] || printf '%s\n' "$CODESIGN_INFO" | grep -q "Info.plist=not bound"; then
    step "Binding ad-hoc bundle signature"
    if [ -d "$TARGET/Contents/Resources/runtime/bin" ]; then
      for bin in "$TARGET/Contents/Resources/runtime/bin"/*; do
        [ -f "$bin" ] && [ -x "$bin" ] || continue
        codesign --force --sign - "$bin" >/dev/null 2>&1 || true
      done
    fi
    codesign --force --deep --sign - "$TARGET" >/dev/null 2>&1 || warn "ad-hoc codesign failed"
  fi
  warn "Unsigned build; quarantine removed. Re-run this script to update."
fi

step_marker done
ok "Installed PodGents $VERSION"
if [ -z "$NO_LAUNCH" ]; then
  open -a "$TARGET" || die "installed, but launch failed; open $TARGET manually"
fi
