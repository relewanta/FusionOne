#!/usr/bin/env python3
"""Rotate the private R1 admin service JWT in the ignored .env file."""

import base64
import hashlib
import hmac
import json
import os
import subprocess
import time
import uuid
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]
COMPOSE_ENV_FILE = ROOT / ".env"
TTL_SECONDS = 30 * 24 * 60 * 60


def b64url(raw: bytes) -> str:
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode("ascii")


def parse_env(path: Path) -> tuple[list[str], dict[str, str]]:
    lines = path.read_text().splitlines()
    values: dict[str, str] = {}
    for line in lines:
        raw = line.strip()
        if not raw or raw.startswith("#"):
            continue
        key, sep, value = raw.partition("=")
        if sep:
            values[key.strip()] = value.strip().strip('"').strip("'")
    return lines, values


def mint(secret: str, account_id: int, login: str, now_ns: int, restore_epoch: str) -> str:
    issued = now_ns // 1_000_000_000
    claims = {
        "id": account_id,
        "login": login,
        "role": "admin",
        "restore_epoch": restore_epoch,
        "issued_at_ns": now_ns,
        "jti": str(uuid.uuid4()),
        "iat": issued,
        "exp": issued + TTL_SECONDS,
    }
    header = b64url(json.dumps({"alg": "HS256", "typ": "JWT"}, separators=(",", ":")).encode())
    payload = b64url(json.dumps(claims, separators=(",", ":")).encode())
    message = f"{header}.{payload}".encode()
    signature = hmac.new(secret.encode(), message, hashlib.sha256).digest()
    return f"{message.decode()}.{b64url(signature)}"


def write_env(path: Path, lines: list[str], values: dict[str, str], token: str) -> None:
    updates = {
        "ADMIN_SERVICE_LOGIN": values["ADMIN_SERVICE_LOGIN"],
        "ADMIN_SERVICE_ACCOUNT_ID": values["ADMIN_SERVICE_ACCOUNT_ID"],
        "ADMIN_SERVICE_RESTORE_EPOCH": values["ADMIN_SERVICE_RESTORE_EPOCH"],
        "ADMIN_SERVICE_ALLOWED_CIDRS": values.get("ADMIN_SERVICE_ALLOWED_CIDRS", "127.0.0.1/32,::1/128"),
        "ADMIN_SERVICE_TOKEN": token,
    }
    replaced: set[str] = set()
    output: list[str] = []
    for line in lines:
        key, sep, _ = line.partition("=")
        key = key.strip()
        if sep and key in updates:
            if key in replaced:
                raise ValueError(f"duplicate {key} in .env")
            output.append(f"{key}={updates[key]}")
            replaced.add(key)
        else:
            output.append(line)
    for key, value in updates.items():
        if key not in replaced:
            output.append(f"{key}={value}")
    temporary = path.with_name(f".{path.name}.{os.getpid()}.tmp")
    fd = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        with os.fdopen(fd, "w") as stream:
            stream.write("\n".join(output) + "\n")
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
        os.chmod(path, 0o600)
    finally:
        temporary.unlink(missing_ok=True)


def main() -> None:
    _, compose_values = parse_env(COMPOSE_ENV_FILE)
    runtime_name = compose_values.get("FUSION_RUNTIME_ENV_FILE", ".env")
    runtime_file = Path(runtime_name)
    if not runtime_file.is_absolute():
        runtime_file = ROOT / runtime_file
    runtime_file = runtime_file.resolve()
    if runtime_file.parent != ROOT:
        raise SystemExit("runtime env file must be located in the project root")
    lines, values = parse_env(runtime_file)
    secret = values.get("JWT_ADMIN_SECRET", "")
    login = compose_values.get("ADMIN_SERVICE_LOGIN", values.get("ADMIN_SERVICE_LOGIN", ""))
    account_id = compose_values.get("ADMIN_SERVICE_ACCOUNT_ID", values.get("ADMIN_SERVICE_ACCOUNT_ID", ""))
    if len(secret) < 32 or not login or not account_id.isdecimal() or int(account_id) < 1:
        raise SystemExit("service account configuration is incomplete")
    if values.get("ADMIN_SERVICE_ALLOWED_CIDRS", "127.0.0.1/32,::1/128") != "127.0.0.1/32,::1/128":
        raise SystemExit("token rotation supports loopback-only service access")
    query = "SELECT restore_epoch::text FROM security_recovery_state WHERE singleton AND recovery_hold=FALSE AND restore_completed_at IS NOT NULL;"
    result = subprocess.run(
        ["docker", "exec", "remnawave-fusion-postgresql", "psql", "-U", "postgres", "-d", "remnawave", "-X", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-c", query],
        capture_output=True,
        text=True,
        timeout=30,
        check=False,
    )
    epochs = [line.strip() for line in result.stdout.splitlines() if line.strip()]
    if result.returncode or len(epochs) != 1 or str(uuid.UUID(epochs[0])) != epochs[0]:
        raise SystemExit("current completed recovery epoch is unavailable; token was not changed")
    values["ADMIN_SERVICE_RESTORE_EPOCH"] = epochs[0]
    token = mint(secret, int(account_id), login, time.time_ns(), epochs[0])
    values["ADMIN_SERVICE_LOGIN"] = login
    values["ADMIN_SERVICE_ACCOUNT_ID"] = account_id
    write_env(runtime_file, lines, values, token)
    print("R1 admin service token rotated in the selected runtime env file; token value suppressed.")


if __name__ == "__main__":
    main()
