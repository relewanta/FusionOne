# Разработка и QA

## Репозиторий

- `main.go`, `internal/` — Go backend с R1 production entry point.
- `frontend/` — Vue 3/Vite приложение, Node unit tests, Vitest и PWA checks.
- `docker-compose.yml`, `.env.example` — официальный runtime stack и шаблон операторской конфигурации.
- `deploy/`, `scripts/operations/`, `scripts/acceptance/` — поддерживаемые deployment/recovery и acceptance инструменты.

Сохраняйте текущие границы модулей и API-контракты. Не меняйте production-данные. Не добавляйте browser automation/auditing инструменты; действующий QA использует Node, Vitest, Go и browser-free PWA checks.

## Frontend

Используйте Node.js 26.15, зафиксированный проектом и CI:

```sh
cd frontend
npm ci
npm run qa:fast -- --file src/features/landing/components/Hero.vue --unit tests/unit/landing.test.js
npm run qa:standard -- --unit tests/unit/admin.test.js
npm run qa:full
```

FAST принимает повторные `--file` и опциональный тестовый путь под `tests/unit/` или `tests/vitest/`. STANDARD принимает соответствующие `--unit`. FULL выполняет полный набор Node/Vitest, lint/format, build и browser-free PWA checks.

### Удалённый Vite-режим на существующем VPS

Команда `fusion-dev` переключает существующие домены Caddy между Vite и настроенным опубликованным frontend-образом:

```sh
fusion-dev on
fusion-dev status
fusion-dev off
```

DEV монтирует текущую frontend-копию в Node-контейнер и обслуживает её через HTTPS с Vite HMR. При первом включении создаются Basic Auth-реквизиты в `$FUSION_DEPLOY_DIR/.fusion-dev-credentials` (по умолчанию `/root/FusionOne`). Храните файл закрытым. Для другой рабочей копии задайте `FUSION_DEV_SOURCE` при вызове `fusion-dev on`.

В DEV API направляется только в Vite Mock API на базе `tests/visual-preview/fixtures.js`; backend и production-БД не используются. Панель DEV Mock API переключает состояние подписки, согласие и onboarding, пустые данные, ошибки и медленные ответы. Там же есть быстрые входы в email, Telegram Mini App, кабинет и админку. Тестовый email — `demo@fusionone.test`, код — `123456`. Оплата открывает локальную mock-страницу, выдачи VPN нет. Кнопка сброса очищает состояние фикстур и локальные demo-сессии. Неподдерживаемые API возвращают mock `404` и не проксируются дальше. `fusion-dev off` возвращает домены на настроенный опубликованный образ без сборки. Команды не перезапускают backend, PostgreSQL или Redis.

## Backend

Используйте версию Go из `go.mod`/Dockerfile. Для локальной работы на ограниченном хосте ограничьте параллелизм:

```sh
GOFLAGS=-p=1 GOMAXPROCS=1 go test ./...
GOFLAGS=-p=1 GOMAXPROCS=1 go vet ./...
```

Интеграционные и acceptance suites могут требовать отдельные disposable PostgreSQL/Redis, Docker, специальные DSN и ресурсы. Следуйте конкретному runner, не направляйте тесты на production и удаляйте только созданные ими временные контейнеры. Для переходов и backup доступны `scripts/acceptance/` и `scripts/operations/`.

## CI

Проверки FusionOne запускаются для pull request и push в `main`, когда меняются файлы за пределами README, AGENTS.md и `docs/`. Полный QA можно запустить вручную через `Quality gates`. Публикация образов доступна через ручной запуск `Production images` из `main` в основном репозитории. По умолчанию запуск публикует и проверяет образы с тегом Git SHA. Чтобы после проверок также обновить оба тега `:main`, включите параметр `promote`. Установка образов на сервер выполняется отдельно. После push проверяйте результат проверок для точного Git SHA. После публикации сверяйте доступность и ревизию обоих образов.

Для публикации в приватном GHCR окружение GitHub Actions `ghcr-release` должно разрешать запуск только из `main`. Задайте в этом окружении переменную `GHCR_RELEASE_USERNAME` и секрет `GHCR_RELEASE_TOKEN` с правами `write:packages` на backend и frontend. Выделенной учётной записи достаточно роли Write на два пакета. Для проверок pull request доступ к приватному GHCR не требуется.
