#!/bin/sh
# PodGents one-command installer (served by the control plane at /install.sh; contains no secrets).
#
# Usage (the generated command supplies the arguments):
#   curl -fsSL https://<control-plane>/install.sh | sh -s -- \
#     --server https://<control-plane> --workspace <workspace-id> --token <connect-token>
#
# Language: human prompts support Simplified Chinese and English. --lang wins, then PODGENTS_LANG,
# LC_ALL, LC_MESSAGES and LANG; the default is English and unknown values fall back to English.
# Command names, flags, exit codes, reason codes, raw log lines and paths are never translated.
#
# This script detects the platform and existing install, fetches the pinned manifest, verifies it,
# installs podgents, installs/starts the background service, registers the workspace with a
# one-time token and reports progress. Exit 0 means installed and the service stays running; it
# does not mean the control plane has seen a heartbeat (machine_state=online is authoritative).
#
# Exit codes:
#   10 unsupported OS/arch   11 manifest fetch/verify failed   12 artifact integrity failed
#   13 install write failed   14 credential/registration unavailable   15 service install/start failed
#
# Safety: set -eu, umask 077 and trap cleanup for temp files; never eval remote content, edit shell
# rc files, delete user files or kill unrelated processes; never echo the token (it only appears in curl args).
set -eu
umask 077

SERVER=""
WORKSPACE=""
TOKEN=""
REQUESTED_VERSION=""
REQUESTED_LANG=""
SUPPORTED="darwin/arm64 linux/amd64 linux/arm64"

usage() {
  cat >&2 <<'USAGE'
usage: install.sh --server <url> --workspace <workspace-id> --token <connect-token> [--version <version>] [--lang zh|en]
USAGE
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --server) SERVER="${2:-}"; shift 2 ;;
    --workspace) WORKSPACE="${2:-}"; shift 2 ;;
    --token) TOKEN="${2:-}"; shift 2 ;;
    --version) REQUESTED_VERSION="${2:-}"; shift 2 ;;
    --lang) REQUESTED_LANG="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "install.sh: unknown option: $1" >&2; usage; exit 2 ;;
  esac
done

if [ -z "$SERVER" ] || [ -z "$WORKSPACE" ] || [ -z "$TOKEN" ]; then
  usage
  exit 2
fi
SERVER="${SERVER%/}"

# The systemd user manager needs XDG_RUNTIME_DIR. Non-login contexts (CI, cloud-init, sudo -u)
# leave it unset and bare `systemctl --user` reports "Failed to connect to bus". Apply the same
# fallback as the CLI so a valid service is not reported as failed for a missing variable.
if [ "$(uname -s)" = "Linux" ] && [ -z "${XDG_RUNTIME_DIR:-}" ]; then
  runtime_dir="/run/user/$(id -u)"
  if [ -d "$runtime_dir" ]; then
    export XDG_RUNTIME_DIR="$runtime_dir"
    if [ -z "${DBUS_SESSION_BUS_ADDRESS:-}" ] && [ -S "$runtime_dir/bus" ]; then
      export DBUS_SESSION_BUS_ADDRESS="unix:path=$runtime_dir/bus"
    fi
  fi
fi

TMP=""
MANIFEST_ERROR=""
SYSTEM_MODE=0
SYSTEM_UNIT="/etc/systemd/system/podgents-daemon.service"
cleanup() {
  if [ -n "$TMP" ] && [ -d "$TMP" ]; then rm -rf "$TMP"; fi
}
trap cleanup EXIT INT TERM HUP

say() { printf '%s\n' "$*" >&2; }

# --- Language and copy ---------------------------------------------------------
# Only human prompts are localized; command names, flags, exit codes, reason codes, paths and
# raw log lines stay unchanged. Language precedence matches the CLI: --lang, PODGENTS_LANG,
# LC_ALL, LC_MESSAGES, LANG, then English. Only the primary tag is used; unknown values fall back to English.
LANG_CODE="en"

resolve_language() {
  candidate="$1"
  if [ -z "$candidate" ]; then
    candidate="${PODGENTS_LANG:-}"
    [ -n "$candidate" ] || candidate="${LC_ALL:-}"
    [ -n "$candidate" ] || candidate="${LC_MESSAGES:-}"
    [ -n "$candidate" ] || candidate="${LANG:-}"
  fi
  base="$(printf '%s' "$candidate" | tr 'A-Z' 'a-z' | cut -d. -f1 | cut -d_ -f1)"
  case "$base" in
    zh|zh-cn) LANG_CODE="zh" ;;
    *) LANG_CODE="en" ;;
  esac
}

# bi <zh> <en> [printf args...]: print one complete sentence in the current language, English by default.
bi() {
  zh_text="$1"
  en_text="$2"
  shift 2
  if [ "$LANG_CODE" = "zh" ]; then
    printf "$zh_text" "$@"
  else
    printf "$en_text" "$@"
  fi
}

