DROP TRIGGER IF EXISTS audit_events_no_update ON audit_events;
DROP FUNCTION IF EXISTS audit_events_append_only();
ALTER TABLE audit_events DROP COLUMN IF EXISTS user_agent;
ALTER TABLE audit_events DROP COLUMN IF EXISTS actor;
