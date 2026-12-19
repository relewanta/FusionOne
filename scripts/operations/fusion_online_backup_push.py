#!/usr/bin/env python3
"""Publish one authenticated online-backup artifact to the existing off-host."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import subprocess
import sys
import time

BASE = "/var/backups/fusion-r1-offhost/online"
FORMAT = "fusion-online-backup-v1"
NAME = re.compile(r"fusion-online-\d{8}T\d{12}Z-[a-f0-9]{12}$")
SSH = ["-n", "-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "-o", "StrictHostKeyChecking=yes", "-o", "LogLevel=ERROR"]


class PushError(Exception):
    pass


def sha(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def run(args, *, timeout=45, check=True):
    try:
        result = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=timeout, check=False, text=True)
    except (OSError, subprocess.TimeoutExpired):
        raise PushError("off-host backup transport unavailable") from None
    if check and result.returncode:
        raise PushError("off-host backup transport failed")
    return result


def ssh(host, command, *, check=True):
    return run(["ssh", *SSH, host, command], check=check)


def publish(folder: Path, expected: str, *, host: str, now=time.time):
    if not re.fullmatch(r"(?:[a-zA-Z0-9_][a-zA-Z0-9_.-]*@)?[a-zA-Z0-9][a-zA-Z0-9.-]*", host):
        raise PushError("valid off-host SSH destination required")
    folder = folder.absolute()
    if folder.is_symlink() or not folder.is_dir() or folder.stat().st_uid != os.geteuid() or folder.stat().st_mode & 0o077:
        raise PushError("private owned encrypted folder required")
    if not NAME.fullmatch(folder.name) or not re.fullmatch(r"[a-f0-9]{64}", expected):
        raise PushError("online artifact identity invalid")
    if {p.name for p in folder.iterdir()} != {"TYPE", "SHA256SUMS", "backup.tar.age"}:
        raise PushError("online artifact files incomplete")
    if any(p.is_symlink() or not p.is_file() or p.stat().st_uid != os.geteuid() or p.stat().st_mode & 0o077 for p in folder.iterdir()):
        raise PushError("online artifact file permissions invalid")
    marker = (folder / "TYPE").read_text()
    match = re.fullmatch(r"fusion-online-backup-v1\n([a-f0-9]{32})", marker)
    digest = sha(folder / "backup.tar.age")
    if not match or digest != expected or (folder / "SHA256SUMS").read_text() != f"{digest}  backup.tar.age\n":
        raise PushError("online artifact checksum or binding mismatch")
    project_id = match.group(1)
    free_result = ssh(host, "df -B1 --output=avail /var/backups/fusion-r1-offhost | tail -n 1 | tr -d '[:space:]'")
    free = free_result.stdout.strip()
    if not free.isdigit() or int(free) < 4 * 1024**3:
        raise PushError("off-host free-space reserve is below 4 GiB")
    stage = ".stage-" + secrets.token_hex(12)
    remote_stage = f"{BASE}/{stage}"
    remote_final = f"{BASE}/{folder.name}"
    qstage, qfinal, qbase = map(shlex.quote, (remote_stage, remote_final, BASE))
    try:
        ssh(host, f"set -eu; install -d -m 700 {qbase}; test ! -e {qfinal}; install -d -m 700 {qstage}")
        for name in ("TYPE", "SHA256SUMS", "backup.tar.age"):
            run(["scp", "-q", "-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "-o", "StrictHostKeyChecking=yes", str(folder / name), f"{host}:{remote_stage}/{name}"], timeout=180)
        quoted_digest = shlex.quote(digest)
        quoted_marker = shlex.quote(marker.rstrip("\n"))
        ssh(host, f"set -eu; test \"$(sha256sum {qstage}/backup.tar.age | cut -d' ' -f1)\" = {quoted_digest}; test \"$(cat {qstage}/TYPE)\" = {quoted_marker}; test \"$(cat {qstage}/SHA256SUMS)\" = {shlex.quote(digest + '  backup.tar.age')} ; chmod 600 {qstage}/TYPE {qstage}/SHA256SUMS {qstage}/backup.tar.age; test ! -e {qfinal}; mv {qstage} {qfinal}")
        helper = Path(__file__).with_name("fusion_online_backup_retention.py")
        helper_digest = sha(helper)
        remote_helper = f"{BASE}/.fusion_online_backup_retention.py"
        remote_helper_tmp = f"{BASE}/.retention-{secrets.token_hex(8)}.partial"
        run(["scp", "-q", "-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "-o", "StrictHostKeyChecking=yes", str(helper), f"{host}:{remote_helper_tmp}"], timeout=60)
        qhelper, qhelpertmp = map(shlex.quote, (remote_helper, remote_helper_tmp))
        ssh(host, f"set -eu; chmod 700 {qhelpertmp}; test \"$(sha256sum {qhelpertmp} | cut -d' ' -f1)\" = {shlex.quote(helper_digest)}; mv -f {qhelpertmp} {qhelper}")
        ssh(host, f"python3 {qhelper} {qbase} {shlex.quote(project_id)}")
    except PushError:
        # If a final folder was already atomically installed, keep it: it is
        # a valid recovery copy even when remote retention/ACK needs attention.
        ssh(host, f"rm -rf -- {qstage}", check=False)
        raise
    return {"sha256": digest, "acknowledged_at": now()}


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    if len(argv) != 2:
        print("online backup transfer arguments invalid", file=sys.stderr)
        return 2
    try:
        receipt = publish(Path(argv[0]), argv[1], host=os.environ.get("FUSION_BACKUP_SSH_HOST", ""))
    except (OSError, PushError):
        print("online backup transfer failed; no successful freshness receipt is implied", file=sys.stderr)
        return 1
    print(json.dumps(receipt, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