# msg <key> [printf args...]: resolve copy by stable key; a missing key never prints the raw key.
msg() {
  msg_key="$1"
  shift
  case "$msg_key" in
    step.intro) bi '开始安装 PodGents，共 %s 个步骤。' 'Installing PodGents in %s steps.' "$@" ;;
    step.env) bi '检查本机环境' 'Checking this machine' "$@" ;;
    step.manifest) bi '读取安装清单' 'Reading the install manifest' "$@" ;;
    step.download) bi '下载并校验安装包' 'Downloading and verifying the package' "$@" ;;
    step.install) bi '安装 podgents' 'Installing podgents' "$@" ;;
    step.service) bi '配置后台服务' 'Configuring the background service' "$@" ;;
    step.enroll) bi '登记到工作空间' 'Registering this machine' "$@" ;;
    step.start) bi '启动并确认' 'Starting and verifying' "$@" ;;
    step.system_service) bi '更新系统服务' 'Updating the system service' "$@" ;;
    step.reuse) bi '沿用既有登记' 'Reusing the existing registration' "$@" ;;
    step.confirm) bi '确认服务状态' 'Confirming service state' "$@" ;;
    step.done) bi '完成' 'done' "$@" ;;
    step.done_in) bi '完成（%s 秒）' 'done in %ss' "$@" ;;
    word.unknown) bi '未知' 'unknown' "$@" ;;
    version.pinned) bi '控制端固定版本 %s（%s）。' 'Control plane pins version %s (%s).' "$@" ;;
    running.title) bi '%s 已经有一个 Daemon 实例在运行，服务因此起不来。' 'A daemon instance is already running on %s, so the service could not start.' "$@" ;;
    running.holder) bi '该实例：PID %s，版本 %s。' 'That instance runs as PID %s, version %s.' "$@" ;;
    running.action) bi '如果它就是要用的那个，不用装服务；否则先停掉它——前台跑的直接 Ctrl-C，装成服务的执行 podgents daemon service uninstall --data-dir %s，再重新安装。' 'If that instance is the one you want, the service is unnecessary; otherwise stop it first — Ctrl-C when it runs in a terminal, or podgents daemon service uninstall --data-dir %s for a service — then reinstall.' "$@" ;;
    log.not_running) bi '后台服务没有在 30 秒内进入运行状态。' 'The background service did not reach a running state within 30 seconds.' "$@" ;;
    log.recent) bi '最近日志（%s）：' 'Recent log (%s):' "$@" ;;
    log.missing) bi '没有找到服务日志（%s）；执行 %s 可以看到当前状态。' 'No service log found (%s); run %s to see the current state.' "$@" ;;
    log.act) bi '请按上面的原因处理后重新执行本安装命令。' 'Fix the cause above, then run this install command again.' "$@" ;;
    err.platform) bi '当前系统/架构不受支持（%s/%s）。' 'Unsupported platform (%s/%s).' "$@" ;;
    info.supported) bi '支持列表：%s' 'Supported targets: %s' "$@" ;;
    info.sudo_user) bi '检测到 root + SUDO_USER=%s，将以该用户身份继续安装。' 'Running as root with SUDO_USER=%s; continuing as that user.' "$@" ;;
    err.need_curl_rerun) bi '需要 curl 以目标用户身份重新执行安装。' 'curl is required to re-run the install as the target user.' "$@" ;;
    err.rerun_download) bi '无法重新获取安装脚本；请以 %s 身份直接执行同一条命令。' 'Cannot re-fetch the install script; run the same command directly as %s.' "$@" ;;
    err.rerun_failed) bi '以 %s 身份安装未成功（退出码 %s）。' 'Installing as %s did not succeed (exit code %s).' "$@" ;;
    err.root) bi '检测到以 root 直接执行，无法证明真实非 root 调用者。' 'Running directly as root; the real non-root caller cannot be proven.' "$@" ;;
    err.root_hint) bi '请以本人身份重新执行同一条命令（不要用 sudo）；工具可见性与数据归属都应属于你本人。' 'Re-run the same command as yourself (do not use sudo); tool visibility and data ownership must belong to you.' "$@" ;;
    err.no_curl) bi '需要 curl 下载制品；请先安装 curl 后重试。' 'curl is required to download the package; install curl and retry.' "$@" ;;
    err.no_tar) bi '需要 tar 解包；请先安装 tar 后重试。' 'tar is required to unpack the package; install tar and retry.' "$@" ;;
    err.unit_unreadable) bi '检测到 %s 但当前用户无法读取，无法确认归属。' 'Found %s but the current user cannot read it, so ownership cannot be confirmed.' "$@" ;;
    err.unit_unreadable_hint) bi '为避免另起服务/重复登记，已停止安装；请让管理员用 root 运行以确认该单元属于本产品。' 'To avoid a second service or duplicate registration the install stopped; ask an administrator to run as root and confirm the unit belongs to this product.' "$@" ;;
    info.system_install) bi '检测到既有系统安装（%s，数据目录 %s），沿用其身份与数据目录。' 'Found an existing system install (%s, data directory %s); keeping its identity and data directory.' "$@" ;;
    info.user_install) bi '检测到既有用户级安装（%s），沿用其数据目录 %s。' 'Found an existing user install (%s); keeping its data directory %s.' "$@" ;;
    repair.nothing) bi '本机没有已安装的 podgents，且接入指令已失效（%s）。' 'No podgents is installed here and the connect command is no longer valid (%s).' "$@" ;;
    repair.regenerate) bi '请在控制端重新生成接入指令后再执行。' 'Generate a new connect command in the control plane, then run it.' "$@" ;;
    repair.stale) bi '接入指令已失效（%s），不下载制品；改用本机已有安装做服务修复。' 'The connect command is no longer valid (%s); not downloading, repairing the local service instead.' "$@" ;;
    repair.sudo) bi '既有系统安装修复需要一次 sudo 授权；请手工执行：' 'Repairing the system install needs one sudo approval; run manually:' "$@" ;;
    repair.user_failed) bi '本机已有安装但服务定义安装失败；请查看 %s daemon service install --scope user 的错误输出。' 'A local install exists but installing the service definition failed; check the error from %s daemon service install --scope user.' "$@" ;;
    repair.done) bi '本机服务已修复并启动；本次接入指令仍需重新生成才能完成登记。' 'The local service is repaired and running; a new connect command is still needed to finish registration.' "$@" ;;
    repair.no_systemctl) bi '当前系统没有 systemctl，无法以后台服务方式启动。' 'systemctl is not available; the service cannot be started in the background.' "$@" ;;
    linger.need) bi '需要为 %s 启用 linger（脱离登录会话持续运行），可能要求一次 sudo 授权。' 'Enabling linger for %s (keeps the service running after logout) may require one sudo approval.' "$@" ;;
    err.token_invalid) bi '接入指令无效或不属于该控制端；请核对后重新生成。' 'The connect command is invalid or belongs to another control plane; check it and generate a new one.' "$@" ;;
    err.token_expired) bi '接入指令已过期，请在控制端重新生成后再执行（本机服务已修复）。' 'The connect command expired; generate a new one in the control plane (the local service was repaired).' "$@" ;;
    err.no_artifact) bi '控制端固定版本没有当前平台的制品；请确认发布产物已上传。' 'The pinned version has no artifact for this platform; confirm the release artifact was uploaded.' "$@" ;;
    err.manifest_fetch) bi '取安装清单失败（%s）；请检查控制端地址与网络后重试。' 'Fetching the manifest failed (%s); check the control-plane address and network, then retry.' "$@" ;;
    err.no_version) bi '安装清单缺少版本信息。' 'The install manifest has no version.' "$@" ;;
    err.version_mismatch) bi '请求版本 %s 与控制端固定版本 %s 不一致。' 'Requested version %s does not match the pinned version %s.' "$@" ;;
    err.version_too_low) bi '固定版本 %s 低于清单要求的最低版本 %s，拒绝安装。' 'Pinned version %s is below the manifest minimum %s; refusing to install.' "$@" ;;
    err.no_target) bi '安装清单没有 %s 的制品。' 'The manifest has no artifact for %s.' "$@" ;;
    err.download) bi '下载制品失败；请重试或在控制端确认制品可用。' 'Download failed; retry, or confirm the artifact is available in the control plane.' "$@" ;;
    err.size) bi '制品大小不符（期望 %s，实际 %s），已停止安装。' 'Artifact size mismatch (expected %s, got %s); install stopped.' "$@" ;;
    err.no_sha) bi '当前系统缺少 sha256 校验工具（sha256sum / shasum），拒绝安装未校验的制品。' 'No sha256 tool (sha256sum / shasum) is available; refusing to install an unverified artifact.' "$@" ;;
    err.sha) bi '制品校验失败（sha256 不一致），已停止安装。' 'Artifact verification failed (sha256 mismatch); install stopped.' "$@" ;;
    err.untar) bi '解包失败；请确认下载到的制品完整。' 'Unpacking failed; confirm the downloaded artifact is complete.' "$@" ;;
    err.system_sudo) bi '更新既有系统安装需要 sudo（二进制在 %s，单元在 %s）。' 'Updating the existing system install needs sudo (binary %s, unit %s).' "$@" ;;
    err.sudo_denied) bi 'sudo 授权失败；请手工执行：' 'sudo approval failed; run manually:' "$@" ;;
    err.system_binary) bi '无法更新 %s。' 'Cannot update %s.' "$@" ;;
    err.system_service) bi '既有系统安装的服务更新失败；请执行下列命令查看原因：' 'Updating the system service failed; run the following to see why:' "$@" ;;
    info.system_reuse) bi '沿用既有系统安装的登记 %s（未新增机器记录）。' 'Reusing the existing system install registration %s (no new machine record).' "$@" ;;
    err.system_inactive) bi '系统服务 podgents-daemon 未处于 active；请执行 systemctl status podgents-daemon 查看原因。' 'The system service podgents-daemon is not active; run systemctl status podgents-daemon to see why.' "$@" ;;
    done.system) bi '完成（既有系统安装已更新到 %s，数据目录 %s 与运行身份保持不变）。' 'Done (existing system install updated to %s; data directory %s and run identity unchanged).' "$@" ;;
    info.system_home) bi '该形态下用户 HOME 里的工具仍不可见，属已知账号模型限制。' "In this mode tools in the user's HOME stay invisible — a known account-model limitation." "$@" ;;
    err.bin_dir) bi '无法创建 %s 所在目录。' 'Cannot create the directory for %s.' "$@" ;;
    err.bin_write) bi '无法写入 %s。' 'Cannot write %s.' "$@" ;;
    err.linger) bi '无法为用户 %s 启用 linger，后台服务在登出后会停止。' 'Cannot enable linger for %s; the service will stop after logout.' "$@" ;;
    err.linger_hint) bi "请先执行 'sudo loginctl enable-linger %s' 再重跑同一条命令。" "Run 'sudo loginctl enable-linger %s' first, then re-run the same command." "$@" ;;
    err.user_manager) bi 'linger 已启用但用户级 systemd 管理器不可用（systemctl --user 连不上）。' 'linger is enabled but the user-level systemd manager is unavailable (systemctl --user cannot connect).' "$@" ;;
    err.user_manager_hint) bi '请确认该账号是普通登录用户且 systemd-logind 正常后重试。' 'Make sure this is a normal login account with a healthy systemd-logind, then retry.' "$@" ;;
    err.service_install) bi '后台服务安装失败；请执行 %s 查看原因。' 'Installing the background service failed; run %s to see why.' "$@" ;;
    info.reused) bi '本机已有该空间的登记，已复用（不新增机器记录）。' 'This machine is already registered to this workspace; reusing it (no new machine record).' "$@" ;;
    err.enroll) bi '登记失败；请重新生成接入指令后重试。' 'Registration failed; generate a new connect command and retry.' "$@" ;;
    done.user) bi '完成。podgents 已安装到 %s，数据目录 %s。' 'Done. podgents is installed at %s with data directory %s.' "$@" ;;
    info.path_hint) bi '提示：%s 不在 PATH 中，请按需自行加入（本脚本不修改 shell 配置）。' 'Note: %s is not in PATH; add it yourself if needed (this script does not modify shell config).' "$@" ;;
    info.online_hint) bi '提示：控制端页面会在收到本机心跳后显示「已连接」；本脚本的退出码 0 不代表已在控制端在线。' 'Note: the control plane shows "connected" only after receiving a heartbeat; exit code 0 does not mean this machine is online.' "$@" ;;
    *) return 0 ;;
  esac
}

