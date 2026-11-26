# Configuration

This file lists the configuration of the build, control plane, daemon, CLI, desktop app and
self-hosted deployment. Build commands live in [BUILD.md](BUILD.md); installation and upgrades in
[SELF-HOSTING.md](SELF-HOSTING.md).

## 1. Precedence and secrets

Control-plane settings are overridden in this order (later wins):

```text
built-in defaults < YAML file < environment variables (PODGENTS_*)
```

Secrets (database password, SMTP password, OAuth client secrets, envelope encryption key, model keys,
artifact registry tokens) are injected only through the environment or files. They never appear in
YAML, the repository, logs or API responses. Development keys in the sample configuration are valid only
for `environment: dev`; `staging` and `production` refuse to start with them.

## 2. Control plane

Config path: `-config <path>` > `PODGENTS_CONFIG`; without either, only built-in defaults apply.
`make serve` passes `server/configs/controlplane.example.yaml`; the self-hosted image defaults to
`/app/controlplane.yaml`.

### 2.1 YAML keys

| Key | Default | Meaning |
| --- | --- | --- |
| `environment` | `dev` | `dev`, `staging`, `production`; production forbids `dev_tokens` and development keys |
| `instance_mode` | `self_hosted` | `hosted`, `self_hosted`; affects wording and default feature flags only |
| `http.addr` | `:8080` | listen address |
| `http.public_url` | `http://localhost:8080` | public URL used in enrollment commands, OAuth callbacks and links |
| `http.web_dir` | empty | web assets directory; empty serves only the API |
| `http.read_timeout` | `30s` | request read timeout |
| `http.write_timeout` | `0s` | write timeout; SSE is governed by heartbeats |
| `http.idle_timeout` | `120s` | idle connection timeout |
| `http.shutdown_timeout` | `15s` | graceful shutdown budget; must cover the executor lease renewal window |
| `http.compress` | `true` | gzip JSON responses; leave off when a proxy compresses the same responses |
| `site.icp_number` | empty | ICP filing number shown in the site footer |
| `site.icp_url` | empty | optional ICP lookup link; defaults to `https://beian.miit.gov.cn/` |
| `desktop.download_url` | project releases page | desktop download entry in the web client; a link only |
| `database.url` | empty | PostgreSQL connection string; inject `PODGENTS_DATABASE_URL` in production |
| `database.max_conns` | `10` | connection pool limit |
| `database.connect_timeout` | `5s` | connection timeout |
| `database.auto_migrate` | `false` | local development only; releases run migrations explicitly |
| `auth.providers` | `[password]` | `password`, `email`, `github`, `gitlab`, `google`; disabled methods are hidden |
| `auth.forgot_password` | `true` | enable password reset |
| `auth.session_ttl` | `720h` | browser session lifetime |
| `auth.allow_registration` | `true` | when off, users join by invitation only |
| `auth.invitation_ttl` | `168h` | invitation link lifetime |
| `auth.reset_ttl` | `2h` | reset token lifetime |
| `auth.password_min_length` | `8` | minimum password length |
| `auth.github` / `gitlab` / `google` | built-in endpoints | `client_id`, `client_secret`, `authorize_url`, `token_url`, `user_info_url`, `scopes` |
| `auth.mail.mode` | `none` | `none` or `smtp`; `email` login and password reset need `smtp` |
| `auth.mail.host` | empty | SMTP host |
| `auth.mail.port` | `587` | SMTP port |
| `auth.mail.username` / `password` / `from` | empty | SMTP credentials and sender |
| `secrets.encryption_key` | development value | base64(32 bytes) envelope key; production must inject it |
| `secrets.key_version` | `1` | key version stored with ciphertext |
| `storage.files_dir` | `data/files` | workspace files; relative paths resolve from the working directory |
| `i18n.locales` | `[zh-CN, en]` | available languages |
| `i18n.default_locale` | `en` | fallback when the browser language does not match |
| `machine.connect_token_ttl` | `30m` | one-time enrollment command lifetime |
| `machine.heartbeat_interval` | `30s` | heartbeat period sent to daemons |
| `machine.offline_after` | `90s` | silence before a machine shows offline; work is never migrated automatically |
| `machine.credential_ttl` | `0s` | machine credential expiry; `0` revokes only on unbind or workspace deletion |
| `agent.elevation_ttl` | `15m` | single-use elevation lifetime |
| `artifacts.version` | empty | fixed release version, e.g. `0.1.1`; `latest` is refused |
| `artifacts.controlplane_version` / `web_version` / `desktop_version` | empty | versions this instance declares; must match `manifest.json`; empty means undeclared |
| `artifacts.min_daemon_version` | empty | minimum daemon version declared in the manifest |
| `artifacts.targets` | `[darwin/arm64, linux/amd64, linux/arm64]` | install allowlist, single source of truth |
| `artifacts.local_dir` | empty | local artifact directory: `manifest.json` + `podgents-agent-*` |
| `artifacts.github_repo` | `podgents/podgents` | GitHub release repository `owner/name` |
| `artifacts.github_token_env` | empty | environment variable holding an optional read-only token |
| `limits.run_retry_max_attempts` | `5` | maximum attempts per run |
| `limits.run_heartbeat_timeout` | `45s` | run lease heartbeat timeout |
| `limits.run_reconcile_timeout` | `60m` | reconciliation window after an executor disappears |
| `limits.result_submit_window` | `168h` | late result submission window |
| `limits.automation_work_expiry` | `12h` | expiry for automation work that never started; `0` disables it |
| `limits.automation_run_timeout` | `45m` | wall-clock limit for one automation run, including all steps |
| `limits.log_retention` | `336h` | log retention |
| `limits.metrics_sample_interval` | `15s` | metric sampling period |
| `limits.event_replay_max` | `2000` | event replay limit |
| `limits.event_stream_heartbeat` | `20s` | SSE heartbeat; `<=0` falls back to 20s |
| `limits.max_upload_bytes` | `67108864` | single upload limit (64 MiB) |
| `limits.run_context_budget_tokens` | `12000` | context budget per run (estimated tokens) |
| `limits.skill_auto_update_interval` | `15m` | skill auto-update synchronization period |
| `deploy.rollout_timeout` | `2m` | readiness limit per release target |
| `deploy.poll_interval` | `2s` | release status polling period |
| `deploy.max_log_lines` | `1000` | log query limit |
| `deploy.log_follow_heartbeat` | `15s` | log follow heartbeat |
| `ssh.session_ttl` | `8h` | hard limit for terminal sessions |
| `official_runtime.enabled` | `false` | enable the bundled Pi executor; off by default |
| `official_runtime.daemon_binary` | empty | bundled daemon path; defaults to a sibling binary |
| `official_runtime.data_dir` | empty | runtime data directory; derived from the files directory |
| `official_runtime.control_plane_url` | empty | callback URL; defaults to the loopback listener |
| `official_runtime.capacity` | `1` | concurrent runs per registered workspace |
| `llm.base_url` | empty | optional OpenAI-compatible title-generation endpoint |
| `llm.default_model` | empty | title model; empty uses the lightweight built-in default |
| `llm.timeout` | `6s` | title generation timeout |
| `support.min_daemon_version` | `0.1.0` | minimum supported daemon; older daemons stop claiming work |
| `support.min_web_version` | `0.1.0` | minimum supported web version |
| `support.min_kubernetes_version` | `1.27` | minimum supported Kubernetes version |
| `log.level` | `info` | log level |
| `log.format` | `json` | log format |
| `dev_tokens` | empty | `dev` only: fixed token-to-principal mapping; production refuses to start with it |

