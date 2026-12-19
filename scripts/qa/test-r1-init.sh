#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
free -h
df -h .
mkdir -p .quality-artifacts/logs
network=""
postgres=""
cleanup() {
  if [[ -n "$postgres" ]]; then docker rm -f "$postgres" >/dev/null 2>&1 || true; fi
  if [[ -n "$network" ]]; then docker network rm "$network" >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT

network=$(docker network create "fusion-init-qa-${RANDOM}-$$")
postgres=$(docker run -d --rm --network "$network" --network-alias postgres \
  --memory 512m --tmpfs /var/lib/postgresql/data:rw,size=256m \
  -e POSTGRES_USER=p014 -e POSTGRES_PASSWORD=p014-local-only \
  -e POSTGRES_DB=fusion_stage4_fixture postgres:15-alpine)
for attempt in {1..60}; do
  if docker exec "$postgres" pg_isready -U p014 -d fusion_stage4_fixture >/dev/null 2>&1; then break; fi
  sleep 1
done
docker exec "$postgres" pg_isready -U p014 -d fusion_stage4_fixture >/dev/null
docker exec "$postgres" createdb -U p014 fusion_p014

docker run --rm --network "$network" --memory 850m --memory-swap 1600m --cpus 1 \
  -v "$PWD:/app" -v fusion-go-build-cache:/root/.cache/go-build \
  -v fusion-go-module-cache:/go/pkg/mod -w /app \
  -e GOFLAGS=-p=1 -e GOMAXPROCS=1 -e GOGC=30 -e GOMEMLIMIT=512MiB \
  -e 'R1_INIT_TEST_ADMIN_URL=postgres://p014:p014-local-only@postgres:5432/fusion_stage4_fixture?sslmode=disable' \
  -e 'INTEGRATION_DATABASE_URL=postgres://p014:p014-local-only@postgres:5432/fusion_p014?sslmode=disable&connect_timeout=3' \
  golang:1.27.5-alpine go test -gcflags=github.com/redis/go-redis/v9=-l -count=1 \
  -run '^(TestInitializeCanonicalIsolated|TestBusinessSettingsSQLUpgradePreservesPreviousR1)$' \
  ./internal/r1profile ./internal/db/v1candidate \
  2>&1 | tee .quality-artifacts/logs/stage4-qa.log
