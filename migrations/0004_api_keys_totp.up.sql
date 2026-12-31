-- OpsBay 0004_api_keys_totp (up)
-- Long-lived API keys and TOTP two-factor authentication.
--
-- Notes:
--   * totp_secret is the active base32 shared secret; totp_pending_secret holds a
--     newly generated secret between /auth/2fa/setup and /auth/2fa/enable so a
--     half-finished enrolment never overwrites a working one.
--   * recovery_code_hashes is a newline-separated list of SHA-256 hex digests of
--     the 10 single-use recovery codes. A code is consumed by deleting its line,
--     so replay is impossible.
--   * api_keys.key_hash is the SHA-256 hex digest of the full secret and is
--     UNIQUE. The plaintext secret ("opsbay_ak_<40 hex chars>") is shown exactly
--     once, at creation time, and is never stored.
--   * api_keys.prefix is the first 16 characters of the secret, kept in clear so
--     the UI can identify a key without holding the secret.
--   * api_keys.role is the effective role of the key. It may narrow the owner's
--     role but can never exceed it; the service enforces that on creation.
--   * user_id is a real foreign key: deleting a user revokes their keys.
--   * expires_at / revoked_at are nullable; a key is active when both are NULL
--     or in the future.

BEGIN;

-- ---------------------------------------------------------------------------
-- users: TOTP two-factor authentication columns
-- ---------------------------------------------------------------------------
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_enabled BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_secret TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_pending_secret TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS recovery_code_hashes TEXT NOT NULL DEFAULT '';

-- ---------------------------------------------------------------------------
-- api_keys
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS api_keys (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    prefix     TEXT NOT NULL,
    key_hash   TEXT NOT NULL UNIQUE,
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    username   TEXT NOT NULL,
    role       TEXT NOT NULL CHECK (role IN ('admin', 'operator', 'viewer')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_api_keys_user_id
    ON api_keys (user_id);

CREATE INDEX IF NOT EXISTS idx_api_keys_prefix
    ON api_keys (prefix);

CREATE INDEX IF NOT EXISTS idx_api_keys_created_at
    ON api_keys (created_at DESC);

-- ---------------------------------------------------------------------------
-- audit_events: filtering indexes for GET /api/v1/audit?actor=&action=
-- ---------------------------------------------------------------------------
CREATE INDEX IF NOT EXISTS idx_audit_events_actor ON audit_events (actor);
CREATE INDEX IF NOT EXISTS idx_audit_events_action ON audit_events (action);

COMMIT;