### 2.2 Environment variables

| Variable | Config key | Notes |
| --- | --- | --- |
| `PODGENTS_CONFIG` | config path | same as `-config` |
| `PODGENTS_ENV` | `environment` | |
| `PODGENTS_INSTANCE_MODE` | `instance_mode` | |
| `PODGENTS_HTTP_ADDR` | `http.addr` | |
| `PODGENTS_HTTP_WEB_DIR` | `http.web_dir` | `/app/web` in the image |
| `PODGENTS_HTTP_COMPRESS` | `http.compress` | `true` / `false` |
| `PODGENTS_PUBLIC_URL` | `http.public_url` | enrollment commands and OAuth callbacks |
| `PODGENTS_SITE_ICP_NUMBER` | `site.icp_number` | |
| `PODGENTS_SITE_ICP_URL` | `site.icp_url` | |
| `PODGENTS_DESKTOP_DOWNLOAD_URL` | `desktop.download_url` | |
| `PODGENTS_DATABASE_URL` | `database.url` | required; secret |
| `PODGENTS_SECRET_ENCRYPTION_KEY` | `secrets.encryption_key` | required; base64(32 bytes) |
| `PODGENTS_FILES_DIR` | `storage.files_dir` | `/data/files` in the image |
| `PODGENTS_ARTIFACTS_VERSION` | `artifacts.version` | fixed daemon artifact version |
| `PODGENTS_ARTIFACTS_CONTROLPLANE_VERSION` | `artifacts.controlplane_version` | |
| `PODGENTS_ARTIFACTS_WEB_VERSION` | `artifacts.web_version` | |
| `PODGENTS_ARTIFACTS_DESKTOP_VERSION` | `artifacts.desktop_version` | |
| `PODGENTS_ARTIFACTS_LOCAL_DIR` | `artifacts.local_dir` | |
| `PODGENTS_ARTIFACTS_GITHUB_REPO` | `artifacts.github_repo` | |
| `PODGENTS_ARTIFACTS_TARGETS` | `artifacts.targets` | comma-separated |
| `PODGENTS_OFFICIAL_RUNTIME_ENABLED` | `official_runtime.enabled` | `true` / `false` |
| `PODGENTS_OFFICIAL_RUNTIME_BINARY` | `official_runtime.daemon_binary` | |
| `PODGENTS_OFFICIAL_RUNTIME_DIR` | `official_runtime.data_dir` | |
| `PODGENTS_OFFICIAL_RUNTIME_URL` | `official_runtime.control_plane_url` | |
| `PODGENTS_OFFICIAL_RUNTIME_CAPACITY` | `official_runtime.capacity` | |
| `PODGENTS_AGENT_ELEVATION_TTL` | `agent.elevation_ttl` | default `15m` |
| `PODGENTS_MACHINE_CONNECT_TOKEN_TTL` | `machine.connect_token_ttl` | |
| `PODGENTS_MACHINE_HEARTBEAT_INTERVAL` | `machine.heartbeat_interval` | |
| `PODGENTS_MACHINE_OFFLINE_AFTER` | `machine.offline_after` | |
| `PODGENTS_SSH_SESSION_TTL` | `ssh.session_ttl` | |
| `PODGENTS_MAIL_MODE` | `auth.mail.mode` | |
| `PODGENTS_SMTP_HOST` / `PODGENTS_SMTP_PORT` | `auth.mail.host` / `port` | |
| `PODGENTS_SMTP_USERNAME` / `PODGENTS_SMTP_PASSWORD` / `PODGENTS_SMTP_FROM` | mail credentials and sender | secret |
| `PODGENTS_GITHUB_CLIENT_ID` / `PODGENTS_GITHUB_CLIENT_SECRET` | `auth.github` | |
| `PODGENTS_GITLAB_CLIENT_ID` / `PODGENTS_GITLAB_CLIENT_SECRET` | `auth.gitlab` | |
| `PODGENTS_GOOGLE_CLIENT_ID` / `PODGENTS_GOOGLE_CLIENT_SECRET` | `auth.google` | |
| `PODGENTS_ALLOW_REGISTRATION` | `auth.allow_registration` | |
| `PODGENTS_AUTH_PROVIDERS` | `auth.providers` | comma-separated |
| `PODGENTS_LOCALES` | `i18n.locales` | comma-separated |
| `PODGENTS_SHUTDOWN_TIMEOUT` | `http.shutdown_timeout` | |
| `PODGENTS_EVENT_REPLAY_MAX` | `limits.event_replay_max` | |
| `PODGENTS_SKILL_AUTO_UPDATE_INTERVAL` | `limits.skill_auto_update_interval` | |
| `PODGENTS_LOG_LEVEL` | `log.level` | |
| `PODGENTS_LLM_API_KEY` | title model key | environment only; secret |
| `PODGENTS_LLM_BASE_URL` | `llm.base_url` | |
| `PODGENTS_LLM_DEFAULT_MODEL` | `llm.default_model` | |
| `PODGENTS_LLM_TIMEOUT` | `llm.timeout` | |