# --- Progress and steps (stderr only, never pollutes `curl | sh` stdout) --------
# A one-command install must show what is happening.
# Each stage gets a fixed number and name, followed by a completion line.
# Numbers advance only on paths that actually run; never print future steps just for appearance.
STEP_TOTAL=0
STEP_INDEX=0
STEP_LABEL=""
STEP_STARTED=0

steps_reset() { STEP_TOTAL="$1"; STEP_INDEX=0; }

step_begin() {
  STEP_INDEX=$((STEP_INDEX + 1))
  STEP_LABEL="$1"
  STEP_STARTED=$(date +%s 2>/dev/null || echo 0)
  printf 'install.sh: [%s/%s] %s…\n' "$STEP_INDEX" "$STEP_TOTAL" "$STEP_LABEL" >&2
}

step_ok() {
  now=$(date +%s 2>/dev/null || echo 0)
  elapsed=$((now - STEP_STARTED))
  if [ "$elapsed" -ge 2 ]; then
    printf 'install.sh: [%s/%s] %s — %s\n' "$STEP_INDEX" "$STEP_TOTAL" "$STEP_LABEL" "$(msg step.done_in "$elapsed")" >&2
  else
    printf 'install.sh: [%s/%s] %s — %s\n' "$STEP_INDEX" "$STEP_TOTAL" "$STEP_LABEL" "$(msg step.done)" >&2
  fi
}

