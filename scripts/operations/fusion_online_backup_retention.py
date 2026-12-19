#!/usr/bin/env python3
"""Conservative retention for the new online-backup namespace only."""
from __future__ import annotations

import datetime as dt
import hashlib
import os
from pathlib import Path
import re
import shutil
import sys

NAME = re.compile(r"fusion-online-(\d{8}T\d{12}Z)-[a-f0-9]{12}$")
FORMAT = "fusion-online-backup-v1"
RECENT = dt.timedelta(hours=48)
HISTORY = dt.timedelta(days=30)
MAX_BYTES = 2 * 1024**3


class RetentionError(Exception):
    pass


def digest(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def inventory(root: Path, project_id: str):
    marker = f"{FORMAT}\n{project_id}"
    found = {}
    for folder in root.iterdir():
        match = NAME.fullmatch(folder.name)
        if not match or folder.is_symlink() or not folder.is_dir():
            continue
        if {p.name for p in folder.iterdir()} != {"TYPE", "SHA256SUMS", "backup.tar.age"}:
            continue
        if any(p.is_symlink() or not p.is_file() for p in folder.iterdir()):
            continue
        try:
            if (folder / "TYPE").read_text() != marker:
                continue
            sums = (folder / "SHA256SUMS").read_text().split()
            artifact = folder / "backup.tar.age"
            if len(sums) != 2 or sums[1] != "backup.tar.age" or not re.fullmatch(r"[a-f0-9]{64}", sums[0]) or artifact.stat().st_size <= 0 or digest(artifact) != sums[0]:
                continue
            stamp = dt.datetime.strptime(match.group(1), "%Y%m%dT%H%M%S%fZ").replace(tzinfo=dt.timezone.utc)
        except (OSError, ValueError):
            continue
        found[folder.name] = (stamp, folder)
    return found


def rotate(root: Path, project_id: str, *, now: dt.datetime | None = None):
    if root.is_symlink() or not root.is_dir() or root.stat().st_uid != 0 or root.stat().st_mode & 0o077:
        raise RetentionError("private owned online backup root required")
    if not re.fullmatch(r"[a-f0-9]{32}", project_id):
        raise RetentionError("invalid online project binding")
    current = now or dt.datetime.now(dt.timezone.utc)
    items = inventory(root, project_id)
    if not items:
        raise RetentionError("no checksum-verified online backup; nothing may be rotated")
    latest = max(items, key=lambda name: items[name][0])
    keep = {latest}
    recent_cutoff, history_cutoff = current - RECENT, current - HISTORY
    daily = {}
    for name, (stamp, _) in items.items():
        if stamp >= recent_cutoff:
            keep.add(name)
        elif stamp >= history_cutoff:
            day = stamp.strftime("%Y-%m-%d")
            if day not in daily or items[daily[day]][0] < stamp:
                daily[day] = name
    keep.update(daily.values())
    if sum((items[name][1] / "backup.tar.age").stat().st_size for name in keep) > MAX_BYTES:
        raise RetentionError("protected online history exceeds 2 GiB; no deletion attempted")
    deleted = 0
    for name, (_, path) in sorted(items.items(), key=lambda pair: pair[1][0]):
        if name in keep:
            continue
        fresh = inventory(root, project_id).get(name)
        if fresh is None or fresh[1] != path or path.parent.resolve() != root.resolve():
            raise RetentionError("online snapshot changed during retention; no further deletion attempted")
        shutil.rmtree(path)
        deleted += 1
    if not inventory(root, project_id):
        raise RetentionError("retention removed the last usable copy")
    return len(keep), deleted


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    if len(argv) != 2:
        print("online retention arguments invalid", file=sys.stderr)
        return 2
    try:
        kept, deleted = rotate(Path(argv[0]), argv[1])
    except (OSError, RetentionError):
        print("online retention failed; existing copies were preserved where possible", file=sys.stderr)
        return 1
    print(f"online backup retention verified: kept={kept} removed={deleted}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
