# Build and Release

The repository has one build entry point: the root `Makefile` and `scripts/`. This file covers
prerequisites, build targets, artifacts, versioning, packaging, signing and the release checklist.
Configuration keys are listed in [CONFIGURATION.md](CONFIGURATION.md).

## 1. Prerequisites

| Tool | Version | Purpose |
| --- | --- | --- |
| Go | 1.26+ | `daemon` and `cli` require 1.26; `contracts/go` and `server` still support 1.21 |
| Node.js | 22.12+ | web and desktop; the desktop engine floor |
| npm | shipped with Node | dependencies and electron-builder |
| Docker | 24+ (optional) | local PostgreSQL, self-hosted instance, cross-platform builds |
| Xcode Command Line Tools | current (macOS desktop only) | `codesign`, `xcrun stapler`, `ditto` |

`make help` lists every target. Install dependencies once:

```bash
make web-install
make desktop-install
```

## 2. Targets

| Target | Purpose | Output |
| --- | --- | --- |
| `make version` | print and verify version consistency | - |
| `make build` | build the control plane and the `podgents` entry point (CLI + daemon) | `bin/podgents-controlplane`, `bin/podgents` |
| `make web-build` | build the web client | `web/dist/` |
| `make desktop-runtime` | build the daemon and prepare the desktop runtime | `desktop/runtime/` |
| `make desktop-dist` | package the desktop app for the current platform | `desktop/release/` |
| `make release` | build the self-hosted release artifacts (cross-platform, reuses `dist/cache`) | `dist/<controlplane version>/` |
| `make local-artifacts` | build single-platform install artifacts | `dist/artifacts-<version>/` |
| `make test` | contract, control plane, daemon, CLI, plus web and desktop when installed | - |
| `make clean` | remove build outputs and the desktop runtime | - |

Go builds also go through the same entry point:

```bash
GOOS=linux GOARCH=arm64 make build          # output in bin/
BIN_DIR=build/linux-arm64 make build        # custom output directory
make build && bin/podgents-controlplane version
make build && bin/podgents version --output json
```

`make build` does not build the web client. Run `make web-build` when the control plane must serve
pages, or use `scripts/release.sh` directly.

## 3. Versions

The root `versions.env` is the only version source. All artifacts share `PRODUCT_VERSION`; each has a
revision that increments only when that artifact changes. Bundled Pi and tool versions are pinned here
as well.

| Artifact | Shape | Example |
| --- | --- | --- |
| Control plane | `<PRODUCT_VERSION>.<REV>` | `0.1.2.3` |
| Web | `<PRODUCT_VERSION>.<REV>` | `0.1.2.5` |
| Daemon (with CLI) | `<PRODUCT_VERSION>.<REV>` | `0.1.2.4` |
| Desktop | `<PRODUCT_VERSION>-<REV>` | `0.1.2-3` |

Desktop must be semver: npm and electron-builder reject four-part versions, so the revision sits in the
prerelease position.

Bundled runtime versions (`PI_VERSION`, `AGENT_BROWSER_VERSION`, `AGENT_DESKTOP_VERSION`) and
optional virtual desktop versions (`BOXLITE_VERSION`, `VDESKTOP_IMAGE_TAG`) pin exact upstream or
OCI image versions and change independently of the component revisions.

```bash
make version                              # verify and print
./scripts/version.sh get web              # print one artifact version for scripts
./scripts/version.sh bump daemon          # increment the daemon revision and sync manifests
./scripts/version.sh bump product minor   # new release line: 0.1.2 -> 0.2.0, revisions reset
./scripts/version.sh set product 0.2.0
```

Versions are mirrored into `package.json`, `package-lock.json`, the self-hosted image tag and
`artifacts.*_version` in `controlplane.yaml`. `make version` fails on drift; `scripts/version.sh sync`
fixes it.

Go binaries receive the version through
`-ldflags "-X main.version=<text> -X main.commit=<COMMIT>"`; the control plane and daemon use their own
version. Desktop packaging writes the version into `package.json` and restores the workspace afterwards.

## 4. Artifacts

### 4.1 Go binaries

