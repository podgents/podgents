#!/usr/bin/env bash
# Runs the self-hosted Docker Compose deployment: up, down, status, logs, and backup.
#
# Usage:
#   scripts/self-hosted.sh up [--build]
#   scripts/self-hosted.sh down
#   scripts/self-hosted.sh status
#   scripts/self-hosted.sh logs [service]
#   scripts/self-hosted.sh backup
#
# The compose file defaults to deploy/self-hosted/docker-compose.yml and reads .env next to it.
# Override with PODGENTS_COMPOSE_FILE, PODGENTS_ENV_FILE, PODGENTS_BACKUP_DIR, or the PODGENTS_*
# variables documented in docs/CONFIGURATION.md.
set -euo pipefail

usage() {
  awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
COMPOSE_FILE=${PODGENTS_COMPOSE_FILE:-"$ROOT/deploy/self-hosted/docker-compose.yml"}
ENV_FILE=${PODGENTS_ENV_FILE:-"$(dirname "$COMPOSE_FILE")/.env"}
export PODGENTS_ENV_FILE="$ENV_FILE"
BACKUP_DIR=${PODGENTS_BACKUP_DIR:-"$ROOT/dist/backups"}

die() { printf 'self-hosted: %s\n' "$*" >&2; exit 1; }
compose() { docker compose --env-file "$ENV_FILE" -f "$COMPOSE_FILE" "$@"; }

env_value() {
  grep -E "^$1=" "$ENV_FILE" 2>/dev/null | tail -1 | cut -d= -f2-
}

require_env() {
  local key
  [ -f "$ENV_FILE" ] || die "missing $ENV_FILE (copy deploy/self-hosted/env.example and fill it in)"
  for key in PODGENTS_POSTGRES_PASSWORD PODGENTS_SECRET_ENCRYPTION_KEY; do
    [ -n "$(env_value "$key")" ] || die "$ENV_FILE is missing $key"
  done
}

wait_ready() {
  local port=${PODGENTS_HTTP_PORT:-$(env_value PODGENTS_HTTP_PORT)}
  port=${port:-8080}
  for _ in $(seq 1 60); do
    if curl -fsS -m 3 "http://127.0.0.1:${port}/readyz" >/dev/null 2>&1; then
      printf 'ready: http://127.0.0.1:%s\n' "$port"
      return 0
    fi
    sleep 2
  done
  die "control plane did not become ready on port $port; check docker compose logs"
}

command=${1:-}
[ -n "$command" ] || { usage; exit 2; }
shift || true

case "$command" in
  up)
    require_env
    compose up -d "$@"
    wait_ready
    ;;
  down)
    require_env
    compose down "$@"
    ;;
  status)
    require_env
    compose ps
    ;;
  logs)
    require_env
    compose logs --tail=200 -f "$@"
    ;;
  backup)
    require_env
    mkdir -p "$BACKUP_DIR"
    stamp=$(date -u +%Y%m%d-%H%M%S)
    user=${PODGENTS_POSTGRES_USER:-$(env_value PODGENTS_POSTGRES_USER)}
    user=${user:-podgents}
    db=${PODGENTS_POSTGRES_DB:-$(env_value PODGENTS_POSTGRES_DB)}
    db=${db:-podgents}
    compose exec -T postgres pg_dump -U "$user" -Fc "$db" >"$BACKUP_DIR/${stamp}.dump"
    compose exec -T controlplane tar -czf - -C /data . >"$BACKUP_DIR/${stamp}-data.tar.gz"
    url=${PODGENTS_PUBLIC_URL:-$(env_value PODGENTS_PUBLIC_URL)}
    if [ -n "$url" ]; then
      curl -fsS -m 10 "${url%/}/api/v1/meta" >"$BACKUP_DIR/${stamp}-meta.json" || true
    fi
    printf 'backup: %s\n' "$BACKUP_DIR/${stamp}.dump"
    printf 'backup: %s\n' "$BACKUP_DIR/${stamp}-data.tar.gz"
    ;;
  -h | --help | help) usage ;;

  *)
    die "unknown command: $command"
    ;;
esac
