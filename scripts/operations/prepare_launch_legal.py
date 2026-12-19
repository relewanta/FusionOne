#!/usr/bin/env python3
"""Prepare an exact owner-approved legal publication payload; never publish it."""
import argparse
import hashlib
import json
import os
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PRIVATE_OUTPUT = ROOT / ".private/approved-legal"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def go_json(value):
    # encoding/json.Marshal defaults: compact UTF-8 with HTML escaping.
    text = json.dumps(value, ensure_ascii=False, separators=(",", ":"))
    for source, replacement in (("&", r"\u0026"), ("<", r"\u003c"), (">", r"\u003e"), ("\u2028", r"\u2028"), ("\u2029", r"\u2029")):
        text = text.replace(source, replacement)
    return text.encode("utf-8")


def prepare(draft, approval_ref, expected_edition_sha256):
    if not re.fullmatch(r"[A-Za-z0-9:_-]{1,160}", approval_ref):
        raise ValueError("invalid approval reference")
    raw_edition = (draft / "edition.json").read_bytes()
    if not re.fullmatch(r"[0-9a-f]{64}", expected_edition_sha256) or digest(raw_edition) != expected_edition_sha256:
        raise ValueError("approved edition hash mismatch")
    edition = json.loads(raw_edition)
    docs = edition["documents"]
    if len(docs) != 9:
        raise ValueError("nine edition documents required")
    texts = {}
    for kind, info in docs.items():
        path = Path(info["file"])
        if path.name != str(path) or path.suffix != ".md":
            raise ValueError("invalid document path")
        raw = (draft / path).read_bytes()
        if digest(raw) != info["sha256"]:
            raise ValueError("document hash mismatch")
        texts[kind] = raw.decode("utf-8")
    groups = {}
    seen = []
    for group in ("terms", "rules", "privacy"):
        members = edition["archive_groups"][group]
        seen.extend(members)
        groups[group] = "\n\n".join(texts[k] for k in members)
        if digest(groups[group].encode()) != edition["archive_sha256"][group]:
            raise ValueError("archive group hash mismatch")
    if len(seen) != 9 or set(seen) != set(docs):
        raise ValueError("document grouping mismatch")
    seller = edition["seller"]
    bundle = {"seller": {"name": seller["name"], "form": seller["form"], "contact": seller["contact"], "settlement_process": seller["settlement_process"], "manual_refund_process": seller["manual_refund_process"], "approval_ref": approval_ref}, **groups}
    return bundle, digest(go_json(bundle))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--draft-dir", required=True, type=Path, help="directory with the private edition manifest and documents")
    parser.add_argument("--approval-ref", required=True, help="reference to explicit owner approval")
    parser.add_argument("--expected-edition-sha256", required=True, help="owner-reviewed edition manifest hash")
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    output = args.output.resolve()
    if output.parent != PRIVATE_OUTPUT.resolve():
        raise ValueError("output must be directly inside the private legal payload directory")
    PRIVATE_OUTPUT.mkdir(mode=0o700, parents=True, exist_ok=True)
    info = PRIVATE_OUTPUT.lstat()
    if not PRIVATE_OUTPUT.is_dir() or info.st_uid != os.geteuid() or info.st_mode & 0o077:
        raise ValueError("private legal payload directory permissions are unsafe")
    bundle, version = prepare(args.draft_dir, args.approval_ref, args.expected_edition_sha256)
    data = json.dumps({"bundle": bundle, "approved_legal": {"version": version, "reference": args.approval_ref}}, ensure_ascii=False, indent=2) + "\n"
    fd = os.open(output, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as stream:
        stream.write(data)
    print(json.dumps({"bundle_version": version, "prepared_only": True}))


if __name__ == "__main__":
    main()
