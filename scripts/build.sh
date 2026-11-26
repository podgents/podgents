#!/usr/bin/env bash
# Builds the control plane, the unified `podgents` binary (CLI + Daemon), and optionally the web client.
#
# Usage:
#   scripts/build.sh                 build Go binaries for the host platform into bin/
#   scripts/build.sh --web           also build web/dist
#   scripts/build.sh --out <dir>     write binaries to another directory
#
# Cross compilation uses the standard GOOS/GOARCH environment variables. Release artifacts
# are produced by scripts/release.sh; this script is the local and CI entry point.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
CONTROLPLANE_VERSION=$("$ROOT/scripts/version.sh" get controlplane)
DAEMON_VERSION=$("$ROOT/scripts/version.sh" get daemon)
COMMIT=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)
GO=${GO:-go}
# A GOROOT inherited from the shell can belong to a different Go release than $GO (version
# managers export one), making go use the wrong compile binary. Let go derive its own GOROOT.
unset GOROOT
BIN_DIR=${BIN_DIR:-"$ROOT/bin"}
BUILD_WEB=0

usage() {
  awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
}

while [ $# -gt 0 ]; do
  case "$1" in
    --web) BUILD_WEB=1; shift ;;
    --out) BIN_DIR=${2:-}; shift 2 ;;
    -h | --help)
      usage
      exit 0
      ;;
    *) printf 'unknown argument: %s\n' "$1" >&2; exit 2 ;;
  esac
done

[ -n "$BIN_DIR" ] || { printf 'build: --out needs a directory\n' >&2; exit 2; }
mkdir -p "$BIN_DIR"
BIN_DIR=$(cd "$BIN_DIR" && pwd)

GOOS=${GOOS:-$("$GO" env GOOS)}
GOARCH=${GOARCH:-$("$GO" env GOARCH)}
CONTROLPLANE_LDFLAGS="-s -w -X main.version=${CONTROLPLANE_VERSION} -X main.commit=${COMMIT}"
DAEMON_LDFLAGS="-s -w -X main.version=${DAEMON_VERSION} -X main.commit=${COMMIT}"

printf 'building PodGents control plane %s / daemon %s (%s) for %s/%s\n' \
  "$CONTROLPLANE_VERSION" "$DAEMON_VERSION" "$COMMIT" "$GOOS" "$GOARCH"

(
  cd "$ROOT/server"
  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" "$GO" build -trimpath -ldflags "$CONTROLPLANE_LDFLAGS" \
    -o "$BIN_DIR/podgents-controlplane" ./cmd/podgents-controlplane
)
(
  cd "$ROOT/cli"
  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" "$GO" build -trimpath -ldflags "$DAEMON_LDFLAGS" \
    -o "$BIN_DIR/podgents" ./cmd/podgents
)

if [ "$BUILD_WEB" = "1" ]; then
  printf 'building web assets\n'
  (cd "$ROOT/web" && npm ci --no-audit --no-fund && npm run build)
fi

printf 'binaries:\n'
ls -1 "$BIN_DIR"/podgents-controlplane "$BIN_DIR"/podgents
if [ "$BUILD_WEB" = "1" ]; then
  printf 'web: %s\n' "$ROOT/web/dist"
fi
