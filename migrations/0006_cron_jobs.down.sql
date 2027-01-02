-- OpsBay 0006_cron_jobs (down)
-- Drops every object created by 0006_cron_jobs.up.sql.
--
-- cron_runs is dropped first: it carries the foreign key into cron_jobs, and
-- CASCADE also removes the indexes attached to either table.

BEGIN;

DROP INDEX IF EXISTS idx_cron_runs_status;
DROP INDEX IF EXISTS idx_cron_runs_started_at;
DROP INDEX IF EXISTS idx_cron_runs_job_id_started_at;
DROP TABLE IF EXISTS cron_runs CASCADE;

DROP INDEX IF EXISTS idx_cron_jobs_enabled;
DROP INDEX IF EXISTS cron_jobs_name_key;
DROP TABLE IF EXISTS cron_jobs CASCADE;

COMMIT;
