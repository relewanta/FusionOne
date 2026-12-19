#!/bin/sh
set -eu

config=/tmp/prometheus.yml
umask 077
if [ -n "${METRICS_TOKEN:-}" ]; then
  case "$METRICS_TOKEN" in
    *[!A-Za-z0-9._~-]*) echo "METRICS_TOKEN must use URL-safe characters" >&2; exit 1 ;;
  esac
  if [ "${#METRICS_TOKEN}" -lt 32 ]; then
    echo "METRICS_TOKEN must contain at least 32 characters" >&2
    exit 1
  fi
  cat > "$config" <<EOF
global:
  scrape_interval: 30s
  evaluation_interval: 30s
rule_files:
  - /etc/prometheus/alerts.yml
alerting:
  alertmanagers:
    - static_configs:
        - targets: ["alertmanager:9093"]
scrape_configs:
  - job_name: fusion-r1
    metrics_path: /metrics
    static_configs:
      - targets: ["fusion-r1-canonical:8081"]
    authorization:
      type: Bearer
      credentials: "$METRICS_TOKEN"
EOF
else
  cat > "$config" <<'EOF'
global:
  evaluation_interval: 30s
rule_files:
  - /etc/prometheus/alerts.yml
alerting:
  alertmanagers:
    - static_configs:
        - targets: ["alertmanager:9093"]
scrape_configs: []
EOF
fi
exec /bin/prometheus --config.file="$config" "$@"
