# Эксплуатация

## Чистая установка

Подготовьте VPS, DNS и официальный Docker Engine/Compose plugin. Рекомендуемая конфигурация полного стека: 2 vCPU, 4 GiB RAM и 30 GiB SSD на 64-bit Ubuntu 22.04/24.04. Нужны входящие TCP 80/443 и UDP 443; проверьте host firewall и отсутствие пересечения Compose подсетей с сетью VPS/VPN. PostgreSQL, Redis и внутренние сервисы не публикуют host-порты.

Получите `docker-compose.yml` и `.env.example` с одного проверенного Git SHA, подготовьте `.env` с режимом `0600`, настройте домены и уникальные секреты. Если GHCR packages приватны для вашего аккаунта, войдите через GitHub token `read:packages`. Не печатайте раскрытую Compose-конфигурацию.

```sh
docker compose config --quiet
docker compose pull
docker compose up -d --wait
docker compose ps
docker compose logs --tail=100 r1-init bot frontend caddy
```

`r1-init` проверяет/устанавливает поддерживаемую схему и создаёт первого владельца. При неизвестной схеме или drift процесс должен остановиться для диагностики. После входа в административную панель смените bootstrap пароль, настройте MFA, сохраните recovery-коды вне VPS, очистите `ADMIN_PASSWORD` из `.env` и снова примените Compose. Держите продажи и trial закрытыми.

## Доступ к GHCR

Для приватных образов создайте GitHub personal access token (classic). В GitHub откройте Settings → Developer settings → Personal access tokens → Tokens (classic) → Generate new token (classic). Укажите название и срок действия, выберите разрешение `read:packages` и создайте токен. Аккаунту нужны права чтения обоих пакетов `remnawave-fusion-backend` и `remnawave-fusion-frontend`. Если организация требует SSO, авторизуйте токен для неё. [Документация GitHub Container registry](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry)

На VPS войдите под тем пользователем, который запускает `docker compose`, и введите токен в приглашении Docker:

```sh
docker login ghcr.io --username GITHUB_USERNAME
```

Замените `GITHUB_USERNAME` на имя аккаунта GitHub. Проверьте скачивание обоих образов, заданных в текущем `.env`. Команда скачивает образы без перезапуска контейнеров:

```sh
docker compose pull bot frontend
```

Если в `.env` закреплены digest образов, Compose проверит именно эти digest. Для новой версии используйте пару digest из успешного release workflow.

До истечения срока создайте новый PAT classic с теми же правами, повторите `docker login` и `docker compose pull bot frontend`. После успешной проверки отзовите старый токен в настройках GitHub. Docker сохраняет авторизацию в настроенном credential store или конфигурации пользователя. Не добавляйте токен в `.env`, Git, логи или историю команд.

При `unauthorized` проверьте срок действия и отзыв токена, затем повторите вход под тем же пользователем ОС, который запускает Compose. При `denied` проверьте `read:packages`, доступ аккаунта к каждому из двух пакетов и авторизацию SSO, если она требуется. Проверьте имена образов и digest в `.env` и наличие этих версий в GHCR. Если используется `sudo docker compose`, авторизацию нужно выполнить для пользователя root.

## Состояние и мониторинг

```sh
docker compose ps
docker compose logs --since=30m bot frontend db redis caddy r1-init prometheus alertmanager backup
docker stats --no-stream
free -h
df -h
docker system df
```

Публичные health endpoints: `/livez`, `/readyz` и `/healthz`. Readiness может закрыть доступ при защитном состоянии. Профиль Prometheus/Alertmanager включён по умолчанию; порты наружу не публикуются. Настройте `METRICS_TOKEN` для сбора закрытых метрик. Для уведомлений задайте обе переменные Alertmanager Telegram. Учитывайте, что наличие мониторинга в Compose само по себе не подтверждает доставку оповещений.

## Обновление и откат приложения

Проверьте успешный GitHub Actions workflow нужного коммита и закрепите парные backend/frontend образы на одном commit SHA. Для обычного канала `main`:

```sh
docker compose pull
docker compose up -d --wait
docker compose ps
docker compose logs --tail=100 r1-init bot frontend
```

Откатите обе ссылки на предыдущий совместимый SHA и повторите pull/up. Не откатывайте БД вручную и не восстанавливайте backup поверх текущих volumes для обычного отката приложения. Если релиз менял схему несовместимым образом, не запускайте старый образ на новой схеме; восстановление выполняйте только в чистую отдельную цель.

## Резервное копирование

Создайте age keypair на доверенном устройстве. Сохраните закрытый identity в отдельных защищённых off-site местах, а на сервер передавайте только публичный recipient. Укажите `BACKUP_AGE_RECIPIENT`, размер и retention-параметры в `.env`.

```sh
umask 077
age-keygen -o fusion-recovery.key
age-keygen -y fusion-recovery.key
docker compose run --rm --no-deps -T backup create
docker compose logs --tail=100 backup
```

Проверяйте свежесть и checksum зашифрованных архивов, доставку за пределы VPS и свободное место. Закрытый age identity не храните рядом с архивом или на том же сервере. Регулярно выполняйте restore rehearsal на чистой цели.

## Восстановление

Восстанавливайте на новом VPS или в отдельные новые пустые volumes. Получите Compose и env-шаблон с согласованного SHA. Сохраните нужные MFA и provider encryption keyrings; задайте новые пароли БД и JWT, домены и backup recipient. `ADMIN_PASSWORD` оставьте пустым/удалите. Поместите архив и временную копию identity в закрытый recovery-каталог с режимом `0700`, файлы — `0600`.

```sh
install -d -m 700 recovery backups
chmod 600 recovery/backup.tar.age recovery/identity.key
docker compose run --rm --no-deps -T restore verify /recovery/backup.tar.age
docker compose run --rm -T restore restore /recovery/backup.tar.age
docker compose up -d --wait
```

Для поддерживаемого V2 архива команда `restore config` может извлечь закрытые настройки; сохраняйте результат только в защищённый файл. Совместимый V1 split-архив не содержит одного `.env`: используйте соответствующие защищённые source env и не подменяйте ими новые домены/секреты. После запуска проверьте целостность архива, владельца/MFA, настройки, выборочные данные, uploads, Redis и readiness. Recovery hold закрывайте только штатной командой после проверки snapshot и отдельного решения владельца. Удалите временную копию identity с сервера. При отказе проверки не обходите защиту и не очищайте target volumes.

Для вспомогательных SSH-скриптов задайте адреса резервного хранилища в локальной конфигурации. `fusion_online_backup_push.py` читает `FUSION_BACKUP_SSH_HOST`, а `panel_backup_pull.sh` читает `PANEL_BACKUP_SSH_HOST`. Подготовьте запись в `known_hosts` до запуска.
