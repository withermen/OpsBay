-- OpsBay 0005_certificate_renewals (down)
-- Drops every object created by 0005_certificate_renewals.up.sql.

BEGIN;

DROP INDEX IF EXISTS idx_certificate_renewals_outcome;
DROP INDEX IF EXISTS idx_certificate_renewals_created_at;
DROP INDEX IF EXISTS idx_certificate_renewals_certificate_id;
DROP TABLE IF EXISTS certificate_renewals;

COMMIT;
