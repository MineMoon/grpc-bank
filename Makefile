# Конфигурация лежит в .env: при первом запуске он создаётся из .env.example.
ifeq (,$(wildcard .env))
$(shell cp .env.example .env)
$(info >>> .env не найден, создан из .env.example)
endif
-include .env

SHELL := /bin/bash
# Под sudo HOME меняется на /root; инструменты остаются в домашнем каталоге вызывающего пользователя.
REAL_HOME := $(if $(SUDO_USER),$(shell getent passwd $(SUDO_USER) | cut -d: -f6),$(HOME))
TOOLS_DIR ?= $(REAL_HOME)/.local/share/grpc-bank-tools
TOOLS_BIN ?= $(TOOLS_DIR)/bin
COMPOSE_FILE ?= deployments/docker-compose.yml

# Локальный Go предпочтительнее системного: под sudo PATH может указывать на нерабочий go.
GO_CANDIDATES := $(TOOLS_DIR)/go/bin/go $(shell command -v go 2>/dev/null) $(REAL_HOME)/tools/go/bin/go
GO ?= $(firstword $(GO_CANDIDATES))
ifeq ($(strip $(GO)),)
$(error Go не найден. Установите Go или передайте: make GO=/path/to/go)
endif

GO_GOPATH := $(shell $(GO) env GOPATH 2>/dev/null)
MIGRATE_CANDIDATES := $(wildcard $(TOOLS_BIN)/migrate) $(shell command -v migrate 2>/dev/null) $(if $(GO_GOPATH),$(GO_GOPATH)/bin/migrate)
MIGRATE ?= $(firstword $(MIGRATE_CANDIDATES))
ifeq ($(strip $(MIGRATE)),)
$(error migrate не найден. Выполните make tools или передайте MIGRATE=/path/to/migrate)
endif

DOCKER ?= docker
DC := $(DOCKER) compose --env-file .env -f $(COMPOSE_FILE)
PROTOC ?= protoc

# Пароль, хост и порт берутся из одного места, полный DSN можно задать явно.
# Пустое значение в .env не считается заданным: собираем DSN из POSTGRES_*/имени базы.
ACCOUNT_SERVICE_DB_URL := $(if $(strip $(ACCOUNT_SERVICE_DB_URL)),$(strip $(ACCOUNT_SERVICE_DB_URL)),postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(ACCOUNTS_DB_NAME)?sslmode=$(POSTGRES_SSLMODE))
PAYMENT_SERVICE_DB_URL := $(if $(strip $(PAYMENT_SERVICE_DB_URL)),$(strip $(PAYMENT_SERVICE_DB_URL)),postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(PAYMENTS_DB_NAME)?sslmode=$(POSTGRES_SSLMODE))
AUDIT_SERVICE_DB_URL := $(if $(strip $(AUDIT_SERVICE_DB_URL)),$(strip $(AUDIT_SERVICE_DB_URL)),postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(AUDIT_DB_NAME)?sslmode=$(POSTGRES_SSLMODE))
REPORT_SERVICE_DB_URL := $(if $(strip $(REPORT_SERVICE_DB_URL)),$(strip $(REPORT_SERVICE_DB_URL)),postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(PAYMENTS_DB_NAME)?sslmode=$(POSTGRES_SSLMODE))

export

.PHONY: start run infra report-role down reset build clean clean-bin clean-db clean-all \
	migrate-up migrate-down proto proto-clean tools test vet fmt check smoke ps logs

# 1. Запуск: поднимает инфраструктуру, накатывает миграции, собирает бинарники и запускает сервисы.
#    Ctrl+C останавливает сервисы, контейнеры продолжают работать до make down.
start: infra report-role migrate-up build
	@./scripts/run.sh

# 2. Запуск уже собранных сервисов без миграций и пересборки
run:
	@./scripts/run.sh

# 3. Инфраструктура: PostgreSQL, Redis, MinIO и Redpanda; --wait ждёт healthcheck.
infra:
	$(DC) up -d --wait