# --- Progress reporting (failures never block the install; the page just shows less) ---
report() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsS -m 10 -o /dev/null -X POST "$SERVER/api/v1/install/progress" \
      -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
      -H "Idempotency-Key: podgents-progress-$1" \
      --data "{\"stage\":\"$1\"}" >/dev/null 2>&1 || true
  fi
}

report_failure() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsS -m 10 -o /dev/null -X POST "$SERVER/api/v1/install/progress" \
      -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
      -H "Idempotency-Key: podgents-failure-$1-$2" \
      --data "{\"failure\":{\"stage\":\"$1\",\"reason\":\"$2\"}}" >/dev/null 2>&1 || true
  fi
}

report_reused() {
  curl -fsS -m 10 -o /dev/null -X POST "$SERVER/api/v1/install/progress" \
    -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
    -H "Idempotency-Key: podgents-progress-reused_existing" \
    --data "{\"stage\":\"reused_existing\",\"machine_id\":\"$1\"}" 2>/dev/null || true
}

# --- JSON extraction (controlled structures only; no jq dependency) -------------
json_target_string() {
  awk -v os="$2" -v arch="$3" -v want="$4" '
    function value_of(text, key,   pat, rest, end) {
      pat = "\"" key "\"[[:space:]]*:[[:space:]]*\""
      if (!match(text, pat)) { return "" }
      rest = substr(text, RSTART + RLENGTH)
      end = index(rest, "\"")
      if (end == 0) { return "" }
      return substr(rest, 1, end - 1)
    }
    BEGIN { RS = "}" }
    {
      if (value_of($0, "os") == os && value_of($0, "arch") == arch) {
        found = value_of($0, want)
        if (found != "") { print found; exit }
      }
    }
  ' "$1"
}

json_target_number() {
  awk -v os="$2" -v arch="$3" -v want="$4" '
    function value_of(text, key,   pat, rest, end) {
      pat = "\"" key "\"[[:space:]]*:[[:space:]]*\""
      if (!match(text, pat)) { return "" }
      rest = substr(text, RSTART + RLENGTH)
      end = index(rest, "\"")
      if (end == 0) { return "" }
      return substr(rest, 1, end - 1)
    }
    function number_of(text, key,   pat, rest) {
      pat = "\"" key "\"[[:space:]]*:[[:space:]]*"
      if (!match(text, pat)) { return "" }
      rest = substr(text, RSTART + RLENGTH)
      if (!match(rest, /^[0-9]+/)) { return "" }
      return substr(rest, 1, RLENGTH)
    }
    BEGIN { RS = "}" }
    {
      if (value_of($0, "os") == os && value_of($0, "arch") == arch) {
        found = number_of($0, want)
        if (found != "") { print found; exit }
      }
    }
  ' "$1"
}

# json_registration_value <file> <workspace-id>: read this workspace's machine_id.
json_registration_value() {
  awk -v want="$2" '
    function value_of(text, key,   pat, rest, end) {
      pat = "\"" key "\"[[:space:]]*:[[:space:]]*\""
      if (!match(text, pat)) { return "" }
      rest = substr(text, RSTART + RLENGTH)
      end = index(rest, "\"")
      if (end == 0) { return "" }
      return substr(rest, 1, end - 1)
    }
    BEGIN { RS = "}" }
    {
      if (value_of($0, "workspace_id") == want) {
        found = value_of($0, "machine_id")
        if (found != "") { print found; exit }
      }
    }
  ' "$1"
}

json_top_string() {
  sed -n 's/.*"'"$2"'"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$1" | head -n 1
}

json_top_number() {
  sed -n 's/.*"'"$2"'"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$1" | head -n 1
}

# service_log_has_daemon_running <data-dir>: whether the service log shows an existing instance for this data directory.
service_log_has_daemon_running() {
  for log in "$1/daemon.err.log" "$1/daemon.log"; do
    if [ -r "$log" ] && grep -q "another podgents daemon instance is already running" "$log" 2>/dev/null; then
      return 0
    fi
  done
  return 1
}

# explain_daemon_running <bin>: report the running instance that prevents the service from starting.
explain_daemon_running() {
  bin="$1"
  pid=""
  version=""
  status="$TMP/daemon.status.json"
  if "$bin" daemon status --data-dir "$DATA_DIR" --output json >"$status" 2>/dev/null; then
    block="$TMP/daemon.instance.json"
    awk '/"instance"[[:space:]]*:/{inside=1} inside{print} inside && /^  }/ {exit}' "$status" >"$block" 2>/dev/null || : >"$block"
    if [ -s "$block" ]; then
      pid="$(json_top_number "$block" pid)"
      version="$(json_top_string "$block" version)"
    fi
  fi
  say "install.sh: $(msg running.title "$DATA_DIR")"
  if [ -n "$pid" ]; then
    unknown="$(msg word.unknown)"
    say "install.sh: $(msg running.holder "$pid" "${version:-$unknown}")"
  fi
  say "install.sh: $(msg running.action "$DATA_DIR")"
}

# explain_service_log: when the service is not up after 30 seconds, show the real reason from its log.
# Filter the systemd-unit-only ProtectHome hint: this install uses a user service,
# and that hint would mislead troubleshooting on macOS and user-level installs.
explain_service_log() {
  say "install.sh: $(msg log.not_running)"
  shown=0
  for log in "$DATA_DIR/daemon.err.log" "$DATA_DIR/daemon.log"; do
    [ -r "$log" ] || continue
    lines="$(grep -v 'ProtectHome' "$log" 2>/dev/null | tail -n 3)"
    [ -n "$lines" ] || continue
    say "install.sh: $(msg log.recent "$log")"
    printf '%s\n' "$lines" | while IFS= read -r line; do say "install.sh:   $line"; done
    shown=1
  done
  if [ "$shown" -eq 0 ]; then
    say "install.sh: $(msg log.missing "$DATA_DIR/daemon.err.log" "'$BIN_PATH daemon status'")"
  else
    say "install.sh: $(msg log.act)"
  fi
}

