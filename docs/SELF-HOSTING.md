# Self-Hosting

One control-plane image serves both the API and the web client on the same origin. The only required
dependency is PostgreSQL 16; there is no Redis, message queue, object storage or call to a hosted
service. Configuration keys are listed in [CONFIGURATION.md](CONFIGURATION.md).

## 1. Install with Docker Compose

Requirements: Docker 24+ with Compose v2, 2 vCPU, 2 GiB RAM and 10 GiB disk to start.

```bash
# Build the image from the repository root (version comes from versions.env)
docker build -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .

cd deploy/self-hosted
cp env.example .env
# Required: PODGENTS_POSTGRES_PASSWORD, PODGENTS_SECRET_ENCRYPTION_KEY, PODGENTS_PUBLIC_URL
openssl rand -base64 32          # for PODGENTS_SECRET_ENCRYPTION_KEY
docker compose up -d
# or from the repository root: scripts/self-hosted.sh up
docker compose ps                # controlplane becomes healthy
```

Compose orders the first start: `postgres` healthy -> one-shot `migrate` service runs `migrate up`
(exit on failure, the control plane never starts on an unmigrated database) -> `controlplane` passes
`/readyz`.

Verify:

```bash
curl -fsS http://localhost:8080/healthz        # {"status":"ok",...}
curl -fsS http://localhost:8080/readyz         # ok only while the database is reachable
curl -fsS http://localhost:8080/api/v1/meta    # instance name, versions and effective limits
```

Open `PODGENTS_PUBLIC_URL`, register the first account and create a workspace. A reverse proxy only
needs to forward `/`; SSE (`/api/v1/workspaces/*/events/stream`) requires buffering off and a relaxed
read timeout.

### Compression

The control plane compresses JSON responses itself when the client sends `Accept-Encoding: gzip`.
`text/event-stream`, pre-encoded artifact downloads and responses under 1 KiB stay uncompressed.
There is nothing to configure for the default path, but a proxy must not break it:

- Never strip or rewrite `Content-Encoding` for `/api/`.
- If the proxy compresses instead, `gzip_types` must include `application/json` (nginx and openresty
  omit it by default).
- If `gzip_proxied` is set, include at least `any` (or `auth`), otherwise requests carrying
  `Authorization` are not compressed.

To compress at the proxy only, set `http.compress: false` and use
`gzip on; gzip_types application/json; gzip_proxied any; gzip_min_length 1024;`. Do not compress on
both sides.

### Reverse proxy and WebSockets

`podgents ssh` (`/api/v1/shell/ssh`), the web terminal (`/api/v1/shell/web`), and live remote
desktop/browser stage streaming and takeover (`/api/v1/bot/stage/web`) use WebSockets on the
existing HTTPS port. Add the following inside the site's `server { }` block; the rest of `/` still
forwards to the control plane (set `proxy_set_header X-Forwarded-Proto $scheme;` on proxied
locations so HSTS headers are emitted on HTTPS requests).

```nginx
location = /api/v1/shell/ssh {
    proxy_pass http://controlplane:8080;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_read_timeout 28800s;
    proxy_send_timeout 28800s;
}

location = /api/v1/shell/web {
    proxy_pass http://controlplane:8080;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_read_timeout 28800s;
    proxy_send_timeout 28800s;
}

location = /api/v1/bot/stage/web {
    proxy_pass http://controlplane:8080;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_read_timeout 28800s;
    proxy_send_timeout 28800s;
}

# Other shell endpoints are plain HTTP but must not be buffered either.
location ^~ /api/v1/shell/ {
    proxy_pass http://controlplane:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
}
```

`proxy_read_timeout` covers the 8-hour session cap. The web terminal sends a WebSocket ping every
30 seconds, the CLI SSH transport sends a keepalive every 30 seconds, and `/api/v1/bot/stage/web`
sends a WebSocket ping every 25 seconds. Without forwarding `Upgrade` and `Connection "upgrade"`
(for example, when a catch-all `location /` clears `Connection`), WebSocket handshakes for terminals
and remote desktop/browser live view fail with `400 Bad Request`.