# 3a. Роль только для чтения: создаётся и на уже заполненном томе, и на чистом старте.
report-role:
	@sed -e "s/@@REPORT_USER@@/$(REPORT_DB_USER)/g" \
	     -e "s/@@REPORT_PASSWORD@@/$(REPORT_DB_PASSWORD)/g" \
	     -e "s/@@POSTGRES_USER@@/$(POSTGRES_USER)/g" \
	     deployments/report_role.sql | \
	$(DOCKER) exec -i bank_postgres psql --username "$(POSTGRES_USER)" --dbname "$(PAYMENTS_DB_NAME)" \
		-v ON_ERROR_STOP=1 -f -

# 4. Остановка контейнеров
down:
	$(DC) down

# 5. Перезапуск инфраструктуры (данные сохраняются) и пересборка бинарников
reset:
	$(DC) restart
	@echo ">>> Ожидание готовности PostgreSQL после перезапуска..."
	@until $(DOCKER) exec bank_postgres pg_isready -U "$$POSTGRES_USER" > /dev/null 2>&1; do sleep 1; done
	@$(MAKE) build
	@echo ">>> Контейнеры перезапущены (данные сохранены), бинарники пересобраны в bin/!"

# 6. Сборка всех бинарников в bin/
build:
	@mkdir -p bin
	$(GO) build -o bin/account-service ./cmd/account-service
	$(GO) build -o bin/payment-service ./cmd/payment-service
	$(GO) build -o bin/report-service ./cmd/report-service
	$(GO) build -o bin/audit-service ./cmd/audit-service
	$(GO) build -o bin/api-gateway ./cmd/api-gateway

# 7. Локальные проверки без Docker и базы
test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

check: build vet test
	@echo ">>> Сборка, vet и юнит-тесты пройдены."

# 8. Быстрая проверка поднятого шлюза
smoke:
	@curl -fsS "http://127.0.0.1:$${GATEWAY_HTTP_PORT:-8080}/api/v1/health"
	@echo

ps:
	$(DC) ps

logs:
	$(DC) logs -f

# 9. Очистка бинарников (proto НЕ ТРОГАЕТ)
clean: clean-bin

clean-bin:
	rm -rf bin/

# 10. Очистка данных базы (удаляет все тома compose, образы НЕ трогает)
clean-db:
	$(DC) down -v

# 11. Полная очистка: бинарники + данные (proto и Docker-образы НЕ трогает)
clean-all: clean-bin clean-db
	@echo ">>> Бинарники и данные баз данных очищены."

# ==============================================================================
# МИГРАЦИИ
# ==============================================================================

migrate-up:
	$(MIGRATE) -path migrations/accounts_db -database "$(ACCOUNT_SERVICE_DB_URL)" up
	$(MIGRATE) -path migrations/payments_db -database "$(PAYMENT_SERVICE_DB_URL)" up
	$(MIGRATE) -path migrations/audit_db -database "$(AUDIT_SERVICE_DB_URL)" up

migrate-down:
	$(MIGRATE) -path migrations/audit_db -database "$(AUDIT_SERVICE_DB_URL)" down -all
	$(MIGRATE) -path migrations/payments_db -database "$(PAYMENT_SERVICE_DB_URL)" down -all
	$(MIGRATE) -path migrations/accounts_db -database "$(ACCOUNT_SERVICE_DB_URL)" down -all

# ==============================================================================
# PROTOBUF И ИНСТРУМЕНТЫ
# ==============================================================================

proto:
	PATH="$(TOOLS_BIN):$$PATH" $(PROTOC) --proto_path=api/proto \
	       --go_out=. --go_opt=module=grpc-bank \
	       --go-grpc_out=. --go-grpc_opt=module=grpc-bank \
	       api/proto/account/account.proto \
	       api/proto/payment/payment.proto \
	       api/proto/report/report.proto \
	       api/proto/audit/audit.proto

proto-clean:
	rm -rf pkg/api/*

# Установка инструментов в локальный каталог, не требует прав root.
tools:
	@mkdir -p $(TOOLS_BIN)
	GOBIN=$(TOOLS_BIN) $(GO) install -tags postgres github.com/golang-migrate/migrate/v4/cmd/migrate@latest
	GOBIN=$(TOOLS_BIN) $(GO) install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
	GOBIN=$(TOOLS_BIN) $(GO) install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
	@echo ">>> Инструменты установлены в $(TOOLS_BIN)"