# version_ge <a> <b>: return 0 when a >= b (compares dotted numbers; non-numeric parts count as 0).
version_ge() {
  awk -v a="$1" -v b="$2" 'BEGIN {
    n = split(a, av, "."); m = split(b, bv, ".")
    count = (n > m) ? n : m
    for (i = 1; i <= count; i++) {
      x = (i <= n) ? av[i] + 0 : 0
      y = (i <= m) ? bv[i] + 0 : 0
      if (x > y) { exit 0 }
      if (x < y) { exit 1 }
    }
    exit 0
  }'
}

resolve_language "$REQUESTED_LANG"
steps_reset 7
say "install.sh: $(msg step.intro "$STEP_TOTAL")"
step_begin "$(msg step.env)"

# --- 1. Platform detection (fixed allowlist; no guessing, no downgrade) --------
case "$(uname -s 2>/dev/null || echo unknown)" in
  Darwin) OS_NAME="darwin" ;;
  Linux) OS_NAME="linux" ;;
  *) OS_NAME="" ;;
esac
case "$(uname -m 2>/dev/null || echo unknown)" in
  arm64|aarch64) ARCH_NAME="arm64" ;;
  x86_64|amd64) ARCH_NAME="amd64" ;;
  *) ARCH_NAME="" ;;
esac
TARGET="$OS_NAME/$ARCH_NAME"
case " $SUPPORTED " in
  *" $TARGET "*) ;;
  *)
    report_failure download unsupported_platform
    say "install.sh: $(msg err.platform "$(uname -s 2>/dev/null || echo unknown)" "$(uname -m 2>/dev/null || echo unknown)")"
    say "install.sh: $(msg info.supported "$SUPPORTED")"
    exit 10
    ;;
esac

# --- 2. Identity guard: the primary daemon must run as the real caller ---------
# Running as root cannot prove the real user: either drop to SUDO_USER or fail explicitly.
# Never install the primary daemon as a root service.
if [ "$(id -u)" -eq 0 ]; then
  target_user="${SUDO_USER:-}"
  if [ -n "$target_user" ] && [ "$target_user" != "root" ] && id "$target_user" >/dev/null 2>&1; then
    say "install.sh: $(msg info.sudo_user "$target_user")"
    # As root, enable linger for the target user so the service survives logout.
    if command -v loginctl >/dev/null 2>&1; then
      loginctl enable-linger "$target_user" >/dev/null 2>&1 || true
    fi
    # A piped install has no script file to re-read, so fetch a fresh copy from the public URL
    # and run it as the target user. This keeps the token out of shell strings and avoids nested
    # sudo without a TTY.
    if ! command -v curl >/dev/null 2>&1; then
      report_failure service identity_unprovable
      say "install.sh: $(msg err.need_curl_rerun)"
      exit 15
    fi
    rerun="$(mktemp "${TMPDIR:-/tmp}/podgents-install-script.XXXXXX")"
    if ! curl -fsSL -m 30 "$SERVER/install.sh" -o "$rerun" 2>/dev/null; then
      rm -f "$rerun"
      report_failure service identity_unprovable
      say "install.sh: $(msg err.rerun_download "$target_user")"
      exit 15
    fi
    chmod 0644 "$rerun"
    # sudo env_reset drops XDG_RUNTIME_DIR/DBUS_SESSION_BUS_ADDRESS, which makes the child
    # `systemctl --user` fail with "Failed to connect to bus"; pass both explicitly.
    target_uid="$(id -u "$target_user")"
    set -- --server "$SERVER" --workspace "$WORKSPACE" --token "$TOKEN"
    if [ -n "$REQUESTED_VERSION" ]; then set -- "$@" --version "$REQUESTED_VERSION"; fi
    sudo -u "$target_user" -H env \
      "XDG_RUNTIME_DIR=/run/user/$target_uid" \
      "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$target_uid/bus" \
      "PODGENTS_LANG=$LANG_CODE" \
      sh "$rerun" "$@" || {
      status=$?
      rm -f "$rerun"
      say "install.sh: $(msg err.rerun_failed "$target_user" "$status")"
      exit "$status"
    }
    rm -f "$rerun"
    exit 0
  fi
  report_failure service identity_unprovable
  say "install.sh: $(msg err.root)"
  say "install.sh: $(msg err.root_hint)"
  exit 15
fi

if ! command -v curl >/dev/null 2>&1; then
  say "install.sh: $(msg err.no_curl)"
  exit 11
fi
if ! command -v tar >/dev/null 2>&1; then
  say "install.sh: $(msg err.no_tar)"
  exit 11
fi

TMP="$(mktemp -d "${TMPDIR:-/tmp}/podgents-install.XXXXXX")"

# Installs often run without a login session (ssh commands, CI, `curl | sh`): fill in the user
# runtime directory so `systemctl --user` does not fail with "Failed to connect to bus" on systemd 252.
if [ "$OS_NAME" = "linux" ] && [ -z "${XDG_RUNTIME_DIR:-}" ]; then
  export XDG_RUNTIME_DIR="/run/user/$(id -u)"
fi