```text
bin/podgents-controlplane    control plane (REST + SSE + static web assets)
bin/podgents                 CLI + daemon (`podgents daemon ...`)
```

`server`, `cli` and `daemon` are separate Go modules; `contracts/go` is the shared contract module.
Build scripts run `go build` inside each module.

### 4.2 Release archives

`make release` produces (`controlplane.yaml` inside the archive uses relative `web` and `data/files`
paths so it can run from the unpacked directory):

```text
dist/<version>/
  podgents-<version>-<os>-<arch>.tar.gz        control plane + web assets + sample config + README/CHANGELOG
  podgents-agent-<version>-<os>-<arch>.tar.gz  single `podgents` (CLI + daemon)
  install-desktop.sh                           macOS installer
  update-desktop.sh                            repack and install the macOS app from the repository
  manifest.json                                install allowlist, sizes, sha256
  SHA256SUMS
```

Default build platforms: `linux/amd64 linux/arm64 darwin/amd64 darwin/arm64`. The install allowlist
defaults to `darwin/arm64 linux/amd64 linux/arm64` and must match
`server/internal/install.DefaultTargets`. `darwin/amd64` is a spare artifact and compile check; it is
not in the manifest.

### 4.3 Desktop

`make desktop-dist` or `scripts/package-desktop.sh` produces:

```text
desktop/release/
  PodGents-<version>-mac-arm64.dmg
  PodGents-<version>-mac-arm64.zip
  PodGents-<version>-win-x64.exe
  PodGents-<version>-linux-x86_64.AppImage
  build-info.json      version, commit, platform, signing/notarization status
  SHA256SUMS
  latest-mac.yml       only for signed and notarized macOS builds
```

macOS ships Apple silicon (arm64) only. Windows NSIS installers need wine; Linux AppImages build most
reliably on Linux.

```bash
# Windows x64 runtime on Linux/macOS (the installer still needs wine)
scripts/package-desktop.sh --platform win32 --arch x64 --out "dist/desktop/$(./scripts/version.sh get desktop)"

# macOS arm64
scripts/package-desktop.sh --platform darwin --arch arm64 --out "dist/desktop/$(./scripts/version.sh get desktop)"

# Linux x64
scripts/package-desktop.sh --platform linux --arch x64 --out "dist/desktop/$(./scripts/version.sh get desktop)"
```

`desktop/runtime/` and `desktop/.runtime-cache/` are never committed and hold one target platform at a
time. The bundled Pi, `agent-browser` and `agent-desktop` versions are pinned in `versions.env` and
ship with the desktop app independently of the PodGents version.

## 5. Variables

### 5.1 Build and release

| Variable | Default | Meaning |
| --- | --- | --- |
| `versions.env` | `versions.env` | read-only; change versions through `scripts/version.sh` |
| `COMMIT` | `git rev-parse --short HEAD` | commit baked into binaries |
| `GO` | `go` | Go executable |
| `BIN_DIR` | `bin` | `make build` output directory |
| `GOOS` / `GOARCH` | current platform | Go cross-compilation target |
| `BUILD_PLATFORMS` | `linux/amd64 linux/arm64 darwin/amd64 darwin/arm64` | platforms built by `scripts/release.sh` |
| `INSTALL_TARGETS` | `darwin/arm64 linux/amd64 linux/arm64` | install allowlist; must match the server |
| `MIN_DAEMON_VERSION` | current daemon version | minimum daemon version written into `manifest.json` |
| `REBUILD` | `0` | `make release REBUILD=1` ignores `dist/cache` |
| `PODGENTS_DESKTOP_PLATFORM` | current platform | `darwin`, `linux`, `win32` |
| `PODGENTS_DESKTOP_ARCH` | current architecture | `arm64`, `x64` |
| `PODGENTS_DESKTOP_OUT` | empty | copy desktop artifacts here |
| `PODGENTS_DESKTOP_DAEMON` | built automatically | prebuilt daemon path |
| `PODGENTS_DESKTOP_SERVER_URL` | empty | instance URL written into the installer |
| `PODGENTS_DESKTOP_UPDATE_URL` | GitHub Releases | update feed written into `app-update.yml` |
| `CSC_NAME` | auto-detected | macOS signing identity |
| `APPLE_ID` / `APPLE_APP_SPECIFIC_PASSWORD` / `APPLE_TEAM_ID` | empty | Apple ID notarization credentials |
| `APPLE_API_KEY` / `APPLE_API_KEY_ID` / `APPLE_API_ISSUER` | empty | API key notarization credentials |

