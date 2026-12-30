-- OpsBay 0003_certificates (down)
-- Drops every object created by 0003_certificates.up.sql.

BEGIN;

DROP INDEX IF EXISTS idx_certificates_status;
DROP INDEX IF EXISTS idx_certificates_not_after;
DROP INDEX IF EXISTS idx_certificates_domain_id;
DROP TABLE IF EXISTS certificates;

COMMIT;