# --- 3. Detect an existing system install (before download and enroll) --------
# An existing system install (User=podgents + /var/lib/podgents) keeps its identity and ownership;
# only binaries and unit files are updated. This also avoids inventing a second registration from $HOME.
if [ "$OS_NAME" = "linux" ] && [ -e "$SYSTEM_UNIT" ]; then
  if [ ! -r "$SYSTEM_UNIT" ]; then
    report_failure service service_scope_unknown
    say "install.sh: $(msg err.unit_unreadable "$SYSTEM_UNIT")"
    say "install.sh: $(msg err.unit_unreadable_hint)"
    exit 15
  fi
  if grep -q "PodGents managed daemon" "$SYSTEM_UNIT" 2>/dev/null; then
    SYSTEM_MODE=1
    SYSTEM_BINARY="$(sed -n 's/^ExecStart=\([^ ]*\).*/\1/p' "$SYSTEM_UNIT" | head -n 1)"
    SYSTEM_DATA_DIR="$(sed -n 's/.*--data-dir[= ]\([^ ]*\).*/\1/p' "$SYSTEM_UNIT" | head -n 1)"
    SYSTEM_CONFIG="$(sed -n 's/.*--config[= ]\([^ ]*\).*/\1/p' "$SYSTEM_UNIT" | head -n 1)"
    [ -n "$SYSTEM_BINARY" ] || SYSTEM_BINARY="/usr/local/bin/podgents"
    [ -n "$SYSTEM_DATA_DIR" ] || SYSTEM_DATA_DIR="/var/lib/podgents"
    say "install.sh: $(msg info.system_install "$SYSTEM_UNIT" "$SYSTEM_DATA_DIR")"
  fi
fi

# A user install may be a migrated system install whose unit is gone but whose data directory
# survives only in the user unit. Ignoring it would create a second directory under $HOME and
# duplicate the registration with a new workspace root.
USER_UNIT="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/podgents.service"
USER_UNIT_DATA_DIR=""
if [ "$SYSTEM_MODE" -eq 0 ] && [ "$OS_NAME" = "linux" ] && [ -r "$USER_UNIT" ] && \
   grep -q "PodGents managed daemon" "$USER_UNIT" 2>/dev/null; then
  USER_UNIT_DATA_DIR="$(sed -n 's/.*--data-dir[= ]\([^ ]*\).*/\1/p' "$USER_UNIT" | head -n 1)"
  [ -n "$USER_UNIT_DATA_DIR" ] || USER_UNIT_DATA_DIR=""
fi

# Precedence: explicit environment > existing system unit > existing user unit > default XDG path.
DATA_DIR="${PODGENTS_DAEMON_DATA_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/podgents}"
if [ "$SYSTEM_MODE" -eq 1 ]; then
  DATA_DIR="$SYSTEM_DATA_DIR"
elif [ -z "${PODGENTS_DAEMON_DATA_DIR:-}" ] && [ -n "$USER_UNIT_DATA_DIR" ]; then
  DATA_DIR="$USER_UNIT_DATA_DIR"
  say "install.sh: $(msg info.user_install "$USER_UNIT" "$DATA_DIR")"
fi

step_ok
step_begin "$(msg step.manifest)"

# --- 4. Fetch the manifest (token auth, three retries with backoff) ------------
fetch_manifest() {
  attempt=1
  while [ "$attempt" -le 3 ]; do
    code="$(curl -sS -m 20 -o "$TMP/manifest.json" -w '%{http_code}' \
      -H "Authorization: Bearer $TOKEN" "$SERVER/api/v1/install/manifest" 2>/dev/null || echo 000)"
    case "$code" in
      200) return 0 ;;
      401) MANIFEST_ERROR="unauthorized"; return 3 ;;
      409)
        reason="$(json_top_string "$TMP/manifest.json" reason || true)"
        MANIFEST_ERROR="${reason:-token_unusable}"
        return 4
        ;;
      404) MANIFEST_ERROR="artifact_unavailable"; return 5 ;;
      *)
        if [ "$attempt" -eq 3 ]; then MANIFEST_ERROR="http_$code"; return 2; fi
        sleep "$attempt"
        attempt=$((attempt + 1))
        ;;
    esac
  done
  MANIFEST_ERROR="http_unknown"
  return 2
}

# Used/expired token: local repair only, no artifact download (a used token never downloads).
repair_local() {
  existing=""
  for candidate in "${PODGENTS_BIN:-}" "$HOME/.local/bin/podgents" /usr/local/bin/podgents; do
    if [ -n "$candidate" ] && [ -x "$candidate" ]; then existing="$candidate"; break; fi
  done
  if [ -z "$existing" ] && command -v podgents >/dev/null 2>&1; then
    existing="$(command -v podgents)"
  fi
  if [ -z "$existing" ]; then
    say "install.sh: $(msg repair.nothing "$MANIFEST_ERROR")"
    say "install.sh: $(msg repair.regenerate)"
    return 1
  fi
  say "install.sh: $(msg repair.stale "$MANIFEST_ERROR")"
  if [ "$SYSTEM_MODE" -eq 1 ]; then
    if ! sudo -n "$SYSTEM_BINARY" daemon service install --scope system --managed --data-dir "$DATA_DIR" >/dev/null 2>&1; then
      say "install.sh: $(msg repair.sudo)"
      say "  sudo $SYSTEM_BINARY daemon service install --scope system --data-dir $DATA_DIR"
      return 2
    fi
    return 0
  fi
  if ! "$existing" daemon service install --scope user --managed --data-dir "$DATA_DIR" >/dev/null 2>&1; then
    say "install.sh: $(msg repair.user_failed "$existing")"
    return 2
  fi
  start_user_service "$existing" || return 3
  say "install.sh: $(msg repair.done)"
  return 0
}

# start_user_service starts the user service and confirms running=true from local observation.
start_user_service() {
  bin="$1"
  if [ "$OS_NAME" = "darwin" ]; then
    launchctl kickstart -k "gui/$(id -u)/ai.podgents.daemon" >/dev/null 2>&1 || true
    launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/ai.podgents.daemon.plist" >/dev/null 2>&1 || true
    launchctl kickstart -k "gui/$(id -u)/ai.podgents.daemon" >/dev/null 2>&1 || true
  else
    if ! command -v systemctl >/dev/null 2>&1; then
      say "install.sh: $(msg repair.no_systemctl)"
      return 1
    fi
    systemctl --user daemon-reload >/dev/null 2>&1 || true
    systemctl --user enable --now podgents.service >/dev/null 2>&1 || return 1
  fi
  waited=0
  while [ "$waited" -lt 30 ]; do
    if "$bin" daemon status --data-dir "$DATA_DIR" --output json 2>/dev/null | grep -q '"running"[[:space:]]*:[[:space:]]*true'; then
      return 0
    fi
    sleep 1
    waited=$((waited + 1))
  done
  return 1
}