### 5.2 Docker image

| Argument | Default | Meaning |
| --- | --- | --- |
| `CONTROLPLANE_VERSION` | `versions.env` | control-plane binary version in the image |
| `DAEMON_VERSION` | `versions.env` | daemon and CLI binary version in the image |
| `COMMIT` | `unknown` | build commit |
| `GOPROXY` | Go default | module proxy for build machines without access to `proxy.golang.org` |

The bundled Pi version is read from `PI_VERSION` in the root `versions.env` and is shared with the
desktop-bundled Pi.

```bash
docker build \
  --build-arg CONTROLPLANE_VERSION="$(./scripts/version.sh get controlplane)" \
  --build-arg DAEMON_VERSION="$(./scripts/version.sh get daemon)" \
  -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .
```

The optional isolated Linux virtual desktop image is defined in `deploy/vdesktop/Dockerfile` and
tagged with `VDESKTOP_IMAGE_TAG`:

```bash
docker build \
  -f deploy/vdesktop/Dockerfile \
  --build-arg AGENT_DESKTOP_VERSION="$(./scripts/version.sh agent-desktop)" \
  --build-arg AGENT_BROWSER_VERSION="$(./scripts/version.sh agent-browser)" \
  -t "ghcr.io/podgents/podgents-vdesktop:$(./scripts/version.sh vdesktop-image-tag)" .
```

### 5.3 Frontend and desktop development

| Variable | Default | Meaning |
| --- | --- | --- |
| `PODGENTS_API_TARGET` | `http://127.0.0.1:8080` | Vite dev proxy target |
| `VITE_PODGENTS_API_BASE` | empty (same origin) | API base at build time |
| `VITE_PODGENTS_WORKSPACE_ID` / `VITE_PODGENTS_TOKEN` | empty | debug session for the development baseline page |
| `PODGENTS_DESKTOP_SERVER_URL` | empty | instance opened on desktop launch |
| `PODGENTS_DESKTOP_UPDATE_URL` | empty | runtime update feed override |

## 6. Release checklist

1. Bump only the artifacts that changed and add a `CHANGELOG.md` section for each
   (`## [<version>] - YYYY-MM-DD — <component>`). `make release` verifies that every bumped version has
   a section.
2. Run the checks:

```bash
make test
make build
./bin/podgents-controlplane version
./bin/podgents version --output json
```

3. Build artifacts: `make release` (add `REBUILD=1` to ignore the cache). The install allowlist is
   defined by `server/internal/install.DefaultTargets`; change both sides together.
4. Tag: `git tag -a "v$(./scripts/version.sh get controlplane)" -m "PodGents $(./scripts/version.sh get controlplane)"`.
5. Upload control-plane and desktop artifacts plus checksums to GitHub Releases or a static directory.
   For automated releases from GitHub Actions, run the **Release** workflow (`.github/workflows/release.yml`)
   via **Actions → Release → Run workflow**: it builds the server/agent archives and cross-platform
   desktop installers, pushes multi-arch control-plane (`ghcr.io/<owner>/podgents`, `podgents/podgents`)
   and virtual desktop (`ghcr.io/<owner>/podgents-vdesktop`, `podgents/podgents-vdesktop`, controlled by
   `publish_vdesktop` and tagged with `VDESKTOP_IMAGE_TAG`) container images to GHCR and Docker Hub
   (Docker Hub requires `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` secrets; optional repository overrides
   `DOCKERHUB_REPOSITORY` and `DOCKERHUB_VDESKTOP_REPOSITORY`), and creates the `v<controlplane_version>`
   GitHub Release with unified `SHA256SUMS`.
6. Verify from the public URL, not from local files:

```bash
BASE=https://github.com/podgents/podgents/releases/download/v$(./scripts/version.sh get controlplane)
curl -fsSL "$BASE/manifest.json" | jq -e '.version'
curl -fsSL "$BASE/SHA256SUMS"
curl -fsSL "$BASE/install-desktop.sh" | head -1
```

