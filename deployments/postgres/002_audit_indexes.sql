CREATE INDEX IF NOT EXISTS idx_audit_events_ts ON audit_events (ts DESC);
CREATE INDEX IF NOT EXISTS idx_audit_events_client_ts ON audit_events (client_id, ts DESC);
CREATE INDEX IF NOT EXISTS idx_audit_events_request_id ON audit_events (request_id);
CREATE INDEX IF NOT EXISTS idx_audit_events_provider_model_ts ON audit_events (provider, model, ts DESC);
CREATE INDEX IF NOT EXISTS idx_audit_events_decision_ts ON audit_events (decision, ts DESC);