YAML keys not listed here cannot be overridden by environment variables.

## 3. Daemon

Config path: `--config` > `$XDG_CONFIG_HOME/podgents/daemon.yaml` (Windows
`%APPDATA%\PodGents\daemon.yaml`). Service installation generates the real file;
`daemon/configs/daemon.example.yaml` documents the fields.

| Field | Default | Environment | Meaning |
| --- | --- | --- | --- |
| `data_dir` | `~/.local/share/podgents`; service `/var/lib/podgents` | `PODGENTS_DAEMON_DATA_DIR` | data, ledger, logs and versions |
| `log_file` | `<data_dir>/daemon.log` | - | daemon log |
| `log_level` | `info` | `PODGENTS_DAEMON_LOG_LEVEL` | |
| `capacity` | `2` | `PODGENTS_DAEMON_CAPACITY` | concurrent runs on this machine |
| `official` | `false` | `PODGENTS_DAEMON_OFFICIAL` | marks the bundled runtime |
| `desktop` | `false` | `PODGENTS_DAEMON_DESKTOP` | marks the desktop runtime; disables self-update |
| `bundled_skills` | empty | `PODGENTS_DAEMON_BUNDLED_SKILLS` | bundled skill directory |
| `heartbeat` | `15s` | - | heartbeat period |
| `tool_timeout` | `30s` | - | control-plane call and probe timeout |
| `run_timeout` | `0` | - | hard run limit; `0` means unlimited |
| `run_idle_timeout` | `2h` | - | fallback after complete tool silence |
| `workspace_root` | `<data_dir>/workspaces` | `PODGENTS_DAEMON_WORKSPACE_ROOT` | worktree root |
| `min_versions` | built-in verified versions | - | minimum supported tool versions |
| `tools.claude_code` / `codex` / `pi` | empty (PATH) | - | tool executable overrides |
| `metrics.write_url` | empty | - | optional metric write endpoint |
| `metrics.token_file` | empty | - | metric token file |
| `metrics.categraf_dir` | empty | - | local Categraf configuration directory |
| `metrics.managed_workspace` | empty | - | receive collector settings from a workspace |
| `update.mode` | `notify` | `PODGENTS_DAEMON_UPDATE_MODE` | `auto`, `notify`, `off` |
| `update.window` | empty | `PODGENTS_DAEMON_UPDATE_WINDOW` | e.g. `02:00-05:00` |
| `update.max_defer` | `24h` | - | maximum deferral while busy |
| `update.keep_versions` | `3` | - | retained historical versions |
| `registrations` | forbidden | - | legacy field; presence fails startup, registrations live in `registrations.json` |

