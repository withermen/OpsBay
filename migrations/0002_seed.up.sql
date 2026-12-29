-- OpsBay 0002_seed (up)
--
-- Seeds the default admin identity referenced by docs/API_CONTRACT.md:
--   username: admin
--   email:    admin@opsbay.local
--   role:     admin
--
-- IMPORTANT — PASSWORD HASHING LIVES IN GO, NOT IN SQL.
-- -------------------------------------------------------------------------
-- The password_hash below is a PLACEHOLDER and is NOT a usable credential.
-- PostgreSQL cannot compute Argon2id/bcrypt hashes, so the Go server is the
-- single source of truth for credentials: on startup it looks up the admin
-- user (OPSBAY_ADMIN_USERNAME, default "admin") and, if the stored hash is
-- missing or is this placeholder, it re-hashes OPSBAY_ADMIN_PASSWORD
-- (default "opsbay") with Argon2id (preferred) or bcrypt and writes the real
-- hash back to users.password_hash.
--
-- Consequently this seed is safe to apply before or after the server starts:
-- it only guarantees the row exists. The seed is idempotent via
-- ON CONFLICT DO NOTHING, so re-running it never clobbers a real hash.

BEGIN;

INSERT INTO users (id, username, email, password_hash, role)
VALUES (
    'u_1',
    'admin',
    'admin@opsbay.local',
    -- placeholder, replaced at runtime by the Go server (Argon2id/bcrypt)
    'PLACEHOLDER_NOT_A_HASH_seeded_by_go_server',
    'admin'
)
ON CONFLICT DO NOTHING;

COMMIT;
