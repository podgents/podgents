# 构建与发布

仓库只有一个构建入口：根目录 `Makefile` 与 `scripts/`。本文件说明前置条件、构建目标、产物、
版本与发布流程；全部配置项见 [`CONFIGURATION.zh-CN.md`](CONFIGURATION.zh-CN.md)，自部署安装与升级见
[`SELF-HOSTING.zh-CN.md`](SELF-HOSTING.zh-CN.md)。

## 1. 前置

| 工具 | 版本 | 用途 |
| --- | --- | --- |
| Go | 1.26+ | `daemon`、`cli` 的 `go.mod` 要求 1.26；`contracts/go`、`server` 仍兼容 1.21 |
| Node.js | 22.12+ | Web 与桌面端；`desktop` 的引擎下限 |
| npm | 随 Node | 依赖安装与 electron-builder |
| Docker | 24+（可选） | 本地 PostgreSQL、自部署实例、跨平台构建环境 |
| Xcode Command Line Tools | 最新（仅 macOS 桌面端） | `codesign`、`xcrun stapler`、`ditto` |

`make help` 列出全部目标。第一次构建前安装依赖：

```bash
make web-install
make desktop-install
```

## 2. 常用目标

| 目标 | 作用 | 产物 |
| --- | --- | --- |
| `make version` | 打印版本、提交，并校验各清单一致 | 无 |
| `make build` | 校验版本并构建控制端与统一入口 `podgents`（含 Daemon） | `bin/podgents-controlplane`、`bin/podgents` |
| `make web-build` | 构建 Web 客户端 | `web/dist/` |
| `make desktop-runtime` | 构建 Daemon 并准备桌面端内置运行时 | `desktop/runtime/` |
| `make desktop-dist` | 打包当前平台的桌面安装包 | `desktop/release/` |
| `make release` | 构建自部署发行包（跨平台，未变更的产物复用 `dist/cache`） | `dist/<controlplane 版本>/` |
| `make local-artifacts` | 构建本机单平台安装制品 | `dist/artifacts-<version>/` |
| `make test` | 契约、控制端、Daemon、CLI，以及已安装依赖的前端/桌面端测试 | 无 |
| `make clean` | 删除构建产物与桌面端运行时 | 无 |

手工构建 Go 二进制也走同一入口：

```bash
GOOS=linux GOARCH=arm64 make build          # 输出到 bin/
BIN_DIR=build/linux-arm64 make build        # 指定输出目录
make build && bin/podgents-controlplane version
make build && bin/podgents version --output json
```

`make build` 不构建 Web；控制端需要页面时执行 `make web-build`，或直接用 `scripts/release.sh`。

## 3. 版本

仓库根 `versions.env` 是唯一事实源：所有产物共用 `PRODUCT_VERSION` 这条发布线，各自再带一个
只在自己有改动时才递增的 revision；内置 Pi 与随包工具的版本也在这里固定：

| 产物 | 版本形态 | 示例 |
| --- | --- | --- |
| 控制端 | `<PRODUCT_VERSION>.<REV>` | `0.1.2.3` |
| Web | `<PRODUCT_VERSION>.<REV>` | `0.1.2.5` |
| Daemon（含 CLI） | `<PRODUCT_VERSION>.<REV>` | `0.1.2.4` |
| 桌面端 | `<PRODUCT_VERSION>-<REV>` | `0.1.2-3` |

桌面端必须是 semver：npm 与 electron-builder 不接受四段号，所以 revision 放在预发布位。

内置运行时（`PI_VERSION`、`AGENT_BROWSER_VERSION`、`AGENT_DESKTOP_VERSION`）与可选虚拟桌面版本
（`BOXLITE_VERSION`、`VDESKTOP_IMAGE_TAG`）记录上游包或 OCI 镜像的固定版本，与组件 revision 分开维护。

```bash
make version                          # 校验并打印
./scripts/version.sh get web          # 只输出某个产物版本，供脚本使用
./scripts/version.sh bump daemon      # 只递增 Daemon revision，并同步清单与示例镜像 tag
./scripts/version.sh bump product minor   # 换发布线：0.1.2 -> 0.2.0，revision 归零
./scripts/version.sh set product 0.2.0
```

版本会镜像到 `package.json`、`package-lock.json`、自部署示例镜像 tag 与 `controlplane.yaml` 的
`artifacts.*_version`；源码提交后必须一致，`make version` 不一致会直接失败，
`scripts/version.sh sync` 会一起修正。

