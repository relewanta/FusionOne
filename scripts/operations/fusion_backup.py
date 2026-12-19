#!/usr/bin/env python3
"""Encrypted, consistent Compose backups and fresh-server restore. Python 3.10+."""
from __future__ import annotations

import argparse
import contextlib
import datetime as dt
import fcntl
import hashlib
import json
import math
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import signal
import subprocess
import sys
import tarfile
import tempfile
import time
import uuid
from urllib.parse import unquote, urlsplit

FORMAT = "fusion-full-backup-v1"
R1_FORMAT = "fusion-r1-full-backup-v1"
SKIP_DIRS = {".git", ".agents", ".codex", ".aws", ".fusion-test-space", ".quality-artifacts", "node_modules", "dist", "data", "pgdata", "redisdata", "backups", "test-results", "__pycache__", ".cache"}
SKIP_SUFFIXES = {".age", ".zip", ".gz", ".tgz", ".dump", ".log", ".key", ".pem", ".pyc", ".test"}
BACKUP_NAME = re.compile(r"fusion-full-[0-9]{8}T[0-9]{6}Z-[a-f0-9]{12}$")
BACKUP_VOLUME_HELPER_IMAGE = "alpine:3.22"
BACKUP_VOLUME_HELPER_IMAGE_ID = "sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f"
ERROR_LOG = None
REDIS_RESTORE_SCRIPT = """
test -z "$(ls -A /data)"
cat > /data/dump.rdb
# Load RDB with AOF disabled first. Redis otherwise prefers AOF and can ignore the snapshot.
redis-server --bind 127.0.0.1 --port 6379 --dir /data --appendonly no --daemonize yes --logfile /tmp/fusion-redis-restore.log
trap 'redis-cli SHUTDOWN NOSAVE >/dev/null 2>&1 || true' EXIT
i=0
until redis-cli PING 2>/dev/null | grep -q PONG; do
  i=$((i+1)); test "$i" -lt 60; sleep 1
done
redis-cli CONFIG SET appendonly yes | grep -q OK
i=0
while :; do
  info="$(redis-cli --raw INFO persistence | tr -d '\\r')"
  if printf '%s' "$info" | grep -q 'aof_rewrite_in_progress:0' &&
     printf '%s' "$info" | grep -q 'aof_rewrite_scheduled:0' &&
     printf '%s' "$info" | grep -q 'aof_last_bgrewrite_status:ok'; then break; fi
  i=$((i+1)); test "$i" -lt 600; sleep 1
done
redis-cli SHUTDOWN SAVE
trap - EXIT
chown -R redis:redis /data
"""


class Failure(Exception):
    pass


def run(args, *, cwd=None, data=None, stdin=None, stdout=None, env=None, timeout=None):
    # Never echo command lines, child stderr or resolved Compose configuration: they may contain secrets.
    try:
        result = subprocess.run([str(v) for v in args], cwd=cwd, input=data, stdin=stdin,
                                stdout=stdout or subprocess.PIPE, stderr=subprocess.PIPE,
                                env=env, timeout=timeout, check=False)
    except (OSError, subprocess.TimeoutExpired) as exc:
        raise Failure("Не удалось выполнить " + Path(str(args[0])).name) from exc
    if result.returncode:
        if ERROR_LOG:
            try:
                with os.fdopen(os.open(ERROR_LOG,os.O_WRONLY|os.O_CREAT|os.O_APPEND|os.O_NOFOLLOW,0o600),"ab") as log:
                    os.chmod(ERROR_LOG,0o600)
                    log.write(dt.datetime.now(dt.timezone.utc).isoformat().encode()+b" "+Path(str(args[0])).name.encode()+b"\n"+result.stderr+b"\n")
            except OSError:
                pass
            raise Failure("Команда "+Path(str(args[0])).name+" завершилась с ошибкой. Подробности в защищённом журнале: "+str(ERROR_LOG))
        raise Failure("Команда " + Path(str(args[0])).name + " завершилась с ошибкой. Секретные параметры и вывод скрыты.")
    return result.stdout or b""


def digest(path):
    result = hashlib.sha256()
    with Path(path).open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            result.update(block)
    return result.hexdigest()


def private_write(path, data):
    with Path(path).open("xb") as stream:
        os.chmod(path, 0o600)
        stream.write(data)


def regular(path):
    path = Path(path)
    if path.is_symlink() or not path.is_file():
        raise Failure("Ожидался обычный файл: " + path.name)
    return path


@contextlib.contextmanager
def locked(path):
    with Path(path).open("a") as stream:
        os.chmod(path, 0o600)
        try:
            fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            raise Failure("Другая операция резервного копирования уже выполняется.") from exc
        yield


def source_archive(project, output, *, include_project_env=True):
    if include_project_env and not regular(project / ".env").stat().st_size:
        raise Failure("В проекте нет рабочего .env.")
    if not include_project_env:
        candidate = project / ".env"
        if candidate.exists() and (candidate.is_symlink() or not candidate.is_file()):
            raise Failure("Некорректный корневой .env.")
    with tarfile.open(output, "w:gz", compresslevel=6, dereference=False) as archive:
        for root, dirs, files in os.walk(project, followlinks=False):
            dirs[:] = sorted(d for d in dirs if d not in SKIP_DIRS and not Path(root, d).is_symlink())
            for name in sorted(files):
                source = Path(root, name)
                relative = source.relative_to(project)
                if source.is_symlink() or not source.is_file() or source == output:
                    continue
                if name.startswith(".fusion-restore-env-") or name in {"remnawave-fusion", "combined_code.txt", "filelist.txt", ".fusion-operation.lock"} or (not include_project_env and relative.as_posix() == ".env") or source.suffix.lower() in SKIP_SUFFIXES:
                    continue
                with source.open("rb") as stream:
                    if re.search(rb"(?m)^AGE-SECRET-KEY-[A-Z0-9]+\s*$", stream.read(4096)):
                        continue
                archive.add(source, arcname=relative.as_posix(), recursive=False)
    os.chmod(output, 0o600)


def validate_tar(path, *, allow_dirs=True):
    seen = set()
    with tarfile.open(path, "r:*") as archive:
        for member in archive:
            name = member.name
            while name.startswith("./"):
                name = name[2:]
            if name in {"", "."} and member.isdir():
                continue
            parsed = PurePosixPath(name)
            if (not name or parsed.is_absolute() or ".." in parsed.parts or
                    "\\" in name or name in seen or not (member.isfile() or (allow_dirs and member.isdir()))):
                raise Failure("Небезопасная структура архива: ссылки, повторяющиеся или недопустимые пути.")
            seen.add(name)
    return seen


