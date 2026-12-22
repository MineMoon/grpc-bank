# grpc-bank

Учебный банковский стенд на Go: HTTP-шлюз, пять gRPC/REST-сервисов, PostgreSQL, Redis, MinIO и Redpanda.

## Возможности

- Вход по логину и паролю, JWT с ролями `CLIENT`, `OPERATOR`, `ADMIN`, blacklist токенов в Redis и выход с отзывом токена.
- Счета и карты: создание счёта, пополнение, перевод, выпуск и блокировка карты.
- Переводы идемпотентны по `X-Idempotency-Key` или полю `idempotency_key`.
- Перевод выполняется в одной транзакции PostgreSQL с блокировкой строк `ORDER BY id FOR UPDATE`.
- Выписки XLSX/PDF: период до 365 дней, чтение через роль только для чтения, кэш в MinIO на 24 часа.
- Аудит действий пишется в таблицу с запретом `UPDATE` и `DELETE`.
- События переводов публикуются в Kafka-топик, обрабатываются адаптером с дедупликацией и DLQ.
- Логи в формате JSON, сквозной `X-Correlation-ID` передаётся от HTTP-шлюза к gRPC-сервисам.

## Архитектура

```
Клиент
  │ HTTP :8080
  ▼
api-gateway ──▶ account-service      :50051 ──▶ accounts_db
            ├──▶ payment-service     :50052 ──▶ payments_db
            ├──▶ report-service      :50053 ──▶ payments_db (read-only роль)
            └──▶ audit-service       :50054 ──▶ audit_db
                           │
                           └── Kafka/Redpanda: banking.transfers.v1 и DLQ
```

Дополнительно поднимаются Redis для blacklist JWT и MinIO для файлов выписок. Все контейнеры описаны в `deployments/docker-compose.yml`.

## Требования

- Go 1.26 или новее. На этой машине Go устанавливается через `mise` (см. раздел «Установка инструментов»).
- Docker и Docker Compose. Нужны образы `postgres:16-alpine`, `redis:7-alpine`, `bitnamilegacy/minio:latest`, `redpandadata/redpanda:latest`.
- Доступ к `/var/run/docker.sock`. Если пользователь не состоит в группе `docker`, запуск контейнеров требует прав администратора (`sudo`).
- `golang-migrate`, `protoc`, `protoc-gen-go`, `protoc-gen-go-grpc`. Плагины и migrate ставятся через `make tools`; `protoc` должен быть в системе.
- Сетевой доступ к `proxy.golang.org` при первой установке зависимостей и инструментов.

## Установка инструментов (перед первым запуском)

На этой машине Go и `migrate` устанавливаются через `mise`:

```bash
# Go
mise install go@1.27.5
mise use go@1.27.5

# golang-migrate
mise install gomigrate@4.20.1
mise use gomigrate@4.20.1
```

После этого добавьте в `PATH`:

```bash
export PATH="$HOME/.local/share/mise/installs/go/1.27.5/bin:$PATH"
export PATH="$HOME/.local/share/mise/installs/gomigrate/4.20.1/migrate:$PATH"
```

Или передавайте пути явно при вызове `make`:

```bash
make GO="$HOME/.local/share/mise/installs/go/1.27.5/bin/go" \
     MIGRATE="$HOME/.local/share/mise/installs/gomigrate/4.20.1/migrate" \
     check
```

## Быстрый старт

### Способ 1: одна команда (рекомендуется)

```bash
./scripts/start.sh
```

Скрипт создаст `.env` из шаблона (если нет), поднимет инфраструктуру (PostgreSQL, Redis, MinIO, Redpanda), применит роль только для чтения, накатит миграции, соберёт пять бинарников в `bin/` и запустит все сервисы по порядку. Логи выводятся в консоль. Для остановки нажмите `Ctrl+C`, затем выполните `./scripts/stop.sh`.

### Способ 2: через Makefile

```bash
make build                 # собрать бинарники
make infra                 # поднять контейнеры Docker
make report-role           # создать роль для чтения (report-service)
make migrate-up            # накатить миграции трёх баз
./scripts/run.sh           # запустить все 5 сервисов (Ctrl+C — остановить)
```

Демо-пользователь из миграции: `demo` / `demo1234`.

