# Конфигурация

Официальная установка использует корневые `docker-compose.yml` и `.env.example`, скопированный в закрытый `.env`. Инфраструктурные параметры и секреты задаются в окружении; бизнес-настройки хранятся в PostgreSQL и меняются через административный интерфейс.

## Защита файла

На сервере храните каталог установки с ограниченным доступом, а `.env` — с режимом `0600`. Вводите значения интерактивно. Не передавайте секреты аргументами shell и не публикуйте вывод `docker compose config`, `env`, `docker inspect` или журналов.

```sh
chmod 600 .env
docker compose config --quiet
```

## Образы и домены

| Переменные | Назначение |
| --- | --- |
| `FUSION_BACKEND_IMAGE`, `FUSION_FRONTEND_IMAGE` | Парные образы. Фиксируйте оба на одном проверенном commit SHA для релиза/rollback. |
| `USER_DOMAIN`, `ADMIN_DOMAIN` | Домены user/API и admin поверх HTTPS без схемы. |
| `PUBLIC_DOMAINS` | Имена публичного сайта/кабинета, обслуживаемые Caddy. |
| `FUSION_SUBNET`, `FUSION_EDGE_SUBNET` | Compose подсети; при конфликте согласованно меняйте подсети и статические адреса. |
| `FUSION_CADDY_IP`, `FUSION_FRONTEND_IP`, `FUSION_FRONTEND_EDGE_IP`, `FRONTEND_TRUSTED_PROXY_CIDR` | Внутренние адреса proxy и frontend. Не доверяйте произвольным CIDR. |

## Первый владелец, БД и сессии

| Переменные | Назначение |
| --- | --- |
| `ADMIN_LOGIN`, `ADMIN_PASSWORD` | Создание первого владельца. После первого входа очистите пароль из файла и перезапустите Compose. |
| `POSTGRES_PASSWORD`, `MIGRATION_PASSWORD`, `RUNTIME_PASSWORD` | Независимые пароли bootstrap, миграционной и runtime ролей. Генерируйте новые случайные значения. |
| `JWT_ADMIN_SECRET`, `JWT_USER_SECRET` | Независимые ключи подписи административных и пользовательских сессий. Их смена отзовёт соответствующие сессии. |
| `MFA_ACTIVE_KEY_ID`, `MFA_ENCRYPTION_KEYS` | Активный ключ и версия keyring для шифрования MFA и защищённых данных. Сохраняйте старые ключи при ротации и держите резервную custody отдельно. |

Подробности разделения ролей и поведения init описаны в [инициализации R1](../deploy/R1-INITIALIZATION.md). Не подключайте новый init к неизвестной или не прошедшей проверку схеме.

## Внешние службы

| Переменные | Назначение |
| --- | --- |
| `BOT_TOKEN`, `BOT_USERNAME`, `R1_BOT_WEBHOOK_SECRET` | Telegram Bot API, Mini App и opt-in webhook. Webhook secret должен быть отдельным случайным значением. |
| `PANEL_URL`, `API_TOKEN`, `SUB_BASE_URL` | Remnawave Panel и базовый URL подписки. Используйте отдельный ограниченный токен. |
| `R1_STOCK_NATIVE_RISK` | Оставьте пустым; не включайте без отдельного решения и необходимых проверок. |
| `PLATEGA_MERCHANT_ID`, `PLATEGA_SECRET`, `R1_PLATEGA_PAYLOAD_KEYS` | Platega merchant и keyring; оставьте незаданными до принятия merchant-конфигурации и тестового сценария. |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM` | SMTP для email-потоков. Заполните согласованно с вашим почтовым провайдером. |

Отсутствие необязательной интеграции не должно блокировать несвязанные функции. Интеграции и их ограничения описаны в [docs/integrations.md](integrations.md).

## Мониторинг и backup

| Переменные | Назначение |
| --- | --- |
| `COMPOSE_PROFILES` | По умолчанию включает `monitoring`; очистка значения отключает профиль. |
| `METRICS_TOKEN` | Случайный URL-safe bearer для закрытого scrape. Пустое значение выключает сбор метрик приложений. |
| `ALERTMANAGER_TELEGRAM_BOT_TOKEN`, `ALERTMANAGER_TELEGRAM_CHAT_ID` | Необязательная доставка алертов; задайте оба поля или ни одного. |
| `BACKUP_AGE_RECIPIENT` | Публичный age recipient; непустое значение включает ежедневное шифрованное резервирование. Закрытый identity держите вне сервера. |
| `BACKUP_DIRECTORY`, `BACKUP_KEEP`, `BACKUP_MAX_MIB` | Каталог, число хранимых копий и предел размера данных до шифрования. Планируйте свободное место согласно runbook. |
| `BACKUP_TELEGRAM_BOT_TOKEN`, `BACKUP_TELEGRAM_CHAT_ID` | Необязательная доставка в приватный Telegram; задайте оба или ни одного. Это не заменяет off-site копию. |
| `BACKUP_RECOVERY_DIR` | Временный каталог для восстановления. Ограничьте права на каталог и файлы. |

`BACKUP_CONFIG_FILE` и operator-only snapshot/maintenance параметры предназначены только соответствующим служебным операциям. Не добавляйте их в стандартный `.env` без нужды. Процедуры находятся в [руководстве эксплуатации](operations.md).
