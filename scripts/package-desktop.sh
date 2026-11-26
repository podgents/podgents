#!/usr/bin/env bash
# Builds the desktop installers for one platform/arch and verifies the result.
#
# This is the single desktop packaging entry point. It builds the Daemon for the target,
# stages the runtime (Pi, agent-browser, agent-desktop), runs desktop/scripts/package.mjs,
# and optionally copies the artifacts to a release directory.
#
# Usage:
#   scripts/package-desktop.sh                          host platform, host arch
#   scripts/package-desktop.sh --platform darwin --arch arm64 --out dist/desktop/<version>
#   scripts/package-desktop.sh --platform linux --arch x64 --dir
#   scripts/package-desktop.sh --platform darwin --arch arm64 --require-signature
#
# macOS signing is configured through electron-builder's standard environment:
#   CSC_NAME="Developer ID Application: ..." APPLE_ID=... APPLE_APP_SPECIFIC_PASSWORD=...
#   APPLE_TEAM_ID=... scripts/package-desktop.sh --platform darwin --arch arm64 --require-signature
#
# Without a Developer ID the build is marked unsigned, update metadata is removed, and the
# result must be installed with scripts/install-desktop.sh.
set -euo pipefail

usage() {
  awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
# Packaging output; the in-app update points this at a scratch directory.
if [ -n "${PODGENTS_DESKTOP_BUILD_DIR:-}" ]; then
  case "$PODGENTS_DESKTOP_BUILD_DIR" in
    /*) RELEASE_DIR="$PODGENTS_DESKTOP_BUILD_DIR" ;;
    *) RELEASE_DIR="$ROOT/$PODGENTS_DESKTOP_BUILD_DIR" ;;
  esac
  export PODGENTS_DESKTOP_BUILD_DIR
else
  RELEASE_DIR="$ROOT/desktop/release"
fi
GO=${GO:-go}
# A GOROOT inherited from the shell can belong to a different Go release than $GO (version
# managers export one), making go use the wrong compile binary. Let go derive its own GOROOT.
unset GOROOT
export GO
PLATFORM=${PODGENTS_DESKTOP_PLATFORM:-}
ARCH=${PODGENTS_DESKTOP_ARCH:-}
OUT=${PODGENTS_DESKTOP_OUT:-}
DIR_ONLY=0
REQUIRE_SIGNATURE=0
DAEMON=${PODGENTS_DESKTOP_DAEMON:-}

while [ $# -gt 0 ]; do
  case "$1" in
    --platform) PLATFORM=${2:-}; shift 2 ;;
    --arch) ARCH=${2:-}; shift 2 ;;
    --out) OUT=${2:-}; shift 2 ;;
    --daemon) DAEMON=${2:-}; shift 2 ;;
    --dir) DIR_ONLY=1; shift ;;
    --require-signature) REQUIRE_SIGNATURE=1; shift ;;
    -h | --help) usage; exit 0 ;;
    *) printf 'unknown argument: %s\n' "$1" >&2; exit 2 ;;
  esac
done

DESKTOP_VERSION=$("$ROOT/scripts/version.sh" get desktop)
DAEMON_VERSION=$("$ROOT/scripts/version.sh" get daemon)
"$ROOT/scripts/version.sh" check
grep -q "^## \[${DESKTOP_VERSION}\]" "$ROOT/CHANGELOG.md" ||
  { printf 'desktop: CHANGELOG.md has no entry for %s\n' "$DESKTOP_VERSION" >&2; exit 1; }
COMMIT=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)

if [ -z "$PLATFORM" ]; then
  case "$(uname -s)" in
    Darwin) PLATFORM=darwin ;;
    Linux) PLATFORM=linux ;;
    MINGW* | MSYS* | CYGWIN*) PLATFORM=win32 ;;
    *) printf 'unsupported host: %s\n' "$(uname -s)" >&2; exit 1 ;;
  esac
fi

if [ -z "$ARCH" ]; then
  case "$(uname -m)" in
    arm64 | aarch64) ARCH=arm64 ;;
    x86_64 | amd64) ARCH=x64 ;;
    *) printf 'unsupported host arch: %s\n' "$(uname -m)" >&2; exit 1 ;;
  esac
fi

case "$PLATFORM/$ARCH" in
  darwin/arm64) GOOS=darwin; GOARCH=arm64 ;;
  linux/x64) GOOS=linux; GOARCH=amd64 ;;
  linux/arm64) GOOS=linux; GOARCH=arm64 ;;
  win32/x64) GOOS=windows; GOARCH=amd64 ;;
  *) printf 'unsupported desktop target: %s/%s\n' "$PLATFORM" "$ARCH" >&2; exit 1 ;;
esac

case "$GOOS" in
  windows) EXT=.exe ;;
  *) EXT= ;;
esac

if [ -z "$DAEMON" ]; then
  DAEMON="$ROOT/dist/desktop-build/${GOOS}-${GOARCH}/podgents${EXT}"
  mkdir -p "$(dirname "$DAEMON")"
  printf '==> building Daemon for %s/%s\n' "$GOOS" "$GOARCH"
  (
    cd "$ROOT/cli"
    CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" "$GO" build -trimpath \
      -ldflags "-s -w -X main.version=${DAEMON_VERSION} -X main.commit=${COMMIT}" \
      -o "$DAEMON" ./cmd/podgents
  )
fi
[ -f "$DAEMON" ] || { printf 'missing Daemon binary: %s\n' "$DAEMON" >&2; exit 1; }

printf '==> staging desktop runtime\n'
(cd "$ROOT/desktop" && node scripts/prepare-runtime.mjs --platform "$PLATFORM" --arch "$ARCH" --daemon "$DAEMON")

printf '==> packaging desktop %s (%s)\n' "$DESKTOP_VERSION" "$PLATFORM-$ARCH"
args=(--platform "$PLATFORM" --arch "$ARCH")
[ "$DIR_ONLY" = "1" ] && args+=(--dir)
[ "$REQUIRE_SIGNATURE" = "1" ] && args+=(--require-signature)
(cd "$ROOT/desktop" && node scripts/package.mjs "${args[@]}")

if [ -n "$OUT" ]; then
  [ "$DIR_ONLY" = "0" ] || { printf '--out cannot be combined with --dir\n' >&2; exit 2; }
  mkdir -p "$OUT"
  for file in "$RELEASE_DIR"/*; do
    [ -f "$file" ] || continue
    case "$(basename "$file")" in
      SHA256SUMS | build-info.json | UNSIGNED | builder-*) continue ;;
    esac
    cp -f "$file" "$OUT/"
  done
  cp -f "$RELEASE_DIR/build-info.json" "$OUT/build-info-${PLATFORM}-${ARCH}.json"
  (
    cd "$OUT"
    for file in *; do
      [ -f "$file" ] && [ ! -L "$file" ] || continue
      case "$file" in
        SHA256SUMS | index.html) continue ;;
      esac
      if command -v sha256sum >/dev/null 2>&1; then
        printf '%s  %s\n' "$(sha256sum "$file" | awk '{print $1}')" "$file"
      else
        printf '%s  %s\n' "$(shasum -a 256 "$file" | awk '{print $1}')" "$file"
      fi
    done >SHA256SUMS
  )
  printf '==> copied artifacts to %s\n' "$OUT"
  ls -1 "$OUT"
fi
