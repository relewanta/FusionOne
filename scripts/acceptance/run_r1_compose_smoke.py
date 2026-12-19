#!/usr/bin/env python3
"""Build and boot the canonical R1 Compose profile on disposable PG/Redis."""

from __future__ import annotations

import base64
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
import tempfile
import time
import traceback
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
COMPOSE_FILE = ROOT / "deploy/r1/compose.yaml"
BACKEND_TAG = "fusion-r1-backend:acceptance-20261216"
FRONTEND_TAG = "fusion-r1-frontend:acceptance-20261216"
PG_IMAGE = "postgres:15-alpine"
REDIS_IMAGE = "redis:7-alpine"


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
        raise RuntimeError(f"command failed ({result.returncode}): {args[0]} {detail}")
    return (result.stdout or "").strip()


def wait_pg(container: str, deadline: float) -> None:
    while time.monotonic() < deadline:
        if run(["docker", "inspect", "-f", "{{.State.Running}}", container]) != "true":
            raise RuntimeError("isolated PostgreSQL exited before readiness")
        try:
            run(["docker", "exec", container, "pg_isready", "-U", "postgres"])
            return
        except RuntimeError:
            pass
        time.sleep(0.5)
    raise TimeoutError("isolated PostgreSQL readiness timeout")


def wait_redis(container: str, deadline: float) -> None:
    while time.monotonic() < deadline:
        try:
            if run(["docker", "exec", container, "redis-cli", "ping"]) == "PONG":
                return
        except RuntimeError:
            pass
        time.sleep(0.5)
    raise TimeoutError("isolated Redis readiness timeout")


def wait_compose_healthy(project: str, env_file: Path, port: str) -> None:
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        ids = run(["docker", "compose", "--env-file", str(env_file), "-p", project, "-f", str(COMPOSE_FILE), "ps", "-q"], capture=True).splitlines()
        states = []
        for container_id in ids:
            state = json.loads(run(["docker", "inspect", container_id]))[0]["State"]
            health = state.get("Health", {}).get("Status", state["Status"])
            states.append((state["Status"], health))
        if len(states) == 2 and all(status == "running" and health == "healthy" for status, health in states):
            with urllib.request.urlopen(f"http://127.0.0.1:{port}/app/", timeout=3) as response:
                if response.status == 200 and b"<!doctype html" in response.read(4096).lower():
                    return
        if any(status in {"exited", "dead"} for status, _ in states):
            raise RuntimeError("R1 Compose smoke service exited before healthy")
        time.sleep(1)
    raise TimeoutError("R1 Compose services did not become healthy")


def free_loopback_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def isolated_subnet() -> str:
    networks = json.loads(run(["docker", "network", "inspect", *run(["docker", "network", "ls", "-q"]).split()], capture=True))
    used = []
    for network in networks:
        for config in network.get("IPAM", {}).get("Config") or []:
            subnet = config.get("Subnet")
            if subnet:
                used.append(subnet)
    import ipaddress

    for _ in range(500):
        subnet = ipaddress.ip_network(f"172.30.{secrets.randbelow(240) + 10}.0/24")
        if all(not subnet.overlaps(ipaddress.ip_network(value, strict=False)) for value in used):
            return str(subnet)
    raise RuntimeError("could not find a non-overlapping disposable Docker subnet")


