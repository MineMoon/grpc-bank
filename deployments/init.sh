#!/bin/sh
# Создаёт базы и роль только для чтения при первой инициализации тома pgdata.
set -eu

psql --username "$POSTGRES_USER" --dbname postgres --set ON_ERROR_STOP=1 \
	-c "CREATE DATABASE \"$ACCOUNTS_DB_NAME\"" \
	-c "CREATE DATABASE \"$PAYMENTS_DB_NAME\"" \
	-c "CREATE DATABASE \"$AUDIT_DB_NAME\""

# Report Service читает транзакции через роль с правом SELECT (локальная
# имитация read-only реплики). Права на будущие таблицы выдаются заранее.
report_user_sql=$(printf '%s' "$REPORT_DB_USER" | sed "s/'/''/g")
report_password_sql=$(printf '%s' "$REPORT_DB_PASSWORD" | sed "s/'/''/g")

psql --username "$POSTGRES_USER" --dbname "$PAYMENTS_DB_NAME" --set ON_ERROR_STOP=1 <<SQL
DO \$\$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '$report_user_sql') THEN
        EXECUTE format('CREATE ROLE %I LOGIN PASSWORD %L', '$report_user_sql', '$report_password_sql');
    END IF;
END
\$\$;

GRANT USAGE ON SCHEMA public TO "$REPORT_DB_USER";
ALTER DEFAULT PRIVILEGES FOR ROLE "$POSTGRES_USER" IN SCHEMA public
    GRANT SELECT ON TABLES TO "$REPORT_DB_USER";
SQL
