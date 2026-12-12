#!/usr/bin/env bash
# Reads, validates, and bumps the per-artifact release versions.
#
# versions.env holds the shared product version, one revision per artifact, and the pinned
# versions of the runtimes shipped with the artifacts, so an artifact that did not change keeps
# its version instead of being rebuilt and republished. Package manifests mirror the component
# versions because npm and electron-builder read them directly.
#
# Component versions are <PRODUCT_VERSION>.<REV> for the control plane, web and daemon, and
# <PRODUCT_VERSION>-<REV> for the desktop app, which must stay valid semver.
#
# Usage:
#   scripts/version.sh                       print every version
#   scripts/version.sh get [component]       print the product or component version
#   scripts/version.sh pi                    print the bundled Pi version
#   scripts/version.sh agent-browser         print the bundled agent-browser version
#   scripts/version.sh agent-desktop         print the bundled agent-desktop version
#   scripts/version.sh boxlite               print the pinned BoxLite version
#   scripts/version.sh vdesktop-image-tag    print the virtual desktop OCI image tag
#   scripts/version.sh check                 fail when versions.env or a mirrored manifest is out of sync
#   scripts/version.sh sync                  rewrite mirrored manifests from versions.env
#   scripts/version.sh bump <component>      increase one artifact revision
#   scripts/version.sh bump product <part>   raise the product line (patch|minor|major) and reset revisions
#   scripts/version.sh set product <x.y.z>   pin the product line and reset revisions
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
VERSIONS_FILE="$ROOT/versions.env"
COMPONENTS=(controlplane web daemon desktop)
PACKAGE_FILES=("$ROOT/web/package.json" "$ROOT/desktop/package.json")
LOCK_FILES=("$ROOT/web/package-lock.json" "$ROOT/desktop/package-lock.json")
DEPLOY_FILES=("$ROOT/deploy/self-hosted/docker-compose.yml" "$ROOT/deploy/self-hosted/env.example")
DEPLOY_CONFIG="$ROOT/deploy/self-hosted/controlplane.yaml"
ARTIFACT_KEYS=(version controlplane_version web_version desktop_version vdesktop_image_tag)

usage() {
  awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
}

fail() {
  printf 'version: %s\n' "$*" >&2
  exit 1
}

read_key() {
  local key=$1 value
  value=$(awk -F= -v key="$key" '$1 == key { print $2; exit }' "$VERSIONS_FILE")
  [ -n "$value" ] || fail "versions.env is missing $key"
  printf '%s' "$value"
}

product_version() { read_key PRODUCT_VERSION; }

component_rev() {
  case "$1" in
    controlplane) read_key CONTROLPLANE_REV ;;
    web) read_key WEB_REV ;;
    daemon) read_key DAEMON_REV ;;
    desktop) read_key DESKTOP_REV ;;
    *) fail "unknown component '$1' (expected one of: ${COMPONENTS[*]})" ;;
  esac
}

component_version() {
  local product rev
  product=$(product_version)
  rev=$(component_rev "$1")
  if [ "$1" = "desktop" ]; then
    printf '%s-%s' "$product" "$rev"
  else
    printf '%s.%s' "$product" "$rev"
  fi
}

valid_product() { [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; }

valid_rev() { [[ "$1" =~ ^[0-9]+$ ]]; }

# Server-side artifacts gain a fourth numeric segment; the desktop app keeps a semver
# prerelease segment because electron-builder and npm reject four-part versions.
valid_component_version() {
  case "$1" in
    desktop) [[ "$2" =~ ^[0-9]+\.[0-9]+\.[0-9]+-[0-9]+$ ]] ;;
    *) [[ "$2" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ || "$2" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] ;;
  esac
}

package_version() {
  awk -F'"' '/"version"[[:space:]]*:/ { print $4; exit }' "$1"
}

replace_package_version() {
  local file=$1 version=$2 current tmp
  current=$(package_version "$file")
  [ "$current" = "$version" ] && return 0
  tmp=$(mktemp "${TMPDIR:-/tmp}/podgents-version.XXXXXX")
  awk -v v="$version" 'BEGIN { done = 0 }
    !done && /"version"[[:space:]]*:/ {
      sub(/"version"[[:space:]]*:[[:space:]]*"[^"]*"/, "\"version\": \"" v "\"")
      done = 1
    }
    { print }' "$file" >"$tmp"
  cat "$tmp" >"$file"
  rm -f "$tmp"
}

