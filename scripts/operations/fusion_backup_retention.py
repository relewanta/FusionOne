#!/usr/bin/env python3
"""Conservative retention for complete, independent Fusion full snapshots."""
from __future__ import annotations

import argparse
import datetime as dt
import fcntl
import hashlib
import os
from pathlib import Path
import re
import shutil
import sys

NAME = re.compile(r"fusion-full-(\d{8}T\d{6}Z)-[a-f0-9]{12}$")
FORMAT = b"fusion-full-backup-v1\n"
RECENT = dt.timedelta(hours=48)
HISTORY = dt.timedelta(days=30)
MAX_RETAINED_BYTES = 2 * 1024**3


class RetentionError(Exception):
    pass


def sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def inventory(root: Path, marker: bytes) -> dict[str, tuple[dt.datetime, Path]]:
    if root.is_symlink() or not root.is_dir():
        raise RetentionError("snapshot root must be a real directory")
    result = {}
    for entry in root.iterdir():
        match = NAME.fullmatch(entry.name)
        if not match:
            continue  # Unknown/incomplete resources are preserved.
        if entry.is_symlink() or not entry.is_dir():
            continue
        children = list(entry.iterdir())
        if {item.name for item in children} != {"TYPE", "backup.tar.age", "SHA256SUMS"}:
            continue
        if any(item.is_symlink() or not item.is_file() for item in children):
            continue
        try:
            if (entry / "TYPE").read_bytes() != marker:
                continue
            if (entry / "backup.tar.age").stat().st_size <= 0:
                continue
            sums = (entry / "SHA256SUMS").read_text().split()
            if len(sums) != 2 or sums[1] != "backup.tar.age" or not re.fullmatch(r"[a-f0-9]{64}", sums[0]):
                continue
            if sha256(entry / "backup.tar.age") != sums[0]:
                continue
            stamp = dt.datetime.strptime(match.group(1), "%Y%m%dT%H%M%SZ").replace(tzinfo=dt.timezone.utc)
        except (OSError, ValueError):
            continue  # Never rotate anything whose safety cannot be established.
        result[entry.name] = (stamp, entry)
    return result


def choose(items: dict[str, tuple[dt.datetime, Path]], baseline: set[str], now: dt.datetime,
           max_bytes: int = MAX_RETAINED_BYTES) -> set[str]:
    if not items:
        raise RetentionError("no checksum-verified full snapshots; nothing may be rotated")
    keep = set(baseline) & items.keys()
    latest_id = max(items, key=lambda key: items[key][0])
    keep.add(latest_id)
    daily: dict[str, str] = {}
    cutoff = now - HISTORY
    recent_cutoff = now - RECENT
    for name, (stamp, _) in items.items():
        if stamp >= recent_cutoff:
            keep.add(name)
        elif stamp >= cutoff:
            day = stamp.strftime("%Y-%m-%d")
            if day not in daily or items[daily[day]][0] < stamp:
                daily[day] = name
    keep.update(daily.values())
    mandatory = baseline | {latest_id}
    sizes = {name: (path / "backup.tar.age").stat().st_size for name, (_, path) in items.items()}
    total = sum(sizes[name] for name in keep)
    mandatory_total = sum(sizes[name] for name in mandatory)
    if mandatory_total > max_bytes:
        raise RetentionError("protected baseline plus latest usable copy exceeds the storage budget")
    if total > max_bytes:
        for name in sorted(keep - mandatory, key=lambda item: items[item][0]):
            keep.remove(name)
            total -= sizes[name]
            if total <= max_bytes:
                break
    if total > max_bytes:
        raise RetentionError("retained snapshots exceed storage budget; no deletion attempted")
    return keep


def rotate(root: Path, baseline_path: Path, *, now: dt.datetime | None = None,
           dry_run: bool = False, max_bytes: int = MAX_RETAINED_BYTES) -> tuple[int, int]:
    backup_lock_path = root / ".fusion-backup.lock"
    lock_path = root / ".retention.lock"
    with backup_lock_path.open("a") as backup_lock, lock_path.open("a") as lock:
        os.chmod(backup_lock_path, 0o600)
        os.chmod(lock_path, 0o600)
        fcntl.flock(backup_lock, fcntl.LOCK_EX)
        fcntl.flock(lock, fcntl.LOCK_EX)
        if baseline_path.is_symlink() or not baseline_path.is_file() or baseline_path.stat().st_mode & 0o077:
            raise RetentionError("protected baseline manifest must be a private regular file")
        baseline = set(baseline_path.read_text().splitlines())
        if any(not re.fullmatch(r"fusion-full-\d{8}T\d{6}Z-[a-f0-9]{12}", item) for item in baseline):
            raise RetentionError("invalid protected baseline manifest")
        if not baseline:
            raise RetentionError("protected baseline manifest is empty")
        baseline_markers = set()
        for name in baseline:
            folder = root / name
            marker_path = folder / "TYPE"
            if folder.is_symlink() or marker_path.is_symlink() or not marker_path.is_file():
                raise RetentionError("a protected baseline snapshot is missing or unsafe")
            baseline_markers.add(marker_path.read_bytes())
        if len(baseline_markers) != 1:
            raise RetentionError("protected baseline snapshots do not share the expected backup format/project")
        marker = next(iter(baseline_markers))
        if not re.fullmatch(rb"fusion-full-backup-v1\n[a-f0-9]{32}", marker):
            raise RetentionError("protected baseline has an unknown backup format/project marker")
        items = inventory(root, marker)
        if not baseline.issubset(items):
            raise RetentionError("a protected baseline snapshot is missing or fails checksum validation")
        current = now or dt.datetime.now(dt.timezone.utc)
        if isinstance(max_bytes, bool) or not isinstance(max_bytes, int) or max_bytes <= 0:
            raise RetentionError("invalid retention storage budget")
        keep = choose(items, baseline, current, max_bytes)
        deletions = [name for name in items if name not in keep]
        # Full snapshots are self-contained; reject a format change before any deletion.
        if not dry_run:
            for name in deletions:
                path = items[name][1]
                if path.is_symlink() or path.parent.resolve() != root.resolve():
                    raise RetentionError("snapshot path changed during retention")
                current = inventory(root, marker).get(name)
                if current is None or current[1] != path:
                    raise RetentionError("snapshot changed during retention; no further deletion attempted")
                shutil.rmtree(path)
        return len(keep), len(deletions)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=Path)
    parser.add_argument("baseline", type=Path)
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args()
    try:
        kept, removed = rotate(args.root, args.baseline, dry_run=args.dry_run)
    except (OSError, RetentionError) as exc:
        print("retention failed: " + str(exc), file=sys.stderr)
        return 1
    print(f"verified full snapshots retained={kept} eligible_for_removal={removed} dry_run={args.dry_run}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
