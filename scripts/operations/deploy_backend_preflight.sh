#!/usr/bin/env bash
set -Eeuo pipefail

# Deploy one backend image only after that exact image verifies the live R1
# schema read-only. This catches canonical fingerprint drift before Compose
# replaces the currently serving process.
candidate=${1:?usage: deploy_backend_preflight.sh IMAGE}
container=${FUSION_BACKEND_CONTAINER:-remnawave-fusion}
wait_seconds=${FUSION_DEPLOY_WAIT_SECONDS:-90}
compose_file=${FUSION_COMPOSE_FILE:-docker-compose.yml}
compose_env_file=${FUSION_COMPOSE_ENV_FILE:-}
compose_project=${FUSION_COMPOSE_PROJECT_NAME:-}
image_variable=${FUSION_BACKEND_IMAGE_VARIABLE:-FUSION_BACKEND_IMAGE}
[[ "$image_variable" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] || { echo 'invalid backend image variable' >&2; exit 2; }

compose() {
  local args=()
  [[ -z "$compose_env_file" ]] || args+=(--env-file "$compose_env_file")
  [[ -z "$compose_project" ]] || args+=(-p "$compose_project")
  [[ -n "${FUSION_COMPOSE_FILE:-}" ]] && args+=(-f "$compose_file")
  docker compose "${args[@]}" "$@"
}

container_ref() {
  local current
  current=$(compose ps -a -q bot 2>/dev/null || true)
  printf '%s' "${current:-$container}"
}

set_candidate_image() {
  export "$image_variable=$1"
  # Retain compatibility with compose files that use this older online-image
  # override while R1 profile files consume FUSION_R1_BACKEND_IMAGE.
  export FUSION_ONLINE_BACKEND_IMAGE="$1"
}

current_id=$(docker inspect --format '{{.Image}}' "$(container_ref)")
docker image inspect "$candidate" >/dev/null
candidate_id=$(docker image inspect --format '{{.Id}}' "$candidate")

if [[ "$candidate_id" == "$current_id" ]]; then
  echo 'candidate is already deployed; no changes made'
  exit 0
fi

rollback="fusion-r1-rollback-backend-$(date -u +%Y%m%dt%H%M%Sz)-${current_id#sha256:}"
rollback=${rollback:0:94}:local
rollback_created=0
if docker image inspect "$current_id" >/dev/null 2>&1; then
  docker image tag "$current_id" "$rollback"
  rollback_created=1
else
  rollback=${FUSION_BACKEND_ROLLBACK_IMAGE:-}
  if [[ -z "$rollback" ]] || ! docker image inspect "$rollback" >/dev/null 2>&1; then
    echo 'current backend image is unavailable and no verified rollback image was supplied' >&2
    exit 1
  fi
fi

# Uses the selected service runtime environment and the exact candidate image;
# the command only reads and verifies the canonical schema fingerprint.
set_candidate_image "$candidate"
if ! compose run --rm --no-deps bot ./remnawave-fusion r1-schema-check; then
  if (( rollback_created )); then docker image rm "$rollback" >/dev/null; fi
  echo 'candidate failed the read-only schema preflight; current backend is untouched' >&2
  exit 1
fi

wait_healthy() {
  local remaining=$wait_seconds state
  while (( remaining > 0 )); do
    state=$(docker inspect --format '{{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$(container_ref)" 2>/dev/null || true)
    [[ "$state" == 'running|healthy' ]] && return 0
    [[ "$state" == exited\|* || "$state" == dead\|* ]] && return 1
    sleep 2
    remaining=$((remaining - 2))
  done
  return 1
}

set_candidate_image "$candidate"
if compose up -d --no-deps bot && wait_healthy; then
  echo 'candidate backend is healthy'
  exit 0
fi

echo 'candidate did not become healthy; restoring the previous backend image' >&2
set_candidate_image "$rollback"
if compose up -d --no-deps bot && wait_healthy; then
  echo 'previous backend image restored and healthy' >&2
else
  echo 'rollback start failed; operator intervention required' >&2
fi
exit 1
