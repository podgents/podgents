#!/usr/bin/env bash
# Release smoke test: exercises the core HTTP paths of a running instance.
#
# Prerequisite: deploy/self-hosted/docker compose is running and BASE points at the instance.
# Usage: BASE=http://localhost:8080 scripts/smoke.sh
#
# Covers probes, registration, sign-in, workspace/project/topic creation, messages, file
# upload/download, stats overview, the SSE stream and session revocation. Everything uses real
# HTTP and never touches the database directly.
set -euo pipefail

BASE="${BASE:-http://localhost:8080}"
STAMP="smoke-$(date +%s)"
EMAIL="${STAMP}@podgents.test"
PASS="podgents-smoke-pass"

say() { printf '\n=== %s ===\n' "$1"; }
fail() { printf 'FAIL: %s\n' "$1" >&2; exit 1; }

say "probes"
curl -fsS "${BASE}/healthz" >/dev/null || fail "healthz"
curl -fsS "${BASE}/readyz" >/dev/null || fail "readyz"
curl -fsS "${BASE}/api/v1/meta" | jq -e '.product == "podgents"' >/dev/null || fail "meta"

say "register"
REG=$(curl -fsS -X POST "${BASE}/api/v1/auth/register" \
  -H 'Content-Type: application/json' -H "Idempotency-Key: ${STAMP}-reg" \
  -d "{\"email\":\"${EMAIL}\",\"password\":\"${PASS}\",\"display_name\":\"Smoke Test\",\"locale\":\"zh-CN\",\"timezone\":\"Asia/Shanghai\"}")
echo "${REG}" | jq -e '.user.email' >/dev/null || fail "register"

say "login"
TOKEN=$(curl -fsS -X POST "${BASE}/api/v1/auth/login" \
  -H 'Content-Type: application/json' -H "Idempotency-Key: ${STAMP}-login" \
  -d "{\"provider\":\"password\",\"email\":\"${EMAIL}\",\"password\":\"${PASS}\"}" | jq -r '.token')
[ -n "${TOKEN}" ] && [ "${TOKEN}" != "null" ] || fail "login token"
AUTH=(-H "Authorization: Bearer ${TOKEN}")

say "workspace"
WS=$(curl -fsS -X POST "${BASE}/api/v1/workspaces" "${AUTH[@]}" \
  -H 'Content-Type: application/json' -H "Idempotency-Key: ${STAMP}-ws" \
  -d "{\"name\":\"冒烟空间 ${STAMP}\"}")
WSID=$(echo "${WS}" | jq -r '.id')
[ -n "${WSID}" ] && [ "${WSID}" != "null" ] || fail "workspace id"
echo "workspace=${WSID}"

say "project"
PROJ=$(curl -fsS -X POST "${BASE}/api/v1/workspaces/${WSID}/projects" "${AUTH[@]}" \
  -H 'Content-Type: application/json' -H "Idempotency-Key: ${STAMP}-proj" \
  -d '{"name":"冒烟项目","description":"发行冒烟"}')
PROJID=$(echo "${PROJ}" | jq -r '.id')
[ -n "${PROJID}" ] && [ "${PROJID}" != "null" ] || fail "project id"
echo "project=${PROJID}"

say "topic + message"
TOPIC=$(curl -fsS -X POST "${BASE}/api/v1/workspaces/${WSID}/topics" "${AUTH[@]}" \
  -H 'Content-Type: application/json' -H "Idempotency-Key: ${STAMP}-topic" \
  -d "{\"title\":\"发行冒烟话题 ${STAMP}\",\"visibility\":\"public\",\"mode\":\"directed\",\"project_id\":\"${PROJID}\",\"first_message\":{\"body_format\":\"markdown\",\"body\":\"自部署实例的首条内容\"}}")
TOPICID=$(echo "${TOPIC}" | jq -r '.id')
[ -n "${TOPICID}" ] && [ "${TOPICID}" != "null" ] || fail "topic id"
MSG=$(curl -fsS -X POST "${BASE}/api/v1/workspaces/${WSID}/topics/${TOPICID}/messages" "${AUTH[@]}" \
  -H 'Content-Type: application/json' -H "Idempotency-Key: ${STAMP}-msg" \
  -d '{"body_format":"markdown","body":"自部署实例的真实消息"}')
echo "${MSG}" | jq -e '.id' >/dev/null || fail "message"
echo "topic=${TOPICID}"

say "file upload/download"
printf 'podgents smoke file content %s\n' "${STAMP}" > /tmp/podgents-smoke-upload.txt
UP=$(curl -fsS -X POST "${BASE}/api/v1/workspaces/${WSID}/files" "${AUTH[@]}" \
  -H "Idempotency-Key: ${STAMP}-file" -F 'file=@/tmp/podgents-smoke-upload.txt;type=text/plain;filename=smoke.txt')
FILEID=$(echo "${UP}" | jq -r '.id')
[ -n "${FILEID}" ] && [ "${FILEID}" != "null" ] || fail "file id"
curl -fsS "${BASE}/api/v1/workspaces/${WSID}/files/${FILEID}/content" "${AUTH[@]}" > /tmp/podgents-smoke-download.txt
cmp -s /tmp/podgents-smoke-upload.txt /tmp/podgents-smoke-download.txt || fail "file roundtrip differs"
echo "file=${FILEID} roundtrip=ok"

say "stats overview"
FROM=$(date -u -v-1d +%Y-%m-%dT%H:00:00Z 2>/dev/null || date -u -d '1 day ago' +%Y-%m-%dT%H:00:00Z)
TO=$(date -u -v+1d +%Y-%m-%dT%H:00:00Z 2>/dev/null || date -u -d '1 day' +%Y-%m-%dT%H:00:00Z)
STATS=$(curl -fsS "${BASE}/api/v1/workspaces/${WSID}/stats/overview?from=${FROM}&to=${TO}" "${AUTH[@]}")
echo "${STATS}" | jq -e '.range.from and .range.to' >/dev/null || fail "stats"
echo "stats_window=${FROM}..${TO}"

say "events stream"
curl -fsS -N --max-time 3 "${BASE}/api/v1/workspaces/${WSID}/events/stream?after=0" "${AUTH[@]}" 2>/dev/null | head -c 400 | tee /tmp/podgents-smoke-sse.txt >/dev/null || true
[ -s /tmp/podgents-smoke-sse.txt ] || fail "events stream empty"
echo "sse bytes=$(wc -c < /tmp/podgents-smoke-sse.txt | tr -d ' ')"

say "cross-workspace rejection"
FOREIGN=$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/api/v1/workspaces/00000000-0000-4000-8000-000000000000/topics" "${AUTH[@]}")
[ "${FOREIGN}" = "404" ] || [ "${FOREIGN}" = "403" ] || fail "foreign workspace status ${FOREIGN}"
echo "foreign_workspace_status=${FOREIGN}"

say "logout"
curl -fsS -X DELETE "${BASE}/api/v1/auth/session" "${AUTH[@]}" -H "Idempotency-Key: ${STAMP}-logout" -o /dev/null || fail "logout"
AFTER=$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/api/v1/workspaces" "${AUTH[@]}")
[ "${AFTER}" = "401" ] || fail "revoked session status ${AFTER}"
echo "revoked_session_status=${AFTER}"

printf '\nSMOKE OK workspace=%s topic=%s file=%s email=%s\n' "${WSID}" "${TOPICID}" "${FILEID}" "${EMAIL}"
