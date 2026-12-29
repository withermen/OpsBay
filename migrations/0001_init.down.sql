-- OpsBay 0001_init (down)
-- Drops every object created by 0001_init.up.sql, in reverse dependency order.

BEGIN;

DROP INDEX IF EXISTS idx_metric_samples_created_at;
DROP TABLE IF EXISTS metric_samples;

DROP INDEX IF EXISTS idx_sessions_user_id;
DROP TABLE IF EXISTS sessions;

DROP INDEX IF EXISTS idx_audit_events_created_at;
DROP TABLE IF EXISTS audit_events;

DROP INDEX IF EXISTS idx_domains_name;
DROP TABLE IF EXISTS domains;

DROP TABLE IF EXISTS users;

COMMIT;
