# AGENTS.md

Go gRPC banking demo. Module `grpc-bank`; human-facing Russian runbook: `README.md`. Keep the README in sync when commands or configuration change.

## Verification
- `go build ./...`, `make build`, `go vet ./...`, `go test ./...`, and `make check` pass on the current tree. Keep them green.
- `go test ./...` runs unit tests only: fake repositories and fake gRPC clients, no Postgres, no network, no running services.
- Single package: `go test ./internal/payment/service`. Single case: `go test ./internal/payment/service -run TestPaymentServiceIdempotency -v`.
- Tests use `testing`, `net/http/httptest`, and the project's existing `decimal`/gRPC/chi deps; there is no mocking library or test framework. Fakes are hand-written. Do not make the default suite depend on a database or a live service.
- Repository SQL and transaction paths are intentionally uncovered. Runtime verification of those requires `make start` plus the services.
- `internal/account/repository/postgres_test.go` deliberately passes a nil pool to test a guard that runs before SQL; keep validation ahead of pool use.

## Tests
- Tests sit beside their packages: `*_test.go` in `service`, `handler`, `config`, `repository`, `integration`, `pkg/env`, `pkg/postgres`, and `pkg/logging`.
- Service and gRPC handler tests use a real service with a fake repository. Gateway tests use fake generated gRPC clients with `httptest` and the real chi router.
- Config tests use `t.Setenv`; each subtest sets the variables it needs. Config loading has no built-in defaults.
- `pkg/env` tests cover `.env` parsing, required variables, and DSN composition; `pkg/postgres` is tested only for invalid DSN parsing, before any connection attempt.

## Services and runtime dependencies
- `cmd/account-service`: gRPC `:50051`, database `accounts_db`.
- `cmd/payment-service`: gRPC `:50052`, database `payments_db`; calls account-service over gRPC and consumes `banking.transfers.v1` through an isolated mock АБС/СБП adapter with PostgreSQL dedup and a DLQ.
- `cmd/report-service`: gRPC `:50053`, reads `payments_db` through the read-only `bank_report` role and stores statements in MinIO.
- `cmd/audit-service`: gRPC `:50054`, append-only `audit_db`.
- `cmd/api-gateway`: HTTP REST `:8080`, calls all four gRPC services; checks JWT roles, Redis revocation, and account/card ownership.
- Start order: account-service -> payment-service -> report-service -> audit-service -> api-gateway. Postgres and migrations must be ready first; the gateway also needs Redis. `scripts/run.sh` enforces the order, waits for each port, and stops all five together.
- gRPC reflection is registered in all four gRPC services, so `grpcurl` works without local proto files.
- One Postgres 16 instance holds three databases (`accounts_db`, `payments_db`, `audit_db`). Compose also starts Redis, MinIO, and Redpanda.

## Commands
- `make start`: creates `.env` from `.env.example` when missing, starts the Docker stack, runs migrations, builds `bin/`, then launches all five services via `scripts/run.sh`. It blocks until Ctrl+C; containers keep running until `make down`.
- `make run`: launches the already built services only (no migrations, no rebuild).
- `make infra`: starts and waits for Postgres, Redis, MinIO, and Redpanda. `make smoke` checks `/api/v1/health`.
- `scripts/start.sh`: one-command full lifecycle (`.env` → infrastructure → report-role → migrations → build → services). Blocks until Ctrl+C.
- `scripts/stop.sh`: stops and removes Docker containers.
- `scripts/clean.sh`: full cleanup (services, containers, volumes, `bin/`).
- Go and `migrate` are discovered via `mise` on this machine: `GO=$HOME/.local/share/mise/installs/go/1.27.5/bin/go`, `MIGRATE=$HOME/.local/share/mise/installs/gomigrate/4.20.1/migrate`. Override with `GO=` / `MIGRATE=`.
- `make report-role`: applies `deployments/report_role.sql` inside `bank_postgres`; it is idempotent and also runs from `make start`, so read-only access works on existing volumes.
- `make check`: builds binaries, runs `go vet`, and runs unit tests without Docker or a database.
- Go, `migrate`, and protobuf plugins are discovered locally. Override with `GO=`, `MIGRATE=`, or run `make tools`. `protoc` must be installed system-wide.
- Build without touching the DB: `make build`, or `go build -o bin/account-service ./cmd/account-service` (same for the other four binaries).
- `make down` / `make reset` (restarts containers, keeps data, rebuilds `bin/`) / `make clean-db` (deletes compose volumes) / `make clean-all`.
- `bin/` is gitignored; do not commit build artifacts.
- `make migrate-up` / `make migrate-down`: applies or rolls back all three migration directories; URLs are assembled in the Makefile from `.env`.