def main() -> int:
    suffix = secrets.token_hex(4)
    project = f"r1accept{suffix}"
    network = f"r1-acceptance-{suffix}"
    postgres = f"r1-acceptance-pg-{suffix}"
    redis = f"r1-acceptance-redis-{suffix}"
    db_name = f"fusion_accept_{suffix}"
    operator, app = f"r1op_{suffix}", f"r1app_{suffix}"
    operator_password, app_password, pg_password = (secrets.token_urlsafe(24) for _ in range(3))
    owner_password = secrets.token_urlsafe(32)
    uploads = None
    compose_env = None
    temp_root = Path(tempfile.mkdtemp(prefix="r1-compose-", dir=ROOT / ".quality-artifacts"))
    temp_root.chmod(0o700)
    uploads = temp_root / "uploads"
    uploads.mkdir(mode=0o750)
    os.chown(uploads, 10001, 10001)
    created_network = False
    started: list[str] = []
    built_backend = False
    built_frontend = False
    profile_env = temp_root / "profile.env"
    runtime_env = temp_root / "runtime.env"
    runtime: dict[str, str] = {}
    diagnostic_secrets = [operator_password, app_password, pg_password, owner_password]
    runtime_env.chmod(0o600) if runtime_env.exists() else None
    port = str(free_loopback_port())
    frontend_ip = ""
    db_url = f"postgres://{app}:{app_password}@postgres:5432/{db_name}?sslmode=disable"
    migration_url = f"postgres://{operator}:{operator_password}@postgres:5432/{db_name}?sslmode=disable&options=-crole%3Dfusion_migration"

    try:
        if subprocess.run(["docker", "image", "inspect", BACKEND_TAG], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
            run(["docker", "build", "--pull=false", "-t", BACKEND_TAG, "-f", "Dockerfile", "."], capture=False)
            built_backend = True
        if subprocess.run(["docker", "image", "inspect", FRONTEND_TAG], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
            run(["docker", "build", "--pull=false", "-t", FRONTEND_TAG, "-f", "frontend/Dockerfile", "frontend"], capture=False)
            built_frontend = True
        backend_image = run(["docker", "image", "inspect", "-f", "{{.Id}}", BACKEND_TAG])
        frontend_image = run(["docker", "image", "inspect", "-f", "{{.Id}}", FRONTEND_TAG])

        subnet = isolated_subnet()
        frontend_ip = str(__import__("ipaddress").ip_network(subnet).network_address + 10)
        run(["docker", "network", "create", "--driver", "bridge", "--subnet", subnet, network])
        created_network = True
        run(["docker", "run", "-d", "--rm", "--name", postgres, "--network", network, "--network-alias", "postgres",
             "-e", "POSTGRES_USER=postgres", "-e", f"POSTGRES_PASSWORD={pg_password}", "-e", "POSTGRES_DB=postgres",
             "--tmpfs", "/var/lib/postgresql/data:rw,nosuid,nodev,size=768m", PG_IMAGE], capture=True)
        started.append(postgres)
        wait_pg(postgres, time.monotonic() + 45)
        run(["docker", "run", "-d", "--rm", "--name", redis, "--network", network, "--network-alias", "redis",
             REDIS_IMAGE, "redis-server", "--save", "", "--appendonly", "no"], capture=True)
        started.append(redis)
        wait_redis(redis, time.monotonic() + 30)

        role_sql = f"""
CREATE ROLE fusion_migration NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE fusion_runtime NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE {operator} LOGIN PASSWORD '{operator_password}' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE {app} LOGIN PASSWORD '{app_password}' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
GRANT fusion_migration TO {operator};
GRANT fusion_runtime TO {app};
CREATE DATABASE {db_name} OWNER fusion_migration;
"""
        run(["docker", "exec", "-i", postgres, "psql", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1"], input_text=role_sql)
        run(["docker", "exec", postgres, "psql", "-U", "postgres", "-d", db_name, "-v", "ON_ERROR_STOP=1", "-c", "ALTER SCHEMA public OWNER TO fusion_migration;"])
        run(["docker", "run", "--rm", "--network", network, "-e", f"MIGRATION_DATABASE_URL={migration_url}",
             "--entrypoint", "/app/remnawave-fusion", backend_image, "r1-install"])
        roles_sql = (ROOT / "internal/db/v1candidate/roles.sql").read_text(encoding="utf-8")
        run(["docker", "exec", "-i", postgres, "psql", "-U", "postgres", "-d", db_name, "-v", "ON_ERROR_STOP=1"], input_text=roles_sql)

        keys = {
            "k1": base64.b64encode(secrets.token_bytes(32)).decode("ascii"),
        }
        admin_jwt, user_jwt = secrets.token_urlsafe(48), secrets.token_urlsafe(48)
        while admin_jwt == user_jwt:
            user_jwt = secrets.token_urlsafe(48)
        bot_token = "123456789:" + secrets.token_urlsafe(40)
        runtime = {
            "DATABASE_URL": db_url,
            "R1_AUTH_REDIS_ADDR": "redis:6379",
            "REDIS_URL": "redis://redis:6379",
            "JWT_ADMIN_SECRET": admin_jwt,
            "JWT_USER_SECRET": user_jwt,
            "MFA_ACTIVE_KEY_ID": "k1",
            "MFA_ENCRYPTION_KEYS": json.dumps(keys, separators=(",", ":")),
            "BOT_TOKEN": bot_token,
            "USER_DOMAIN": "https://user.acceptance.invalid",
            "ADMIN_DOMAIN": "https://admin.acceptance.invalid",
            "MINI_APP_URL": "https://user.acceptance.invalid/app/",
            "R1_VERIFIED_CLOCK_SKEW": "30s",
            "TELEGRAM_EXCHANGE_TTL_SECONDS": "120",
            "TELEGRAM_SESSION_TTL_SECONDS": "600",
            "ADMIN_MFA_OPTIONAL_LOCAL": "false",
            "R1_BUSINESS_POLICY": '{"quote_ttl":"1m","data_policy_ref":"acceptance-only-no-publication"}',
        }
        runtime_env.write_text("".join(f"{key}={value}\n" for key, value in runtime.items()), encoding="utf-8")
        runtime_env.chmod(0o600)
        diagnostic_secrets.extend(runtime.values())
        run(["docker", "run", "--rm", "--network", network, "-e", f"MIGRATION_DATABASE_URL={migration_url}",
             "-e", "ADMIN_LOGIN=release-owner", "-e", f"ADMIN_PASSWORD={owner_password}",
             "--entrypoint", "/app/remnawave-fusion", backend_image, "r1-owner-init"])
        run(["docker", "run", "--rm", "--network", network, "-e", f"DATABASE_URL={db_url}",
             "--entrypoint", "/app/remnawave-fusion", backend_image, "r1-schema-check"])

        values = {
            "FUSION_R1_BACKEND_IMAGE": backend_image,
            "FUSION_R1_FRONTEND_IMAGE": frontend_image,
            "FUSION_R1_RUNTIME_ENV": str(runtime_env),
            "FUSION_R1_UPLOADS_DIR": str(uploads),
            "FUSION_R1_NETWORK": network,
            "FUSION_FRONTEND_IP": frontend_ip,
            "FUSION_R1_BIND_PORT": port,
            "FRONTEND_TRUSTED_PROXY_CIDR": f"{frontend_ip.rsplit('.', 1)[0]}.1/32",
            "FUSION_BACKEND_MEMORY": "1024m",
            "FUSION_BACKEND_CPUS": "1.0",
            "FUSION_BACKEND_PIDS": "256",
            "FUSION_FRONTEND_MEMORY": "256m",
            "FUSION_FRONTEND_CPUS": "0.50",
            "FUSION_FRONTEND_PIDS": "64",
            "FUSION_LOG_MAX_SIZE": "5m",
            "FUSION_LOG_MAX_FILES": "2",
        }
        profile_env.write_text("".join(f"{key}={value}\n" for key, value in values.items()), encoding="utf-8")
        profile_env.chmod(0o600)
        run(["docker", "compose", "--env-file", str(profile_env), "-p", project, "-f", str(COMPOSE_FILE), "config", "-q"])
        try:
            run(["docker", "compose", "--env-file", str(profile_env), "-p", project, "-f", str(COMPOSE_FILE), "up", "-d"], capture=False)
        except RuntimeError:
            raw = subprocess.run(["docker", "compose", "--env-file", str(profile_env), "-p", project, "-f", str(COMPOSE_FILE), "logs", "--no-color"], cwd=ROOT, text=True, capture_output=True).stdout
            for secret in sorted((value for value in diagnostic_secrets if len(value) >= 6), key=len, reverse=True):
                raw = raw.replace(secret, "[redacted]")
            log_path = ROOT / ".quality-artifacts/logs/r1-compose-smoke-failure-2026-12-16.log"
            log_path.write_text(raw[-20000:], encoding="utf-8")
            raise RuntimeError("R1 Compose startup failed; secret-redacted service logs saved") from None
        wait_compose_healthy(project, profile_env, port)
        run(["docker", "compose", "--env-file", str(profile_env), "-p", project, "-f", str(COMPOSE_FILE), "exec", "-T", "bot",
             "./remnawave-fusion", "r1-schema-check"])
        live = run(["docker", "compose", "--env-file", str(profile_env), "-p", project, "-f", str(COMPOSE_FILE), "exec", "-T", "bot",
                    "wget", "-q", "-O-", "http://127.0.0.1:8081/livez"])
        if "alive" not in live.lower():
            raise RuntimeError("R1 backend liveness response was not healthy")
        owner_count = run(["docker", "exec", postgres, "psql", "-U", "postgres", "-d", db_name, "-Atqc",
                           "SELECT count(*) FROM admin_users WHERE login='release-owner'"])
        if owner_count != "1":
            raise RuntimeError("isolated owner bootstrap did not produce exactly one owner")
        print("PASS: built pinned Go/Node R1 images; fresh isolated PostgreSQL roles/install/owner/schema-check; Redis; selected R1 Compose; backend/frontend health and PWA shell.")
        print(f"isolated_profile={project} loopback_port={port}; no live provider or public endpoint was configured")
        return 0
    finally:
        if profile_env.exists():
            subprocess.run(["docker", "compose", "--env-file", str(profile_env), "-p", project, "-f", str(COMPOSE_FILE), "down", "--remove-orphans"], cwd=ROOT, check=False, capture_output=True)
        for container in reversed(started):
            subprocess.run(["docker", "stop", "--time", "5", container], check=False, capture_output=True)
        if created_network:
            subprocess.run(["docker", "network", "rm", network], check=False, capture_output=True)
        if built_backend:
            subprocess.run(["docker", "image", "rm", BACKEND_TAG], check=False, capture_output=True)
        if built_frontend:
            subprocess.run(["docker", "image", "rm", FRONTEND_TAG], check=False, capture_output=True)
        shutil.rmtree(temp_root, ignore_errors=True)


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Exception as error:
        # Do not echo environment values, DSNs, image logs or generated credentials.
        print(f"R1 compose acceptance failed: {type(error).__name__}", file=os.sys.stderr)
        if os.getenv("R1_COMPOSE_DEBUG") == "1":
            traceback.print_exc()
        raise SystemExit(1)
