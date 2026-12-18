#!/usr/bin/env bash
# Builds the self-hosted release bundle for the current component versions.
#
# Output (dist/<controlplane version>/):
#   podgents-<controlplane>-<os>-<arch>.tar.gz        control plane + web assets + config sample
#   podgents-agent-<daemon>-<os>-<arch>.tar.gz       one `podgents` binary (CLI + Daemon)
#   install-desktop.sh                              macOS installer for the desktop artifact feed
#   manifest.json                                   per-artifact versions, install allowlist, sizes and sha256
#   SHA256SUMS                                      checksums for every file above
#
# Versions come from versions.env and are never guessed from git tags. A component whose version
# did not change is not rebuilt: its previous build is reused from dist/cache. This script only
# builds and packages: it does not tag, publish, upload, or touch a remote environment.
#
# Usage:
#   scripts/release.sh                 build every artifact for the current versions
#   scripts/release.sh --rebuild-web   ignore the cached web build and rebuild it
#   scripts/release.sh --rebuild       ignore every cached binary and rebuild everything
#
# Install targets must stay aligned with server/internal/install.DefaultTargets.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
CONTROLPLANE_VERSION=$("$ROOT/scripts/version.sh" get controlplane)
DAEMON_VERSION=$("$ROOT/scripts/version.sh" get daemon)
WEB_VERSION=$("$ROOT/scripts/version.sh" get web)
DESKTOP_VERSION=$("$ROOT/scripts/version.sh" get desktop)
"$ROOT/scripts/version.sh" check
for version in "$CONTROLPLANE_VERSION" "$DAEMON_VERSION" "$WEB_VERSION"; do
  grep -q "^## \[${version}\]" "$ROOT/CHANGELOG.md" ||
    { printf 'release: CHANGELOG.md has no entry for %s\n' "$version" >&2; exit 1; }
done
COMMIT=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)
GO=${GO:-go}
# A GOROOT inherited from the shell can belong to a different Go release than $GO (version
# managers export one), making go use the wrong compile binary. Let go derive its own GOROOT.
unset GOROOT
OUT="$ROOT/dist/${CONTROLPLANE_VERSION}"
CACHE="$ROOT/dist/cache"
MIN_DAEMON_VERSION=${MIN_DAEMON_VERSION:-$DAEMON_VERSION}
CONTROLPLANE_LDFLAGS="-s -w -X main.version=${CONTROLPLANE_VERSION} -X main.commit=${COMMIT}"
DAEMON_LDFLAGS="-s -w -X main.version=${DAEMON_VERSION} -X main.commit=${COMMIT}"
REUSE_WEB=1
REUSE_BIN=1

# Build targets include darwin/amd64 as a fallback artifact and a compile check; the install
# allowlist below is what the control plane and installer are allowed to offer.
BUILD_PLATFORMS=${BUILD_PLATFORMS:-"linux/amd64 linux/arm64 darwin/amd64 darwin/arm64"}
INSTALL_TARGETS=${INSTALL_TARGETS:-"darwin/arm64 linux/amd64 linux/arm64"}

while [ $# -gt 0 ]; do
  case "$1" in
    --rebuild-web) REUSE_WEB=0; shift ;;
    --rebuild)
      REUSE_WEB=0
      REUSE_BIN=0
      rm -rf "$CACHE"
      shift
      ;;
    -h | --help)
      awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
      exit 0
      ;;
    *) printf 'unknown argument: %s\n' "$1" >&2; exit 2 ;;
  esac
done

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

# Packages a directory with maximum gzip compression and strips macOS AppleDouble metadata.
pack_tar_gz() {
  local output=$1 dir=$2
  shift 2
  COPYFILE_DISABLE=1 tar -cf - -C "$dir" "$@" | gzip -9n >"$output"
}

cleanup() { rm -rf "$OUT"/staging-*; }
trap cleanup EXIT

web_assets() {
  local cached="$CACHE/web/${WEB_VERSION}/dist"
  if [ "$REUSE_WEB" = "1" ] && [ -d "$cached" ]; then
    printf '==> reusing web %s from cache\n' "$WEB_VERSION" >&2
    printf '%s\n' "$cached"
    return 0
  fi
  printf '==> building web %s\n' "$WEB_VERSION" >&2
  (cd "$ROOT/web" && npm ci --no-audit --no-fund && npm run build) >&2
  rm -rf "$cached"
  mkdir -p "$(dirname "$cached")"
  cp -R "$ROOT/web/dist" "$cached"
  printf '%s\n' "$cached"
}