def extract_regular(path, dest, *, source_code=False):
    # Do not use extractall: reject links and special files, ignore stored owners/permissions.
    validate_tar(path)
    dest.mkdir(parents=True, exist_ok=True, mode=0o700)
    with tarfile.open(path, "r:*") as archive:
        for member in archive:
            name = member.name
            while name.startswith("./"):
                name = name[2:]
            if name in {"", "."}:
                continue
            target = dest / name
            if member.isdir():
                target.mkdir(parents=True, exist_ok=True, mode=0o700)
                continue
            target.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            with archive.extractfile(member) as source, target.open("xb") as output:
                os.chmod(target, 0o644 if source_code and not Path(name).name.startswith(".env") and "override" not in name else 0o600)
                shutil.copyfileobj(source, output, 1024 * 1024)
            if name.endswith((".sh", ".py")):
                os.chmod(target, 0o700)


class Compose:
    def __init__(self, project, files=None, *, env_file=None):
        self.project = Path(project).resolve()
        env_path = regular(Path(env_file) if env_file else self.project / ".env")
        env_text = env_path.read_text()
        if not files:
            configured = re.search(r"(?m)^\s*(?:export\s+)?COMPOSE_FILE\s*=([^\n]+)", env_text)
            if configured:
                value = configured[1].strip().strip(chr(34) + chr(39))
                if "$" in value or "#" in value:
                    raise Failure("Передайте Compose-файлы явно через --compose-file.")
                files = value.split(":")
            else:
                files = ["docker-compose.yml"]
                if (self.project / "docker-compose.override.yml").exists():
                    files.append("docker-compose.override.yml")
        self.files = []
        for file in files:
            p = (self.project / file).resolve()
            if not p.is_relative_to(self.project) or not p.is_file():
                raise Failure("Compose-файлы должны находиться внутри папки проекта.")
            self.files.append(p.relative_to(self.project).as_posix())
        self.cmd = ["docker", "compose", "--project-directory", str(self.project), "--env-file", str(env_path)]
        for file in self.files:
            self.cmd.extend(["-f", str(self.project / file)])
        # Resolve application settings only from the project's file, not an operator's exported overrides.
        self.env = os.environ.copy()
        for key in re.findall(r"(?m)^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=", env_text):
            self.env.pop(key, None)
        for key in ("COMPOSE_FILE", "COMPOSE_PROJECT_NAME", "COMPOSE_PROFILES"):
            self.env.pop(key, None)
        self.config = json.loads(self.call("config", "--format", "json"))
        services = self.config.get("services", {})
        if not {"bot", "db", "redis", "frontend", "uploads-init"} <= set(services):
            raise Failure("Нужна стандартная Compose-установка Fusion с db/redis/bot/frontend/uploads-init.")
        url = urlsplit(services["bot"]["environment"].get("DATABASE_URL", ""))
        db_service = services["db"]
        if url.scheme not in {"postgres", "postgresql"} or url.hostname not in {"db", db_service.get("container_name")} or url.port not in {None, 5432}:
            raise Failure("Внешняя PostgreSQL не поддерживается этой командой. Нужен отдельный согласованный бэкап внешней БД.")
        self.database = unquote(url.path.lstrip("/"))
        if not self.database or len(self.database) > 63 or "\x00" in self.database:
            raise Failure("Некорректное имя базы данных.")
        self.volumes = {}
        for service, target in (("bot", "/app/data/uploads"), ("db", "/var/lib/postgresql/data"), ("redis", "/data")):
            mounts = [v for v in services[service].get("volumes", []) if v.get("target") == target]
            if len(mounts) != 1 or mounts[0].get("type") != "volume":
                raise Failure("Для переноса требуются именованные тома PostgreSQL, Redis и uploads.")
            logical = mounts[0]["source"]
            volume = self.config.get("volumes", {}).get(logical, {})
            if volume.get("external"):
                raise Failure("Внешние Docker volumes требуют отдельного переноса.")
            self.volumes[service] = volume.get("name", self.config["name"] + "_" + logical)

    def call(self, *args, **options):
        return run(self.cmd + list(args), cwd=self.project, env=self.env, **options)

    def container(self, service, *, running=False):
        args = ["ps", "-q"] if running else ["ps", "-a", "-q"]
        values = self.call(*args, service).decode().split()
        if len(values) != 1:
            raise Failure("Не найден единственный контейнер службы " + service)
        return values[0]

    def exec(self, service, command, **options):
        return self.call("exec", "-T", service, *command, **options)

    def helper(self, service, command, *, mount=None, **options):
        args = ["run", "--rm", "--no-deps", "--pull", "never", "-T", "--user", "0:0"]
        if mount:
            args += ["-v", mount]
        return self.call(*args, "--entrypoint", command[0], service, *command[1:], **options)

    def read_only_volume_helper(self, service, command, **options):
        if service != "bot" or not command or command[0] not in {"tar"}:
            raise Failure("Запрещена команда вспомогательного read-only контейнера.")
        image_id = run(["docker", "image", "inspect", "--format", "{{.Id}}", BACKUP_VOLUME_HELPER_IMAGE],
                       cwd=self.project, env=self.env).decode().strip()
        if image_id != BACKUP_VOLUME_HELPER_IMAGE_ID:
            raise Failure("Локальный helper image не совпадает с утверждённым digest.")
        container = self.container(service)
        # Read the uploads volume as the application UID. On rootless/userns
        # Docker, container root maps to a different host UID and cannot read
        # files owned by the application even though it is UID 0 in-container.
        args = ["docker", "run", "--rm", "--pull", "never", "--network", "none",
                "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges:true",
                "--user", "10001:10001", "--volumes-from", container + ":ro",
                "--entrypoint", command[0], BACKUP_VOLUME_HELPER_IMAGE, *command[1:]]
        return run(args, cwd=self.project, env=self.env, **options)

    def resume(self,services):
        # uploads-init is a required one-shot dependency of bot, but Compose
        # environments commonly remove its completed container with `run
        # --rm`. Recreate and wait for the declared ownership initializer
        # before `start`; otherwise Compose refuses to restart bot and the
        # recovery path leaves services stopped after a snapshot.
        if "bot" in services:
            self.call("up", "--no-deps", "uploads-init")
        self.call("start",*services)
        deadline=time.monotonic()+120
        while time.monotonic()<deadline:
            ready=True
            for service in services:
                state=json.loads(run(["docker","inspect","--format","{{json .State}}",self.container(service)]))
                if not state.get("Running"):
                    raise Failure("Служба "+service+" не запустилась после снимка.")
                health=state.get("Health",{}).get("Status")
                if health=="unhealthy":
                    raise Failure("Служба "+service+" не прошла healthcheck после снимка.")
                ready=ready and health in {None,"healthy"}
            if ready:
                return
            time.sleep(1)
        raise Failure("Службы не подтвердили готовность после снимка.")


