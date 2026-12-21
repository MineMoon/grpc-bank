\set ON_ERROR_STOP on

DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = :'report_user') THEN
        EXECUTE format('CREATE ROLE %I LOGIN PASSWORD %L', :'report_user', :'report_password');
    ELSE
        EXECUTE format('ALTER ROLE %I WITH LOGIN PASSWORD %L', :'report_user', :'report_password');
    END IF;
END
$$;

GRANT USAGE ON SCHEMA public TO :"report_user";
GRANT SELECT ON ALL TABLES IN SCHEMA public TO :"report_user";
ALTER DEFAULT PRIVILEGES FOR ROLE :"postgres_user" IN SCHEMA public
    GRANT SELECT ON TABLES TO :"report_user";
