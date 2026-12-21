#!/usr/bin/env bash
# Запуск всего проекта за одну команду.
# Остановка: Ctrl+C, затем ./scripts/stop.sh
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

# .env из шаблона, если нет своего
if [[ ! -f .env ]]; then
  cp .env.example .env
fi

GO="${GO:-$(command -v go || echo "$HOME/.local/share/mise/installs/go/1.27.5/bin/go")}"
MIGRATE="${MIGRATE:-$(command -v migrate || echo "$HOME/.local/share/mise/installs/gomigrate/4.20.1/migrate")}"

export GO MIGRATE DOCKER="sudo docker"

echo ">>> Инфраструктура..."
make infra

echo ">>> Ожидание PostgreSQL..."
until sudo docker exec bank_postgres pg_isready -U "${POSTGRES_USER:-postgres}" >/dev/null 2>&1; do
  sleep 1
done

echo ">>> Роль отчётов..."
make report-role

echo ">>> Миграции..."
make migrate-up

echo ">>> Сборка..."
make build

echo ">>> Сервисы запускаются. Ctrl+C — остановить сервисы, затем ./scripts/stop.sh"
./scripts/run.sh