def pg(compose, tool, extra, *, database=None, **options):
    # Always use the final TCP server; the entrypoint's temporary init server is
    # socket-only and is not a safe restore target. Credentials stay in the owned
    # service environment, never command arguments/logs.
    script = ('if [ -n "${POSTGRES_PASSWORD:-}" ]; then export PGPASSWORD="$POSTGRES_PASSWORD"; fi; '
              'export PGCONNECT_TIMEOUT=2; tool="$1"; db="$2"; shift 2; '
              'exec "$tool" -h 127.0.0.1 -U "$POSTGRES_USER" -d "$db" "$@"')
    return compose.exec("db", ["sh", "-ec", script, "sh", tool, database or compose.database, *extra], **options)


def wait_pg_tcp_sql(compose, *, timeout=90):
    if isinstance(timeout, bool) or not isinstance(timeout, (int, float)) or not math.isfinite(timeout) or timeout <= 0:
        raise Failure("Некорректный предел ожидания PostgreSQL TCP/SQL.")
    initial = compose.config["services"]["db"]["environment"].get("POSTGRES_DB", "postgres")
    deadline = time.monotonic() + timeout
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise Failure("PostgreSQL final TCP/SQL readiness: истёк срок ожидания; restore не начат.")
        try:
            result = pg(compose, "psql", ["-v", "ON_ERROR_STOP=1", "-Atqc", "SELECT 1"],
                        database=initial, timeout=min(3, remaining))
            if result.strip() == b"1":
                return
        except Failure:
            pass  # Expected during clean init. Never echo child output/secrets.
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise Failure("PostgreSQL final TCP/SQL readiness: истёк срок ожидания; restore не начат.")
        time.sleep(min(0.2, remaining))


def file_output(path, fn):
    with Path(path).open("xb") as output:
        os.chmod(path, 0o600)
        fn(output)


def prune(dest, keep, project_id=None, format_name=FORMAT, *, newest=None):
    if keep == 0:
        return
    marker=format_name if project_id is None else format_name+"\n"+project_id
    candidates = sorted(p for p in dest.iterdir() if p.is_dir() and not p.is_symlink() and BACKUP_NAME.fullmatch(p.name)
                        and set(child.name for child in p.iterdir()) == {"TYPE", "backup.tar.age", "SHA256SUMS"}
                        and all(child.is_file() and not child.is_symlink() for child in p.iterdir())
                        and (p / "TYPE").read_text() == marker)
    if newest in candidates:
        candidates.remove(newest)
        candidates.append(newest)
    for folder in candidates[:-keep]:
        if set(p.name for p in folder.iterdir()) == {"TYPE", "backup.tar.age", "SHA256SUMS"} and not any(p.is_symlink() for p in folder.iterdir()):
            shutil.rmtree(folder)


def write_backup_status(path, project_id, completed_at, *, remote_ack):
    """Optional telemetry receipt; never a remote retention/restore guarantee."""
    if not path:
        return
    path = Path(path)
    if not re.fullmatch(r"[a-f0-9]{32}", project_id) or not math.isfinite(completed_at) or completed_at <= 0:
        raise Failure("Некорректный telemetry receipt.")
    if path.exists() or path.is_symlink():
        info = path.lstat()
        if path.is_symlink() or not path.is_file() or info.st_uid != os.geteuid() or info.st_mode & 0o077 or info.st_size > 4096:
            raise Failure("Telemetry receipt должен быть приватным обычным файлом.")
        try:
            old = json.loads(path.read_bytes())
        except (ValueError, TypeError):
            raise Failure("Некорректный telemetry receipt.") from None
        if not isinstance(old, dict) or old.get("format") != "fusion-backup-status-v1" or old.get("project_id") != project_id:
            raise Failure("Чужой telemetry receipt не перезаписывается.")
        if completed_at < old.get("completed_at", completed_at):
            raise Failure("Telemetry clock не может идти назад.")
    data = {"format": "fusion-backup-status-v1", "project_id": project_id,
            "completed_at": completed_at, "remote_ack": remote_ack is True}
    fd, temporary = tempfile.mkstemp(prefix=".fusion-status-", dir=path.parent)
    try:
        with os.fdopen(fd, "wb") as stream:
            stream.write((json.dumps(data, sort_keys=True) + "\n").encode())
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def publish_backup(final, dest, args, project_id):
    """A failed transfer/prune cannot publish a new successful receipt."""
    if args.remote:
        run(["rsync", "-r", "--protect-args", "--timeout=120", "-e", "ssh -o BatchMode=yes -o ConnectTimeout=20", "--chmod=D700,F600", "--", str(final), args.remote],timeout=3600)
        print("Копия отправлена во внешнее хранилище.", flush=True)
    prune(dest, args.keep, project_id)
    write_backup_status(getattr(args, "status_file", None), project_id, time.time(), remote_ack=bool(args.remote))


def create(args):
    state={"compose":None,"resume":[]}
    try:
        _create(args,state)
    except BaseException:
        if state["resume"] and state["compose"]:
            try:
                state["compose"].resume(list(reversed(state["resume"])))
            except Failure as exc:
                raise Failure("Бэкап не завершён, и службы не подтвердили повторный запуск. Проверьте docker compose ps и запустите bot/frontend вручную.") from exc
        raise


