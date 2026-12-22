#!/usr/bin/env bash
# Full recovery drill with the exact production images, throwaway volumes and
# fixture credentials. Run only on a host reserved for disposable projects.
set -euo pipefail
umask 077
: "${FUSION_BACKEND_IMAGE:?set backend commit image}"
: "${FUSION_FRONTEND_IMAGE:?set frontend commit image}"
root="$(pwd)"
tmp="$(mktemp -d)"
project="fusion-recovery-$(basename "$tmp" | tr '[:upper:]' '[:lower:]' | tr -cd '[:alnum:]')"
export BACKUP_CONFIG_FILE="$tmp/.env"
compose=(docker compose --project-directory "$tmp" -p "$project" --env-file "$tmp/.env" -f "$tmp/docker-compose.yml")
cp "$root/docker-compose.yml" "$tmp/docker-compose.yml"
cleanup() {
  result=$?
  if ((result != 0)); then
    "${compose[@]}" ps -a >&2 || true
    "${compose[@]}" logs --tail 50 db r1-init backup >&2 || true
  fi
  "${compose[@]}" --profile restore down --volumes --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$tmp"
  return "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir -m 700 "$tmp/backups" "$tmp/recovery" "$tmp/fixture"
age-keygen -o "$tmp/recovery/identity.key" 2>/dev/null
age-keygen -o "$tmp/wrong.key" 2>/dev/null
recipient="$(age-keygen -y "$tmp/recovery/identity.key")"
secret() { openssl rand -hex 32; }
mfa_key="$(openssl rand -base64 32)"
cat > "$tmp/.env" <<EOF
USER_DOMAIN=account.example.com
ADMIN_DOMAIN=admin.example.com
PUBLIC_DOMAINS=example.com, account.example.com
CADDY_HTTP_PORT=127.0.0.1:19080
CADDY_HTTPS_PORT=127.0.0.1:19443
ADMIN_LOGIN=ci-restore-owner
ADMIN_PASSWORD=$(secret)
POSTGRES_PASSWORD=$(secret)
MIGRATION_PASSWORD=$(secret)
RUNTIME_PASSWORD=$(secret)
JWT_ADMIN_SECRET=$(secret)
JWT_USER_SECRET=$(secret)
MFA_ACTIVE_KEY_ID=ci-key
MFA_ENCRYPTION_KEYS={"ci-key":"${mfa_key}"}
COMPOSE_PROFILES=
FUSION_SUBNET=10.247.41.0/24
FUSION_EDGE_SUBNET=10.247.42.0/24
FUSION_CADDY_IP=10.247.42.2
FUSION_FRONTEND_IP=10.247.41.3
FUSION_FRONTEND_EDGE_IP=10.247.42.3
FRONTEND_TRUSTED_PROXY_CIDR=10.247.42.2/32
FUSION_BACKEND_IMAGE=${FUSION_BACKEND_IMAGE}
FUSION_FRONTEND_IMAGE=${FUSION_FRONTEND_IMAGE}
BACKUP_KEEP=1
BACKUP_MAX_MIB=64
EOF
db() { "${compose[@]}" exec -T db psql -U postgres -d remnawave -X -v ON_ERROR_STOP=1 "$@"; }
rds() { "${compose[@]}" exec -T redis redis-cli --raw "$@"; }
restore() { "${compose[@]}" run --rm -T restore "$@"; }
offline() { "${compose[@]}" run --no-deps --rm -T restore "$@"; }
backup() { "${compose[@]}" run --no-deps --rm -T -e "BACKUP_AGE_RECIPIENT=$recipient" backup create; }
down() { "${compose[@]}" --profile restore down --volumes --remove-orphans; }
up() { "${compose[@]}" up -d --wait --wait-timeout 240; }
reject() {
  expected="$1"
  shift
  if "$@" > "$tmp/rejected.log" 2>&1; then
    printf 'Expected refusal: %s\n' "$expected" >&2
    exit 1
  fi
  grep -F "$expected" "$tmp/rejected.log" || { cat "$tmp/rejected.log" >&2; exit 1; }
}
archive_path() { find "$tmp/backups" -mindepth 2 -maxdepth 2 -type f -path '*/fusion-full-*/backup.tar.age'; }
state() {
  db -Atq <<'SQL'
SELECT md5(row_to_json(a)::text) FROM admin_users a;
SELECT md5(row_to_json(m)::text) FROM admin_mfa m;
SELECT value FROM settings WHERE key='app_name';
SELECT verified_email FROM users;
SELECT body FROM support_messages;
SELECT channel FROM legal_acceptances;
SQL
}

up
mfa_envelope="$(MFA_FIXTURE_KEY="$mfa_key" node <<'JS'
const { createCipheriv, randomBytes } = require('node:crypto');
const nonce = randomBytes(12);
const cipher = createCipheriv('aes-256-gcm', Buffer.from(process.env.MFA_FIXTURE_KEY, 'base64'), nonce);
cipher.setAAD(Buffer.from('fusion/admin_mfa/v1/ci-key/1'));
const data = Buffer.concat([nonce, cipher.update('JBSWY3DPEHPK3PXP'), cipher.final(), cipher.getAuthTag()]);
process.stdout.write('mfa1:ci-key:' + data.toString('base64').replace(/=+$/, ''));
JS
)"
printf 'ci-attachment' > "$tmp/fixture/body.txt"
attachment_hash="$(sha256sum "$tmp/fixture/body.txt" | cut -d' ' -f1)"
"${compose[@]}" exec -T bot sh -ec 'mkdir -p data/uploads/support; cat > data/uploads/support/ci.txt' < "$tmp/fixture/body.txt"
db -q -v mfa="$mfa_envelope" -v hash="$attachment_hash" <<'SQL'
INSERT INTO admin_mfa (admin_id,secret,enabled,last_counter) SELECT id, :'mfa', true, 123 FROM admin_users;
INSERT INTO settings (key,value) VALUES ('app_name','CI restore drill');
INSERT INTO users (id,verified_email,access_state,revision)
VALUES ('10000000-0000-0000-0000-000000000001','restore@example.test','enabled',1);
INSERT INTO legal_versions (id,version,content_hash)
VALUES ('20000000-0000-0000-0000-000000000001','synthetic',repeat('0',64));
INSERT INTO legal_acceptances (user_id,legal_version,channel)
VALUES ('10000000-0000-0000-0000-000000000001','20000000-0000-0000-0000-000000000001','web');
INSERT INTO support_tickets (id,user_id,revision,state)
VALUES ('30000000-0000-0000-0000-000000000001','10000000-0000-0000-0000-000000000001',1,'open');
INSERT INTO files (id,user_id,object_ref,state,size_bytes,content_hash,mime_type)
VALUES ('40000000-0000-0000-0000-000000000001','10000000-0000-0000-0000-000000000001','support/ci.txt','attached',13,:'hash','text/plain');
INSERT INTO support_messages (id,ticket_id,user_id,body,attachment_id)
VALUES ('50000000-0000-0000-0000-000000000001','30000000-0000-0000-0000-000000000001',
'10000000-0000-0000-0000-000000000001','synthetic support message','40000000-0000-0000-0000-000000000001');
SQL
saved_state="$(state)"
old_epoch="$(db -Atqc 'SELECT restore_epoch FROM security_recovery_state')"
rds SET r1:telegram:update:1:123:done synthetic EX 3600 >/dev/null
rds SET r1:telegram:update:1:124:processing synthetic EX 3600 >/dev/null
rds SET state:1 synthetic EX 3600 >/dev/null

