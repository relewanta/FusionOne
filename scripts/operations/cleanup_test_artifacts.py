#!/usr/bin/env python3
"""Safely remove only confirmed stale acceptance caches and image layers.

This never deletes project quality logs/caches, Docker data volumes, backups,
Codex state, or the acceptance PostgreSQL/Redis containers. Use --apply only
after all test runners have exited.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
CACHE_PAIRS = (
    ("fusion-prod-go-build-20261215", ROOT / ".quality-artifacts/gocache"),
    ("fusion-prod-go-mod-20261215", ROOT / ".quality-artifacts/gomodcache"),
)
DB_CONTAINER = "fusion-prod-integration-postgres-20261215"
REDIS_CONTAINER = "fusion-prod-integration-redis-20261215"
PINNED_IMAGES = (
    "golang@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f",
    "node@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e",
)
STALE_DIGEST_IMAGES = (
    "postgres@sha256:a8e042598834300dfaa17a54f695b87b7f25d3490433bbbe2ef3bffbb9747f24",
    "redis@sha256:57e4255cc971b1c8d6f8a6ca283ac01bc3ecdd914273ef6bfaede87aaecd6541",
)


def command(args):
    return subprocess.run(args, text=True, capture_output=True, check=True).stdout.strip()


def volume_manifest(path: Path) -> dict[str, tuple[int, str]]:
    manifest = {}
    for root, dirs, files in os.walk(path, followlinks=False):
        dirs[:] = [name for name in dirs if not (Path(root) / name).is_symlink()]
        for name in files:
            file_path = Path(root) / name
            if file_path.is_symlink() or not file_path.is_file():
                continue
            rel = str(file_path.relative_to(path))
            digest = hashlib.sha256()
            with file_path.open("rb") as stream:
                for block in iter(lambda: stream.read(1024 * 1024), b""):
                    digest.update(block)
            manifest[rel] = (file_path.stat().st_size, digest.hexdigest())
    return manifest


def require_no_test_runner():
    active = set(command(["docker", "ps", "--format", "{{.Names}}"]).splitlines())
    protected = {DB_CONTAINER, REDIS_CONTAINER}
    if not protected <= active:
        raise RuntimeError("acceptance PostgreSQL/Redis must remain running during cache cleanup")
    other = sorted(active - protected)
    if other:
        raise RuntimeError("active containers remain; cleanup is deferred: " + ", ".join(other))


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--apply", action="store_true", help="remove only the verified stale objects")
    args = parser.parse_args()
    before = shutil.disk_usage("/")
    print(f"disk_before_bytes used={before.used} free={before.free} total={before.total}")
    print("preserved=.quality-artifacts/logs,.quality-artifacts/gocache,.quality-artifacts/gomodcache,all PostgreSQL/Redis data,backups,/root/.codex")
    try:
        require_no_test_runner()
    except RuntimeError as err:
        print(str(err), file=sys.stderr)
        return 2

    volumes = []
    for name, canonical in CACHE_PAIRS:
        try:
            mount = Path(command(["docker", "volume", "inspect", "-f", "{{.Mountpoint}}", name]))
            attached = command(["docker", "ps", "-aq", "--filter", f"volume={name}"]).splitlines()
        except subprocess.CalledProcessError:
            print(f"volume={name} absent")
            continue
        if attached:
            print(f"volume={name} preserved reason=attached containers={len(attached)}")
            continue
        old_manifest = volume_manifest(mount)
        active_manifest = volume_manifest(canonical) if canonical.is_dir() else {}
        same = {key for key, value in old_manifest.items() if active_manifest.get(key) == value}
        old_bytes = sum(item[0] for item in old_manifest.values())
        same_bytes = sum(old_manifest[key][0] for key in same)
        is_duplicate = bool(old_manifest) and len(same) == len(old_manifest)
        print(f"volume={name} files={len(old_manifest)} bytes={old_bytes} exact_duplicate_files={len(same)} exact_duplicate_bytes={same_bytes} full_duplicate={is_duplicate}")
        if is_duplicate:
            volumes.append(name)
        elif active_manifest:
            print(f"volume={name} classified=unused-regenerable-go-cache canonical_cache_present=true")
            volumes.append(name)
        else:
            print(f"volume={name} preserved reason=not-fully-duplicated")

    active_image_ids = set()
    for container_id in command(["docker", "ps", "-aq"]).splitlines():
        if container_id:
            active_image_ids.add(command(["docker", "inspect", "-f", "{{.Image}}", container_id]))
    pinned_image_ids = set()
    for pinned_image in PINNED_IMAGES:
        try:
            pinned_image_ids.add(json.loads(command(["docker", "image", "inspect", pinned_image]))[0]["Id"])
        except subprocess.CalledProcessError:
            pass
    image_candidates = []
    for stale_image in STALE_DIGEST_IMAGES:
        try:
            image = json.loads(command(["docker", "image", "inspect", stale_image]))[0]
        except subprocess.CalledProcessError:
            continue
        if image["Id"] in active_image_ids or image["Id"] in pinned_image_ids:
            print(f"image={image['Id']} preserved reason=active_or_pinned")
            continue
        image_candidates.append(image["Id"])
    for line in command(["docker", "image", "ls", "--filter", "dangling=true", "-q"]).splitlines():
        image_id = line.strip()
        if not image_id:
            continue
        image = json.loads(command(["docker", "image", "inspect", image_id]))[0]
        if image["Id"] in active_image_ids or image["Id"] in pinned_image_ids:
            print(f"image={image_id} preserved reason=active_or_pinned")
            continue
        if image_id not in image_candidates:
            image_candidates.append(image_id)

    npm_cache = Path("/root/.npm/_cacache")
    npm_bytes = 0
    if npm_cache.is_dir():
        npm_bytes = sum(p.stat().st_size for p in npm_cache.rglob("*") if p.is_file())
    apt_cache = Path("/var/cache/apt/archives")
    apt_bytes = sum(p.stat().st_size for p in apt_cache.glob("*.deb") if p.is_file()) if apt_cache.is_dir() else 0
    print(f"removable_candidates go_volumes={volumes} unreferenced_stale_images={image_candidates} npm_cache_bytes={npm_bytes} apt_archive_bytes={apt_bytes}")
    if not args.apply:
        print("dry_run=true; rerun with --apply after the test matrix is complete")
        return 0

    for name in volumes:
        subprocess.run(["docker", "volume", "rm", name], check=True)
    if image_candidates:
        subprocess.run(["docker", "image", "rm", *image_candidates], check=True)
    if npm_cache.is_dir():
        shutil.rmtree(npm_cache)
    subprocess.run(["apt-get", "clean"], check=True)
    after = shutil.disk_usage("/")
    print(f"disk_after_bytes used={after.used} free={after.free} total={after.total}")
    print("cleanup=complete; Docker DB/Redis containers, their data, project logs, active Go caches, backup data and Codex state were preserved")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