Go 二进制的版本通过 `-ldflags "-X main.version=<版本文本> -X main.commit=<COMMIT>"` 注入，控制端与
Daemon 各自取自己的版本；桌面端由 `desktop/scripts/package.mjs` 在打包期间写入 `package.json`，
打包结束恢复工作区。

## 4. 产物

### 4.1 Go 二进制

```text
bin/podgents-controlplane    控制端（REST + SSE + Web 静态文件）
bin/podgents                 CLI + Daemon（`podgents daemon …`）
```

`server`、`cli`、`daemon` 是独立 Go 模块；`contracts/go` 是共享契约模块。构建脚本在各自模块目录内执行
`go build`，不依赖根目录的 `go.mod`。

### 4.2 发行包

`make release` 生成（控制端包内的 `controlplane.yaml` 使用 `web` 与 `data/files` 相对路径，
在解包目录可直接启动）：

```text
dist/<version>/
  podgents-<version>-<os>-<arch>.tar.gz        控制端 + Web 产物 + 配置样例 + README/CHANGELOG
  podgents-agent-<version>-<os>-<arch>.tar.gz  单个 `podgents`（CLI + Daemon）
  install-desktop.sh                          macOS 安装脚本
  update-desktop.sh                           从仓库重新打包并安装 macOS 桌面端
  manifest.json                               安装 allowlist、size、sha256
  SHA256SUMS
```

构建平台默认 `linux/amd64 linux/arm64 darwin/amd64 darwin/arm64`；安装 allowlist 默认
`darwin/arm64 linux/amd64 linux/arm64`，必须与 `server/internal/install.DefaultTargets` 保持一致。
`darwin/amd64` 只作为备用产物与编译检查，不进入清单。

### 4.3 桌面端

`make desktop-dist` 或 `scripts/package-desktop.sh` 按平台构建：

```text
desktop/release/
  PodGents-<version>-mac-arm64.dmg
  PodGents-<version>-mac-arm64.zip
  PodGents-<version>-win-x64.exe
  PodGents-<version>-linux-x86_64.AppImage
  build-info.json      版本、提交、平台、签名/公证状态
  SHA256SUMS
  latest-mac.yml      仅已签名并公证的 macOS 构建保留
```

macOS 只构建 Apple 芯片（arm64）。Windows 的 NSIS 安装包需要 wine；Linux AppImage 在 Linux 上构建最稳妥。
跨平台准备运行时的命令：

```bash
# Windows x64（在 Linux/macOS 上准备运行时；出安装包仍需 wine）
scripts/package-desktop.sh --platform win32 --arch x64 --out "dist/desktop/$(./scripts/version.sh get desktop)"

# macOS arm64
scripts/package-desktop.sh --platform darwin --arch arm64 --out "dist/desktop/$(./scripts/version.sh get desktop)"

# Linux x64
scripts/package-desktop.sh --platform linux --arch x64 --out "dist/desktop/$(./scripts/version.sh get desktop)"
```

`desktop/runtime/` 与 `desktop/.runtime-cache/` 不进仓库，同一个目录只能放一个目标平台。
内置 Pi、`agent-browser` 与 `agent-desktop` 的版本都在仓库根 `versions.env` 固定（Pi 与服务端镜像共享），
随桌面端发版一起升级，与 PodGents 版本分开。

## 5. 变量

### 5.1 构建与发布

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `versions.env` | `versions.env` 文件 | 只读；需要改版本时用 `scripts/version.sh` |
| `COMMIT` | `git rev-parse --short HEAD` | 注入二进制的提交号 |
| `GO` | `go` | Go 可执行文件 |
| `BIN_DIR` | `bin` | `make build` 的输出目录 |
| `GOOS` / `GOARCH` | 当前平台 | Go 交叉构建目标 |
| `BUILD_PLATFORMS` | `linux/amd64 linux/arm64 darwin/amd64 darwin/arm64` | `scripts/release.sh` 构建的平台 |
| `INSTALL_TARGETS` | `darwin/arm64 linux/amd64 linux/arm64` | 安装 allowlist，必须与服务端一致 |
| `MIN_DAEMON_VERSION` | 当前 Daemon 版本 | 写入 `manifest.json` 的最低 Daemon 版本 |
| `REBUILD` | `0` | `make release REBUILD=1` 忽略 `dist/cache`，强制重编所有产物 |
| `PODGENTS_DESKTOP_PLATFORM` | 当前平台 | 桌面端目标：`darwin`、`linux`、`win32` |
| `PODGENTS_DESKTOP_ARCH` | 当前架构 | 桌面端目标：`arm64`、`x64` |
| `PODGENTS_DESKTOP_OUT` | 空 | 复制桌面产物的目录 |
| `PODGENTS_DESKTOP_DAEMON` | 自动构建 | 预构建的 Daemon 路径 |
| `PODGENTS_DESKTOP_SERVER_URL` | 空 | 写入安装包的实例地址 |
| `PODGENTS_DESKTOP_UPDATE_URL` | GitHub Releases | 写入 `app-update.yml` 的更新源 |
| `CSC_NAME` | 自动发现 | macOS 签名身份 |
| `APPLE_ID` / `APPLE_APP_SPECIFIC_PASSWORD` / `APPLE_TEAM_ID` | 空 | Apple ID 公证凭据 |
| `APPLE_API_KEY` / `APPLE_API_KEY_ID` / `APPLE_API_ISSUER` | 空 | API key 公证凭据 |

