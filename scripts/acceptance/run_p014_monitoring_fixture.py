#!/usr/bin/env python3
"""Run the P125 SQL/Redis -> Prometheus -> Alertmanager test in an owned network."""

from __future__ import annotations

import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
from urllib.request import urlopen

ROOT = Path(__file__).resolve().parents[2]
NETWORK = "fusion-prod-integration-20261215"
PROMETHEUS_IMAGE = "prom/prometheus:v3.5.0"
ALERTMANAGER_IMAGE = "prom/alertmanager:v0.28.1"
PROMETHEUS = "fusion-p014-prometheus-20261216"
ALERTMANAGER = "fusion-p014-alertmanager-20261216"
TOKEN = "synthetic-only-p125-private-metrics-token"


def run(args: list[str], *, capture: bool = False) -> str:
    result = subprocess.run(args, check=True, text=True, capture_output=capture)
    return result.stdout.strip() if capture else ""


def wait_ready(url: str, container: str) -> None:
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline:
        state = run(["docker", "inspect", "-f", "{{.State.Running}}", container], capture=True)
        if state != "true":
            raise RuntimeError(f"owned monitoring container exited: {container}")
        try:
            with urlopen(url, timeout=1) as response:
                if response.status == 200:
                    return
        except Exception:
            time.sleep(0.5)
    raise TimeoutError(f"monitoring readiness timed out: {container}")


def main() -> int:
    names = run(["docker", "ps", "-a", "--format", "{{.Names}}"], capture=True).splitlines()
    collision = {PROMETHEUS, ALERTMANAGER}.intersection(names)
    if collision:
        raise RuntimeError("refusing to replace existing containers: " + ", ".join(sorted(collision)))
    networks = run(["docker", "network", "ls", "--format", "{{.Name}}"], capture=True).splitlines()
    if NETWORK not in networks:
        raise RuntimeError(f"expected acceptance network is absent: {NETWORK}")

    for image in (PROMETHEUS_IMAGE, ALERTMANAGER_IMAGE):
        run(["docker", "image", "inspect", image]) if image in run(
            ["docker", "image", "ls", "--format", "{{.Repository}}:{{.Tag}}"], capture=True
        ).splitlines() else run(["docker", "pull", image])

    temp_root = Path(tempfile.mkdtemp(prefix="p014-monitoring-", dir=ROOT / ".quality-artifacts"))
    temp_root.chmod(0o755)
    prom_config = temp_root / "prometheus.yml"
    alert_config = temp_root / "alertmanager.yml"
    prom_config.write_text(
        f"""global:
  scrape_interval: 1s
  evaluation_interval: 1s
rule_files: [\"/etc/prometheus/rules.yml\"]
alerting:
  alertmanagers:
    - static_configs:
        - targets: [\"alertmanager:9093\"]
scrape_configs:
  - job_name: fusion-r1
    metrics_path: /metrics
    bearer_token: {TOKEN}
    static_configs:
      - targets: [\"fusion-r1-canonical:8081\"]
""",
        encoding="utf-8",
    )
    (temp_root / "rules.yml").write_text(
        """groups:
  - name: p125-isolated
    rules:
      - alert: FusionDueBoundaryDelayed
        expr: sum(fusion_oldest_due_seconds) > 120
        labels: {severity: warning}
      - alert: FusionRemoteWriteUnknown
        expr: sum(fusion_remote_write_unknown_age_seconds) > 120
        labels: {severity: warning}
      - alert: FusionSecurityRecoveryHold
        expr: sum(fusion_security_recovery_hold) == 1
        labels: {severity: warning}
      - alert: FusionPausedCheckoutInFlight
        expr: (sum(fusion_sales_paused_scopes) > 0) and (sum(fusion_checkout_inflight) > 0)
        labels: {severity: warning}
      - alert: FusionCanonicalTelemetryUnavailable
        expr: absent(fusion_oldest_due_seconds) or absent(fusion_remote_write_unknown_age_seconds)
        labels: {severity: warning}
      - alert: FusionPoolTelemetryUnavailable
        expr: absent(fusion_db_pool_in_use) or absent(fusion_db_pool_max)
        labels: {severity: warning}
""",
        encoding="utf-8",
    )
    alert_config.write_text(
        """route:
  receiver: p125-test-hook
  group_by: [alertname]
  group_wait: 0s
  group_interval: 1s
  repeat_interval: 1h
receivers:
  - name: p125-test-hook
    webhook_configs:
      - url: http://fusion-r1-canonical:8081/hook
        send_resolved: true
""",
        encoding="utf-8",
    )
    for path in (prom_config, alert_config, temp_root / "rules.yml"):
        path.chmod(0o644)

    started: list[str] = []
    try:
        run(
            [
                "docker", "run", "-d", "--rm", "--name", ALERTMANAGER,
                "--network", NETWORK, "--network-alias", "alertmanager",
                "--user", "65534:65534", "--read-only", "--cap-drop=ALL",
                "--security-opt", "no-new-privileges:true",
                "-v", f"{alert_config}:/etc/alertmanager/alertmanager.yml:ro",
                "--tmpfs", "/tmp:rw,nosuid,nodev,size=8m,uid=65534,gid=65534,mode=0700",
                "--tmpfs", "/alertmanager:rw,nosuid,nodev,size=16m,uid=65534,gid=65534,mode=0700",
                ALERTMANAGER_IMAGE,
                "--config.file=/etc/alertmanager/alertmanager.yml",
                "--storage.path=/alertmanager", "--web.listen-address=:9093",
                "--cluster.listen-address=",
            ],
            capture=True,
        )
        started.append(ALERTMANAGER)
        run(
            [
                "docker", "run", "-d", "--rm", "--name", PROMETHEUS,
                "--network", NETWORK, "--network-alias", "prometheus",
                "-p", "127.0.0.1:19090:9090",
                "--user", "65534:65534", "--read-only", "--cap-drop=ALL",
                "--security-opt", "no-new-privileges:true",
                "-v", f"{prom_config}:/etc/prometheus/prometheus.yml:ro",
                "-v", f"{temp_root / 'rules.yml'}:/etc/prometheus/rules.yml:ro",
                "--tmpfs", "/tmp:rw,nosuid,nodev,size=8m,uid=65534,gid=65534,mode=0700",
                "--tmpfs", "/prometheus:rw,nosuid,nodev,size=64m,uid=65534,gid=65534,mode=0700",
                PROMETHEUS_IMAGE,
                "--config.file=/etc/prometheus/prometheus.yml",
                "--storage.tsdb.path=/prometheus", "--storage.tsdb.retention.time=1h",
                "--storage.tsdb.retention.size=48MB", "--web.listen-address=:9090",
            ],
            capture=True,
        )
        started.append(PROMETHEUS)
        wait_ready("http://127.0.0.1:19090/-/ready", PROMETHEUS)
        environment = os.environ.copy()
        environment["R1_P014_MONITORING_FIXTURE"] = "owned-disposable"
        log = ROOT / ".quality-artifacts/logs/p014-monitoring-prometheus-alertmanager-2026-12-16.jsonl"
        result = subprocess.run(
            [
                "python3", "scripts/acceptance/run_integrations.py", "p014-v1candidate",
                "--run", "^TestOperationalMetricsActualSQLPrivateScrapeNativeAlertsAndPrimaryFailure$",
                "--log", str(log.relative_to(ROOT)),
            ],
            cwd=ROOT,
            env=environment,
            text=True,
        )
        return result.returncode
    finally:
        for name in reversed(started):
            subprocess.run(["docker", "stop", "--time", "5", name], check=False, capture_output=True)
        shutil.rmtree(temp_root, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
