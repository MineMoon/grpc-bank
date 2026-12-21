# Постман-коллекция для демонстрации grpc-bank

Этот файл предназначен для другой LLM: она поможет вам пошагово настроить Postman Collection + Environment и выполнить все запросы по порядку, чтобы показать, что проект работает.

## 0. Предварительное условие

Проект должен быть запущен:

```bash
./scripts/start.sh   # поднимает инфраструктуру, миграции, 5 сервисов
```

Все сервисы слушают на `http://127.0.0.1:8080` (api-gateway).

---

## 1. Environment (переменные Postman)

Создайте Environment с именем `grpc-bank-local` и следующими переменными:

| Переменная | Значение | Примечание |
|---|---|---|
| `base_url` | `http://127.0.0.1:8080` | URL шлюза |
| `demo_login` | `demo` | 데мо-пользователь из миграции |
| `demo_password` | `demo1234` | пароль демо-пользователя |
| `token` | `` (пусто) | заполнится автоматически после `/auth/login` |
| `account_id` | `` (пусто) | заполнится автоматически после создания счёта |
| `account_number` | `` (пусто) | из ответа создания счёта |
| `second_account_id` | `` (пусто) | для теста перевода |
| `card_id` | `` (пусто) | заполнится после выпуска карты |
| `idempotency_key` | `demo-transfer-001` | ключ идемпотентности для перевода |

---

## 2. Пошаговый план запросов (выполнять строго в этом порядке)

### Шаг 1. Health check
**Цель:** убедиться, что шлюз живо.

- **Метод:** `GET`
- **URL:** `{{base_url}}/api/v1/health`
- **Тело:** отсутствует
- **Ожидаемый ответ:** `ok` (HTTP 200)

### Шаг 2. Логин
**Цель:** получить JWT-токен демо-пользователя.

- **Метод:** `POST`
- **URL:** `{{base_url}}/api/v1/auth/login`
- **Заголовки:** `Content-Type: application/json`
- **Тело:**
```json
{
  "login": "{{demo_login}}",
  "password": "{{demo_password}}"
}
```
- **Ожидаемый ответ:** JSON с полем `token` (HTTP 200)
- **Тест (TestsTab), сохранить токен в переменную:**
```javascript
const data = pm.response.json();
pm.collectionVariables.set("token", data.token);
pm.collectionVariables.set("expires_in", data.expires_in);
```

### Шаг 3. Создание счёта (RUB)
**Цель:** создать счёт для клиента.

- **Метод:** `POST`
- **URL:** `{{base_url}}/api/v1/accounts`
- **Заголовки:** `Content-Type: application/json`, `Authorization: Bearer {{token}}`
- **Тело:**
```json
{
  "currency": "RUB"
}
```
- **Ожидаемый ответ:** JSON с `account_id` и `account_number` (HTTP 201)
- **Тест, сохранить account_id:**
```javascript
const data = pm.response.json();
pm.collectionVariables.set("account_id", data.account_id);
pm.collectionVariables.set("account_number", data.account_number);
```

### Шаг 4. Проверка баланса счёта
**Цель:** убедиться, что баланс 0.

- **Метод:** `GET`
- **URL:** `{{base_url}}/api/v1/accounts/{{account_id}}`
- **Заголовки:** `Authorization: Bearer {{token}}`
- **Тело:** отсутствует
- **Ожидаемый ответ:** JSON с полем `balance: "0"` (HTTP 200)

### Шаг 5. Пополнение счёта
**Цель:** положить деньги на счёт.

- **Метод:** `POST`
- **URL:** `{{base_url}}/api/v1/accounts/deposit`
- **Заголовки:** `Content-Type: application/json`, `Authorization: Bearer {{token}}`
- **Тело:**
```json
{
  "account_id": "{{account_id}}",
  "amount": "1000.00"
}
```
- **Ожидаемый ответ:** JSON `{"status":"SUCCESS","balance_after":"1000"}` (HTTP 200)

### Шаг 6. Повторная проверка баланса
**Цель:** убедиться, что баланс стал 1000.

- **Метод:** `GET`
- **URL:** `{{base_url}}/api/v1/accounts/{{account_id}}`
- **Заголовки:** `Authorization: Bearer {{token}}`
- **Тело:** отсутствует
- **Ожидаемый ответ:** JSON с `balance: "1000"` (HTTP 200)

### Шаг 7. Создание второго счёта (для перевода)
**Цель:** получить счёт-получатель.

- **Метод:** `POST`
- **URL:** `{{base_url}}/api/v1/accounts`
- **Заголовки:** `Content-Type: application/json`, `Authorization: Bearer {{token}}`
- **Тело:**
```json
{
  "currency": "RUB"
}
```
- **Ожидаемый ответ:** JSON со вторым `account_id` (HTTP 201)
- **Тест:**
```javascript
const data = pm.response.json();
pm.collectionVariables.set("second_account_id", data.account_id);
```

### Шаг 8. Перевод (с идемпотентностью)
**Цель:** перевести 300.00 с первого счёта на второй.

- **Метод:** `POST`
- **URL:** `{{base_url}}/api/v1/transfers`
- **Заголовки:**
  - `Content-Type: application/json`
  - `Authorization: Bearer {{token}}`
  - `X-Idempotency-Key: {{idempotency_key}}`