def _create(args,state):
    global ERROR_LOG
    if not args.recipient or not args.dest:
        raise Failure("Укажите --recipient age1... и --dest /папка/копий (или BACKUP_AGE_RECIPIENT и BACKUP_DEST).")
    if not shutil.which("age"):
        raise Failure("Установите age для шифрования резервных копий.")
    if args.remote and not shutil.which("rsync"):
        raise Failure("Установите rsync для передачи во внешнее хранилище.")
    project = Path(args.project_dir).resolve()
    dest = Path(args.dest).expanduser().resolve()
    if dest.is_relative_to(project):
        raise Failure("Храните резервные копии вне папки проекта.")
    dest.mkdir(parents=True, exist_ok=True, mode=0o700)
    os.chmod(dest, 0o700)
    ERROR_LOG=dest / ".fusion-last-error.log"
    compose = Compose(project, args.compose_file)
    extra_sources=[regular(Path(path).expanduser().resolve()) for path in args.extra]
    with locked(dest / ".fusion-backup.lock"), locked(project / ".fusion-operation.lock"), tempfile.TemporaryDirectory(prefix=".fusion-stage-", dir=dest) as temp:
        id_file=project / ".fusion-backup-project-id"
        if not id_file.exists():
            private_write(id_file,uuid.uuid4().hex.encode())
        project_id=regular(id_file).read_text().strip()
        if not re.fullmatch("[a-f0-9]{32}",project_id):
            raise Failure("Некорректный идентификатор проекта резервных копий.")
        stage = Path(temp)
        payload = stage / "payload"
        payload.mkdir(mode=0o700)
        # Validate the recipient before any downtime.
        run(["age", "-r", args.recipient], data=b"backup preflight")
        for service in ("db", "redis"):
            compose.container(service, running=True)
        runtime = json.loads(run(["docker", "inspect", compose.container("bot")]))[0]
        live_env = dict(item.split("=", 1) for item in runtime["Config"]["Env"] if "=" in item)
        expected = compose.config["services"]["bot"]["environment"]
        if any(str(value or "") != live_env.get(key, "") for key, value in expected.items()):
            raise Failure("Рабочие переменные контейнера отличаются от .env/Compose. Примените конфигурацию перед созданием переносимой копии.")
        resume = []
        for service in ("frontend", "bot"):
            if compose.call("ps", "-q", service).strip():
                resume.append(service)
        state.update(compose=compose,resume=resume)
        print("На время снимка останавливаем кабинет и обработчики…", flush=True)
        try:
            if resume:
                compose.call("stop", "-t", "60", *resume)
            if any(compose.call("ps", "-q", service).strip() for service in ("frontend", "bot")):
                raise Failure("Не удалось остановить все обработчики.")
            file_output(payload / "database.dump", lambda out: pg(compose, "pg_dump", ["--format=custom"], stdout=out))
            file_output(payload / "roles.sql", lambda out: compose.exec("db", ["sh", "-ec", 'exec pg_dumpall -U "$POSTGRES_USER" --roles-only'], stdout=out))
            with (payload / "database.dump").open("rb") as source:
                pg(compose, "pg_restore", ["--list"], stdin=source)
            compose.exec("redis", ["redis-cli", "SAVE"])
            file_output(payload / "redis.rdb", lambda out: compose.exec("redis", ["cat", "/data/dump.rdb"], stdout=out))
            file_output(payload / "uploads.tar.gz", lambda out: compose.read_only_volume_helper("bot", ["tar", "-C", "/app/data/uploads", "-czf", "-", "."], stdout=out))
            validate_tar(payload / "uploads.tar.gz")
            source_archive(project, payload / "project.tar.gz")
            extra_names = []
            for index, source in enumerate(extra_sources):
                name = "extra-" + str(index + 1) + "-" + source.name
                shutil.copyfile(source, payload / name)
                os.chmod(payload / name, 0o600)
                extra_names.append(name)
            manifest = {
                "format": FORMAT, "created_at": dt.datetime.now(dt.timezone.utc).isoformat(),
                "database": compose.database, "compose_files": compose.files,
                "image_id": runtime.get("Image"), "extras": extra_names,
                "files": {p.name: {"bytes": p.stat().st_size, "sha256": digest(p)} for p in payload.iterdir()},
            }
            private_write(payload / "manifest.json", json.dumps(manifest, ensure_ascii=False, indent=2).encode())
        finally:
            # Restart only services that were running before this operation, even if backup failed.
            if resume and not args.leave_stopped:
                compose.resume(list(reversed(resume)))
                state["resume"]=[]
        print("Снимок готов. Шифруем архив…", flush=True)
        plain = stage / "backup.tar"
        with tarfile.open(plain, "w", dereference=False) as archive:
            for file in sorted(payload.iterdir()):
                archive.add(file, arcname=file.name, recursive=False)
        folder = stage / "complete"
        folder.mkdir(mode=0o700)
        run(["age", "-r", args.recipient, "-o", folder / "backup.tar.age", plain])
        private_write(folder / "TYPE", (FORMAT+"\n"+project_id).encode())
        private_write(folder / "SHA256SUMS", (digest(folder / "backup.tar.age") + "  backup.tar.age\n").encode())
        stamp = dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
        final = dest / ("fusion-full-" + stamp + "-" + uuid.uuid4().hex[:12])
        folder.rename(final)
        print("Создан бэкап: " + str(final / "backup.tar.age"), flush=True)
        publish_backup(final, dest, args, project_id)
        state["resume"]=[]
        if args.leave_stopped:
            print("Кабинет и обработчики оставлены остановленными для окончательного переноса.",flush=True)


def r1_container(project, service):
    result = run(["docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+project,
                  "--filter", "label=com.docker.compose.service="+service]).decode().split()
    if len(result) != 1:
        raise Failure("Не найдена единственная запущенная R1-служба "+service+".")
    obj = json.loads(run(["docker", "inspect", result[0]]))[0]
    labels = obj.get("Config", {}).get("Labels", {}) or {}
    if (not obj.get("State", {}).get("Running") or labels.get("com.docker.compose.project") != project or
            labels.get("com.docker.compose.service") != service or obj.get("HostConfig", {}).get("Privileged")):
        raise Failure("R1-служба не прошла проверку идентичности/изоляции.")
    return obj


def wait_container_healthy(container_id, *, timeout=120):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        obj = json.loads(run(["docker", "inspect", container_id]))[0]
        state = obj.get("State", {})
        health = state.get("Health", {}).get("Status")
        if not state.get("Running"):
            raise Failure("R1-служба не запустилась после снимка.")
        if health == "unhealthy":
            raise Failure("R1-служба не прошла healthcheck после снимка.")
        if health in {None, "healthy"}:
            return
        time.sleep(1)
    raise Failure("R1-служба не подтвердила healthcheck после снимка.")


def r1_compose(project, profile_env):
    deploy = project / "deploy/r1"
    if not regular(deploy / "compose.yaml") or not regular(profile_env):
        raise Failure("Не найден R1 Compose или приватный profile env.")
    if profile_env.stat().st_uid != 0 or profile_env.stat().st_mode & 0o077:
        raise Failure("R1 profile env должен принадлежать root и иметь права 0600.")
    raw = run(["docker", "compose", "--project-directory", deploy, "--env-file", profile_env,
               "-f", deploy / "compose.yaml", "-p", "remnawave-fusion-r1", "config", "--format", "json"])
    config = json.loads(raw)
    if set(config.get("services", {})) != {"bot", "frontend"}:
        raise Failure("Ожидался только канонический R1 app Compose профиль.")
    return config


