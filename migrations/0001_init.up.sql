-- OpsBay 0001_init (up)
-- Day-1 schema for the OpsBay control panel.
-- All primary keys are application-generated TEXT ids (e.g. "u_1", "d_1", "a_1")
-- except metric_samples, which is an append-only time series keyed by BIGSERIAL.

BEGIN;

-- ---------------------------------------------------------------------------
-- users
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS users (
    id            TEXT PRIMARY KEY,
    username      TEXT UNIQUE NOT NULL,
    email         TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'viewer'
                  CHECK (role IN ('admin', 'operator', 'viewer')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------------------
-- domains
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS domains (
    id            TEXT PRIMARY KEY,
    name          TEXT UNIQUE NOT NULL,
    document_root TEXT NOT NULL,
    php_version   TEXT NOT NULL DEFAULT '8.3',
    ssl_enabled   BOOLEAN NOT NULL DEFAULT false,
    status        TEXT NOT NULL DEFAULT 'active'
                  CHECK (status IN ('active', 'suspended', 'pending')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_domains_name ON domains (name);

-- ---------------------------------------------------------------------------
-- audit_events (append-only)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS audit_events (
    id         TEXT PRIMARY KEY,
    actor      TEXT NOT NULL,
    action     TEXT NOT NULL,
    target     TEXT NOT NULL DEFAULT '',
    ip         TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_audit_events_created_at
    ON audit_events (created_at DESC);

-- ---------------------------------------------------------------------------
-- sessions
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sessions (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions (user_id);

-- ---------------------------------------------------------------------------
-- metric_samples (append-only time series for /api/v1/metrics/history)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS metric_samples (
    id               BIGSERIAL PRIMARY KEY,
    cpu_percent      DOUBLE PRECISION NOT NULL,
    mem_used_bytes   BIGINT NOT NULL,
    mem_total_bytes  BIGINT NOT NULL,
    disk_used_bytes  BIGINT NOT NULL,
    disk_total_bytes BIGINT NOT NULL,
    net_rx_bytes     BIGINT NOT NULL,
    net_tx_bytes     BIGINT NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_metric_samples_created_at
    ON metric_samples (created_at DESC);

COMMIT;