```bash
TOKEN=$(curl -fsS -X POST http://127.0.0.1:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"login":"demo","password":"demo1234"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')

curl -fsS http://127.0.0.1:8080/api/v1/health

curl -fsS -X POST http://127.0.0.1:8080/api/v1/accounts \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"currency":"RUB"}'
```

`user_id` для `CLIENT` берётся из токена, поэтому его можно не передавать. Проверка здоровья шлюза доступна также через `make smoke`.

## Остановка и очистка

| Команда | Действие |
|---|---|
| `Ctrl+C` | остановить запущенные сервисы (`scripts/run.sh` / `scripts/start.sh`) |
| `./scripts/stop.sh` | остановить и удалить контейнеры Docker |
| `./scripts/clean.sh` | полностью очистить проект: сервисы, контейнеры, volumes, `bin/` |
| `make down` | остановить контейнеры Docker |
| `make clean-db` | удалить volumes базы данных |
| `make clean-all` | удалить `bin/` и volumes |

## HTTP API

Все пути начинаются с `/api/v1`.

| Метод | Путь | Назначение |
|---|---|---|
| `GET` | `/health` | проверка шлюза |
| `POST` | `/auth/login` | получить JWT |
| `POST` | `/auth/logout` | отозвать JWT |
| `POST` | `/accounts` | создать счёт |
| `GET` | `/accounts/{id}` | получить счёт |
| `POST` | `/accounts/deposit` | пополнить счёт |
| `POST` | `/accounts/{accountId}/cards` | выпустить карту |
| `GET` | `/accounts/{accountId}/cards` | список карт счёта |
| `POST` | `/cards/{id}/block` | заблокировать карту |
| `GET` | `/accounts/{id}/statement?start_date=...&end_date=...&format=xlsx` | выписка |
| `POST` | `/transfers` | перевод |

Суммы передаются строками, например `"1000.00"`. Деньги хранятся как `NUMERIC(18,4)` и `shopspring/decimal`.

Клиент видит только свои счета и карты. Роли `OPERATOR` и `ADMIN` проходят проверку ролей на шлюзе. Заголовок `X-Correlation-ID` можно передать самому, иначе шлюз сгенерирует его.

Коды ошибок: `400` за некорректное тело, `401` без токена, `403` при нехватке прав или чужом счёте, `404` если объект не найден, `409` при дублировании счёта, `422` при отклонённом переводе, `500` для внутренних ошибок.

## Конфигурация

`.env` единственный источник настроек. Шаблон `.env.example` коммитится, `.env` нет. Makefile копирует шаблон, если файла нет, и не перезаписывает существующий файл. Переменные окружения имеют приоритет над файлом.

| Переменная | Назначение |
|---|---|
| `POSTGRES_*` | пользователь, пароль, адрес и SSL базы |
| `ACCOUNTS_DB_NAME`, `PAYMENTS_DB_NAME`, `AUDIT_DB_NAME` | имена баз |
| `REPORT_DB_USER`, `REPORT_DB_PASSWORD` | роль только для чтения для report-service |
| `REDIS_ADDR`, `REDIS_PORT` | Redis и порт контейнера |
| `ACCOUNT_SERVICE_GRPC_PORT`, `PAYMENT_SERVICE_GRPC_PORT`, `REPORT_SERVICE_GRPC_PORT`, `AUDIT_SERVICE_GRPC_PORT`, `GATEWAY_HTTP_PORT` | порты сервисов |
| `ACCOUNT_SERVICE_ADDR`, `PAYMENT_SERVICE_ADDR`, `REPORT_SERVICE_ADDR`, `AUDIT_SERVICE_ADDR` | адреса gRPC-сервисов |
| `JWT_SECRET`, `JWT_TTL_SECONDS` | подпись и срок жизни JWT |
| `KAFKA_BROKERS`, `KAFKA_TRANSFER_TOPIC`, `KAFKA_DLQ_TOPIC`, `KAFKA_CONSUMER_GROUP` | шина переводов и DLQ |
| `S3_*` | MinIO, бакет и публичная база URL |
| `*_DB_URL` | явные DSN вместо сборки из `POSTGRES_*` |