- **Тело:**
```json
{
  "idempotency_key": "{{idempotency_key}}",
  "from_account_id": "{{account_id}}",
  "to_account_id": "{{second_account_id}}",
  "amount": "300.00"
}
```
- **Ожидаемый ответ:** JSON с `payment_id`, `status: "SUCCESS"` (HTTP 200)

### Шаг 9. Проверка баланса после перевода
**Цель:** первый счёт должен стать 700, второй — 300.

- **Метод:** `GET`
- **URL:** `{{base_url}}/api/v1/accounts/{{account_id}}`
- **Заголовки:** `Authorization: Bearer {{token}}`
- **Тело:** отсутствует
- **Ожидаемый ответ:** `balance: "700"` (HTTP 200)

- **Метод:** `GET`
- **URL:** `{{base_url}}/api/v1/accounts/{{second_account_id}}`
- **Заголовки:** `Authorization: Bearer {{token}}`
- **Тело:** отсутствует
- **Ожидаемый ответ:** `balance: "300"` (HTTP 200)

### Шаг 10. Выпуск карты
**Цель:** выпустить карту на первый счёт.

- **Метод:** `POST`
- **URL:** `{{base_url}}/api/v1/accounts/{{account_id}}/cards`
- **Заголовки:** `Content-Type: application/json`, `Authorization: Bearer {{token}}`
- **Тело:** отсутствует (или `{}`)
- **Ожидаемый ответ:** JSON с картой: `id`, `pan_mask`, `status: "active"` (HTTP 201)
- **Тест:**
```javascript
const data = pm.response.json();
pm.collectionVariables.set("card_id", data.id);
```

### Шаг 11. Список карт счёта
**Цель:** увидеть выпущенную карту.

- **Метод:** `GET`
- **URL:** `{{base_url}}/api/v1/accounts/{{account_id}}/cards`
- **Заголовки:** `Authorization: Bearer {{token}}`
- **Тело:** отсутствует
- **Ожидаемый ответ:** массив с одной картой (HTTP 200)

### Шаг 12. Блокировка карты
**Цель:** заблокировать карту.

- **Метод:** `POST`
- **URL:** `{{base_url}}/api/v1/cards/{{card_id}}/block`
- **Заголовки:** `Authorization: Bearer {{token}}`
- **Тело:** отсутствует
- **Ожидаемый ответ:** JSON карты со `status: "blocked"` (HTTP 200)

### Шаг 13. Выписка (statement)
**Цель:** сгенерировать выписку за период.

- **Метод:** `GET`
- **URL:** `{{base_url}}/api/v1/accounts/{{account_id}}/statement?start_date=2026-01-01&end_date=2026-12-31&format=xlsx`
- **Заголовки:** `Authorization: Bearer {{token}}`
- **Тело:** отсутствует
- **Ожидаемый ответ:** JSON с `download_url`, `format: "xlsx"` (HTTP 200)

### Шаг 14. Логаут (отзыв токена)
**Цель:** отозвать JWT.

- **Метод:** `POST`
- **URL:** `{{base_url}}/api/v1/auth/logout`
- **Заголовки:** `Authorization: Bearer {{token}}`
- **Тело:** отсутствует
- **Ожидаемый ответ:** пустое тело, HTTP 204

---

## 3. Отрицательные сценарии (дополнительно, чтобы показать валидацию)

| № | Запрос | Ожидаемый код | Описание |
|---|---|---|---|
| N1 | `GET /api/v1/accounts/{чужой_id}` без токена | 401 | нет JWT |
| N2 | `POST /api/v1/transfers` с суммой `0` | 400 | некорректная сумма |
| N3 | `POST /api/v1/transfers` с тем же `idempotency_key` повторно | 200 | идемпотентность (вернётся тот же платёж) |
| N4 | Перевод с недостаточными средствами | 422 | `FailedPrecondition` |

---

## 4. Что показать преподавателю (чек-лист)

- [ ] `GET /health` → `ok`
- [ ] `POST /auth/login` → токен JWT
- [ ] `POST /api/v1/accounts` → создан счёт с номером `40817810...`
- [ ] `GET /api/v1/accounts/{id}` → баланс и валюта
- [ ] `POST /api/v1/accounts/deposit` → баланс увеличился
- [ ] `POST /api/v1/transfers` с `X-Idempotency-Key` → перевод прошёл
- [ ] Балансы обоих счетов обновлены корректно
- [ ] `POST /api/v1/accounts/{id}/cards` → карта с маской PAN
- [ ] `POST /api/v1/cards/{id}/block` → карта заблокирована
- [ ] `GET /api/v1/accounts/{id}/statement` → выписка со ссылкой
- [ ] `POST /api/v1/auth/logout` → 204

---

## 5. Если что-то не работает

| Симптом | Причина | Решение |
|---|---|---|
| `connection refused` | Сервисы не запущены | `./scripts/start.sh` |
| `401` на запросах с токеном | Токен не�ставлен или просрочен | Пересделать `/auth/login`, обновить `token` |
| `403 access denied` | Попытка чужого счёта | Убедитесь, что `account_id` принадлежит демо-пользователю |
| `422` на переводе | Недостаточно средств | Сначала пополните счёт через `/accounts/deposit` |
| `409` на создание счёта | У пользователя уже есть счёт в этой валюте | Используйте существующий `account_id` |