### 5.2 Docker 镜像

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `CONTROLPLANE_VERSION` | `versions.env` | 镜像内控制端二进制版本 |
| `DAEMON_VERSION` | `versions.env` | 镜像内 Daemon 与 CLI 二进制版本 |
| `COMMIT` | `unknown` | 构建提交号 |
| `GOPROXY` | Go 自身默认值 | 拉取 Go 模块的代理；构建机访问不了 `proxy.golang.org` 时指定 |

镜像内置的 Pi 版本直接读取仓库根目录 `versions.env` 的 `PI_VERSION`，与桌面端内置 Pi 共用同一固定版本。

```bash
docker build \
  --build-arg CONTROLPLANE_VERSION="$(./scripts/version.sh get controlplane)" \
  --build-arg DAEMON_VERSION="$(./scripts/version.sh get daemon)" \
  -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .
```

可选隔离 Linux 虚拟桌面镜像位于 `deploy/vdesktop/Dockerfile`，tag 读取 `VDESKTOP_IMAGE_TAG`：

```bash
docker build \
  -f deploy/vdesktop/Dockerfile \
  --build-arg AGENT_DESKTOP_VERSION="$(./scripts/version.sh agent-desktop)" \
  --build-arg AGENT_BROWSER_VERSION="$(./scripts/version.sh agent-browser)" \
  -t "ghcr.io/podgents/podgents-vdesktop:$(./scripts/version.sh vdesktop-image-tag)" .
```

### 5.3 前端与桌面开发

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `PODGENTS_API_TARGET` | `http://127.0.0.1:8080` | Vite 开发代理的控制端地址 |
| `VITE_PODGENTS_API_BASE` | 空（同源） | Web 构建期 API 地址 |
| `VITE_PODGENTS_WORKSPACE_ID` / `VITE_PODGENTS_TOKEN` | 空 | 仅开发基线页的调试会话 |
| `PODGENTS_DESKTOP_SERVER_URL` | 空 | 桌面端启动时直接打开的实例 |
| `PODGENTS_DESKTOP_UPDATE_URL` | 空 | 桌面端运行时覆盖更新源 |

## 6. 发布清单

1. 只递增改动过的产物，并在 `CHANGELOG.md` 为每个被 bump 的版本新增小节
   （`## [<版本>] - YYYY-MM-DD — <组件名>`）。`make release` 会校验每个被 bump 的版本都有小节。
2. 运行检查：

```bash
make test
make build
./bin/podgents-controlplane version
./bin/podgents version --output json
```

3. 构建产物：`make release`（加 `REBUILD=1` 忽略缓存）。安装 allowlist 由
   `server/internal/install.DefaultTargets` 定义，修改时两边同时改。
4. 打 tag：`git tag -a "v$(./scripts/version.sh get controlplane)" -m "PodGents $(./scripts/version.sh get controlplane)"`。
5. 把控制端与桌面端产物及校验文件上传到 GitHub Releases 或静态目录。
   如需通过 GitHub Actions 发版，可在 **Actions → Release → Run workflow** 手动触发
   `.github/workflows/release.yml`：工作流会自动构建服务端/Agent 压缩包与多平台桌面端安装包，
   将控制端（`ghcr.io/<owner>/podgents`、`podgents/podgents`）和虚拟桌面
   （`ghcr.io/<owner>/podgents-vdesktop`、`podgents/podgents-vdesktop`，受 `publish_vdesktop` 控制、
   按 `VDESKTOP_IMAGE_TAG` 打标）的多架构容器镜像推送到 GHCR 和 Docker Hub（Docker Hub 需配置
   `DOCKERHUB_USERNAME` 与 `DOCKERHUB_TOKEN` Secrets，可选通过 `DOCKERHUB_REPOSITORY` 与
   `DOCKERHUB_VDESKTOP_REPOSITORY` 覆盖仓库名），并创建 `v<controlplane_version>` 的 GitHub Release
   及统一的 `SHA256SUMS`。