replace_lock_versions() {
  local file=$1 version=$2 current tmp
  current=$(awk -F'"' '/"version"[[:space:]]*:/ { print $4; count++; if (count == 2) exit }' "$file")
  [ "$current" = "$version" ] && return 0
  tmp=$(mktemp "${TMPDIR:-/tmp}/podgents-version.XXXXXX")
  awk -v v="$version" 'BEGIN { seen = 0 }
    /"version"[[:space:]]*:/ && seen < 2 {
      sub(/"version"[[:space:]]*:[[:space:]]*"[^"]*"/, "\"version\": \"" v "\"")
      seen++
    }
    { print }' "$file" >"$tmp"
  cat "$tmp" >"$file"
  rm -f "$tmp"
}

check_lock_versions() {
  local file=$1 version=$2 current
  current=$(awk -F'"' '/"version"[[:space:]]*:/ { print $4; count++; if (count == 2) exit }' "$file")
  for value in $current; do
    [ "$value" = "$version" ] && continue
    fail "${file#"$ROOT"/} has lock version '$value', expected '$version' (run scripts/version.sh sync)"
  done
}

# check_builtin_go_version verifies a Go constant pinning a bundled runtime version.
check_builtin_go_version() {
  local rel=$1 sym=$2 expected=$3 file="$ROOT/$1" actual
  actual=$(sed -nE "s/^[[:space:]]*${sym}[[:space:]]*=[[:space:]]*\"([^\"]*)\"/\1/p" "$file" | head -1)
  [ -n "$actual" ] || fail "$rel is missing $sym"
  [ "$actual" = "$expected" ] ||
    fail "$rel $sym is '$actual', expected '$expected' (must match versions.env)"
}

# check_dockerfile_arg verifies a Dockerfile ARG default matches versions.env.
check_dockerfile_arg() {
  local rel=$1 arg=$2 expected=$3 file="$ROOT/$1" actual
  actual=$(sed -nE "s/^[[:space:]]*ARG[[:space:]]+${arg}=([^[:space:]]+).*/\1/p" "$file" | head -1)
  [ -n "$actual" ] || fail "$rel is missing ARG $arg"
  [ "$actual" = "$expected" ] ||
    fail "$rel ARG $arg is '$actual', expected '$expected' (must match versions.env)"
}

