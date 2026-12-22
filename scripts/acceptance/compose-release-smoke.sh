#!/usr/bin/env bash
set -euo pipefail

: "${FUSION_BACKEND_IMAGE:?set backend commit image}"
: "${FUSION_FRONTEND_IMAGE:?set frontend commit image}"
project="fusion-release-${GITHUB_RUN_ID:-local}-${GITHUB_RUN_ATTEMPT:-0}"
env_file="${RUNNER_TEMP:-/tmp}/${project}.env"
export BACKUP_CONFIG_FILE="$env_file"
export BACKUP_DIRECTORY="${RUNNER_TEMP:-/tmp}/${project}-backups"

cleanup() {
  result=$?
  if ((result != 0)); then
    caddy_id="$(docker compose -p "$project" --env-file "$env_file" -f docker-compose.yml ps -q caddy 2>/dev/null || true)"
    if [[ -n "$caddy_id" ]]; then
      echo "Caddy healthcheck output:" >&2
      docker inspect -f '{{range .State.Health.Log}}{{println .Output}}{{end}}' "$caddy_id" >&2 || true
      echo "Caddy container log:" >&2
      docker logs --tail 80 "$caddy_id" 2>&1 >&2 || true
    fi
  fi
  docker compose -p "$project" --env-file "$env_file" -f docker-compose.yml down --volumes --remove-orphans >/dev/null 2>&1 || true
  rm -f "$env_file"
  sudo rmdir "$BACKUP_DIRECTORY" 2>/dev/null || true
  return "$result"
}
trap cleanup EXIT

secret() { openssl rand -hex 32; }
admin_password="$(openssl rand -base64 36 | tr -d '\n')aA1!"
mfa_key="$(openssl rand -base64 32)"
cat > "$env_file" <<EOF
USER_DOMAIN=account.example.com
ADMIN_DOMAIN=admin.example.com
PUBLIC_DOMAINS=example.com, account.example.com
CADDY_HTTP_PORT=127.0.0.1:19080
CADDY_HTTPS_PORT=127.0.0.1:19443
ADMIN_LOGIN=ci-release-owner
ADMIN_PASSWORD=${admin_password}
POSTGRES_PASSWORD=$(secret)
MIGRATION_PASSWORD=$(secret)
RUNTIME_PASSWORD=$(secret)
JWT_ADMIN_SECRET=$(secret)
JWT_USER_SECRET=$(secret)
MFA_ACTIVE_KEY_ID=ci-key
MFA_ENCRYPTION_KEYS={"ci-key":"${mfa_key}"}
FUSION_SUBNET=10.247.31.0/24
FUSION_EDGE_SUBNET=10.247.32.0/24
FUSION_CADDY_IP=10.247.32.2
FUSION_FRONTEND_IP=10.247.31.3
FUSION_FRONTEND_EDGE_IP=10.247.32.3
FRONTEND_TRUSTED_PROXY_CIDR=10.247.32.2/32
COMPOSE_PROFILES=monitoring
METRICS_TOKEN=$(secret)
FUSION_BACKEND_IMAGE=${FUSION_BACKEND_IMAGE}
FUSION_FRONTEND_IMAGE=${FUSION_FRONTEND_IMAGE}
EOF
chmod 600 "$env_file"

compose=(docker compose -p "$project" --env-file "$env_file" -f docker-compose.yml)

owner_state() {
  "${compose[@]}" exec -T db psql -U postgres -d remnawave -v ON_ERROR_STOP=1 -Atqc \
    "SELECT login || ':' || password_hash || ':' || (SELECT count(*) FROM admin_users) FROM admin_users WHERE login='ci-release-owner'"
}

"${compose[@]}" pull
"${compose[@]}" up -d --wait --wait-timeout 240
init_id="$("${compose[@]}" ps -aq r1-init)"
test -n "$init_id"
test "$(docker inspect -f '{{.State.Status}}:{{.State.ExitCode}}' "$init_id")" = exited:0
state_before="$(owner_state)"
test -n "$state_before"

# The existing alert rules and protected app metrics must load on the default
# Compose path. Telegram values are intentionally absent in this fixture.
for _ in $(seq 1 40); do
  if "${compose[@]}" exec -T prometheus wget -qO- http://127.0.0.1:9090/api/v1/targets 2>/dev/null | grep -q '"health":"up"'; then
    break
  fi
  sleep 2
done
"${compose[@]}" exec -T prometheus wget -qO- http://127.0.0.1:9090/api/v1/targets | grep -q '"health":"up"'
"${compose[@]}" exec -T prometheus wget -qO- http://127.0.0.1:9090/api/v1/rules | grep -q FusionCanonicalScrapeFailed
"${compose[@]}" exec -T alertmanager wget -qO- http://127.0.0.1:9093/-/healthy >/dev/null
test -z "$(docker port "$(${compose[@]} ps -q prometheus)" 2>/dev/null)"
test -z "$(docker port "$(${compose[@]} ps -q alertmanager)" 2>/dev/null)"
"${compose[@]}" stop prometheus alertmanager >/dev/null
"${compose[@]}" exec -T bot ./remnawave-fusion healthcheck >/dev/null
"${compose[@]}" start prometheus alertmanager >/dev/null

# Recreate the stack without deleting volumes. The real init command must replay
# successfully and preserve the first owner's credential and surrounding data.
"${compose[@]}" down --remove-orphans
"${compose[@]}" up -d --wait --wait-timeout 240
state_after="$(owner_state)"
test "$state_before" = "$state_after"
init_id="$("${compose[@]}" ps -aq r1-init)"
test "$(docker inspect -f '{{.State.Status}}:{{.State.ExitCode}}' "$init_id")" = exited:0

echo "PASS: both commit images pulled; real r1-init initialized and replayed; owner state persisted across Compose restart (${FUSION_BACKEND_IMAGE}, ${FUSION_FRONTEND_IMAGE})."
