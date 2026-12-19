#!/bin/sh
# Pull only completed encrypted Panel snapshots over verified SSH.
set -eu
umask 077
host=${PANEL_BACKUP_SSH_HOST:?set the Panel backup SSH destination}
case "$host" in
 -*) exit 2 ;;
 *[!A-Za-z0-9_.@-]*) exit 2 ;;
esac
base=/var/backups/fusion-r1-panel
mkdir -p "$base"
chmod 700 "$base"
exec 9>"$base/.pull.lock"
flock -n 9 || exit 1
id=$(ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" 'cat /var/backups/remnawave-r1/latest')
printf '%s\n' "$id" | grep -Eq '^panel-r1-[0-9]{8}T[0-9]{6}Z-[a-f0-9]{12}$' || exit 1
expected=$(ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "cut -d' ' -f1 /var/backups/remnawave-r1/$id/SHA256SUMS")
printf '%s\n' "$expected" | grep -Eq '^[a-f0-9]{64}$' || exit 1
file="$base/$id.age"
if [ ! -f "$file" ]; then
 partial="$base/.$id.partial.$$"
 trap 'rm -f -- "$partial"' EXIT HUP INT TERM
 scp -q -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes "$host:/var/backups/remnawave-r1/$id/backup.tar.age" "$partial"
 test "$(sha256sum "$partial" | cut -d' ' -f1)" = "$expected"
 mv "$partial" "$file"
fi
test "$(sha256sum "$file" | cut -d' ' -f1)" = "$expected"
printf '%s\n' "$id" >"$base/.latest.tmp"
mv "$base/.latest.tmp" "$base/latest"
printf 'Panel snapshot transfer and checksum complete: %s\n' "$id"
