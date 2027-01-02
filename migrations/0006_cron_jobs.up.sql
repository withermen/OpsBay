-- OpsBay 0006_cron_jobs (up)
-- Cron & scheduled tasks: job definitions plus an append-only execution history.
--
-- Notes:
--   * ids are application-generated TEXT ids (e.g. "cj_9f2a1b7c3d4e5f60" for a
--     job, "cr_9f2a1b7c3d4e5f60" for a run), like every other table in this
--     schema.
--   * schedule is the 5-field cron expression in its canonical (normalized)
--     form, e.g. "*/5 * * * *". It is validated by internal/cron before the row
--     is ever written; the column itself stays plain TEXT so a future parser
--     change never needs a data migration.
--   * command is executed with "/bin/sh -c" inside working_dir (when set), so
--     it is shell syntax, not an argv vector.
--   * timeout_seconds bounds a single execution; 0 is never stored (the service
--     substitutes the 60s default), and the service caps the value at 3600.
--   * last_run_at / last_status / last_duration_ms / run_count / fail_count are
--     denormalised execution state maintained by the service layer so the job
--     list renders without aggregating cron_runs on every read. last_run_at is
--     NULL until the job has run once, and last_status is '' in that state.
--     last_status is one of 'success', 'failed', 'timeout' (or '').
--   * cron_runs.job_id is a real foreign key with ON DELETE CASCADE: run history
--     is meaningless once the job is gone, and deleting a job must not leave
--     orphan rows behind.
--   * job_name is a denormalised copy of the job's name at the time of the run,
--     so the history stays readable (and truthful) after the job is renamed.
--   * trigger records what started the run: the background scheduler or a manual
--     "run now" from the API. ("trigger" is a non-reserved keyword in PostgreSQL,
--     so it needs no quoting.)
--   * status is the terminal state of the run: 'success' (exit code 0),
--     'failed' (non-zero exit code) or 'timeout' (the job was killed after
--     timeout_seconds).
--   * stdout / stderr hold the captured output of the run, each capped at
--     OPSBAY_CRON_MAX_OUTPUT_KB (64 KiB by default). truncated is TRUE when
--     either stream hit the cap, so the UI can say so instead of silently
--     showing a partial log.
--   * actor is the username that triggered the run, or 'scheduler' for
--     background ticks.
--   * Run rows are append-only: a row is written once, when the execution
--     finishes, and is never updated.

BEGIN;

-- ---------------------------------------------------------------------------
-- cron_jobs
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS cron_jobs (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    schedule        TEXT NOT NULL,
    command         TEXT NOT NULL,
    working_dir     TEXT NOT NULL DEFAULT '',
    timeout_seconds INTEGER NOT NULL DEFAULT 60,
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_run_at     TIMESTAMPTZ NULL,
    last_status     TEXT NOT NULL DEFAULT '',
    last_duration_ms BIGINT NOT NULL DEFAULT 0,
    run_count       INTEGER NOT NULL DEFAULT 0,
    fail_count      INTEGER NOT NULL DEFAULT 0
);

COMMENT ON TABLE cron_jobs IS
    'Scheduled task definitions: a 5-field cron schedule plus the shell command to run.';

-- Job names are unique case-insensitively, which is what makes a duplicate
-- POST /api/v1/cron/jobs a 409 conflict.
CREATE UNIQUE INDEX IF NOT EXISTS cron_jobs_name_key
    ON cron_jobs (lower(name));

-- The scheduler only ever looks at enabled jobs.
CREATE INDEX IF NOT EXISTS idx_cron_jobs_enabled
    ON cron_jobs (enabled);

-- ---------------------------------------------------------------------------
-- cron_runs
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS cron_runs (
    id          TEXT PRIMARY KEY,
    job_id      TEXT NOT NULL REFERENCES cron_jobs (id) ON DELETE CASCADE,
    job_name    TEXT NOT NULL DEFAULT '',
    trigger     TEXT NOT NULL DEFAULT 'schedule',
    status      TEXT NOT NULL DEFAULT 'success',
    exit_code   INTEGER NOT NULL DEFAULT 0,
    started_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    duration_ms BIGINT NOT NULL DEFAULT 0,
    stdout      TEXT NOT NULL DEFAULT '',
    stderr      TEXT NOT NULL DEFAULT '',
    truncated   BOOLEAN NOT NULL DEFAULT FALSE,
    actor       TEXT NOT NULL DEFAULT ''
);

COMMENT ON TABLE cron_runs IS
    'Append-only execution history for cron_jobs, including captured stdout/stderr.';

-- History for one job, newest first: GET /api/v1/cron/runs?job_id=&limit=&offset=
CREATE INDEX IF NOT EXISTS idx_cron_runs_job_id_started_at
    ON cron_runs (job_id, started_at DESC);

-- Global feed, newest first: GET /api/v1/cron/runs?limit=&offset=
CREATE INDEX IF NOT EXISTS idx_cron_runs_started_at
    ON cron_runs (started_at DESC);

-- Filtering the history by result (success / failed / timeout).
CREATE INDEX IF NOT EXISTS idx_cron_runs_status
    ON cron_runs (status);

COMMIT;