# Starting the scheduler with a recipient creates the first daily copy.
printf 'BACKUP_AGE_RECIPIENT=%s\n' "$recipient" >> "$tmp/.env"
"${compose[@]}" up -d --no-deps backup
for _ in $(seq 1 120); do
  first="$(archive_path)"
  if [[ -n "$first" ]]; then break; fi
  if "${compose[@]}" logs --no-color backup | grep -q "Scheduled backup failed"; then exit 1; fi
  sleep 2
done
test -n "$first"
"${compose[@]}" exec -T bot ./remnawave-fusion healthcheck
cp "$first" "$tmp/recovery/current.tar.age"
offline verify /recovery/current.tar.age
offline config /recovery/current.tar.age > "$tmp/recovered.env"
cmp "$tmp/recovered.env" "$tmp/.env"
backup
test -n "$(archive_path)"
test ! -e "$first"
test "$(archive_path | wc -l)" = 1

# Test actual failure handling over a closed loopback proxy. No Telegram API
# call reaches the internet and the token/chat are synthetic.
"${compose[@]}" run --no-deps --rm -T -e BACKUP_TELEGRAM_BOT_TOKEN=1:synthetic   -e BACKUP_TELEGRAM_CHAT_ID=-1 -e HTTPS_PROXY=http://127.0.0.1:1   -e https_proxy=http://127.0.0.1:1 -e NO_PROXY= -e no_proxy= backup create > "$tmp/telegram.log" 2>&1
grep -F 'Telegram delivery failed; the verified local archive is available.' "$tmp/telegram.log"
test "$(archive_path | wc -l)" = 1
reject 'destination PostgreSQL database is occupied' restore restore /recovery/current.tar.age
test "$(state)" = "$saved_state"

