#!/bin/sh
# Copy the latest completed encrypted Fusion snapshot to the Panel host.
set -eu
umask 077
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
host=${FUSION_BACKUP_HOST:?Set FUSION_BACKUP_HOST in /etc/fusion-r1/operations.env}
base=${FUSION_BACKUP_LOCAL_DIR:-/var/backups/fusion-r1}
remote=${FUSION_BACKUP_REMOTE_DIR:-/var/backups/fusion-r1-offhost}
retention="$script_dir/fusion_backup_retention.py"
baseline=${FUSION_BACKUP_RETENTION_BASELINE:-/etc/fusion-r1-backup/retention-baseline}
exec 9>"$base/.push.lock"
flock -n 9 || exit 1
remote_free=$(ssh -n -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "df -B1 --output=avail $remote | tail -n 1 | tr -d '[:space:]'")
printf '%s\n' "$remote_free" | grep -Eq '^[0-9]+$' || { echo 'offhost backup refused: unable to read free space' >&2; exit 1; }
test "$remote_free" -ge 4294967296 || { echo 'offhost backup refused: free space is below the 4 GiB safety reserve' >&2; exit 1; }
id=$(find "$base" -mindepth 2 -maxdepth 2 -type f -name backup.tar.age -printf '%h\n' | sed 's|.*/||' | grep -E '^fusion-full-[0-9]{8}T[0-9]{6}Z-[a-f0-9]{12}$' | sort | tail -1)
test -n "$id"
expected=$(cut -d' ' -f1 "$base/$id/SHA256SUMS")
printf '%s\n' "$expected" | grep -Eq '^[a-f0-9]{64}$' || exit 1
test "$(sha256sum "$base/$id/backup.tar.age" | cut -d' ' -f1)" = "$expected"
ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "umask 077; mkdir -p $remote/$id"
exists=$(ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "if [ -e $remote/$id/backup.tar.age ]; then sha256sum $remote/$id/backup.tar.age | cut -d' ' -f1; else printf missing; fi")
if [ "$exists" = missing ]; then
 scp -q -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes "$base/$id/backup.tar.age" "$host:$remote/$id/backup.tar.age.partial"
 ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "set -eu; test \"\$(sha256sum $remote/$id/backup.tar.age.partial | cut -d' ' -f1)\" = '$expected'; test ! -e $remote/$id/backup.tar.age; mv $remote/$id/backup.tar.age.partial $remote/$id/backup.tar.age"
else
 test "$exists" = "$expected"
fi
for metadata in TYPE SHA256SUMS; do
 expected_metadata=$(sha256sum "$base/$id/$metadata" | cut -d' ' -f1)
 existing_metadata=$(ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "if [ -f $remote/$id/$metadata ] && [ ! -L $remote/$id/$metadata ]; then sha256sum $remote/$id/$metadata | cut -d' ' -f1; else printf missing; fi")
 if [ "$existing_metadata" = missing ]; then
  scp -q -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes "$base/$id/$metadata" "$host:$remote/$id/$metadata.partial"
  ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "set -eu; test \"\$(sha256sum $remote/$id/$metadata.partial | cut -d' ' -f1)\" = '$expected_metadata'; test ! -e $remote/$id/$metadata; mv $remote/$id/$metadata.partial $remote/$id/$metadata"
 else
  test "$existing_metadata" = "$expected_metadata"
 fi
done
scp -q -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes "$retention" "$host:$remote/.fusion_backup_retention.py.partial"
scp -q -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes "$baseline" "$host:$remote/.retention-baseline.partial"
ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "set -eu; chmod 700 $remote/.fusion_backup_retention.py.partial; chmod 600 $remote/.retention-baseline.partial; mv $remote/.fusion_backup_retention.py.partial $remote/.fusion_backup_retention.py; mv $remote/.retention-baseline.partial $remote/.retention-baseline"
ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "printf '%s\\n' '$id' >$remote/.latest.tmp; mv $remote/.latest.tmp $remote/latest"
ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o LogLevel=ERROR "$host" "python3 $remote/.fusion_backup_retention.py $remote $remote/.retention-baseline"
printf 'Fusion offhost copy and checksum complete: %s\n' "$id"
