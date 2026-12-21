#!/usr/bin/env bash
# Полная очистка проекта: останавливает сервисы, контейнеры, удаляет volumes и bin/.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

echo ">>> Останавливаю сервисы (если запущены)..."
pkill -f "./bin/account-service" 2>/dev/null || true
pkill -f "./bin/payment-service" 2>/dev/null || true
pkill -f "./bin/report-service" 2>/dev/null || true
pkill -f "./bin/audit-service" 2>/dev/null || true
pkill -f "./bin/api-gateway" 2>/dev/null || true

echo ">>> Останавливаю и удаляю контейнеры Docker..."
sudo docker compose --env-file .env -f deployments/docker-compose.yml down -v 2>/dev/null || true

echo ">>> Удаляю бинарники..."
rm -rf bin/

echo ">>> Готово. Проект полностью очищен."