# linger_state trusts only loginctl Linger=yes; anything else is unavailable.
linger_state() {
  if ! command -v loginctl >/dev/null 2>&1; then
    echo "unavailable"
    return
  fi
  value="$(loginctl show-user "$(id -un)" -p Linger --value 2>/dev/null || true)"
  case "$value" in
    yes) echo "enabled" ;;
    no) echo "disabled" ;;
    *) echo "unavailable" ;;
  esac
}

# ensure_linger: self-repair first, then request one normal sudo; still not enabled means fail closed.
ensure_linger() {
  state="$(linger_state)"
  [ "$state" = "enabled" ] && return 0
  if command -v loginctl >/dev/null 2>&1; then
    loginctl enable-linger "$(id -un)" >/dev/null 2>&1 || true
    state="$(linger_state)"
    [ "$state" = "enabled" ] && return 0
    if command -v sudo >/dev/null 2>&1; then
      say "install.sh: $(msg linger.need "$(id -un)")"
      sudo loginctl enable-linger "$(id -un)" >/dev/null 2>&1 || true
      state="$(linger_state)"
      [ "$state" = "enabled" ] && return 0
    fi
  fi
  return 1
}

# wait_user_manager: after linger takes effect the user manager needs time to create the runtime
# directory and D-Bus socket. Wait for the socket instead of sleeping; timeout fails with user_manager_unavailable.
wait_user_manager() {
  uid="$(id -u)"
  waited=0
  while [ "$waited" -lt 15 ]; do
    # Probe the capability directly: reaching the user manager is enough; a session D-Bus is optional.
    if XDG_RUNTIME_DIR="/run/user/$uid" systemctl --user show-environment >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
    waited=$((waited + 1))
  done
  return 1
}

if ! fetch_manifest; then
  case "$MANIFEST_ERROR" in
    unauthorized)
      report_failure enroll connect_token_invalid
      say "install.sh: $(msg err.token_invalid)"
      exit 14
      ;;
    connect_token_used|connect_token_expired|token_unusable)
      repair_status=0
      repair_local || repair_status=$?
      if [ "$repair_status" -eq 0 ]; then
        if [ "$MANIFEST_ERROR" = "connect_token_expired" ]; then
          say "install.sh: $(msg err.token_expired)"
          exit 14
        fi
        exit 0
      fi
      if [ "$repair_status" -eq 2 ] || [ "$repair_status" -eq 3 ]; then
        if [ "$SYSTEM_MODE" -eq 1 ] && [ "$repair_status" -eq 2 ]; then
          report_failure service service_privilege_required
        else
          report_failure service service_start_failed
        fi
        exit 15
      fi
      report_failure enroll connect_token_used
      exit 14
      ;;
    artifact_unavailable)
      report_failure download download_failed
      say "install.sh: $(msg err.no_artifact)"
      exit 11
      ;;
    *)
      report_failure manifest version_mismatch
      say "install.sh: $(msg err.manifest_fetch "$MANIFEST_ERROR")"
      exit 11
      ;;
  esac
fi

VERSION="$(json_top_string "$TMP/manifest.json" version)"
if [ -z "$VERSION" ]; then
  report_failure manifest version_mismatch
  say "install.sh: $(msg err.no_version)"
  exit 11
fi
if [ -n "$REQUESTED_VERSION" ] && [ "$REQUESTED_VERSION" != "$VERSION" ]; then
  report_failure manifest version_mismatch
  say "install.sh: $(msg err.version_mismatch "$REQUESTED_VERSION" "$VERSION")"
  exit 11
fi
MIN_VERSION="$(json_top_string "$TMP/manifest.json" min_daemon_version)"
if [ -n "$MIN_VERSION" ] && ! version_ge "$VERSION" "$MIN_VERSION"; then
  report_failure manifest version_mismatch
  say "install.sh: $(msg err.version_too_low "$VERSION" "$MIN_VERSION")"
  exit 11
fi

SHA256="$(json_target_string "$TMP/manifest.json" "$OS_NAME" "$ARCH_NAME" sha256)"
SIZE="$(json_target_number "$TMP/manifest.json" "$OS_NAME" "$ARCH_NAME" size)"
if [ -z "$SHA256" ] || [ -z "$SIZE" ]; then
  report_failure manifest target_unsupported
  say "install.sh: $(msg err.no_target "$TARGET")"
  exit 11
fi
report manifest_ok
step_ok
say "install.sh: $(msg version.pinned "$VERSION" "$TARGET")"
step_begin "$(msg step.download)"

# --- 5. Download and verify -----------------------------------------------------
if ! curl -fsSL -m 300 -o "$TMP/podgents-agent.tar.gz" \
  -H "Authorization: Bearer $TOKEN" \
  "$SERVER/api/v1/install/artifacts/$OS_NAME/$ARCH_NAME"; then
  report_failure download download_failed
  say "install.sh: $(msg err.download)"
  exit 11
fi

actual_size="$(wc -c <"$TMP/podgents-agent.tar.gz" | tr -d ' ')"
if [ "$actual_size" != "$SIZE" ]; then
  report_failure verify checksum_mismatch
  say "install.sh: $(msg err.size "$SIZE" "$actual_size")"
  exit 12
fi
if command -v sha256sum >/dev/null 2>&1; then
  actual_sha="$(sha256sum "$TMP/podgents-agent.tar.gz" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1; then
  actual_sha="$(shasum -a 256 "$TMP/podgents-agent.tar.gz" | awk '{print $1}')"
else
  actual_sha=""
fi
if [ -z "$actual_sha" ]; then
  report_failure verify checksum_mismatch
  say "install.sh: $(msg err.no_sha)"
  exit 12
fi
if [ "$actual_sha" != "$SHA256" ]; then
  report_failure verify checksum_mismatch
  say "install.sh: $(msg err.sha)"
  exit 12
fi
report downloaded
step_ok
step_begin "$(msg step.install)"

if ! tar -xzf "$TMP/podgents-agent.tar.gz" -C "$TMP" podgents 2>/dev/null; then
  report_failure install permission_denied
  say "install.sh: $(msg err.untar)"
  exit 13
fi
chmod 0755 "$TMP/podgents" 2>/dev/null || true