def create_r1(args):
    """Encrypted, consistent backup of the selected split-project R1 profile."""
    if not args.recipient or not re.fullmatch(r"age1[0-9a-z]{20,}", args.recipient):
        raise Failure("Укажите проверяемый публичный age recipient.")
    if not shutil.which("age"):
        raise Failure("Установите age для шифрования резервных копий.")
    project = Path(args.project_dir).resolve()
    profile_env = Path(args.profile_env).expanduser().resolve()
    runtime_env = Path(args.runtime_env).expanduser().resolve()
    migration_env = Path(args.migration_env).expanduser().resolve()
    postgres_password = Path(args.postgres_password_file).expanduser().resolve()
    extras = [profile_env, runtime_env, migration_env, postgres_password]
    for path in extras:
        regular(path)
        if path.stat().st_uid != 0 or path.stat().st_mode & 0o077:
            raise Failure("Operator/runtime конфигурация должна быть root-owned и иметь права 0600.")
    dest = Path(args.dest).expanduser().resolve()
    if dest.is_relative_to(project):
        raise Failure("Храните резервные копии вне папки проекта.")
    dest.mkdir(parents=True, exist_ok=True, mode=0o700)
    os.chmod(dest, 0o700)
    available = shutil.disk_usage(dest).free
    if available < args.min_free_bytes:
        raise Failure("Бэкап отказан: свободное место ниже настроенного резерва.")
    if args.min_free_bytes < 4_831_838_208:
        raise Failure("Для R1 same-host snapshot требуется резерв не менее 4.5 GiB.")
    # Validate the public recipient before stopping either application service.
    run(["age", "-r", args.recipient], data=b"R1 backup recipient preflight")
    config = r1_compose(project, profile_env)
    bot, frontend = r1_container("remnawave-fusion-r1", "bot"), r1_container("remnawave-fusion-r1", "frontend")
    db, redis = r1_container("fusion-r1-state", "db"), r1_container("fusion-r1-state", "redis")
    expected_bot = config["services"]["bot"].get("environment", {})
    live_bot = dict(x.split("=", 1) for x in bot["Config"].get("Env", []) if "=" in x)
    if any(str(value or "") != live_bot.get(key, "") for key, value in expected_bot.items()):
        raise Failure("Live R1 backend config differs from the selected Compose/profile files.")
    for name in ("MIGRATION_DATABASE_URL", "ADMIN_LOGIN", "ADMIN_PASSWORD", "POSTGRES_PASSWORD", "DB_PASSWORD"):
        if name in live_bot:
            raise Failure("Operator/bootstrap credentials are present in the R1 serving runtime.")
    if (not bot["HostConfig"].get("ReadonlyRootfs") or bot["Config"].get("User") != "10001:10001" or
            bot["Image"] != json.loads(run(["docker", "image", "inspect", config["services"]["bot"]["image"]]))[0]["Id"]):
        raise Failure("R1 backend image/runtime security binding changed.")
    envdb = dict(x.split("=", 1) for x in db["Config"].get("Env", []) if "=" in x)
    database = envdb.get("POSTGRES_DB", "")
    bootstrap = envdb.get("POSTGRES_USER", "")
    if not database or not bootstrap:
        raise Failure("R1 PostgreSQL database identity is missing.")
    mounts = {m.get("Destination"): m for m in bot.get("Mounts", [])}
    if not {"/app/data/uploads", "/app/data/logs"} <= set(mounts):
        raise Failure("R1 upload/log mounts are incomplete.")
    helper_id = run(["docker", "image", "inspect", "--format", "{{.Id}}", BACKUP_VOLUME_HELPER_IMAGE]).decode().strip()
    if helper_id != BACKUP_VOLUME_HELPER_IMAGE_ID:
        raise Failure("Approved read-only R1 snapshot helper digest is unavailable.")
    if args.check_only:
        print("PASS_R1_BACKUP_PREFLIGHT: exact app/data services, immutable image, private configs and snapshot helper verified; no service was stopped.")
        return

    stamp = dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    project_id = hashlib.sha256((str(project)+"\0"+str(profile_env)).encode()).hexdigest()[:32]
    stopped = []
    with locked(dest / ".fusion-r1-backup.lock"), locked(project / ".fusion-operation.lock"), tempfile.TemporaryDirectory(prefix=".fusion-r1-stage-", dir=dest) as temporary:
        stage = Path(temporary)
        payload = stage / "payload"
        payload.mkdir(mode=0o700)
        try:
            # Stop only the two R1 app services. Telegram retries updates during
            # the short capture window; PostgreSQL and Redis stay running.
            for obj in (frontend, bot):
                run(["docker", "stop", "--time", "45", obj["Id"]], timeout=55)
                stopped.append(obj["Id"])
            for name, container, command in (
                ("database.dump", db["Id"], ["pg_dump", "-U", bootstrap, "--format=custom", "--no-owner", "-d", database]),
                ("roles.sql", db["Id"], ["pg_dumpall", "-U", bootstrap, "--roles-only"]),
            ):
                file_output(payload / name, lambda output, c=container, cmd=command: run(["docker", "exec", "-i", c, *cmd], stdout=output))
            with (payload / "database.dump").open("rb") as source:
                run(["docker", "exec", "-i", db["Id"], "pg_restore", "--list"], stdin=source)
            run(["docker", "exec", redis["Id"], "redis-cli", "SAVE"], timeout=30)
            file_output(payload / "redis.rdb", lambda output: run(["docker", "exec", redis["Id"], "cat", "/data/dump.rdb"], stdout=output))
            read_args = ["docker", "run", "--rm", "--pull", "never", "--network", "none", "--read-only",
                         "--cap-drop=ALL", "--security-opt=no-new-privileges:true", "--user", "10001:10001",
                         "--volumes-from", bot["Id"]+":ro", "--entrypoint", "tar", BACKUP_VOLUME_HELPER_IMAGE,
                         "-C", "/app/data/uploads", "-czf", "-", "."]
            file_output(payload / "uploads.tar.gz", lambda output: run(read_args, stdout=output))
            validate_tar(payload / "uploads.tar.gz")
            source_archive(project, payload / "project.tar.gz", include_project_env=False)
            extra_names = []
            for source in extras:
                name = "operator-"+source.name
                shutil.copyfile(source, payload / name)
                os.chmod(payload / name, 0o600)
                extra_names.append(name)
            manifest = {
                "format": R1_FORMAT, "created_at": dt.datetime.now(dt.timezone.utc).isoformat(),
                "database": database, "backend_image_id": bot.get("Image"), "frontend_image_id": frontend.get("Image"),
                "postgres_image_id": db.get("Image"), "redis_image_id": redis.get("Image"),
                "extras": extra_names,
                "files": {p.name: {"bytes": p.stat().st_size, "sha256": digest(p)} for p in payload.iterdir()},
            }
            private_write(payload / "manifest.json", json.dumps(manifest, ensure_ascii=False, indent=2).encode())
        finally:
            restart_failed = False
            for container in reversed(stopped):
                try:
                    run(["docker", "start", container], timeout=30)
                except Failure:
                    restart_failed = True
            for container in reversed(stopped):
                try:
                    wait_container_healthy(container)
                except Failure:
                    restart_failed = True
            if restart_failed:
                raise Failure("R1 snapshot capture finished but app service restart did not verify; check docker ps immediately.")

        plain = stage / "backup.tar"
        with tarfile.open(plain, "w", dereference=False) as archive:
            for item in sorted(payload.iterdir()):
                archive.add(item, arcname=item.name, recursive=False)
        if shutil.disk_usage(dest).free < args.min_free_bytes:
            raise Failure("Бэкап отменён: временные данные нарушили резерв свободного диска.")
        folder = stage / "complete"
        folder.mkdir(mode=0o700)
        run(["age", "-r", args.recipient, "-o", folder / "backup.tar.age", plain])
        private_write(folder / "TYPE", (R1_FORMAT+"\n"+project_id).encode())
        private_write(folder / "SHA256SUMS", (digest(folder / "backup.tar.age")+"  backup.tar.age\n").encode())
        final = dest / ("fusion-r1-"+stamp+"-"+uuid.uuid4().hex[:12])
        folder.rename(final)
        print("Создан зашифрованный R1 snapshot: "+str(final / "backup.tar.age"), flush=True)
        prune(dest, args.keep, project_id, R1_FORMAT)


