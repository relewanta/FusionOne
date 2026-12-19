#!/usr/bin/env python3
"""Exercise the selected R1 deploy/rollback script on disposable containers."""

from __future__ import annotations

import base64
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
import tarfile
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
COMPOSE_FILE = ROOT / "deploy/r1/compose.yaml"
NETWORK_IMAGE = "postgres:15-alpine"
REDIS_IMAGE = "redis:7-alpine"
PROXY = "https://proxy.golang.org"


def run(args: list[str], *, capture: bool = True, input_text: str | None = None) -> str:
    result = subprocess.run(
        args,
        cwd=ROOT,
        input=input_text,
        text=True,
        stdout=subprocess.PIPE if capture else None,
        stderr=subprocess.STDOUT if capture else None,
    )
    if result.returncode:
        detail = (result.stdout or "")[-1200:] if capture else ""
        raise RuntimeError(f"command failed: {args[0]} {detail}")
    return (result.stdout or "").strip()


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def wait_pg(container: str) -> None:
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline:
        try:
            run(["docker", "exec", container, "pg_isready", "-U", "postgres"])
            return
        except RuntimeError:
            time.sleep(0.5)
    raise TimeoutError("disposable PostgreSQL readiness timeout")


def wait_redis(container: str) -> None:
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        try:
            if run(["docker", "exec", container, "redis-cli", "ping"]) == "PONG":
                return
        except RuntimeError:
            pass
        time.sleep(0.5)
    raise TimeoutError("disposable Redis readiness timeout")


def archive_ref(ref: str, destination: Path) -> None:
    archive = destination.with_suffix(".tar")
    run(["git", "archive", "--format=tar", "--output", str(archive), ref])
    destination.mkdir(mode=0o700)
    with tarfile.open(archive) as stream:
        stream.extractall(destination, filter="data")
    archive.unlink()


def wait_healthy(project: str, profile: Path, deadline: float) -> None:
    while time.monotonic() < deadline:
        ids = run(["docker", "compose", "--env-file", str(profile), "-p", project, "-f", str(COMPOSE_FILE), "ps", "-a", "-q", "bot"]).splitlines()
        if ids:
            state = json.loads(run(["docker", "inspect", ids[0]]))[0]["State"]
            health = state.get("Health", {}).get("Status", state["Status"])
            if state["Status"] == "running" and health == "healthy":
                return
            if state["Status"] in {"exited", "dead"}:
                raise RuntimeError("R1 rollback smoke service exited")
        time.sleep(1)
    raise TimeoutError("R1 rollback smoke backend did not become healthy")


def wait_restart_count(container: str, deadline: float) -> None:
    while time.monotonic() < deadline:
        state = json.loads(run(["docker", "inspect", container]))[0]
        if state["RestartCount"] >= 1:
            return
        time.sleep(0.5)
    raise TimeoutError("isolated R1 backend restart policy was not applied")