Internal variables set by the service/daemon subcommands: `PODGENTS_DAEMON_UPDATE_STATE`,
`PODGENTS_DAEMON_INFRA_STATE`, `PODGENTS_DAEMON_CONNECT_TOKEN`. `PODGENTS_DAEMON_UPDATE_MODE` can also
be written through `podgents daemon update policy --mode ...`.

## 4. CLI

| Variable / flag | Default | Meaning |
| --- | --- | --- |
| `--config` / `PODGENTS_CLI_CONFIG` | `$XDG_CONFIG_HOME/podgents/cli.json` or `~/.config/podgents/cli.json` | config file, 0600 |
| `--server` / `PODGENTS_SERVER` | config file | control-plane URL |
| `PODGENTS_TOKEN` | config file | platform token; secret |
| `PODGENTS_LANG` / `LC_ALL` / `LC_MESSAGES` / `LANG` | system language | human-readable output language |
| `--output` | `table` | `table` or `json` |

`cli.json` fields: `control_plane_url`, `token`, `language`. The token stays on the machine;
`config show` masks it.

## 5. Self-hosted Compose

`deploy/self-hosted/docker-compose.yml` reads `.env` next to it (copied from `env.example`).

| Variable | Default | Meaning |
| --- | --- | --- |
| `PODGENTS_IMAGE` | `podgents/podgents:<controlplane version>` | control-plane image; upgrades only change the tag |
| `PODGENTS_HTTP_BIND` | empty (all interfaces) | optional bind prefix such as `127.0.0.1:` |
| `PODGENTS_PUBLIC_URL` | `http://localhost:8080` | public URL |
| `PODGENTS_HTTP_PORT` | `8080` | host port |
| `PODGENTS_POSTGRES_VERSION` | `16` | PostgreSQL image version |
| `PODGENTS_POSTGRES_USER` | `podgents` | database user |
| `PODGENTS_POSTGRES_PASSWORD` | required | database password; secret |
| `PODGENTS_POSTGRES_DB` | `podgents` | database name |
| `PODGENTS_SECRET_ENCRYPTION_KEY` | required | base64(32 bytes); secret |
| `PODGENTS_OFFICIAL_RUNTIME_ENABLED` | `false` | bundled Pi runtime |
| `PODGENTS_OFFICIAL_RUNTIME_CAPACITY` | `1` | concurrent runs per workspace |
| `PODGENTS_OFFICIAL_RUNTIME_DIR` | `/data/runtime` | runtime data directory |
| `PODGENTS_OFFICIAL_RUNTIME_URL` | empty (loopback) | callback URL |