@contextlib.contextmanager
def unpack(archive, identity, *, temp_dir=None):
    if not str(archive).strip():
        raise Failure("Не указан путь к backup.tar.age. Задайте BACKUP_FILE в текущем SSH-сеансе или передайте полный путь прямо в команде.")
    archive = regular(Path(archive).expanduser().resolve())
    identity = regular(Path(identity).expanduser().resolve())
    if identity.stat().st_mode & 0o077:
        raise Failure("Ключ восстановления доступен другим пользователям. Установите chmod 600 на файл ключа.")
    checksum = regular(archive.parent / "SHA256SUMS").read_text().split()
    if len(checksum) != 2 or checksum[1] != archive.name or checksum[0] != digest(archive):
        raise Failure("Архив повреждён: контрольная сумма не совпадает.")
    with tempfile.TemporaryDirectory(prefix="fusion-restore-", dir=temp_dir) as temp:
        root = Path(temp)
        plain = root / "backup.tar"
        run(["age", "-d", "-i", identity, "-o", plain, archive])
        payload = root / "payload"
        extract_regular(plain, payload)
        manifest_file = regular(payload / "manifest.json")
        if manifest_file.stat().st_size > 1024 * 1024:
            raise Failure("Некорректный манифест.")
        manifest = json.loads(manifest_file.read_text())
        if manifest.get("format") != FORMAT or not isinstance(manifest.get("files"), dict):
            raise Failure("Неизвестный формат бэкапа.")
        if not {"database.dump", "roles.sql", "uploads.tar.gz", "redis.rdb", "project.tar.gz"} <= set(manifest["files"]):
            raise Failure("Бэкап неполный.")
        expected = set(manifest["files"]) | {"manifest.json"}
        if set(p.name for p in payload.iterdir()) != expected:
            raise Failure("Неполный или изменённый состав бэкапа.")
        for name, info in manifest["files"].items():
            if Path(name).name != name:
                raise Failure("Недопустимый путь в манифесте.")
            file = regular(payload / name)
            if file.stat().st_size != info["bytes"] or digest(file) != info["sha256"]:
                raise Failure("Не совпадает содержимое файла: " + name)
        with (payload / "database.dump").open("rb") as stream:
            if stream.read(5) != b"PGDMP":
                raise Failure("Некорректный дамп PostgreSQL.")
        with (payload / "redis.rdb").open("rb") as stream:
            if stream.read(5) != b"REDIS":
                raise Failure("Некорректный снимок Redis.")
        validate_tar(payload / "uploads.tar.gz")
        source_names = validate_tar(payload / "project.tar.gz")
        if not {".env", "docker-compose.yml"} <= source_names:
            raise Failure("В бэкапе нет исходников или .env.")
        if set(expected) - {"manifest.json", "database.dump", "roles.sql", "redis.rdb", "uploads.tar.gz", "project.tar.gz", *manifest.get("extras", [])}:
            raise Failure("Архив содержит неподдерживаемый тип данных; используйте исходную версию для восстановления.")
        yield payload, manifest


def verify(args):
    with unpack(args.archive, args.identity, temp_dir=args.temp_dir) as (_, manifest):
        print("Бэкап исправен: база, Redis, файлы, настройки и исходники проверены.")
        print("Дата: " + manifest["created_at"])


def check_restore_destination(compose):
    existing_volumes = set(run(["docker", "volume", "ls", "-q"]).decode().split())
    if existing_volumes.intersection(compose.volumes.values()) or compose.call("ps", "-a", "-q").strip():
        raise Failure("Целевые Docker volumes или контейнеры уже существуют. Ничего не перезаписано.")
    existing_names = set(run(["docker", "ps", "-a", "--format", "{{.Names}}"]).decode().split())
    if any(s.get("container_name") in existing_names for s in compose.config["services"].values()):
        raise Failure("Имена контейнеров заняты другим проектом. Остановите прежнюю установку по инструкции, не удаляя её данные.")


def without_compose_identity(text):
    for name in ("COMPOSE_PROJECT_NAME", "COMPOSE_FILE"):
        text = re.sub(r"(?m)^\s*(?:export\s+)?" + name + r"\s*=.*\n?", "", text)
    return text


@contextlib.contextmanager
def provisional_restore_env(path, text):
    """Compose service env_file reads .env directly, independently of --env-file."""
    created = None
    if not path.exists():
        private_write(path, text.encode())
        created = path.stat()
    try:
        yield
    finally:
        if created is not None:
            try:
                current = path.lstat()
                if (current.st_ino, current.st_dev) == (created.st_ino, created.st_dev) and not path.is_symlink() and path.read_text() == text:
                    path.unlink()
            except FileNotFoundError:
                pass


def prepare_existing_restore(target, payload, manifest, args):
    """Preflight an existing clone without changing code, env or Docker data."""
    for name in ("main.go", "docker-compose.yml"):
        regular(target / name)
    env_path = target / ".env"
    id_path = target / ".fusion-backup-project-id"
    if env_path.is_symlink() or id_path.is_symlink() or (target / "restored-extras").is_symlink():
        raise Failure(".env, идентификатор бэкапов и restored-extras не должны быть симлинками.")
    if (target / "restored-extras").exists() and not (target / "restored-extras").is_dir():
        raise Failure("restored-extras должен быть каталогом; существующий файл не заменяется.")
    if env_path.exists() and args.env_file:
        raise Failure("Для --data-only с существующим .env редактируйте его на месте. --env-file разрешён только если .env ещё нет.")
    if run(["docker", "ps", "-a", "--filter", "label=com.docker.compose.project.working_dir=" + str(target.resolve()), "-q"]).strip():
        raise Failure("У этой папки уже есть контейнеры. Нужен незапущенный клон; действующие данные автоматически не заменяются.")

    snapshot = payload.parent / "saved-project"
    extract_regular(payload / "project.tar.gz", snapshot, source_code=True)
    migrations = list((snapshot / "internal/db/migrations").glob("*.sql"))
    if not migrations:
        raise Failure("В копии нет исходных миграций. Для неё используйте полное восстановление в новую папку.")
    for saved in migrations:
        current = target / saved.relative_to(snapshot)
        if current.is_symlink() or not current.is_file() or digest(current) != digest(saved):
            raise Failure("Клон старее копии или изменена применённая миграция " + saved.name + ". Используйте совместимую версию исходников.")

    if env_path.exists():
        env_text = regular(env_path).read_text()
    elif args.env_file:
        env_text = regular(Path(args.env_file).expanduser()).read_text()
    else:
        # Recover infrastructure settings but never reuse the source project's volume identity.
        env_text = without_compose_identity((snapshot / ".env").read_text())
    keep_existing_env = env_path.exists()
    with provisional_restore_env(env_path, env_text):
        return finish_existing_restore(target, payload, manifest, snapshot, env_text, keep_existing_env)