# add_missing_artifact_keys appends artifact keys the file does not carry yet.
#
# Rewriting an existing line cannot introduce a key that a later release added, so a config
# that predates the key would stay without it forever and nothing would point that out: a
# missing artifact version is legal (the artifact is simply not advertised), which means the
# sample config silently drifts away from the versions this release publishes.
add_missing_artifact_keys() {
  local file=$1 version=$2 cp=$3 web=$4 desktop=$5 vdesktop_tag=$6 tmp
  tmp=$(mktemp "${TMPDIR:-/tmp}/podgents-version.XXXXXX")
  awk -v keys="version controlplane_version web_version desktop_version vdesktop_image_tag" \
    -v values="${version} ${cp} ${web} ${desktop} ${vdesktop_tag}" '
    BEGIN { count = split(keys, KEY, " "); split(values, VALUE, " "); blanks = 0 }
    function emit_missing(   i) {
      for (i = 1; i <= count; i++)
        if (!(KEY[i] in seen)) printf "  %s: \"%s\"\n", KEY[i], VALUE[i]
    }
    # Blank lines inside the block are held back so new keys land right under the ones above.
    function flush_blanks() {
      while (blanks > 0) { printf "\n"; blanks-- }
    }
    # Only a bare "artifacts:" opens the block; an inline mapping is left untouched.
    /^artifacts:[[:space:]]*$/ { in_block = 1; print; next }
    !in_block { print; next }
    {
      if ($0 ~ /^[[:space:]]*$/) { blanks++; next }
      if ($0 ~ /^[[:space:]]*#/) { flush_blanks(); print; next }
      # Keys of this block are indented; the first unindented line ends it.
      if ($0 ~ /^[[:space:]]+[A-Za-z_][A-Za-z0-9_]*:/) {
        flush_blanks()
        name = $1
        sub(/:$/, "", name)
        seen[name] = 1
        print
        next
      }
      emit_missing()
      flush_blanks()
      print
      in_block = 0
    }
    END { if (in_block) { emit_missing(); flush_blanks() } }
  ' "$file" >"$tmp"
  cat "$tmp" >"$file"
  rm -f "$tmp"
}

sync_deploy_versions() {
  local image=$1 daemon=$2 cp=$3 web=$4 desktop=$5 vdesktop_tag=$6 file tmp
  for file in "${DEPLOY_FILES[@]}"; do
    [ -f "$file" ] || fail "missing $file"
    tmp=$(mktemp "${TMPDIR:-/tmp}/podgents-version.XXXXXX")
    sed -E "s#podgents/podgents:[0-9]+\.[0-9]+\.[0-9]+(\.[0-9]+)?#podgents/podgents:${image}#g" "$file" >"$tmp"
    cat "$tmp" >"$file"
    rm -f "$tmp"
  done
  tmp=$(mktemp "${TMPDIR:-/tmp}/podgents-version.XXXXXX")
  sed -E \
    -e "s#^([[:space:]]*)version: \".*\"#\1version: \"${daemon}\"#" \
    -e "s#^([[:space:]]*)controlplane_version: \".*\"#\1controlplane_version: \"${cp}\"#" \
    -e "s#^([[:space:]]*)web_version: \".*\"#\1web_version: \"${web}\"#" \
    -e "s#^([[:space:]]*)desktop_version: \".*\"#\1desktop_version: \"${desktop}\"#" \
    -e "s#^([[:space:]]*)vdesktop_image_tag: \".*\"#\1vdesktop_image_tag: \"${vdesktop_tag}\"#" \
    "$DEPLOY_CONFIG" >"$tmp"
  cat "$tmp" >"$DEPLOY_CONFIG"
  rm -f "$tmp"
  add_missing_artifact_keys "$DEPLOY_CONFIG" "$daemon" "$cp" "$web" "$desktop" "$vdesktop_tag"
}

sync_manifests() {
  local daemon cp web desktop vdesktop_tag
  daemon=$(component_version daemon)
  cp=$(component_version controlplane)
  web=$(component_version web)
  desktop=$(component_version desktop)
  vdesktop_tag=$(read_key VDESKTOP_IMAGE_TAG)
  replace_package_version "$ROOT/web/package.json" "$web"
  replace_lock_versions "$ROOT/web/package-lock.json" "$web"
  replace_package_version "$ROOT/desktop/package.json" "$desktop"
  replace_lock_versions "$ROOT/desktop/package-lock.json" "$desktop"
  sync_deploy_versions "$cp" "$daemon" "$cp" "$web" "$desktop" "$vdesktop_tag"
}

write_versions() {
  local product=$1 still=$2 pi browser agent boxlite vdesktop_tag portable_git portable_git_sha256
  pi=$(read_key PI_VERSION)
  browser=$(read_key AGENT_BROWSER_VERSION)
  agent=$(read_key AGENT_DESKTOP_VERSION)
  portable_git=$(read_key PORTABLE_GIT_VERSION)
  portable_git_sha256=$(read_key PORTABLE_GIT_SHA256)
  boxlite=$(read_key BOXLITE_VERSION)
  vdesktop_tag=$(read_key VDESKTOP_IMAGE_TAG)
  cat >"$VERSIONS_FILE" <<EOF
# Release versions. PRODUCT_VERSION is the shared line every artifact starts with; each artifact
# carries its own revision that only increases when that artifact changed.
#
# Component version shapes:
#   controlplane / web / daemon: <PRODUCT_VERSION>.<REV>   e.g. 0.1.2.3
#   desktop:                     <PRODUCT_VERSION>-<REV>   e.g. 0.1.2-3 (must stay semver)
PRODUCT_VERSION=${product}
CONTROLPLANE_REV=${still}
WEB_REV=${still}
DAEMON_REV=${still}
DESKTOP_REV=${still}

# Bundled runtime versions. Pi ships in both the server image and the desktop app; the desktop
# app also ships agent-browser and agent-desktop together with their skills.

# Upstream npm packages; keep the exact versions.
PI_VERSION=${pi}
AGENT_BROWSER_VERSION=${browser}
AGENT_DESKTOP_VERSION=${agent}

# Git for Windows release and SHA-256 of its x64 PortableGit archive.
PORTABLE_GIT_VERSION=${portable_git}
PORTABLE_GIT_SHA256=${portable_git_sha256}

# Optional on-demand Linux virtual desktop runtime and OCI image versions.
BOXLITE_VERSION=${boxlite}
VDESKTOP_IMAGE_TAG=${vdesktop_tag}
EOF
}

check_all() {
  local product component version file current expected name
  product=$(product_version)
  valid_product "$product" || fail "PRODUCT_VERSION must be x.y.z, got '$product'"
  for component in "${COMPONENTS[@]}"; do
    version=$(component_version "$component")
    valid_component_version "$component" "$version" ||
      fail "${component} version '$version' has the wrong shape"
  done
  for name in PI_VERSION AGENT_BROWSER_VERSION AGENT_DESKTOP_VERSION BOXLITE_VERSION; do
    current=$(read_key "$name")
    [[ "$current" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] ||
      fail "${name} must be x.y.z, got '$current'"
  done
  [[ "$(read_key PORTABLE_GIT_VERSION)" =~ ^[0-9]+\.[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] ||
    fail "PORTABLE_GIT_VERSION must be x.y.z or x.y.z.rev"
  [[ "$(read_key PORTABLE_GIT_SHA256)" =~ ^[0-9a-f]{64}$ ]] ||
    fail "PORTABLE_GIT_SHA256 must be a SHA-256 hex digest"
  current=$(read_key VDESKTOP_IMAGE_TAG)
  [[ "$current" =~ ^[0-9]+\.[0-9]+\.[0-9]+(\.[0-9]+)?(-[0-9A-Za-z.-]+)?$ ]] ||
    fail "VDESKTOP_IMAGE_TAG must be x.y.z (optionally with .rev or -suffix), got '$current'"

  for entry in \
    "contracts/go/v1/virtual_desktop.go:DefaultVirtualDesktopImageTag:VDESKTOP_IMAGE_TAG" \
    "daemon/internal/tools/builtin_runtime.go:DefaultAgentBrowserVersion:AGENT_BROWSER_VERSION" \
    "daemon/internal/tools/builtin_runtime.go:DefaultAgentDesktopVersion:AGENT_DESKTOP_VERSION" \
    "daemon/internal/vdesktop/config.go:DefaultBoxLiteVersion:BOXLITE_VERSION" \
    "daemon/internal/vdesktop/config.go:DefaultImageTag:VDESKTOP_IMAGE_TAG" \
    "server/internal/skill/builtin.go:builtinAgentBrowserVersion:AGENT_BROWSER_VERSION" \
    "server/internal/skill/builtin.go:builtinAgentDesktopVersion:AGENT_DESKTOP_VERSION"; do
    file=${entry%%:*}
    rest=${entry#*:}
    check_builtin_go_version "$file" "${rest%%:*}" "$(read_key "${rest#*:}")"
  done

  check_dockerfile_arg "deploy/vdesktop/Dockerfile" "AGENT_DESKTOP_VERSION" "$(read_key AGENT_DESKTOP_VERSION)"
  check_dockerfile_arg "deploy/vdesktop/Dockerfile" "AGENT_BROWSER_VERSION" "$(read_key AGENT_BROWSER_VERSION)"

  expected=$(component_version web)
  [ "$(package_version "$ROOT/web/package.json")" = "$expected" ] ||
    fail "web/package.json has version '$(package_version "$ROOT/web/package.json")', expected '$expected' (run scripts/version.sh sync)"
  check_lock_versions "$ROOT/web/package-lock.json" "$expected"

  expected=$(component_version desktop)
  [ "$(package_version "$ROOT/desktop/package.json")" = "$expected" ] ||
    fail "desktop/package.json has version '$(package_version "$ROOT/desktop/package.json")', expected '$expected' (run scripts/version.sh sync)"
  check_lock_versions "$ROOT/desktop/package-lock.json" "$expected"

  expected="podgents/podgents:$(component_version controlplane)"
  for file in "${DEPLOY_FILES[@]}"; do
    current=$(grep -oE 'podgents/podgents:[0-9]+(\.[0-9]+)*' "$file" | head -1)
    [ "$current" = "$expected" ] ||
      fail "${file#"$ROOT"/} has image '$current', expected '$expected' (run scripts/version.sh sync)"
  done

  for name in "${ARTIFACT_KEYS[@]}"; do
    case "$name" in
      version) expected=$(component_version daemon) ;;
      controlplane_version) expected=$(component_version controlplane) ;;
      web_version) expected=$(component_version web) ;;
      desktop_version) expected=$(component_version desktop) ;;
      vdesktop_image_tag) expected=$(read_key VDESKTOP_IMAGE_TAG) ;;
    esac
    # A release that adds an artifact key must see it appear in the sample, so report a
    # missing key as missing instead of as an empty value that nobody can act on.
    line=$(grep -E "^[[:space:]]*${name}:" "$DEPLOY_CONFIG" | head -1 || true)
    [ -n "$line" ] ||
      fail "deploy/self-hosted/controlplane.yaml artifacts.${name} is missing, expected '$expected' (run scripts/version.sh sync)"
    current=$(printf '%s' "$line" | sed -E 's/^[^:]*:[[:space:]]*//; s/^"(.*)"$/\1/')
    [ "$current" = "$expected" ] ||
      fail "deploy/self-hosted/controlplane.yaml artifacts.${name} is '$current', expected '$expected' (run scripts/version.sh sync)"
  done
}

show() {
  local commit
  commit=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)
  printf 'product       %s\ncontrolplane  %s\nweb           %s\ndaemon        %s\ndesktop       %s\npi            %s\nagent-browser %s\nagent-desktop %s\nboxlite       %s\nvdesktop      %s\ncommit        %s\nsource        versions.env\n' \
    "$(product_version)" "$(component_version controlplane)" "$(component_version web)" \
    "$(component_version daemon)" "$(component_version desktop)" \
    "$(read_key PI_VERSION)" "$(read_key AGENT_BROWSER_VERSION)" "$(read_key AGENT_DESKTOP_VERSION)" \
    "$(read_key BOXLITE_VERSION)" "$(read_key VDESKTOP_IMAGE_TAG)" \
    "$commit"
}

