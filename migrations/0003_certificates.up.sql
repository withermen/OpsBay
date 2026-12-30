-- OpsBay 0003_certificates (up)
-- SSL/TLS certificate store: imported PEM bundles, OpsBay-issued self-signed
-- certificates (ECDSA P-256) and ACME HTTP-01 orders.
--
-- Notes:
--   * ids are application-generated TEXT ids (e.g. "c_1"), like every other table
--     in this schema.
--   * domain_id is deliberately NOT a foreign key: a certificate may be imported
--     or issued before (or without) a matching Domain row, and deleting a domain
--     must never cascade away its certificate.
--   * fingerprint is the SHA-256 hex digest of the DER-encoded leaf certificate.
--     It is UNIQUE, which is what makes a re-import a 409 conflict.
--   * key_pem holds the private key material and is never returned by the API.

BEGIN;

-- ---------------------------------------------------------------------------
-- certificates
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS certificates (
    id          TEXT PRIMARY KEY,
    domain_id   TEXT NOT NULL DEFAULT '',
    common_name TEXT NOT NULL,
    sans        TEXT[] NOT NULL DEFAULT '{}',
    issuer      TEXT NOT NULL DEFAULT '',
    serial      TEXT NOT NULL DEFAULT '',
    key_type    TEXT NOT NULL DEFAULT '',
    fingerprint TEXT NOT NULL UNIQUE,
    cert_pem    TEXT NOT NULL DEFAULT '',
    key_pem     TEXT NOT NULL DEFAULT '',
    not_before  TIMESTAMPTZ NOT NULL,
    not_after   TIMESTAMPTZ NOT NULL,
    status      TEXT NOT NULL DEFAULT 'valid'
                CHECK (status IN ('valid', 'expiring', 'expired', 'pending')),
    source      TEXT NOT NULL DEFAULT 'imported'
                CHECK (source IN ('imported', 'self-signed', 'acme')),
    auto_renew  BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_certificates_domain_id
    ON certificates (domain_id);

CREATE INDEX IF NOT EXISTS idx_certificates_not_after
    ON certificates (not_after);

CREATE INDEX IF NOT EXISTS idx_certificates_status
    ON certificates (status);

COMMIT;
