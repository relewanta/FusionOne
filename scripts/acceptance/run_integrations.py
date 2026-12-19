#!/usr/bin/env python3
"""Reproducibly run isolated Go integration profiles inside pinned Go/Docker.

This runner never creates, drops, or mutates a production database. It requires
the task-owned PostgreSQL/Redis integration network and exact fixture DSNs.
"""

import argparse
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[2]
GO_IMAGE = "golang@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f"
NETWORK = "fusion-prod-integration-20261215"
PG = "postgres://p014:p014-local-only@postgres:5432/fusion_p014?sslmode=disable&connect_timeout=3"


def command(profile: str) -> tuple[list[str], dict[str, str], bool]:
    env: dict[str, str] = {}
    setup = False
    if profile == "p006":
        env.update(INTEGRATION_DATABASE_URL="postgres://p006:p006-local-only@postgres:5432/fusion_p006?sslmode=disable&connect_timeout=3", P006_LAB_SCOPE="disposable-scratch")
        tests = "go test -race -p 1 -parallel 1 ./internal/contracts/integration -run ^TestPostgresRemoteJournal$ -count=1 -json"
    elif profile == "p007-candidate":
        env.update(INTEGRATION_DATABASE_URL="postgres://p007:p007-local-only@postgres:5432/fusion_p007?sslmode=disable&connect_timeout=3", P007_LAB_SCOPE="disposable-scratch")
        tests = "go test -race -p 1 -parallel 1 ./internal/db/v1candidate -run ^TestPostgresCandidate$ -count=1 -json"
    elif profile == "p007-restore":
        env.update(INTEGRATION_DATABASE_URL="postgres://p007:p007-local-only@postgres:5432/fusion_p007_restore?sslmode=disable&connect_timeout=3", P007_LAB_SCOPE="disposable-scratch")
        setup = True
        tests = "go test -race -p 1 -parallel 1 ./internal/db/v1candidate -run ^TestPostgresRestoredCandidate$ -count=1 -json"
    elif profile == "p014-v1candidate":
        env.update(INTEGRATION_DATABASE_URL=PG, DATABASE_URL=PG,
                   REDIS_URL="redis:6379", INTEGRATION_REDIS_ADDR="redis:6379",
                   FUSION_P164_NATIVE_DUMP="owned-disposable",
                   FUSION_P165_NATIVE_DUMP="owned-disposable")
        if os.getenv("R1_P014_MONITORING_FIXTURE") == "owned-disposable":
            env["INTEGRATION_PROMETHEUS_URL"] = "http://prometheus:9090"
        setup = True
        tests = "go test -race -p 1 -parallel 1 -timeout=30m ./internal/db/v1candidate -count=1 -json -run __DYNAMIC_P014_TESTS__"
    elif profile == "p014-r1":
        env.update(INTEGRATION_DATABASE_URL=PG, DATABASE_URL=PG, REDIS_URL="redis:6379", INTEGRATION_REDIS_ADDR="redis:6379", R1_DUMP_RESTORE_MATRIX="owned-disposable-only")
        setup = True
        tests = "go test -race -p 1 -parallel 1 -timeout=30m ./internal/r1profile -count=1 -json"
    elif profile in {"p008", "p009", "p010", "p011", "p012", "p013"}:
        env["INTEGRATION_DATABASE_URL"] = f"postgres://p{profile[1:]}:p{profile[1:]}-local-only@postgres:5432/fusion_{profile}?sslmode=disable&connect_timeout=3"
        env["INTEGRATION_REDIS_ADDR"] = "redis:6379"
        packages = {
            "p008": ("TestMFARewrapPostgresCAS", "./internal/repository"),
            "p009": ("TestMiniAppSessionPostgresReloadAndRevoke", "./internal/http/web"),
            "p010": ("TestActivityClockPostgresUTC|TestAccessActivityPostgresSeparationAndExpiry", "./internal/state ./internal/repository"),
            "p011": ("TestSupportIngressConcurrentWebAndUnpaidTelegram|TestSupportIngressErrorsCancelAndNoUnlimitedActor", "./internal/service"),
            "p012": ("TestSupportIngressConcurrentWebAndUnpaidTelegram|TestSupportIngressErrorsCancelAndNoUnlimitedActor|TestSupportAttachmentLifecycleLocal|TestSupportAttachmentDeleteRetryLocal|TestSupportAttachmentUploadFailureRetainsJournal|TestSupportAttachmentRevokedReplayDenied|TestSupportAttachmentRetentionHonorsActiveGrace|TestSupportRequestLockCancellationAndSingleConnection", "./internal/service ./internal/repository"),
            "p013": ("TestOwnerMutationSQLAtomicAuditAndPreconditions|TestOwnerMutationSQLConcurrentRevisionAndRevocation|TestOwnerMutationSQLCreateDeleteAuditRollback|TestOwnerMutationSQLMailingAtomicReplayAndPrivacy|TestOwnerMutationSQLMailingConcurrentReplay|TestOwnerMutationSQLMailingRevocationAfterWait|TestOwnerMutationSQLMailingQueueCommitAndRetry", "./internal/http/admin"),
        }
        pattern, package_args = packages[profile]
        tests = f"go test -race -p 1 -parallel 1 -timeout=15m -count=1 -json -run=^({pattern})$ {package_args}"
        setup = True
    else:
        raise ValueError(profile)
    return tests.split(), env, setup


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("profile", choices=("p006", "p007-candidate", "p007-restore", "p008", "p009", "p010", "p011", "p012", "p013", "p014-v1candidate", "p014-r1"))
    parser.add_argument("--log", type=Path, required=True)
    parser.add_argument("--run", help="optional Go test regexp for a targeted profile check")
    parser.add_argument("--network", default=NETWORK)
    args = parser.parse_args()
    tests, env, setup = command(args.profile)
    if args.run:
        if "__DYNAMIC_P014_TESTS__" in tests:
            marker = tests.index("__DYNAMIC_P014_TESTS__")
            tests[marker - 1:marker + 1] = ["-run=" + args.run]
        else:
            run_flag = next((index for index, value in enumerate(tests) if value == "-run" or value.startswith("-run=")), None)
            if run_flag is None:
                tests.append("-run=" + args.run)
            elif tests[run_flag] == "-run":
                tests[run_flag:run_flag + 2] = ["-run=" + args.run]
            else:
                tests[run_flag] = "-run=" + args.run
    args.log.parent.mkdir(parents=True, exist_ok=True)
    # Create an isolated throwaway network/database when absent. Names and
    # credentials are fixed to this harness and cannot target production.
    networks = subprocess.run(["docker", "network", "ls", "--format", "{{.Name}}"], check=True, text=True, capture_output=True).stdout.splitlines()
    if args.network not in networks:
        subprocess.run(["docker", "network", "create", args.network], check=True, capture_output=True)
    containers = subprocess.run(["docker", "ps", "-a", "--format", "{{.Names}}"], check=True, text=True, capture_output=True).stdout.splitlines()
    pg_name, redis_name = "fusion-prod-integration-postgres-20261215", "fusion-prod-integration-redis-20261215"
    if pg_name not in containers:
        subprocess.run(["docker", "run", "-d", "--name", pg_name, "--network", args.network,
                        "--network-alias", "postgres", "-e", "POSTGRES_USER=p014",
                        "-e", "POSTGRES_PASSWORD=p014-local-only", "-e", "POSTGRES_DB=fusion_p014",
                        "postgres:15-alpine"], check=True, capture_output=True)
    else:
        state = subprocess.run(["docker", "inspect", "-f", "{{.State.Running}}", pg_name], capture_output=True, text=True, check=True).stdout.strip()
        if state != "true":
            subprocess.run(["docker", "start", pg_name], check=True, capture_output=True)
        attached = subprocess.run(["docker", "inspect", "-f", "{{json .NetworkSettings.Networks}}", pg_name], capture_output=True, text=True, check=True).stdout
        if args.network not in attached:
            subprocess.run(["docker", "network", "connect", "--alias", "postgres", args.network, pg_name], check=True, capture_output=True)
    if redis_name not in containers:
        subprocess.run(["docker", "run", "-d", "--name", redis_name, "--network", args.network,
                        "--network-alias", "redis", "redis:7-alpine", "redis-server", "--appendonly", "yes"], check=True, capture_output=True)
    else:
        state = subprocess.run(["docker", "inspect", "-f", "{{.State.Running}}", redis_name], capture_output=True, text=True, check=True).stdout.strip()
        if state != "true":
            subprocess.run(["docker", "start", redis_name], check=True, capture_output=True)
        attached = subprocess.run(["docker", "inspect", "-f", "{{json .NetworkSettings.Networks}}", redis_name], capture_output=True, text=True, check=True).stdout
        if args.network not in attached:
            subprocess.run(["docker", "network", "connect", "--alias", "redis", args.network, redis_name], check=True, capture_output=True)
    for service, ready_command in (
        ("PostgreSQL", ["docker", "exec", pg_name, "pg_isready", "-U", "p014", "-d", "postgres"]),
        ("Redis", ["docker", "exec", redis_name, "redis-cli", "ping"]),
    ):
        for _ in range(60):
            ready = subprocess.run(ready_command, capture_output=True, text=True)
            if ready.returncode == 0 and (service != "Redis" or ready.stdout.strip() == "PONG"):
                break
            time.sleep(1)
        else:
            raise RuntimeError(f"disposable integration {service} did not become ready")
    role_setup = (
        "for n in 006 007 008 009 010 011 012 013; do "
        "if ! psql -U p014 -d postgres -Atqc \"SELECT 1 FROM pg_roles WHERE rolname='p${n}'\" | grep -q 1; then "
        "psql -U p014 -d postgres -v ON_ERROR_STOP=1 -c \"CREATE ROLE p${n} LOGIN SUPERUSER PASSWORD 'p${n}-local-only'\" >/dev/null; fi; "
        "db=fusion_p${n}; psql -U p014 -d postgres -Atqc \"SELECT 1 FROM pg_database WHERE datname='$db'\" | grep -q 1 || createdb -U p014 -O p${n} \"$db\"; "
        "done; psql -U p014 -d postgres -Atqc \"SELECT 1 FROM pg_database WHERE datname='fusion_p007_restore'\" | grep -q 1 || createdb -U p014 -O p007 fusion_p007_restore"
    )
    subprocess.run(["docker", "exec", pg_name, "sh", "-ec", role_setup], check=True, capture_output=True)
    if args.profile == "p007-candidate":
        existing_relations = subprocess.run(
            ["docker", "exec", pg_name, "psql", "-U", "p014", "-d", "fusion_p007", "-Atqc",
             "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN ('r','v','m','S','p')"],
            check=True, text=True, capture_output=True).stdout.strip()
        if existing_relations != "0":
            tests = "go test -race -p 1 -parallel 1 ./internal/db/v1candidate -run ^TestPostgresCandidateRepeatVerification$ -count=1 -json".split()
    docker = [
        "docker", "run", "--rm", "--network", args.network,
        "-v", f"{ROOT}:/workspace", "-v", f"{ROOT / '.quality-artifacts/gomodcache'}:/go/pkg/mod",
        "-v", f"{ROOT / '.quality-artifacts/gocache'}:/root/.cache/go-build", "-w", "/workspace",
        "-e", "GOFLAGS=-p=1", "-e", "GOMAXPROCS=1",
    ]
    if args.profile == "p014-v1candidate":
        docker.extend(("--network-alias", "fusion-r1-canonical"))
    for key, value in env.items():
        docker.extend(("-e", f"{key}={value}"))
    docker.append(GO_IMAGE)
    if setup:
        shell = "set -eu; apt-get update -qq; apt-get install -y -qq postgresql-client python3 >/dev/null; "
        if args.profile == "p007-restore":
            shell += "python3 scripts/acceptance/run_p007_restore_fixture.py; "
        if args.profile == "p014-v1candidate":
            shell += ("go build -o /tmp/mfa-rewrap ./cmd/mfa-rewrap; "
                      "export T011_MFA_REWRAP_BINARY=/tmp/mfa-rewrap; "
                      "python3 scripts/acceptance/run_native_restore_fixtures.py >/tmp/p164-p165-controller.log 2>&1 & native_ctl=$!; "
                      "trap 'kill $native_ctl 2>/dev/null || true' EXIT; ")
        if args.profile == "p014-r1":
            shell += "go build -o /tmp/fusion-main .; install -m 755 /tmp/fusion-main /p214-main; install -m 755 /tmp/fusion-main /p215-main; install -m 755 /tmp/fusion-main /p219-main; python3 scripts/acceptance/run_security_restore_matrix.py >/tmp/r1-matrix-controller.log 2>&1 & ctl=$!; trap 'kill $ctl 2>/dev/null || true' EXIT; "
        if "__DYNAMIC_P014_TESTS__" in tests:
            shell += "test_names=$(go test -list '^Test' ./internal/db/v1candidate | sed -n '/^Test/p' | grep -vE '^(TestPostgresCandidate|TestPostgresCandidateRepeatVerification|TestPostgresRestoredCandidate)$' | paste -sd'|' -); "
            rendered_tests = [f'"^({{test_names}})$"' if value == "__DYNAMIC_P014_TESTS__" else shlex.quote(value) for value in tests]
            shell += "exec " + " ".join(rendered_tests).replace("^({test_names})$", "^(${test_names})$")
        else:
            shell += "exec " + " ".join(shlex.quote(value) for value in tests)
        docker.extend(("sh", "-ec", shell))
    else:
        docker.extend(tests)
    with args.log.open("wb") as stream:
        result = subprocess.run(docker, cwd=ROOT, stdout=stream, stderr=subprocess.STDOUT)
    executed = failed = skipped = 0
    skipped_tests: set[str] = set()
    with args.log.open(encoding="utf-8", errors="replace") as stream:
        for line in stream:
            try:
                event = json.loads(line)
            except json.JSONDecodeError:
                continue
            if event.get("Test") and event.get("Action") == "run":
                executed += 1
            elif event.get("Test") and event.get("Action") == "fail":
                failed += 1
            elif event.get("Test") and event.get("Action") == "skip":
                skipped += 1
                skipped_tests.add(event["Test"])
    print(f"profile={args.profile} exit={result.returncode} run={executed} fail={failed} skip={skipped} log={args.log}")
    if executed == 0:
        print("refusing success: Go test executed no tests", file=sys.stderr)
        return result.returncode or 2
    if failed:
        return result.returncode or 1
    allowed_skips = {
        "p014-v1candidate": {
            "TestT067IndependentOperatorLab",  # explicit operator-lab controller handshake
            "TestBrowserNginxCanonicalFeedPauseCacheAndMissingHalf",
            "TestBrowserNginxOwnerPauseConcurrentCreateAndCurrentRole",
            "TestBrowserNginxPaidKindsCallbackFulfillmentAndSupport",
            "TestBrowserNginxCanonicalCallbackAndImportPipeline",
            "TestBrowserNginxOTPConsentCheckoutAndPause",
            "TestLifecycleSQLSignalChild",  # exercised as a subprocess by its parent test
            "TestOperationalMetricsActualSQLPrivateScrapeNativeAlertsAndPrimaryFailure",
        },
        "p014-r1": {
            "TestAuthorizedDueNativePeriodicAndRestart",
            "TestAuthorizedThousandDueNativeCatchUp",
            "TestAuthorizedCanonicalNativeFlow",
            "TestCanonicalBrowserMini",
            "TestCanonicalDeploymentFixture",
        },
    }.get(args.profile, set()) if not args.run else set()
    if skipped_tests != allowed_skips:
        print(f"unexpected skip set: {sorted(skipped_tests)}", file=sys.stderr)
        return result.returncode or 2
    return result.returncode


if __name__ == "__main__":
    raise SystemExit(main())