bump_component() {
  local component=$1 current next file tmp
  current=$(component_rev "$component")
  valid_rev "$current" || fail "revision for $component must be a number, got '$current'"
  next=$((current + 1))
  file="$VERSIONS_FILE"
  tmp=$(mktemp "${TMPDIR:-/tmp}/podgents-version.XXXXXX")
  case "$component" in
    controlplane) sed -E "s/^CONTROLPLANE_REV=.*/CONTROLPLANE_REV=${next}/" "$file" >"$tmp" ;;
    web) sed -E "s/^WEB_REV=.*/WEB_REV=${next}/" "$file" >"$tmp" ;;
    daemon) sed -E "s/^DAEMON_REV=.*/DAEMON_REV=${next}/" "$file" >"$tmp" ;;
    desktop) sed -E "s/^DESKTOP_REV=.*/DESKTOP_REV=${next}/" "$file" >"$tmp" ;;
  esac
  cat "$tmp" >"$file"
  rm -f "$tmp"
  sync_manifests
  component_version "$component"
}

bump_product() {
  local part=${1:-patch} product major minor patch
  case "$part" in patch | minor | major) ;; *) usage; exit 2 ;; esac
  product=$(product_version)
  valid_product "$product" || fail "PRODUCT_VERSION must be x.y.z, got '$product'"
  IFS=. read -r major minor patch <<<"$product"
  case "$part" in
    major) major=$((major + 1)); minor=0; patch=0 ;;
    minor) minor=$((minor + 1)); patch=0 ;;
    patch) patch=$((patch + 1)) ;;
  esac
  write_versions "$major.$minor.$patch" 0
  sync_manifests
  product_version
}