cp "$tmp/recovery/current.tar.age" "$tmp/recovery/corrupt.tar.age"
truncate -s -10 "$tmp/recovery/corrupt.tar.age"
reject 'wrong identity or damaged ciphertext' offline verify /recovery/corrupt.tar.age
mv "$tmp/recovery/identity.key" "$tmp/right.key"
cp "$tmp/wrong.key" "$tmp/recovery/identity.key"
reject 'wrong identity or damaged ciphertext' offline verify /recovery/current.tar.age
mv "$tmp/right.key" "$tmp/recovery/identity.key"

# Build a split-project V1 archive with the actual historical member layout
# and native data formats. Preserve original refs/ACLs in the fixture.
"${compose[@]}" exec -T db pg_dump -U postgres -Fc --no-owner -d remnawave > "$tmp/fixture/database.dump"
"${compose[@]}" exec -T db pg_dumpall -U postgres --roles-only > "$tmp/fixture/roles.sql"
rds SAVE >/dev/null
"${compose[@]}" exec -T redis cat /data/dump.rdb > "$tmp/fixture/redis.rdb"
"${compose[@]}" exec -T bot tar -C data/uploads -czf - . > "$tmp/fixture/uploads.tar.gz"
VIEW="$tmp/fixture" ROOT="$root" python3 <<'PY'
import os
from pathlib import Path
import tarfile
p = Path(os.environ["VIEW"])
with tarfile.open(p / "project.tar.gz", "w:gz") as t:
    for name in ("deploy/r1/compose.yaml", "deploy/r1/state.compose.yaml"):
        t.add(Path(os.environ["ROOT"]) / name, arcname=name)
PY
rm "$tmp/fixture/body.txt"
for name in profile.env runtime.env migration.env postgres-bootstrap.pass; do
  printf 'isolated fixture\n' > "$tmp/fixture/operator-$name"
done
V1="$tmp/fixture" python3 <<'PY'
import hashlib, json, os
from pathlib import Path
p = Path(os.environ["V1"])
m = {"format":"fusion-r1-full-backup-v1", "database":"fusion",
     "postgres_image_id":"sha256:" + "a"*64, "redis_image_id":"sha256:" + "b"*64,
     "files":{f.name: {"bytes":f.stat().st_size,"sha256":hashlib.sha256(f.read_bytes()).hexdigest()} for f in p.iterdir()}}
(p / "manifest.json").write_text(json.dumps(m))
PY
tar -C "$tmp/fixture" -cf - $(cd "$tmp/fixture" && find . -maxdepth 1 -type f -printf '%f\n') |
  age -r "$recipient" -o "$tmp/recovery/legacy.tar.age"