## 2. Secrets and persistent data

| Data | Location | Backup |
| --- | --- | --- |
| Database (all business data) | volume `podgents_podgents-db` | logical `pg_dump` backup (section 5) |
| Workspace files | volume `podgents_podgents-data` (`/data/files`) | archive the volume |
| Official runtime data | volume `podgents_podgents-data` (`/data/runtime`) | archive with the volume |
| Secrets (connection credentials, registry passwords) | encrypted in the database, key from `PODGENTS_SECRET_ENCRYPTION_KEY` | back up with the database; keep the key separately |

`PODGENTS_SECRET_ENCRYPTION_KEY` lives only in the environment and must stay unchanged across restarts
and upgrades. Without it the stored ciphertext cannot be decrypted, and the UI shows the secret as
unavailable instead of pretending it works. Never commit `.env`.

## 3. Registration, mail and OAuth

```yaml
auth:
  allow_registration: false   # invitation-only
  providers: [password, email, github, google]
  mail:
    mode: smtp                # required for email codes and password reset
```

SMTP credentials come from `PODGENTS_SMTP_HOST`, `PORT`, `USERNAME`, `PASSWORD` and `FROM`. GitHub and
Google also require the callback `https://<instance>/login/oauth/github` (or `/google`) registered in
the provider application, plus `PODGENTS_GITHUB_CLIENT_ID`/`_SECRET` and
`PODGENTS_GOOGLE_CLIENT_ID`/`_SECRET`. Methods without credentials never appear on the login page.

## 4. Official runtime

The image bundles Pi and a local executor, disabled by default. Set `official_runtime.enabled: true`
(or `PODGENTS_OFFICIAL_RUNTIME_ENABLED=true`) to register the executor and offer "official runtime"
when creating an agent. Model endpoints, protocol, model list and keys are configured per workspace
under Settings -> Model Services; keys are write-only. The bundled Pi version is pinned in
`versions.env` (`PI_VERSION`) and only changes when the image is rebuilt.

The official runtime shares the control-plane container and account: use it for trusted,
single-team deployments. Hosted multi-tenant deployments need per-run isolation beyond this.
`/api/v1/meta` exposes `features.official_runtime`, and a hosted instance logs a same-account boundary
warning at startup. The platform never assigns cluster or build work to the official runtime.

## 5. Upgrade

1. Back up first (section 6). Upgrades do not roll data back automatically; `migrate down` only rolls
   back schema.
2. Diff the shipped `controlplane.yaml` against the mounted configuration and add new keys. Missing
   keys default to empty and are omitted from responses, so a feature can fail silently (for example
   a missing `artifacts.desktop_version` breaks desktop update checks).
3. Switch the image tag and restart: `PODGENTS_IMAGE=podgents/podgents:<new> docker compose up -d`.
   The `migrate` service runs `migrate up` first, in a single transaction; on failure the control plane
   is not started.
4. Check `curl /api/v1/meta`, `docker compose ps`, and that fields you rely on are present. The
   startup log warns with `artifacts_component_version_unset` when the manifest declares a version the
   configuration leaves empty.
5. Incompatible migrations fail `migrate up` with an explicit error. Keep the old image and restore
   the database backup; never use `migrate down` in production instead of a restore.

The database schema was consolidated into a single baseline. A database created by an earlier release
is adopted in place by `migrate up`: the runner records the baseline and skips replaying DDL. Nothing
to run by hand.

### Daemon upgrades

Daemons on Linux and macOS are managed by a version selector; upgrading only rewrites selector state in
the data directory. No new enrollment command, no root edit of the service unit.

```bash
podgents daemon update policy --mode notify   # auto | notify (default) | off
podgents daemon update status

# From the UI: Infrastructure -> Machines -> select targets -> push
# Or: POST /api/v1/workspaces/<id>/machines/updates {"machine_ids":[...]}
```