set_product() {
  local version=$1
  valid_product "$version" || fail "product version must be x.y.z, got '$version'"
  write_versions "$version" 0
  sync_manifests
  product_version
}

[ -f "$VERSIONS_FILE" ] || fail "missing versions.env"

case "${1:-show}" in
  get)
    if [ $# -ge 2 ] && [ "$2" != "product" ]; then
      component_version "$2"
    else
      product_version
    fi
    ;;
  pi) read_key PI_VERSION ;;
  agent-browser) read_key AGENT_BROWSER_VERSION ;;
  agent-desktop) read_key AGENT_DESKTOP_VERSION ;;
  boxlite) read_key BOXLITE_VERSION ;;
  vdesktop-image-tag) read_key VDESKTOP_IMAGE_TAG ;;
  show) show ;;
  check)
    check_all
    show
    ;;
  sync)
    sync_manifests
    show
    ;;
  bump)
    [ $# -ge 2 ] || { usage; exit 2; }
    case "$2" in
      product) bump_product "${3:-patch}" ;;
      *) bump_component "$2" ;;
    esac
    ;;
  set)
    [ $# -eq 3 ] && [ "$2" = "product" ] || { usage; exit 2; }
    set_product "$3"
    ;;
  help | -h | --help) usage ;;
  *) usage; exit 2 ;;
esac