# build_binary <cache-dir> <output-path> <module-dir> <package> <ldflags>
build_binary() {
  local target=$1 output=$2 module=$3 pkg=$4 ldflags=$5
  if [ -f "$target" ] && [ "$REUSE_BIN" = "1" ]; then
    mkdir -p "$(dirname "$output")"
    cp -f "$target" "$output"
    printf '==> reusing %s\n' "${target#"$ROOT"/}"
    return 0
  fi
  mkdir -p "$(dirname "$target")" "$(dirname "$output")"
  (
    cd "$ROOT/$module"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" "$GO" build -trimpath -ldflags "$ldflags" -o "$output" "$pkg"
  )
  cp -f "$output" "$target"
}

rm -rf "$OUT"
mkdir -p "$OUT"

WEB_DIST=$(web_assets)

for platform in $BUILD_PLATFORMS; do
  os=${platform%/*}
  arch=${platform#*/}
  staging="$OUT/staging-${os}-${arch}"
  mkdir -p "$staging/controlplane" "$staging/agent"

  printf '==> building %s/%s\n' "$os" "$arch"
  build_binary "$CACHE/controlplane/${CONTROLPLANE_VERSION}/${os}-${arch}/podgents-controlplane" \
    "$staging/controlplane/podgents-controlplane" server ./cmd/podgents-controlplane "$CONTROLPLANE_LDFLAGS"
  build_binary "$CACHE/daemon/${DAEMON_VERSION}/${os}-${arch}/podgents" \
    "$staging/agent/podgents" cli ./cmd/podgents "$DAEMON_LDFLAGS"

  cp -R "$WEB_DIST" "$staging/controlplane/web"
  # Remove sourcemaps and OS metadata files if present in the built web assets.
  find "$staging/controlplane/web" -type f \( -name '*.map' -o -name '.DS_Store' \) -delete
  # The binary bundle runs from its extraction directory; container-only absolute paths would
  # fail config validation, so the packaged sample points web and files at relative directories.
  sed -E 's#^([[:space:]]*web_dir:[[:space:]]*).*#\1"web"#; s#^([[:space:]]*files_dir:[[:space:]]*).*#\1"data/files"#' \
    "$ROOT/deploy/self-hosted/controlplane.yaml" >"$staging/controlplane/controlplane.yaml"
  cp "$ROOT/README.md" "$staging/controlplane/README.md"
  cp "$ROOT/CHANGELOG.md" "$staging/controlplane/CHANGELOG.md"
  cp "$ROOT/versions.env" "$staging/controlplane/versions.env"

  pack_tar_gz "$OUT/podgents-${CONTROLPLANE_VERSION}-${os}-${arch}.tar.gz" "$staging/controlplane" .

  for target in $INSTALL_TARGETS; do
    if [ "$target" = "$platform" ]; then
      pack_tar_gz "$OUT/podgents-agent-${DAEMON_VERSION}-${os}-${arch}.tar.gz" "$staging/agent" podgents
    fi
  done
  rm -rf "$staging"
done

printf '==> writing manifest.json\n'
{
  printf '{\n'
  printf '  "version": "%s",\n' "$DAEMON_VERSION"
  printf '  "controlplane_version": "%s",\n' "$CONTROLPLANE_VERSION"
  printf '  "web_version": "%s",\n' "$WEB_VERSION"
  printf '  "desktop_version": "%s",\n' "$DESKTOP_VERSION"
  printf '  "min_daemon_version": "%s",\n' "$MIN_DAEMON_VERSION"
  printf '  "targets": [\n'
  first=1
  for target in $INSTALL_TARGETS; do
    os=${target%/*}
    arch=${target#*/}
    artifact="$OUT/podgents-agent-${DAEMON_VERSION}-${os}-${arch}.tar.gz"
    [ -f "$artifact" ] || { printf 'missing install artifact: %s\n' "$artifact" >&2; exit 1; }
    size=$(wc -c <"$artifact" | tr -d ' ')
    digest=$(sha256_file "$artifact")
    if [ "$first" -eq 1 ]; then first=0; else printf ',\n'; fi
    printf '    {"os": "%s", "arch": "%s", "size": %s, "sha256": "%s"}' \
      "$os" "$arch" "$size" "$digest"
  done
  printf '\n  ]\n'
  printf '}\n'
} >"$OUT/manifest.json"

cp "$ROOT/scripts/install-desktop.sh" "$OUT/install-desktop.sh"
chmod 755 "$OUT/install-desktop.sh"

printf '==> writing SHA256SUMS\n'
(
  cd "$OUT"
  for file in ./*.tar.gz ./install-desktop.sh ./manifest.json; do
    printf '%s  %s\n' "$(sha256_file "$file")" "${file#./}"
  done
) >"$OUT/SHA256SUMS"

printf '==> wrote %s\n' "${OUT#"$ROOT"/}"