def finish_existing_restore(target, payload, manifest, snapshot, env_text, keep_existing_env):
    env_path = target / ".env"
    id_path = target / ".fusion-backup-project-id"
    stage_env = payload.parent / "existing-runtime.env"
    private_write(stage_env, env_text.encode())
    current = Compose(target, env_file=stage_env)
    check_restore_destination(current)
    saved = Compose(snapshot, manifest["compose_files"])
    current_vars = current.config["services"]["bot"]["environment"]
    saved_vars = saved.config["services"]["bot"]["environment"]
    for name in ("JWT_ADMIN_SECRET", "JWT_USER_SECRET"):
        if current_vars.get(name, "") != saved_vars.get(name, ""):
            raise Failure("В .env не совпадает " + name + " с бэкапом. Сохраните исходный секрет для сессий и MFA; значения в журнал не выводятся.")
    if current.database != saved.database:
        raise Failure("Имя БД клона отличается от бэкапа. Настройте DATABASE_URL/POSTGRES_DB на исходное имя до восстановления.")

    updated = without_compose_identity(env_text).rstrip() + "\nCOMPOSE_PROJECT_NAME=fusion-restored-" + uuid.uuid4().hex[:12] + "\nCOMPOSE_FILE=" + ":".join(current.files) + "\n"
    stage_env.write_text(updated)
    final = Compose(target, current.files, env_file=stage_env)
    check_restore_destination(final)
    # Commit only after every read-only check; never overwrite the original configuration without a copy.
    if regular(env_path).read_text() != env_text:
        raise Failure(".env изменился во время проверки. Конфигурация не заменена; повторите после завершения правок.")
    previous = None
    if keep_existing_env:
        previous = target / (".env.before-restore-" + uuid.uuid4().hex[:12])
        private_write(previous, env_path.read_bytes())
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(prefix=".fusion-restore-env-", dir=target, delete=False) as output:
            temporary = Path(output.name)
            output.write(updated.encode())
        os.replace(temporary, env_path)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)
    if not id_path.exists() and (snapshot / ".fusion-backup-project-id").is_file():
        private_write(id_path, (snapshot / ".fusion-backup-project-id").read_bytes())
    if previous:
        print("Прежний .env сохранён отдельно: " + previous.name, flush=True)
    print("Восстанавливаем только данные; исходники и .git остаются на месте.", flush=True)
    return Compose(target, current.files)


def prepare_restored_policy(compose):
    """Fence canonical sessions on the NEW target; never starts ingress/workers."""
    layout = pg(compose, "psql", ["-Atqc", "SELECT to_regclass('public.schema_fingerprint') IS NOT NULL"]).strip()
    if layout == b"f":
        return False
    if layout != b"t":
        raise Failure("Не удалось определить схему восстановленной базы.")
    try:
        previous = str(uuid.UUID(pg(compose, "psql", ["-Atqc", "SELECT restore_epoch FROM security_recovery_state WHERE singleton"]).decode().strip()))
    except (ValueError, UnicodeError):
        raise Failure("Неизвестен epoch восстановленной базы; обработчики остаются остановлены.") from None
    # Old binaries may ignore unknown entrypoint arguments. Require the exact
    # capability marker before invoking the existing backup-storage dispatcher.
    compose.helper("bot", ["sh", "-ec", "grep -a -q FUSION_BACKUP_RESTORE_EPOCH_V1 /app/remnawave-fusion"])
    compose.helper("bot", ["/app/remnawave-fusion", "backup-storage", "prepare-restore"])
    query = "SELECT recovery_hold AND restore_completed_at IS NULL AND restore_epoch<>'" + previous + "'::uuid AND NOT EXISTS(SELECT 1 FROM sales_policy WHERE mode<>'recovery_hold') FROM security_recovery_state WHERE singleton"
    if pg(compose, "psql", ["-Atqc", query]).strip() != b"t":
        raise Failure("Не подтверждён новый epoch/hold; обработчики остаются остановлены.")
    return True


