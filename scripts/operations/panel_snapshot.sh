#!/bin/sh
# Run on the Panel host: encrypted snapshot; preserves all previous backups.
set -eu
umask 077
base=/var/backups/remnawave-r1
recipient_file=/etc/remnawave-r1-backup/recipient.txt
age_bin=/usr/local/lib/remnawave-r1-backup/age
mkdir -p "$base"
chmod 700 "$base"
exec 9>"$base/.lock"
flock -n 9 || { echo 'Panel backup already running' >&2; exit 1; }
stage=$(mktemp -d "$base/.stage.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT HUP INT TERM
docker exec remnawave-db sh -ec 'export PGPASSWORD="$POSTGRES_PASSWORD"; exec pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' >"$stage/database.dump"
docker exec remnawave-db sh -ec 'export PGPASSWORD="$POSTGRES_PASSWORD"; exec pg_dumpall -U "$POSTGRES_USER" --globals-only' >"$stage/roles.sql"
tar -C /opt -cf "$stage/config.tar" remnawave remnanode
docker exec caddy tar -C /data -cf - . >"$stage/caddy-data.tar"
docker inspect remnawave remnawave-db remnanode caddy --format '{{.Name}} {{.Image}}' >"$stage/images.txt"
date -u '+%Y-%m-%dT%H:%M:%SZ' >"$stage/snapshot-utc.txt"
(cd "$stage" && sha256sum database.dump roles.sql config.tar caddy-data.tar images.txt snapshot-utc.txt > SHA256SUMS)
name="panel-r1-$(date -u +%Y%m%dT%H%M%SZ)-$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
mkdir -m 700 "$base/$name"
recipient=$(cat "$recipient_file")
tar -C "$stage" -cf - database.dump roles.sql config.tar caddy-data.tar images.txt snapshot-utc.txt SHA256SUMS | "$age_bin" -r "$recipient" >"$base/$name/backup.tar.age.partial"
mv "$base/$name/backup.tar.age.partial" "$base/$name/backup.tar.age"
(cd "$base/$name" && sha256sum backup.tar.age > SHA256SUMS)
printf '%s\n' "$name" >"$base/.latest.tmp"
mv "$base/.latest.tmp" "$base/latest"
printf 'Panel backup complete: %s\n' "$name"
