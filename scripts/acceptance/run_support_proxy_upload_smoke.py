#!/usr/bin/env python3
"""Exercise the built production Nginx support upload route with bounded fixtures."""

from __future__ import annotations

import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
FRONTEND_TAG = "fusion-r1-frontend:acceptance-20261216"
UPLOAD_BYTES = 100 * 1024 * 1024


def run(args: list[str], *, capture: bool = True) -> str:
    result = subprocess.run(
        args,
        cwd=ROOT,
        text=True,
        stdout=subprocess.PIPE if capture else None,
        stderr=subprocess.STDOUT if capture else None,
    )
    if result.returncode:
        raise RuntimeError(f"command failed: {args[0]}")
    return (result.stdout or "").strip()


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def wait_frontend(container: str, url: str) -> None:
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        state = json.loads(run(["docker", "inspect", container]))[0]["State"]
        if state["Status"] != "running":
            raise RuntimeError("isolated Nginx container exited")
        try:
            with urllib.request.urlopen(url + "/app/", timeout=2) as response:
                if response.status == 200 and b"<!doctype html" in response.read(4096).lower():
                    return
        except Exception:
            pass
        time.sleep(0.5)
    raise TimeoutError("production Nginx shell did not become ready")


def main() -> int:
    suffix = secrets.token_hex(4)
    network = "r1-upload-" + suffix
    upstream = "r1-upload-upstream-" + suffix
    frontend = "r1-upload-frontend-" + suffix
    temp = Path(tempfile.mkdtemp(prefix="r1-upload-", dir=ROOT / ".quality-artifacts"))
    temp.chmod(0o700)
    payload = temp / "support-video.bin"
    payload.touch(mode=0o600)
    with payload.open("r+b") as stream:
        stream.truncate(UPLOAD_BYTES)
    port = str(free_port())
    started: list[str] = []
    created_network = False
    built_frontend = False
    try:
        if subprocess.run(["docker", "image", "inspect", FRONTEND_TAG], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
            run(["docker", "build", "--pull=false", "-t", FRONTEND_TAG, "-f", "frontend/Dockerfile", "frontend"], capture=False)
            built_frontend = True
        frontend_image = run(["docker", "image", "inspect", "-f", "{{.Id}}", FRONTEND_TAG])
        node_digest = "node:26.15.0-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e"
        if subprocess.run(["docker", "image", "inspect", node_digest], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
            run(["docker", "pull", "--platform", "linux/amd64", node_digest], capture=False)
        node_image = run(["docker", "image", "inspect", "-f", "{{.Id}}", node_digest])
        run(["docker", "network", "create", network])
        created_network = True
        network_info = json.loads(run(["docker", "network", "inspect", network]))[0]
        gateway = network_info["IPAM"]["Config"][0]["Gateway"]
        handler = (
            "const http=require('node:http');"
            "http.createServer((req,res)=>{let n=0;req.on('data',b=>n+=b.length);"
            "req.on('end',()=>{res.writeHead(204,{'X-Received-Bytes':String(n)});res.end()})"
            "}).listen(8081,'0.0.0.0')"
        )
        run(["docker", "run", "-d", "--rm", "--name", upstream, "--network", network,
             "--network-alias", "bot", "--read-only", "--tmpfs", "/tmp:size=8m",
             node_image, "node", "-e", handler])
        started.append(upstream)
        run(["docker", "run", "-d", "--rm", "--name", frontend, "--network", network,
             "-p", f"127.0.0.1:{port}:8080", "-e", f"FRONTEND_TRUSTED_PROXY_CIDR={gateway}/32",
             frontend_image])
        started.append(frontend)
        base = f"http://127.0.0.1:{port}"
        wait_frontend(frontend, base)
        headers = temp / "headers.txt"
        status = run([
            "curl", "--silent", "--show-error", "--max-time", "300", "--limit-rate", "1m",
            "--output", os.devnull, "--dump-header", str(headers), "--write-out", "%{http_code}",
            "-H", "Content-Type: application/octet-stream", "--data-binary", "@" + str(payload),
            base + "/api/user/support/messages",
        ])
        header_text = headers.read_text(encoding="ascii", errors="replace").lower()
        if status != "204" or f"x-received-bytes: {UPLOAD_BYTES}" not in header_text:
            raise RuntimeError("production Nginx did not stream the full supported upload")
        print(f"PASS: production Nginx streamed {UPLOAD_BYTES} bytes through the canonical support upload route and returned HTTP {status}; no public endpoint or persistent volume was used.")
        return 0
    finally:
        for container in reversed(started):
            subprocess.run(["docker", "stop", "--time", "3", container], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if created_network:
            subprocess.run(["docker", "network", "rm", network], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if built_frontend:
            subprocess.run(["docker", "image", "rm", FRONTEND_TAG], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        # Keep the bounded synthetic payload, response headers, and result inputs only while this runner is active.
        for file in temp.iterdir():
            file.unlink(missing_ok=True)
        temp.rmdir()


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Exception as error:
        print(f"support upload smoke failed: {type(error).__name__}", file=os.sys.stderr)
        raise SystemExit(1)
