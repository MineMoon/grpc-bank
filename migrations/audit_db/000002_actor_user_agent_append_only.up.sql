ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS actor TEXT NULL;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS user_agent TEXT NULL;

-- The application user must not be able to rewrite or erase an audit record.
-- A trigger enforces this even for superusers, which bypass SQL grants.
CREATE OR REPLACE FUNCTION audit_events_append_only()
RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append-only';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS audit_events_no_update ON audit_events;
CREATE TRIGGER audit_events_no_update
    BEFORE UPDATE OR DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_append_only();
