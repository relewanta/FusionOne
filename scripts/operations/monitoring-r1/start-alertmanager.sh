#!/bin/sh
set -eu

config=/tmp/alertmanager.yml
umask 077
if [ -n "${ALERTMANAGER_TELEGRAM_BOT_TOKEN:-}" ] || [ -n "${ALERTMANAGER_TELEGRAM_CHAT_ID:-}" ]; then
  if [ -z "${ALERTMANAGER_TELEGRAM_BOT_TOKEN:-}" ] || [ -z "${ALERTMANAGER_TELEGRAM_CHAT_ID:-}" ]; then
    echo "Set both ALERTMANAGER_TELEGRAM_BOT_TOKEN and ALERTMANAGER_TELEGRAM_CHAT_ID, or leave both blank" >&2
    exit 1
  fi
  case "$ALERTMANAGER_TELEGRAM_BOT_TOKEN" in *[!A-Za-z0-9:_-]*) echo "Invalid Telegram bot token characters" >&2; exit 1 ;; esac
  chat_digits=${ALERTMANAGER_TELEGRAM_CHAT_ID#-}
  case "$chat_digits" in ''|*[!0-9]*) echo "ALERTMANAGER_TELEGRAM_CHAT_ID must be an integer" >&2; exit 1 ;; esac
  printf '%s' "$ALERTMANAGER_TELEGRAM_BOT_TOKEN" > /tmp/telegram-bot-token
  cat > "$config" <<EOF
global:
  resolve_timeout: 5m
route:
  receiver: owner-telegram
  group_by: [alertname]
  group_wait: 5s
  group_interval: 5m
  repeat_interval: 4h
receivers:
  - name: owner-telegram
    telegram_configs:
      - bot_token_file: /tmp/telegram-bot-token
        chat_id: $ALERTMANAGER_TELEGRAM_CHAT_ID
        send_resolved: false
        parse_mode: ""
        message: '{{ range .Alerts }}R1 {{ .Status }}: {{ .Labels.alertname }} — {{ .Annotations.summary }}{{ end }}'
EOF
else
  cat > "$config" <<'EOF'
global:
  resolve_timeout: 5m
route:
  receiver: "null"
receivers:
  - name: "null"
EOF
fi
exec /bin/alertmanager --config.file="$config" "$@"