Значения в `.env` не должны содержать пробелы и `#`, так как Makefile подключает файл как свой синтаксис.

## База и миграции

- `deployments/init.sh` при первой инициализации тома `pgdata` создаёт `accounts_db`, `payments_db`, `audit_db` и роль `REPORT_DB_USER`.
- `make start` перед миграциями выполняет `deployments/report_role.sql`: создаёт или обновляет роль и выдаёт `SELECT` на все таблицы `payments_db`. Это работает и на уже существующем томе.
- Миграции лежат в `migrations/accounts_db`, `migrations/payments_db` и `migrations/audit_db`.
- `migrate-up` применяет все три каталога, `migrate-down` откатывает их в обратном порядке.
- Если база не появилась, удалите volumes: `make clean-db`, затем `make start`. Если не хватает только роли, достаточно `make report-role`.
- Идентификаторы хранятся как `UUID`, суммы как `NUMERIC(18,4)`.

## Проверка

```bash
make check
go build ./...
go vet ./...
go test ./...
```

`make check` собирает бинарники, запускает `go vet` и юнит-тесты. Тесты не требуют Docker, PostgreSQL и запущенных сервисов. Один тест:

```bash
go test ./internal/payment/service -run TestPaymentServiceIdempotency -v
```

Перед запуском на этой машине можно добавить Go в PATH:

```bash
export PATH="$HOME/.local/share/mise/installs/go/1.27.5/bin:$PATH"
```

## Команды Makefile

| Команда | Действие |
|---|---|
| `make start` | инфраструктура, миграции, сборка и запуск всех сервисов |
| `make run` | запуск уже собранных сервисов |
| `make infra` | только контейнеры с ожиданием готовности |
| `make report-role` | создать или обновить роль только для чтения в `payments_db` |
| `make build` | сборка пяти бинарников в `bin/` |
| `make check` | сборка, vet и тесты |
| `make smoke` | проверка `/api/v1/health` |
| `make down` | остановить контейнеры |
| `make reset` | перезапустить контейнеры и пересобрать бинарники |
| `make clean-db` | удалить volumes базы и инфраструктуры |
| `make clean-all` | удалить `bin/` и volumes |
| `make migrate-up` / `make migrate-down` | миграции трёх баз |
| `make proto` | перегенерировать код из `.proto` |
| `make tools` | установить `migrate` и плагины protobuf локально |

Go и инструменты ищутся автоматически. При необходимости передайте пути явно: `make start GO=/path/to/go MIGRATE=/path/to/migrate`.

## Скрипты жизненного цикла

| Скрипт | Действие |
|---|---|
| `scripts/start.sh` | полный запуск: `.env` → инфраструктура → роль → миграции → сборка → сервисы |
| `scripts/stop.sh` | остановка и удаление контейнеров Docker |
| `scripts/clean.sh` | полная очистка: сервисы, контейнеры, volumes, `bin/` |
| `scripts/run.sh` | запуск 5 сервисов из `bin/` по порядку (используется `start.sh`) |

## Демонстрация (Postman)

Пошаговый сценарий для демонстрации работы всех эндпоинтов описан в `POSTMAN_DEMO.md`: логин, создание счёта, пополнение, перевод с `X-Idempotency-Key`, выпуск и блокировка карты, выписка, логаут.

## Ограничения

- Перевод между payment-service и account-service не является распределённой транзакцией (PENDING → вызов → SUCCESS, откат не 수행ляется при ошибке обновления статуса).
- Read-only реплика PostgreSQL имитируется ролью с правом `SELECT` в том же экземпляре.
- Адаптер АБС/СБП демонстрационный, реальные ISO 20022 и УФЭБС не реализованы.
- Метрики производительности и SPA в этом репозитории отсутствуют. CI не настроен.

## Устранение неполадок

| Проблема | Решение |
|---|---|
| `command not found: go` | установить Go через mise или передать `GO=/path/to/go` |
| `migrate: command not found` | установить `gomigrate` через mise или передать `MIGRATE=/path/to/migrate` |
| `permission denied` у Docker | добавить пользователя в группу `docker` или запускать с `sudo` |
| `database ... does not exist` | `make clean-db`, затем `make start` |
| порт занят | изменить порт в `.env` |