7. Install once on a clean machine and confirm `/api/v1/meta` reports the control-plane version and
   that sign-in and upgrades work.

Self-hosted instances pin artifacts explicitly. `artifacts.version` (daemon artifacts) must equal
`manifest.json` and the version embedded in the daemon binary; `controlplane_version`, `web_version`
and `desktop_version` are checked against the manifest and fail closed on mismatch
(`artifact_manifest_component_mismatch`). Only a daemon version change triggers machine upgrades.

```yaml
artifacts:
  version: "0.1.2.4"                 # daemon artifacts; latest is not accepted
  controlplane_version: "0.1.2.3"
  web_version: "0.1.2.5"
  desktop_version: "0.1.2-2"
  min_daemon_version: "0.1.0.0"
  targets: [darwin/arm64, linux/amd64, linux/arm64]
  local_dir: "/srv/podgents/artifacts"   # or github_repo + github_token_env
```

### macOS distribution

All four steps are required:

1. `Developer ID Application` signature (`CSC_NAME`, certificate in the build keychain);
2. hardened runtime (`desktop/electron-builder.config.cjs` enables it);
3. notarization (`APPLE_ID` + app-specific password + team ID, or an API key);
4. stapled ticket (electron-builder staples after notarization).

```bash
export CSC_NAME="Developer ID Application: <name> (<TEAMID>)"
export APPLE_ID="<apple-id>"
export APPLE_APP_SPECIFIC_PASSWORD="<app-specific-password>"
export APPLE_TEAM_ID="<team-id>"

scripts/package-desktop.sh --platform darwin --arch arm64 \
  --out "dist/desktop/$(./scripts/version.sh get desktop)" --require-signature
```

`--require-signature` exits non-zero when signing or notarization fails, so a broken build cannot look
successful.

Verify:

```bash
cd desktop/release
shasum -a 256 -c SHA256SUMS
ditto -xk "PodGents-$(./scripts/version.sh get desktop)-mac-arm64.zip" /tmp/podgents-check
codesign --verify --deep --strict /tmp/podgents-check/PodGents.app
codesign -dv --verbose=4 /tmp/podgents-check/PodGents.app
xcrun stapler validate /tmp/podgents-check/PodGents.app
spctl --assess --type execute --verbose=4 /tmp/podgents-check/PodGents.app
```

Upload `latest-mac.yml` and `.blockmap` only after all checks pass.

Without a Developer ID the build still completes, but `desktop/scripts/package.mjs` marks
`build-info.json` with `distributable=false`, omits `app-update.yml`, removes `latest*.yml` and
`.blockmap`, and writes an `UNSIGNED` marker. Such builds are installed with `scripts/install-desktop.sh`
(which verifies sha256, installs into `/Applications` or `~/Applications`, and clears quarantine).
The app's update check reads `desktop_version` from `/api/v1/meta`; when a newer version exists and the
repository is still on the machine, it runs `scripts/update-desktop.sh` in the background to fetch,
package, install and relaunch.

## 7. Rollback

- **Control plane**: keep the previous image and artifact directory; switch `PODGENTS_IMAGE` back and
  run `scripts/self-hosted.sh up`. Migrations only move forward; restore the pre-release backup instead
  of running `migrate down` in production.
- **Daemon**: keep the previous `manifest.json` and `podgents-agent-*`. Switch `artifacts.version` and
  the artifacts back together; already upgraded machines must be reinstalled with the old version
  (a version number rollback is not pushed automatically).
- **Desktop**: switch the `latest*.yml` and installers in the feed back. Installed newer versions do not
  downgrade automatically; macOS users rerun
  `scripts/install-desktop.sh --version <previous>`.

When a release fails, check service health and migration status first, then choose the rollback scope;
never roll back schema and binaries at the same time.

## 8. Cleanup

`make clean` removes `bin/`, `dist/`, `web/dist/`, `desktop/dist/`, `desktop/release/`,
`desktop/runtime/` and `desktop/.runtime-cache/`. Go and npm caches live outside the repository and are
not touched.