# An authenticated, internally consistent copy of an unsupported schema.
db -qc "UPDATE schema_fingerprint SET source_hash=repeat('f',64)"
mkdir "$tmp/changed"
age -d -i "$tmp/recovery/identity.key" "$tmp/recovery/current.tar.age" | tar -xf - -C "$tmp/changed"
"${compose[@]}" exec -T db pg_dump -U postgres -Fc -d remnawave > "$tmp/changed/database.dump"
CHANGED="$tmp/changed" python3 <<'PY'
import hashlib, json, os
from pathlib import Path
p = Path(os.environ["CHANGED"])
manifest = p / "manifest.json"
m = json.loads(manifest.read_text())
dump = (p / "database.dump").read_bytes()
m["files"]["database.dump"] = {"bytes":len(dump), "sha256":hashlib.sha256(dump).hexdigest()}
m["schema"]["fingerprint"] = "f"*64
manifest.write_text(json.dumps(m))
PY
tar -C "$tmp/changed" -cf - database.dump media.tar redis.rdb config.env roles.json manifest.json |
  age -r "$recipient" -o "$tmp/recovery/incompatible.tar.age"
down

# Fresh install uses the captured private configuration with new database and
# JWT credentials. Compose starts only PostgreSQL/Redis for the restore.
sed -E '/^ADMIN_PASSWORD=/d; /^BACKUP_AGE_RECIPIENT=/d; /^(POSTGRES|MIGRATION|RUNTIME|JWT_ADMIN|JWT_USER)_(PASSWORD|SECRET)=/d' "$tmp/recovered.env" > "$tmp/.env"
for key in POSTGRES_PASSWORD MIGRATION_PASSWORD RUNTIME_PASSWORD JWT_ADMIN_SECRET JWT_USER_SECRET; do
  printf '%s=%s\n' "$key" "$(secret)" >> "$tmp/.env"
done
reject 'Incompatible R1 schema' restore restore /recovery/incompatible.tar.age
test "$(db -Atqc "SELECT to_regclass('public.admin_users') IS NULL")" = t

for archive in current legacy; do
  restore restore "/recovery/${archive}.tar.age" | tee "$tmp/restored.log"
  sha="$(sed -n 's/^Restore verified.*SHA-256: //p' "$tmp/restored.log")"
  test "${#sha}" = 64
  up
  "${compose[@]}" exec -T bot ./remnawave-fusion healthcheck
  test "$(state)" = "$saved_state"
  test "$(db -Atqc 'SELECT restore_epoch FROM security_recovery_state')" != "$old_epoch"
  test "$(db -Atqc 'SELECT recovery_hold FROM security_recovery_state')" = t
  test "$(db -Atqc "SELECT count(*) FROM sales_policy WHERE mode='recovery_hold'")" = 4
  test "$(rds GET r1:telegram:update:1:123:done)" = synthetic
  test "$(rds EXISTS r1:telegram:update:1:124:processing state:1)" = 0
  test "$("${compose[@]}" exec -T bot cat data/uploads/support/ci.txt)" = ci-attachment
  restore complete "$sha" --accept-snapshot-loss
  test "$(db -Atqc 'SELECT recovery_hold FROM security_recovery_state')" = f
  test "$(db -Atqc "SELECT count(*) FROM sales_policy WHERE mode='paused'")" = 4
  epoch="$(db -Atqc 'SELECT restore_epoch FROM security_recovery_state')"
  "${compose[@]}" --profile restore down --remove-orphans
  up
  test "$(state)" = "$saved_state"
  test "$(db -Atqc 'SELECT restore_epoch FROM security_recovery_state')" = "$epoch"
  test "$(rds GET r1:telegram:update:1:123:done)" = synthetic
  down
  echo "PASS: ${archive} backup restored on a fresh Compose project; app boot, data, MFA, upload, Redis and replay verified."
done
