#!/usr/bin/env bash
# Builds a single-platform install artifact for local testing: one `podgents` binary plus
# manifest.json, shaped exactly like the release bundle so a control plane can serve it as
# artifacts.local_dir.
#
# Usage: scripts/local-artifacts.sh [out-dir]
#   Default output: dist/artifacts-<version>
#
# Only the host platform is built. Use scripts/release.sh for the cross-platform bundle.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
DAEMON_VERSION=$("$ROOT/scripts/version.sh" get daemon)
CONTROLPLANE_VERSION=$("$ROOT/scripts/version.sh" get controlplane)
WEB_VERSION=$("$ROOT/scripts/version.sh" get web)
DESKTOP_VERSION=$("$ROOT/scripts/version.sh" get desktop)
"$ROOT/scripts/version.sh" check
OUT=${1:-"$ROOT/dist/artifacts-${DAEMON_VERSION}"}
GO=${GO:-go}
# A GOROOT inherited from the shell can belong to a different Go release than $GO (version
# managers export one), making go use the wrong compile binary. Let go derive its own GOROOT.
unset GOROOT
COMMIT=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
  arm64 | aarch64) ARCH=arm64 ;;
  x86_64 | amd64) ARCH=amd64 ;;
  *) printf 'unsupported arch: %s\n' "$(uname -m)" >&2; exit 1 ;;
esac

rm -rf "$OUT"
mkdir -p "$OUT/stage"
STAGE="$OUT/stage"
(
  cd "$ROOT/cli"
  CGO_ENABLED=0 GOOS="$OS" GOARCH="$ARCH" "$GO" build -trimpath \
    -ldflags "-s -w -X main.version=${DAEMON_VERSION} -X main.commit=${COMMIT}" \
    -o "$STAGE/podgents" ./cmd/podgents
)

ARTIFACT="$OUT/podgents-agent-${DAEMON_VERSION}-${OS}-${ARCH}.tar.gz"
tar -czf "$ARTIFACT" -C "$STAGE" podgents
SIZE=$(wc -c <"$ARTIFACT" | tr -d ' ')
if command -v sha256sum >/dev/null 2>&1; then
  SHA=$(sha256sum "$ARTIFACT" | awk '{print $1}')
else
  SHA=$(shasum -a 256 "$ARTIFACT" | awk '{print $1}')
fi
rm -rf "$STAGE"

cat >"$OUT/manifest.json" <<EOF
{
  "version": "${DAEMON_VERSION}",
  "controlplane_version": "${CONTROLPLANE_VERSION}",
  "web_version": "${WEB_VERSION}",
  "desktop_version": "${DESKTOP_VERSION}",
  "min_daemon_version": "${DAEMON_VERSION}",
  "targets": [
    {"os": "${OS}", "arch": "${ARCH}", "size": ${SIZE}, "sha256": "${SHA}"}
  ]
}
EOF

printf 'wrote %s\n' "${OUT#"$ROOT"/}"
ls -1 "$OUT"