# --- 6a. Existing system install: keep identity and data directory; update binaries and units ---
if [ "$SYSTEM_MODE" -eq 1 ]; then
  if ! command -v sudo >/dev/null 2>&1; then
    report_failure service service_privilege_required
    say "install.sh: $(msg err.system_sudo "$SYSTEM_BINARY" "$SYSTEM_UNIT")"
    exit 15
  fi
  if ! sudo -v >/dev/null 2>&1; then
    report_failure service service_privilege_required
    say "install.sh: $(msg err.sudo_denied)"
    say "  sudo install -m 0755 $TMP/podgents $SYSTEM_BINARY"
    say "  sudo $SYSTEM_BINARY daemon service install --scope system --data-dir $DATA_DIR"
    exit 15
  fi
  if ! sudo install -m 0755 "$TMP/podgents" "$SYSTEM_BINARY"; then
    report_failure install permission_denied
    say "install.sh: $(msg err.system_binary "$SYSTEM_BINARY")"
    exit 13
  fi
  step_ok
  step_begin "$(msg step.system_service)"
  set -- --scope system --managed --data-dir "$DATA_DIR"
  if [ -n "$SYSTEM_CONFIG" ]; then set -- "$@" --config "$SYSTEM_CONFIG"; fi
  if ! sudo "$SYSTEM_BINARY" daemon service install "$@" >/dev/null; then
    report_failure service service_start_failed
    say "install.sh: $(msg err.system_service)"
    say "  sudo $SYSTEM_BINARY daemon service install $*"
    exit 15
  fi
  report installed
  step_ok
  step_begin "$(msg step.reuse)"
  # Reuse the existing registration: report reuse without enrolling or creating a machine record.
  if sudo -n "$SYSTEM_BINARY" daemon status --data-dir "$DATA_DIR" --output json >"$TMP/status.json" 2>/dev/null; then
    MACHINE_ID="$(json_registration_value "$TMP/status.json" "$WORKSPACE")"
    if [ -n "$MACHINE_ID" ]; then
      report_reused "$MACHINE_ID"
      say "install.sh: $(msg info.system_reuse "$MACHINE_ID")"
    fi
  fi
  step_ok
  step_begin "$(msg step.confirm)"
  if ! systemctl is-active podgents-daemon >/dev/null 2>&1; then
    report_failure service service_start_failed
    say "install.sh: $(msg err.system_inactive)"
    exit 15
  fi
  report service_started
  step_ok
  say "install.sh: $(msg done.system "$VERSION" "$DATA_DIR")"
  say "install.sh: $(msg info.system_home)"
  exit 0
fi

# --- 6b. User install: binaries and the user service belong to the caller -----
BIN_PATH="$HOME/.local/bin/podgents"
if ! mkdir -p "$(dirname "$BIN_PATH")" 2>/dev/null; then
  report_failure install permission_denied
  say "install.sh: $(msg err.bin_dir "$BIN_PATH")"
  exit 13
fi
if ! cp "$TMP/podgents" "$BIN_PATH.tmp.$$" 2>/dev/null || ! chmod 0755 "$BIN_PATH.tmp.$$" 2>/dev/null || \
   ! mv -f "$BIN_PATH.tmp.$$" "$BIN_PATH" 2>/dev/null; then
  rm -f "$BIN_PATH.tmp.$$" 2>/dev/null || true
  report_failure install permission_denied
  say "install.sh: $(msg err.bin_write "$BIN_PATH")"
  exit 13
fi
report installed
step_ok
step_begin "$(msg step.service)"

if [ "$OS_NAME" = "linux" ]; then
  # Linger keeps the machine online after logout: self-repair, request one sudo, then fail explicitly.
  if ! ensure_linger; then
    report_failure service linger_unavailable
    say "install.sh: $(msg err.linger "$(id -un)")"
    say "install.sh: $(msg err.linger_hint "$(id -un)")"
    exit 15
  fi
  if ! wait_user_manager; then
    report_failure service user_manager_unavailable
    say "install.sh: $(msg err.user_manager)"
    say "install.sh: $(msg err.user_manager_hint)"
    exit 15
  fi
fi

if ! "$BIN_PATH" daemon service install --scope user --managed --data-dir "$DATA_DIR" >/dev/null; then
  report_failure service service_start_failed
  say "install.sh: $(msg err.service_install "'$BIN_PATH daemon service install --scope user --data-dir $DATA_DIR'")"
  exit 15
fi
step_ok
step_begin "$(msg step.enroll)"

# --- 7. Registration (idempotent: reuse this workspace's registration) --------
MACHINE_ID=""
if "$BIN_PATH" daemon status --data-dir "$DATA_DIR" --output json >"$TMP/status.json" 2>/dev/null; then
  MACHINE_ID="$(json_registration_value "$TMP/status.json" "$WORKSPACE")"
fi

if [ -n "$MACHINE_ID" ]; then
  report_reused "$MACHINE_ID"
  say "install.sh: $(msg info.reused)"
else
  if ! "$BIN_PATH" daemon enroll --server "$SERVER" --token "$TOKEN" --data-dir "$DATA_DIR" >/dev/null 2>&1; then
    report_failure enroll enroll_failed
    say "install.sh: $(msg err.enroll)"
    exit 14
  fi
fi

step_ok
step_begin "$(msg step.start)"

# --- 8. Start and confirm from local observation -------------------------------
if ! start_user_service "$BIN_PATH"; then
  # When the service is not up, do not just say "not started": first check whether this data
  # directory already has a running instance, otherwise show the real reason from the service log.
  if service_log_has_daemon_running "$DATA_DIR"; then
    report_failure service host_lock_conflict
    explain_daemon_running "$BIN_PATH"
  else
    report_failure service service_start_failed
    explain_service_log
  fi
  exit 15
fi
if [ -z "$MACHINE_ID" ]; then report service_started; fi
step_ok

say "install.sh: $(msg done.user "$BIN_PATH" "$DATA_DIR")"
case ":$PATH:" in
  *":$(dirname "$BIN_PATH"):"*) ;;
  *) say "install.sh: $(msg info.path_hint "$(dirname "$BIN_PATH")")" ;;
esac
say "install.sh: $(msg info.online_hint)"
exit 0
