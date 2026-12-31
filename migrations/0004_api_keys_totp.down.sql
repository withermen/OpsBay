-- OpsBay 0004_api_keys_totp (down)
-- Drops every object created by 0004_api_keys_totp.up.sql, newest first.

BEGIN;

DROP INDEX IF EXISTS idx_audit_events_action;
DROP INDEX IF EXISTS idx_audit_events_actor;

DROP INDEX IF EXISTS idx_api_keys_created_at;
DROP INDEX IF EXISTS idx_api_keys_prefix;
DROP INDEX IF EXISTS idx_api_keys_user_id;
DROP TABLE IF EXISTS api_keys;

ALTER TABLE users DROP COLUMN IF EXISTS recovery_code_hashes;
ALTER TABLE users DROP COLUMN IF EXISTS totp_pending_secret;
ALTER TABLE users DROP COLUMN IF EXISTS totp_secret;
ALTER TABLE users DROP COLUMN IF EXISTS totp_enabled;

COMMIT;
