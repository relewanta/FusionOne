ARG GO_MODULE_SOURCE=golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1
FROM ${GO_MODULE_SOURCE} AS module_source
FROM redis:8-alpine AS redis_tools
FROM postgres:15-alpine AS postgres_tools

FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS builder

ARG GO_MODULE_PROXY=https://proxy.golang.org
ARG GO_CHECKSUM_DB=sum.golang.org
ENV GOPROXY=${GO_MODULE_PROXY} GOSUMDB=${GO_CHECKSUM_DB} GOTOOLCHAIN=local GOTELEMETRY=off GOFLAGS="-mod=readonly -p=1" GOMAXPROCS=1 GOGC=20 GOMEMLIMIT=384MiB GOTMPDIR=/go-tmp
WORKDIR /app
RUN mkdir -p /go-tmp && test "$(go env GOVERSION)" = go1.27.5

COPY go.mod go.sum ./
RUN --mount=type=cache,id=fusion-r1-release-go-mod-cache,target=/go/pkg/mod,sharing=locked \
    --mount=type=bind,from=module_source,source=/go,target=/cached-go \
    --mount=type=secret,id=build_ca \
    if [ -r /run/secrets/build_ca ]; then export SSL_CERT_FILE=/run/secrets/build_ca; fi; go mod download && go mod verify

COPY . .

RUN --mount=type=cache,id=fusion-r1-release-go-mod-cache,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,id=fusion-r1-local-go-cache,target=/root/.cache/go-build,sharing=locked \
    CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o remnawave-fusion main.go && \
    CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o owner-mfa-recovery ./cmd/owner-mfa-recovery

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

# Use the distribution's maintained codecs, including libx264 and ffprobe.
# The optional build CA is mounted only for package installation in cloud builds.
RUN --mount=type=secret,id=build_ca \
    if [ -r /run/secrets/build_ca ]; then export SSL_CERT_FILE=/run/secrets/build_ca; fi; \
    apk add --no-cache --upgrade ffmpeg 'libcrypto3>=3.5.10-r0' 'libssl3>=3.5.10-r0' \
        python3 py3-psycopg2 py3-redis libpq age curl
COPY --from=postgres_tools /usr/local/bin/pg_dump /usr/local/bin/pg_restore /usr/local/bin/
COPY --from=redis_tools /usr/local/bin/redis-server /usr/local/bin/redis-cli /usr/local/bin/
COPY scripts/operations/compose_backup.py scripts/operations/fusion_backup.py scripts/operations/online_backup_capture.py scripts/operations/online_backup_publication.py scripts/operations/r1_snapshot_restore_check.py /app/backup/
ARG FUSION_RELEASE_REVISION=local
ENV FUSION_RELEASE_REVISION=${FUSION_RELEASE_REVISION} PYTHONDONTWRITEBYTECODE=1

WORKDIR /app

RUN addgroup -g 10001 fusion && adduser -D -u 10001 -G fusion fusion && mkdir -p static data/uploads && chown -R fusion:fusion static data

COPY --from=builder --chown=fusion:fusion /app/remnawave-fusion .
COPY --from=builder --chown=fusion:fusion /app/ru.json .
COPY --from=builder --chown=fusion:fusion /app/static/logo.png static/logo.png
COPY --from=builder --chown=root:root --chmod=0755 /app/owner-mfa-recovery /usr/local/bin/owner-mfa-recovery

USER fusion

EXPOSE 8081

CMD ["./remnawave-fusion"]