## Configuration
- `.env` is the single source of settings; `.env.example` is committed, `.env` is gitignored. The Makefile copies the example when `.env` is missing; never overwrite an existing `.env`, it may hold local values.
- Services load `.env` from the working directory at startup (`pkg/env`); `ENV_FILE` points to another file. Exported variables override file values, and there are no defaults in the config code.
- Required for the normal Docker stack: `POSTGRES_*`, `ACCOUNTS_DB_NAME`, `PAYMENTS_DB_NAME`, `AUDIT_DB_NAME`, `REPORT_DB_USER`, `REPORT_DB_PASSWORD`, `REDIS_ADDR`, `REDIS_PORT`, all five service ports and addresses, `JWT_SECRET`, `JWT_TTL_SECONDS`, `KAFKA_BROKERS`, `KAFKA_TRANSFER_TOPIC`, `KAFKA_DLQ_TOPIC`, `KAFKA_CONSUMER_GROUP`, and `S3_*`.
- DSNs are built from `POSTGRES_*` plus the database name; `*_DB_URL` overrides them. `REPORT_SERVICE_DB_URL` uses the read-only role by default. Changing the password or port in `.env` is enough for Postgres, migrations, and services.
- Makefile `.env` values must stay free of spaces and `#`, because the file is included as Make syntax.

## Schema and migrations
- `deployments/init.sh` creates `accounts_db`, `payments_db`, `audit_db`, and the read-only `bank_report` role on the **first** initialization of the `pgdata` volume; it does not re-run. If a database or role is missing, recreate the volume (`make clean-db`).
- Migrations are split per database: `migrations/accounts_db/`, `migrations/payments_db/`, `migrations/audit_db/`; add numbered `.up.sql`/`.down.sql` pairs to the correct directory.
- Account creation: empty currency becomes `RUB`; `accounts` has a unique `(user_id, currency)` index, and a duplicate maps to gRPC `AlreadyExists` / HTTP 409. Account numbers are `40817810` plus 12 random digits.
- IDs are `UUID` in Postgres and strings in Go/proto; `user_id` must be a valid UUID or inserts fail. Money is `NUMERIC(18,4)` plus `shopspring/decimal`; pass amounts as strings over gRPC/JSON. Do not introduce `float`.
- Payment idempotency: `transactions.idempotency_key` is unique; statuses are `PENDING`/`SUCCESS`/`FAILED`. Reusing a key returns the existing transaction for `SUCCESS` and an error for `PENDING`/`FAILED`. `payment_id` is the DB-generated transaction UUID, not the idempotency key.
- `integration_processed_events` deduplicates Kafka events before the mock adapter posts them; failed events go to `KAFKA_DLQ_TOPIC` and are retried on redelivery.

## Layout conventions
- Per-service layers: `internal/<svc>/{config,domain,repository,service,handler}`. gRPC adapters live in files named `grps.go`; payment config is `internal/payment/config/gonfig.go` (filename typo). Kafka integration lives in `internal/payment/integration`; shared JSON logging and metadata helpers live in `pkg/logging`. Search by package, not filename.
- Generated protobufs in `pkg/api/` are committed; edit `api/proto/` and run `make proto` instead of editing them.
- Gateway routes under `/api/v1`: `GET /health`, `POST /auth/login`, `POST /auth/logout`, account/card CRUD and statement routes, and `POST /transfers`. It maps gRPC `InvalidArgument` to 400, `NotFound` to 404, `AlreadyExists` to 409, `FailedPrecondition` to 422, anything else to 500; missing JWT is 401 and insufficient rights or a foreign account is 403. payment-service wraps every payment failure as `FailedPrecondition`, so failed transfers surface as 422.
- Payment flow is not a distributed transaction: payment-service writes a `PENDING` row, calls account-service `ExecuteTransfer`, then updates status. The account transfer is not rolled back if the status update fails.