6. 从公网地址校验，不信任本地文件：

```bash
BASE=https://github.com/podgents/podgents/releases/download/v$(./scripts/version.sh get controlplane)
curl -fsSL "$BASE/manifest.json" | jq -e '.version'
curl -fsSL "$BASE/SHA256SUMS"
curl -fsSL "$BASE/install-desktop.sh" | head -1
```

7. 在干净机器上安装一次，确认 `/api/v1/meta` 返回控制端版本，且登录与升级路径可用。

自部署实例显式固定制品版本。`artifacts.version`（Daemon 制品）必须等于 `manifest.json` 与
Daemon 二进制内嵌的版本；`controlplane_version`、`web_version` 与 `desktop_version` 会与清单比对，
不一致时失败关闭（`artifact_manifest_component_mismatch`）。只有 Daemon 版本变化才会触发机器升级。

```yaml
artifacts:
  version: "0.1.2.4"                 # Daemon 制品版本；不接受 latest
  controlplane_version: "0.1.2.3"
  web_version: "0.1.2.5"
  desktop_version: "0.1.2-2"
  min_daemon_version: "0.1.0.0"
  targets: [darwin/arm64, linux/amd64, linux/arm64]
  local_dir: "/srv/podgents/artifacts"   # 或 github_repo + github_token_env
```

### macOS 分发

四件事缺一不可：

1. `Developer ID Application` 签名（`CSC_NAME`，证书在构建机钥匙串）；
2. hardened runtime（`desktop/electron-builder.config.cjs` 已开启）；
3. 公证（`APPLE_ID` + App 专用密码 + team ID，或 API key）；
4. staple 票据（electron-builder 在公证后自动 stapler）。

```bash
export CSC_NAME="Developer ID Application: <名称> (<TEAMID>)"
export APPLE_ID="<apple-id>"
export APPLE_APP_SPECIFIC_PASSWORD="<app-specific-password>"
export APPLE_TEAM_ID="<team-id>"

scripts/package-desktop.sh --platform darwin --arch arm64 \
  --out "dist/desktop/$(./scripts/version.sh get desktop)" --require-signature
```

`--require-signature` 在签名或公证失败时非零退出，不会产出“看起来成功”的包。

校验：

```bash
cd desktop/release
shasum -a 256 -c SHA256SUMS
ditto -xk "PodGents-$(./scripts/version.sh get desktop)-mac-arm64.zip" /tmp/podgents-check
codesign --verify --deep --strict /tmp/podgents-check/PodGents.app
codesign -dv --verbose=4 /tmp/podgents-check/PodGents.app
xcrun stapler validate /tmp/podgents-check/PodGents.app
spctl --assess --type execute --verbose=4 /tmp/podgents-check/PodGents.app
```

全部检查通过后再上传 `latest-mac.yml` 与 `.blockmap`。

没有 Developer ID 时构建仍可完成，但 `desktop/scripts/package.mjs` 会把 `build-info.json` 标记为
`distributable=false`，不写 `app-update.yml`，删除 `latest*.yml` 与 `.blockmap`，并写出 `UNSIGNED`
标记。这类构建用 `scripts/install-desktop.sh` 安装（校验 sha256、安装到 `/Applications` 或
`~/Applications`、清除 quarantine）。应用的更新检查读取 `/api/v1/meta` 的 `desktop_version`；
有新版本且仓库仍在本机时，后台执行 `scripts/update-desktop.sh` 完成拉取、打包、安装与重启。

## 7. 回滚

- **控制端**：保留上一个镜像与制品目录；把 `PODGENTS_IMAGE` 切回并执行 `scripts/self-hosted.sh up`。
  迁移只向前；生产回退数据时恢复发布前备份，不要执行 `migrate down`。
- **Daemon**：保留上一个 `manifest.json` 与 `podgents-agent-*`。把 `artifacts.version` 与制品一起
  切回；已经升级的机器需要重新安装旧版本（版本号回退不会被自动推送）。
- **桌面端**：把 feed 里的 `latest*.yml` 与安装包切回。已安装的新版本不会自动降级；macOS 用户
  重新执行 `scripts/install-desktop.sh --version <上一版本>`。

发布失败时先确认服务健康与迁移状态，再决定回滚范围；不要同时回滚数据库结构与二进制。

## 8. 清理

`make clean` 删除 `bin/`、`dist/`、`web/dist/`、`desktop/dist/`、`desktop/release/`、
`desktop/runtime/` 与 `desktop/.runtime-cache/`。Go 与 npm 缓存不在仓库内，不会被清理。
