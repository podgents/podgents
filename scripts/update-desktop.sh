#!/usr/bin/env bash
# Rebuilds and reinstalls the macOS desktop app from this checkout.
#
# The app runs this script for its own "check for updates" flow on unsigned builds, and users can run it
# from a terminal. Every phase prints a `##step <name>` marker so a caller can follow progress;
# the install phase quits the running app, replaces the bundle and relaunches it. The version may
# be unchanged when only code moved, so the install always runs instead of comparing versions.
#
# Usage:
#   scripts/update-desktop.sh
#   scripts/update-desktop.sh --arch arm64 --server-url https://podgents.example.com
#   scripts/update-desktop.sh --no-pull
set -euo pipefail

usage() {
  awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
}

ROOT=$(cd "$(dirname "$0")/.." && pwd)

# Packaging is only a step of installing: build into a scratch directory so the checkout keeps
# no second PodGents.app that Spotlight would list next to the installed one.
BUILD_DIR=$(mktemp -d "${TMPDIR:-/tmp}/podgents-desktop-build.XXXXXX")
cleanup() { rm -rf "$BUILD_DIR"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export PODGENTS_DESKTOP_BUILD_DIR="$BUILD_DIR"

# An app started from Finder inherits launchd's bare PATH; add the usual tool locations so
# node, npm and go resolve the same way they do in a terminal.
for dir in /opt/homebrew/bin /usr/local/bin "$HOME/.local/bin" /usr/local/go/bin \
  "${VOLTA_HOME:-$HOME/.volta}/bin" "$HOME/.local/share/fnm/aliases/default/bin" "$HOME/.asdf/shims"; do
  case ":$PATH:" in
    *":$dir:"*) ;;
    *) if [ -d "$dir" ]; then PATH="$dir:$PATH"; fi ;;
  esac
done
# Node managed by nvm is not on any shared path; use the newest installed version.
NVM_ROOT="${NVM_DIR:-$HOME/.nvm}/versions/node"
if ! command -v node >/dev/null 2>&1 && [ -d "$NVM_ROOT" ]; then
  NODE_LATEST=$(cd "$NVM_ROOT" && ls -1 | sed -E 's/^v//' | sort -t. -k1,1n -k2,2n -k3,3n | tail -1)
  if [ -n "$NODE_LATEST" ] && [ -x "$NVM_ROOT/v$NODE_LATEST/bin/node" ]; then
    PATH="$NVM_ROOT/v$NODE_LATEST/bin:$PATH"
  fi
fi
export PATH
ARCH=${PODGENTS_DESKTOP_ARCH:-}
SERVER_URL=${PODGENTS_DESKTOP_SERVER_URL:-}
PULL=1

while [ $# -gt 0 ]; do
  case "$1" in
    --arch) ARCH=${2:-}; shift 2 ;;
    --server-url) SERVER_URL=${2:-}; shift 2 ;;
    --no-pull) PULL=0; shift ;;
    -h | --help) usage; exit 0 ;;
    *) printf 'unknown argument: %s\n' "$1" >&2; exit 2 ;;
  esac
done

[ "$(uname -s)" = "Darwin" ] || { printf 'this updater supports macOS only\n' >&2; exit 2; }

if [ -z "$ARCH" ]; then
  case "$(uname -m)" in
    arm64) ARCH=arm64 ;;
    x86_64) ARCH=x64 ;;
    *) printf 'unsupported host arch: %s\n' "$(uname -m)" >&2; exit 2 ;;
  esac
fi

step() { printf '##step %s\n' "$1"; }

if [ "$PULL" = "1" ]; then
  step pull
  if git -C "$ROOT" symbolic-ref -q HEAD >/dev/null &&
    git -C "$ROOT" rev-parse --abbrev-ref --symbolic-full-name "@{u}" >/dev/null 2>&1; then
    git -C "$ROOT" pull --ff-only
  else
    # Detached or branchless checkouts have nothing to pull; move them to origin/main instead.
    git -C "$ROOT" fetch origin main
    git -C "$ROOT" merge --ff-only FETCH_HEAD
  fi
fi

VERSION=$("$ROOT/scripts/version.sh" get desktop)

step deps
(cd "$ROOT/desktop" && npm ci --no-audit --no-fund)

step build
if [ -n "$SERVER_URL" ]; then
  PODGENTS_DESKTOP_SERVER_URL="$SERVER_URL" "$ROOT/scripts/package-desktop.sh" --platform darwin --arch "$ARCH"
else
  "$ROOT/scripts/package-desktop.sh" --platform darwin --arch "$ARCH"
fi

step install
# The rebuild is the reason to install: a version that did not change still replaces the app.
PODGENTS_DESKTOP_FORCE_INSTALL=1 \
  "$ROOT/scripts/install-desktop.sh" --feed "$BUILD_DIR" --version "$VERSION"

step done
