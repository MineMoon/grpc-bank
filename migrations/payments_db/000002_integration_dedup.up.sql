CREATE TABLE IF NOT EXISTS integration_processed_events (
    event_id TEXT PRIMARY KEY,
    processed_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_integration_processed_events_processed_at
    ON integration_processed_events(processed_at);
