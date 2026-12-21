#!/usr/bin/env bash
# Полный запуск проекта: инфраструктура -> роль -> миграции -> сборка -> сервисы.
# Остановка: Ctrl+C, затем scripts/stop.sh
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

GO_BIN="${GO:-$HOME/.local/share/mise/installs/go/1.27.5/bin/go}"
MIGRATE_BIN="${MIGRATE:-$HOME/.local/share/mise/installs/gomigrate/4.20.1/migrate}"

if [[ ! -x "$GO_BIN" ]]; then
  echo "Go не найден по пути $GO_BIN. Укажите GO=/path/to/go" >&2
  exit 1
fi
if [[ ! -x "$MIGRATE_BIN" ]]; then
  echo "migrate не найден по пути $MIGRATE_BIN. Укажите MIGRATE=/path/to/migrate" >&2
  exit 1
fi

export GO="$GO_BIN"
export MIGRATE="$MIGRATE_BIN"
export DOCKER="sudo docker"

echo ">>> Поднимаю инфраструктуру (PostgreSQL, Redis, MinIO, Redpanda)..."
make infra

echo ">>> Жду готовности PostgreSQL..."
until sudo docker exec bank_postgres pg_isready -U "${POSTGRES_USER:-postgres}" >/dev/null 2>&1; do
  sleep 1
done

echo ">>> Применяю роль только для чтения (report-role)..."
make report-role

echo ">>> Применяю миграции..."
make migrate-up

echo ">>> Собираю бинарники..."
make build

echo ">>> Запускаю сервисы. Логи выводятся ниже. Для остановки нажмите Ctrl+C, затем выполните scripts/stop.sh"
./scripts/run.sh