`PODGENTS_DATABASE_URL` is generated by Compose. `scripts/self-hosted.sh` provides `up`, `down`,
`status`, `logs` and `backup`.

## 6. Build and desktop

Build variables are listed in [BUILD.md](BUILD.md#5-variables). Desktop signing and variants:

| Variable | Meaning |
| --- | --- |
| `CSC_NAME` | macOS signing identity, e.g. `Developer ID Application: ...` |
| `APPLE_ID` / `APPLE_APP_SPECIFIC_PASSWORD` / `APPLE_TEAM_ID` | Apple ID notarization |
| `APPLE_API_KEY` / `APPLE_API_KEY_ID` / `APPLE_API_ISSUER` | API key notarization |
| `PODGENTS_DESKTOP_SERVER_URL` | instance URL written into the installer |
| `PODGENTS_DESKTOP_UPDATE_URL` | generic update feed written into `app-update.yml` |
| `PODGENTS_DESKTOP_VERSION` / `PODGENTS_DESKTOP_FEED_URL` / `PODGENTS_DESKTOP_ZIP_URL` | installer version, feed or direct URL |
| `PODGENTS_DESKTOP_SHA256` | checksum for direct-URL installs |
| `PODGENTS_DESKTOP_INSTALL_DIR` | install directory, default `/Applications` |
| `PODGENTS_DESKTOP_NO_LAUNCH` | `1` installs without launching |
| `PODGENTS_DESKTOP_FORCE_INSTALL` | `1` reinstalls the same version |

## 7. Image build arguments

| Argument | Default | Meaning |
| --- | --- | --- |
| `CONTROLPLANE_VERSION` / `DAEMON_VERSION` | `versions.env` | versions baked into the control plane and daemon/CLI binaries |
| `COMMIT` | `unknown` | build commit |
| `GOPROXY` | Go default | module proxy for build machines that cannot reach `proxy.golang.org` |

The bundled Pi version is read from `PI_VERSION` in the root `versions.env` and is shared with the
desktop-bundled Pi.

## 8. Services and files

- Control-plane data: PostgreSQL 16; every business table carries `workspace_id`.
- Workspace files: `storage.files_dir`; the self-hosted image mounts `/data`.
- Daemon data: `data_dir` (0700) with `registrations.json` (0600), `runs.jsonl`, `logs/` and
  `workspaces/`.
- CLI config: `cli.json` (0600).
- Services: Linux systemd, macOS LaunchAgent, Windows SCM, rendered by
  `podgents daemon service install`; `deploy/systemd/` and `deploy/launchd/` are reference samples.