def restore(args):
    global ERROR_LOG
    target = Path(args.target).expanduser().absolute()
    data_only = getattr(args, "data_only", False)
    if data_only:
        if target.is_symlink() or not target.is_dir():
            raise Failure("Для --data-only нужна уже существующая обычная папка клона.")
    elif target.exists() or target.is_symlink():
        raise Failure("Полное восстановление требует новую папку. Для существующего незапущенного клона есть --data-only; действующие тома не перезаписываются.")
    target.parent.mkdir(parents=True, exist_ok=True)
    ERROR_LOG=target.parent / (".fusion-restore-error-"+uuid.uuid4().hex[:12]+".log")
    with locked(target.parent / ".fusion-restore.lock"), contextlib.ExitStack() as locks, unpack(args.archive, args.identity, temp_dir=args.temp_dir) as (payload, manifest):
        if data_only:
            locks.enter_context(locked(target / ".fusion-operation.lock"))
            compose = prepare_existing_restore(target, payload, manifest, args)
        else:
            extract_regular(payload / "project.tar.gz", target, source_code=True)
            if args.env_file:
                shutil.copyfile(regular(Path(args.env_file).expanduser()), target / ".env")
                os.chmod(target / ".env", 0o600)
            project_name = "fusion-restored-" + uuid.uuid4().hex[:12]
            env_path = target / ".env"
            compose_files = manifest["compose_files"]
            if any(Path(file).is_absolute() or ".." in Path(file).parts for file in compose_files):
                raise Failure("Недопустимый список Compose-файлов.")
            env_path.write_text(without_compose_identity(env_path.read_text()).rstrip() + "\nCOMPOSE_PROJECT_NAME=" + project_name + "\nCOMPOSE_FILE=" + ":".join(compose_files) + "\n")
            compose = Compose(target, compose_files)
            check_restore_destination(compose)
        print("Бэкап проверен. Готовим новую установку…", flush=True)
        if not args.skip_build:
            compose.call("build", "bot", "frontend")
            compose.call("pull", "redis", "uploads-init")
        # Old binaries may ignore unknown CLI arguments and start the bot. Never execute their backup commands.
        compose.helper("bot", ["sh", "-ec", "grep -a -q FUSION_BACKUP_MEDIA_V1 /app/remnawave-fusion"])
        compose.call("up", "-d", "--wait", "--wait-timeout", "90", "db")
        wait_pg_tcp_sql(compose)
        compose.call("run", "--rm", "--no-deps", "-T", "uploads-init")
        try:
            initial_db = compose.config["services"]["db"]["environment"].get("POSTGRES_DB", "postgres")
            if compose.database not in {initial_db, "postgres"}:
                compose.exec("db", ["sh", "-ec", 'if [ -n "${POSTGRES_PASSWORD:-}" ]; then export PGPASSWORD="$POSTGRES_PASSWORD"; fi; export PGCONNECT_TIMEOUT=2; exec createdb -h 127.0.0.1 -U "$POSTGRES_USER" "$1"', "sh", compose.database], timeout=30)
            # The target is a new volume. A second guard rejects any unexpected existing application tables.
            present = pg(compose, "psql", ["-Atqc", "SELECT COUNT(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN ('r','p')"]).strip()
            if present != b"0":
                raise Failure("База уже содержит таблицы. Восстановление поверх данных запрещено.")
            # Keep the new bootstrap role/password (possibly changed via --env-file).
            # Recreate all other original roles and their grants before restoring ownership/ACLs.
            bootstrap = compose.config["services"]["db"]["environment"].get("POSTGRES_USER", "postgres")
            ident = re.escape(bootstrap.replace('"', '""'))
            role_pattern = re.compile(r'^(?:CREATE ROLE|ALTER ROLE) (?:' + re.escape(bootstrap) + r'|"' + ident + r'")(?:;| WITH )')
            role_sql = b"".join(line for line in (payload / "roles.sql").read_bytes().splitlines(keepends=True)
                                 if not role_pattern.match(line.decode("utf-8")))
            pg(compose, "psql", ["-v", "ON_ERROR_STOP=1"], data=role_sql)
            with (payload / "database.dump").open("rb") as source:
                pg(compose, "pg_restore", ["--exit-on-error", "--single-transaction"], stdin=source)
            with (payload / "uploads.tar.gz").open("rb") as source:
                compose.helper("bot", ["sh", "-ec", 'test -z "$(ls -A /app/data/uploads)"; tar -C /app/data/uploads -xzf -; chown -R 10001:10001 /app/data/uploads'], stdin=source)
            with (payload / "redis.rdb").open("rb") as source:
                compose.helper("redis", ["sh", "-ec", REDIS_RESTORE_SCRIPT], stdin=source)
            compose.helper("bot", ["/app/remnawave-fusion", "backup-storage", "probe-db"])
            canonical_held = prepare_restored_policy(compose)
            compose.call("up", "-d", "--wait", "redis")
            if compose.exec("redis", ["redis-cli", "PING"]).strip() != b"PONG":
                raise Failure("Redis не подтвердил восстановление.")
            # pg_restore already checked the database; do not expose the app until explicit start.
            extras = target / "restored-extras"
            if data_only:
                extras = extras / ("restore-" + uuid.uuid4().hex[:12])
            for name in manifest.get("extras", []):
                if name not in manifest["files"]:
                    raise Failure("Недопустимый дополнительный файл.")
                extras.mkdir(mode=0o700, parents=True, exist_ok=True)
                shutil.copyfile(payload / name, extras / name)
                os.chmod(extras / name, 0o600)
            print("Данные восстановлены в " + str(target), flush=True)
            print("Кабинет и бот пока остановлены. Проверьте .env, домены и Caddy, остановите старый сервер.", flush=True)
            if canonical_held:
                print("Новый session epoch установлен; ingress и продажи закрыты. После проверки копии используйте r1-snapshot-complete; затем отдельно проверьте условия возобновления продаж.", flush=True)
            else:
                print("Затем в этой папке выполните: docker compose up -d --build", flush=True)
        except BaseException:
            # Never start workers on a partial restore. Preserve volumes for diagnosis, never delete them automatically.
            print("Восстановление не завершено. Бот не запущен; целевые данные сохранены для диагностики.", file=sys.stderr)
            raise


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description="Полный бэкап Fusion и восстановление на новом сервере.")
    commands = parser.add_subparsers(dest="command", required=True)
    p = commands.add_parser("create", help="Создать согласованный зашифрованный бэкап.")
    p.add_argument("--project-dir", default=str(Path(__file__).resolve().parents[2]))
    p.add_argument("--compose-file", action="append")
    p.add_argument("--dest", default=os.getenv("BACKUP_DEST"))
    p.add_argument("--recipient", default=os.getenv("BACKUP_AGE_RECIPIENT"))
    p.add_argument("--remote", default=os.getenv("BACKUP_REMOTE"))
    p.add_argument("--status-file", help="Необязательный приватный telemetry receipt после полного успеха; путь задаётся явно.")
    p.add_argument("--keep", type=int, default=int(os.getenv("BACKUP_KEEP", "14")))
    p.add_argument("--extra", action="append", default=[])
    p.add_argument("--leave-stopped",action="store_true",help="Финальный перенос: при успехе оставить кабинет и обработчики остановленными.")
    p.set_defaults(func=create)
    p = commands.add_parser("create-r1", help="Создать согласованный зашифрованный snapshot выбранного R1 профиля.")
    p.add_argument("--project-dir", default=str(Path(__file__).resolve().parents[2]))
    p.add_argument("--profile-env", default="/etc/remnawave-fusion/profile.env")
    p.add_argument("--runtime-env", default="/etc/remnawave-fusion/runtime.env")
    p.add_argument("--migration-env", default="/etc/remnawave-fusion/migration.env")
    p.add_argument("--postgres-password-file", default="/etc/remnawave-fusion/postgres-bootstrap.pass")
    p.add_argument("--dest", default=os.getenv("BACKUP_DEST", "/var/lib/remnawave-fusion/backups"))
    p.add_argument("--recipient", default=os.getenv("BACKUP_AGE_RECIPIENT"))
    p.add_argument("--keep", type=int, default=int(os.getenv("BACKUP_KEEP", "14")))
    p.add_argument("--min-free-bytes", type=int, default=4_831_838_208)
    p.add_argument("--check-only", action="store_true", help="Проверить привязку R1 без остановки сервисов и создания копии.")
    p.set_defaults(func=create_r1)
    for command, func in (("verify", verify), ("restore", restore)):
        p = commands.add_parser(command)
        p.add_argument("archive")
        p.add_argument("--identity", required=True, help="Приватный ключ age; chmod 600.")
        p.add_argument("--temp-dir", help="Каталог с местом для расшифровки; по умолчанию системный временный.")
        if command == "restore":
            p.add_argument("--target", required=True)
            p.add_argument("--data-only", action="store_true", help="Восстановить данные в существующий незапущенный клон, сохранив исходники и .git. Существующие тома не перезаписываются.")
            p.add_argument("--env-file", help="Полный .env новой установки. С --data-only разрешён только если в клоне ещё нет .env.")
            p.add_argument("--skip-build", action="store_true", help="Использовать уже собранные образы (для стенда).")
        p.set_defaults(func=func)
    args = parser.parse_args()
    if getattr(args, "keep", 0) < 0:
        parser.error("--keep должен быть неотрицательным.")
    def interrupted(_signal, _frame):
        raise KeyboardInterrupt
    signal.signal(signal.SIGTERM, interrupted)
    try:
        args.func(args)
    except (Failure, OSError, ValueError, tarfile.TarError, KeyError) as exc:
        print("Ошибка: " + str(exc), file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("Операция прервана.", file=sys.stderr)
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main())
