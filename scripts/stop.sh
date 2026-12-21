#!/usr/bin/env bash
# Остановка всего проекта: контейнеры Docker.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

echo ">>> Останавливаю контейнеры (PostgreSQL, Redis, MinIO, Redpanda)..."
sudo docker compose --env-file .env -f deployments/docker-compose.yml down 2>/dev/null || true

echo ">>> Готово."