A push announces the target version, downloads and verifies sha256 while idle, stages it under
`data_dir/bin/versions/<version>-<sha>`, drains work, writes the selector and exits. The service
manager starts the new version; it is ready only after registration and an acknowledged heartbeat. A
third failed start falls back to the previous version and blocks that artifact hash in
`bin/blocked.json`.

- Every artifact shares one release version. `artifacts.version`, `manifest.json` and the
  `podgents-agent-*` filename must match; the control plane fails closed on a mismatch.
- "Converged" is string equality; "should push" is a semver comparison. A new version number without
  matching artifacts is rejected (`target_not_in_release`). `latest` is never accepted.
- Machines with a privileged executor run the infra unit as a second managed unit
  (`service-run --role infra`); restart `podgents-daemon-infra` during a quiet window to align it after
  an upgrade.
- Installations without `update-v1` need one re-run of the install script (it adds
  `service install --managed`).
- Daemons below `support.min_daemon_version` stop claiming new work and show "version too low";
  in-flight work is unaffected.

## 6. Backup and restore

```bash
# Backup: database + file volume + version marker (same as scripts/self-hosted.sh backup)
mkdir -p backup
docker compose exec -T postgres pg_dump -U podgents -Fc podgents > backup/podgents-$(date +%F).dump
docker run --rm -v podgents_podgents-data:/data:ro -v "$PWD/backup":/backup alpine \
  tar -czf /backup/podgents-files-$(date +%F).tar.gz -C /data .
curl -fsS http://localhost:8080/api/v1/meta > backup/meta-$(date +%F).json
```

```bash
# Restore: stop the control plane, restore database and files, start again
docker compose stop controlplane
docker compose exec -T postgres pg_restore -U podgents -d podgents --clean --if-exists < backup/<dump>
docker run --rm -v podgents_podgents-data:/data -v "$PWD/backup":/backup alpine \
  sh -c 'rm -rf /data/* && tar -xzf /backup/<files.tar.gz> -C /data'
docker compose start controlplane
```

After restoring, sign in, open a topic with attachments, and check release history and stats.
`PODGENTS_SECRET_ENCRYPTION_KEY` must match the backup, otherwise secrets stay unreadable.

## 7. No hidden official dependencies

The only external dependencies are PostgreSQL, optional SMTP, and the Git repositories, registries and
Kubernetes clusters the operator connects. The repository contains no fixed address of a hosted
service: OAuth endpoints are configurable and only used when client credentials exist. Builds, releases,
logs and metrics run on the operator's machines and clusters. Install, sign-in, workspaces, topics and
files work on an isolated network.

## 8. Without containers

The release archive `podgents-<version>-<os>-<arch>.tar.gz` contains:

```text
podgents-controlplane     control-plane binary
web/                      web assets (point http.web_dir here)
controlplane.yaml         production sample (secrets and database.url injected via environment)
```

`http.web_dir` and `storage.files_dir` are relative (`web`, `data/files`) inside the archive, so it can
run from the unpacked directory:

```bash
PODGENTS_DATABASE_URL='postgres://...' \
PODGENTS_SECRET_ENCRYPTION_KEY="$(openssl rand -base64 32)" \
./podgents-controlplane migrate up -config controlplane.yaml
PODGENTS_DATABASE_URL='postgres://...' PODGENTS_SECRET_ENCRYPTION_KEY='...' \
./podgents-controlplane serve -config controlplane.yaml
```

`podgents-agent-<version>-<os>-<arch>.tar.gz` contains a single `podgents` binary (CLI + daemon).
Unpack it, run `./podgents daemon service install --managed`, then enroll the machine with
`./podgents daemon enroll --server <url> --token <connect-token>`. Service definitions are rendered by
the command; `deploy/systemd/` and `deploy/launchd/` are reference samples only.
