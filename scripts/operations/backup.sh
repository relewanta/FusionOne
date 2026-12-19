#!/usr/bin/env bash
set -euo pipefail
umask 077
script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
if [[ -n "${BACKUP_RETENTION_BASELINE:-}" ]]; then
  free_bytes="$(df -B1 --output=avail "${BACKUP_RETENTION_ROOT:-${BACKUP_DEST:?BACKUP_DEST is required for retention}}" | tail -n 1 | tr -d '[:space:]')"
  [[ "$free_bytes" =~ ^[0-9]+$ ]] || { echo "backup refused: unable to read free space" >&2; exit 1; }
  if (( free_bytes < 4831838208 )); then
    echo "backup refused: free space is below the 4.5 GiB safety reserve" >&2
    exit 1
  fi
fi
python3 "$script_dir/fusion_backup.py" create "$@"
if [[ -n "${BACKUP_RETENTION_BASELINE:-}" ]]; then
  python3 "$script_dir/fusion_backup_retention.py" "${BACKUP_RETENTION_ROOT:-${BACKUP_DEST:?BACKUP_DEST is required for retention}}" "$BACKUP_RETENTION_BASELINE"
fi