def main() -> int:
    if run(["git", "rev-parse", "--verify", "origin/main"]):
        previous_ref = "origin/main"
    else:
        raise RuntimeError("origin/main ref is required to identify the previous release")
    suffix = secrets.token_hex(4)
    project = f"r1rollback{suffix}"
    network = f"r1-rollback-{suffix}"
    postgres = f"r1-rollback-pg-{suffix}"
    redis = f"r1-rollback-redis-{suffix}"
    database = f"r1_rollback_{suffix}"
    operator, app = f"r1op_{suffix}", f"r1app_{suffix}"
    old_tag, current_tag, restart_tag, bad_tag = (f"fusion-r1-rollback-{name}:{suffix}" for name in ("previous", "current", "restart", "candidate"))
    tags = [old_tag, current_tag, restart_tag, bad_tag]
    temp = Path(tempfile.mkdtemp(prefix="r1-rollback-", dir=ROOT / ".quality-artifacts"))
    temp.chmod(0o700)
    contexts = {"previous": temp / "previous", "current": temp / "current"}
    upload_dir = temp / "uploads"
    upload_dir.mkdir(mode=0o750)
    os.chown(upload_dir, 10001, 10001)
    runtime_file, profile_file = temp / "runtime.env", temp / "profile.env"
    runtime_file.chmod(0o600) if runtime_file.exists() else None
    profile_file.chmod(0o600) if profile_file.exists() else None
    postgres_password = secrets.token_urlsafe(24)
    operator_password, app_password = secrets.token_urlsafe(24), secrets.token_urlsafe(24)
    owner_password = secrets.token_urlsafe(32)
    db_url = f"postgres://{app}:{app_password}@postgres:5432/{database}?sslmode=disable"
    migration_url = f"postgres://{operator}:{operator_password}@postgres:5432/{database}?sslmode=disable&options=-crole%3Dfusion_migration"
    pg_started = redis_started = network_created = False
    rollback_images_before: set[str] = set()
    compose_profile: dict[str, str] = {}
    try:
        archive_ref(previous_ref, contexts["previous"])
        archive_ref("HEAD", contexts["current"])
        run(["docker", "network", "create", "--internal", "--driver", "bridge", network])
        network_created = True
        run(["docker", "run", "-d", "--rm", "--name", postgres, "--network", network, "--network-alias", "postgres",
             "-e", "POSTGRES_USER=postgres", "-e", f"POSTGRES_PASSWORD={postgres_password}", "-e", "POSTGRES_DB=postgres",
             "--tmpfs", "/var/lib/postgresql/data:rw,nosuid,nodev,size=768m", NETWORK_IMAGE])
        pg_started = True
        wait_pg(postgres)
        run(["docker", "run", "-d", "--rm", "--name", redis, "--network", network, "--network-alias", "redis",
             REDIS_IMAGE, "redis-server", "--save", "", "--appendonly", "no"])
        redis_started = True
        wait_redis(redis)

        for name, context in contexts.items():
            tag = old_tag if name == "previous" else current_tag
            run(["docker", "build", "--build-arg", f"GO_MODULE_PROXY={PROXY}", "-t", tag, str(context)], capture=False)
        current_image_id = run(["docker", "image", "inspect", "-f", "{{.Id}}", current_tag])
        previous_image_id = run(["docker", "image", "inspect", "-f", "{{.Id}}", old_tag])
        if current_image_id == previous_image_id:
            raise RuntimeError("previous/current release image IDs must differ")

        restart_context = temp / "restart-context"
        restart_context.mkdir(mode=0o700)
        restart_dockerfile = restart_context / "Dockerfile"
        restart_dockerfile.write_text(f"FROM {old_tag}\nCOPY entrypoint.sh /entrypoint.sh\nENTRYPOINT [\"/bin/sh\", \"/entrypoint.sh\"]\n", encoding="utf-8")
        restart_entrypoint = restart_context / "entrypoint.sh"
        restart_entrypoint.write_text(
            "#!/bin/sh\n"
            "set -eu\n"
            'if [ "${1:-}" = "r1-schema-check" ] || [ "${2:-}" = "r1-schema-check" ]; then exec ./remnawave-fusion r1-schema-check; fi\n'
            'if [ ! -e /app/data/uploads/.rollback-smoke-restart-once ]; then touch /app/data/uploads/.rollback-smoke-restart-once; sleep 12; exit 42; fi\n'
            "exec ./remnawave-fusion\n",
            encoding="utf-8",
        )
        restart_entrypoint.chmod(0o755)
        run(["docker", "build", "-f", str(restart_dockerfile), "-t", restart_tag, str(restart_context)], capture=False)
        previous_image_id = run(["docker", "image", "inspect", "-f", "{{.Id}}", restart_tag])

        role_sql = f"""
CREATE ROLE fusion_migration NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE fusion_runtime NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE {operator} LOGIN PASSWORD '{operator_password}' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE {app} LOGIN PASSWORD '{app_password}' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
GRANT fusion_migration TO {operator};
GRANT fusion_runtime TO {app};
CREATE DATABASE {database} OWNER fusion_migration;
"""
        run(["docker", "exec", "-i", postgres, "psql", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1"], input_text=role_sql)
        run(["docker", "exec", postgres, "psql", "-U", "postgres", "-d", database, "-v", "ON_ERROR_STOP=1", "-c", "ALTER SCHEMA public OWNER TO fusion_migration;"])
        run(["docker", "run", "--rm", "--network", network, "-e", f"MIGRATION_DATABASE_URL={migration_url}",
             "--entrypoint", "/app/remnawave-fusion", current_tag, "r1-install"])
        roles_sql = (ROOT / "internal/db/v1candidate/roles.sql").read_text(encoding="utf-8")
        run(["docker", "exec", "-i", postgres, "psql", "-U", "postgres", "-d", database, "-v", "ON_ERROR_STOP=1"], input_text=roles_sql)
        run(["docker", "run", "--rm", "--network", network, "-e", f"MIGRATION_DATABASE_URL={migration_url}",
             "-e", "ADMIN_LOGIN=rollback-owner", "-e", f"ADMIN_PASSWORD={owner_password}",
             "--entrypoint", "/app/remnawave-fusion", current_tag, "r1-owner-init"])

        # The previous release must pass the current schema check before it is
        # accepted as a rollback target. This read-only command also prevents a
        # failed compatibility check from causing a service replacement.
        run(["docker", "run", "--rm", "--network", network, "-e", f"DATABASE_URL={db_url}", restart_tag, "r1-schema-check"])
        marker = f"rollback-{suffix}"
        run(["docker", "exec", postgres, "psql", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-c",
             f"COMMENT ON DATABASE {database} IS '{marker}'"])
        upload_marker = upload_dir / "rollback-marker.txt"
        upload_marker.write_text(marker, encoding="ascii")
        os.chmod(upload_marker, 0o640)

        keyring = {"k1": base64.b64encode(secrets.token_bytes(32)).decode("ascii")}
        runtime = {
            "DATABASE_URL": db_url,
            "R1_AUTH_REDIS_ADDR": "redis:6379",
            "REDIS_URL": "redis://redis:6379",
            "JWT_ADMIN_SECRET": secrets.token_urlsafe(48),
            "JWT_USER_SECRET": secrets.token_urlsafe(48),
            "MFA_ACTIVE_KEY_ID": "k1",
            "MFA_ENCRYPTION_KEYS": json.dumps(keyring, separators=(",", ":")),
            "BOT_TOKEN": "123456789:" + secrets.token_urlsafe(40),
            "USER_DOMAIN": "https://user.acceptance.invalid",
            "ADMIN_DOMAIN": "https://admin.acceptance.invalid",
            "MINI_APP_URL": "https://user.acceptance.invalid/app/",
            "R1_VERIFIED_CLOCK_SKEW": "30s",
            "TELEGRAM_EXCHANGE_TTL_SECONDS": "120",
            "TELEGRAM_SESSION_TTL_SECONDS": "600",
            "ADMIN_MFA_OPTIONAL_LOCAL": "false",
            "R1_BUSINESS_POLICY": '{"quote_ttl":"1m","data_policy_ref":"acceptance-only-no-publication"}',
        }
        runtime_file.write_text("".join(f"{key}={value}\n" for key, value in runtime.items()), encoding="utf-8")
        runtime_file.chmod(0o600)
        compose_profile = {
            "FUSION_R1_BACKEND_IMAGE": restart_tag,
            "FUSION_R1_FRONTEND_IMAGE": old_tag,
            "FUSION_R1_RUNTIME_ENV": str(runtime_file),
            "FUSION_R1_UPLOADS_DIR": str(upload_dir),
            "FUSION_R1_NETWORK": network,
            "FUSION_FRONTEND_IP": "172.31.254.10",
            "FUSION_R1_BIND_PORT": str(free_port()),
            "FRONTEND_TRUSTED_PROXY_CIDR": "172.31.254.1/32",
            "FUSION_BACKEND_MEMORY": "1024m",
            "FUSION_BACKEND_CPUS": "1.0",
            "FUSION_BACKEND_PIDS": "256",
            "FUSION_FRONTEND_MEMORY": "256m",
            "FUSION_FRONTEND_CPUS": "0.50",
            "FUSION_FRONTEND_PIDS": "64",
            "FUSION_LOG_MAX_SIZE": "5m",
            "FUSION_LOG_MAX_FILES": "2",
        }
        profile_file.write_text("".join(f"{key}={value}\n" for key, value in compose_profile.items()), encoding="utf-8")
        profile_file.chmod(0o600)
        compose = ["docker", "compose", "--env-file", str(profile_file), "-p", project, "-f", str(COMPOSE_FILE)]
        run([*compose, "config", "-q"])
        run([*compose, "up", "-d", "--no-deps", "bot"])
        wait_healthy(project, profile_file, time.monotonic() + 75)
        running = run([*compose, "ps", "-q", "bot"]).splitlines()
        if len(running) != 1:
            raise RuntimeError("R1 rollback smoke backend container is ambiguous")
        limits = run(["docker", "inspect", "-f",
                      "{{.HostConfig.Memory}}|{{.HostConfig.NanoCpus}}|{{.HostConfig.PidsLimit}}|{{.HostConfig.RestartPolicy.Name}}",
                      running[0]])
        if limits != "1073741824|1000000000|256|unless-stopped":
            raise RuntimeError(f"isolated R1 backend resource/restart limits differ from the selected profile: {limits}")
        wait_restart_count(running[0], time.monotonic() + 45)
        wait_healthy(project, profile_file, time.monotonic() + 75)
        restarted = json.loads(run(["docker", "inspect", running[0]]))[0]
        if restarted["State"]["Status"] != "running" or restarted["RestartCount"] < 1:
            raise RuntimeError(f"isolated R1 backend did not restart after process termination: {restarted['State']['Status']}/{restarted['RestartCount']}")

        # Build a candidate that allows the exact schema-check command but
        # exits on normal app start, forcing the real helper into rollback.
        candidate_context = temp / "candidate-context"
        candidate_context.mkdir(mode=0o700)
        dockerfile = candidate_context / "Dockerfile"
        dockerfile.write_text(
            f"FROM {current_tag}\n"
            'ENTRYPOINT ["/bin/sh", "-ec", '
            '"if [ \\"$2\\" = r1-schema-check ]; then exec ./remnawave-fusion r1-schema-check; fi; exit 42", '
            '"sh"]\n',
            encoding="utf-8",
        )
        run(["docker", "build", "-f", str(dockerfile), "-t", bad_tag, str(candidate_context)], capture=False)
        profile_name = str(profile_file)
        environment = dict(os.environ)
        environment.update({
            "FUSION_COMPOSE_FILE": str(COMPOSE_FILE),
            "FUSION_COMPOSE_ENV_FILE": profile_name,
            "FUSION_COMPOSE_PROJECT_NAME": project,
            "FUSION_BACKEND_IMAGE_VARIABLE": "FUSION_R1_BACKEND_IMAGE",
            "FUSION_DEPLOY_WAIT_SECONDS": "20",
        })
        rollback_images_before = set(run(["docker", "image", "ls", "--format", "{{.Repository}}:{{.Tag}}"]).splitlines())
        deployment = subprocess.run([str(ROOT / "scripts/operations/deploy_backend_preflight.sh"), bad_tag],
                                    cwd=ROOT, env=environment, text=True, capture_output=True, check=False)
        if deployment.returncode == 0:
            raise RuntimeError("failing candidate unexpectedly became healthy")
        if "previous backend image restored and healthy" not in deployment.stderr:
            raise RuntimeError("rollback image did not return healthy")
        wait_healthy(project, profile_file, time.monotonic() + 45)
        running = run([*compose, "ps", "-a", "-q", "bot"]).splitlines()
        if len(running) != 1 or run(["docker", "inspect", "-f", "{{.Image}}", running[0]]) != previous_image_id:
            raise RuntimeError("previous release image is not the active R1 backend")
        preserved_db = run(["docker", "exec", postgres, "psql", "-U", "postgres", "-d", "postgres", "-Atqc",
                            f"SELECT shobj_description(oid,'pg_database') FROM pg_database WHERE datname='{database}'"])
        if preserved_db != marker or upload_marker.read_text(encoding="ascii") != marker:
            raise RuntimeError("database or upload marker did not survive rollback")
        print("PASS: R1 CPU/RAM/PID/restart settings verified; backend restarted after controlled process exit; distinct previous/current images; failed candidate rolled back; DB/uploads markers preserved.")
        print(f"profile={project}; database={database}; network=internal; no provider credentials or public endpoints used")
        return 0
    finally:
        if compose_profile:
            compose = ["docker", "compose", "--env-file", str(profile_file), "-p", project, "-f", str(COMPOSE_FILE)]
            subprocess.run([*compose, "down", "--remove-orphans"], cwd=ROOT, check=False, capture_output=True)
        for container, started in ((redis, redis_started), (postgres, pg_started)):
            if started:
                subprocess.run(["docker", "stop", "--time", "5", container], check=False, capture_output=True)
        if network_created:
            subprocess.run(["docker", "network", "rm", network], check=False, capture_output=True)
        subprocess.run(["docker", "image", "rm", *tags], check=False, capture_output=True)
        if rollback_images_before:
            rollback_images_after = set(subprocess.run(
                ["docker", "image", "ls", "--format", "{{.Repository}}:{{.Tag}}"],
                cwd=ROOT, text=True, capture_output=True, check=False,
            ).stdout.splitlines())
            generated_rollback_tags = sorted(
                tag for tag in rollback_images_after - rollback_images_before
                if tag.startswith("fusion-r1-rollback-backend-")
            )
            if generated_rollback_tags:
                subprocess.run(["docker", "image", "rm", *generated_rollback_tags], check=False, capture_output=True)
        shutil.rmtree(temp, ignore_errors=True)


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Exception as error:
        print(f"R1 rollback smoke failed: {type(error).__name__}", file=os.sys.stderr)
        if os.getenv("R1_ROLLBACK_DEBUG") == "1":
            raise
        raise SystemExit(1)
