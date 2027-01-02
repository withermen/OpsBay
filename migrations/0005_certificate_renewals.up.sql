-- OpsBay 0005_certificate_renewals (up)
-- Renewal history: one append-only row per renewal attempt, whether it was
-- started by the background scheduler, the REST API or a manual click.
--
-- Notes:
--   * ids are application-generated TEXT ids (e.g. "rn_9f2a1b7c3d4e5f60"), like
--     every other table in this schema.
--   * certificate_id is a real foreign key with ON DELETE CASCADE: renewal
--     history is meaningless once the certificate is gone, and deleting a
--     certificate must not leave orphan rows behind.
--   * common_name / source are denormalised copies of the certificate's values
--     at the time of the attempt. The history has to stay readable (and
--     truthful) after the certificate has been renewed in place or deleted.
--   * trigger records what started the attempt: the background scheduler, a
--     direct API call, or a manual action from the UI. ("trigger" is a
--     non-reserved keyword in PostgreSQL, so it needs no quoting.)
--   * outcome is the terminal state of the attempt. 'skipped' is a first-class
--     outcome, not an error: it is what an imported certificate (which OpsBay
--     can never re-issue) or a certificate outside the renewal window records.
--     Every certificate a sweep considers gets exactly one row.
--   * message is the human-readable result / failure detail, '' when there is
--     nothing to say.
--   * not_before / not_after are the validity dates of the *new* certificate on
--     success and NULL otherwise (a failed or skipped attempt issues nothing).
--   * days_added is the number of days the new certificate's not_after extends
--     beyond the previous one; 0 for failed and skipped attempts.
--   * actor is the username that triggered the attempt, or 'scheduler' for
--     background sweeps.
--   * created_at is when the attempt ran. Rows are never updated.

BEGIN;

-- ---------------------------------------------------------------------------
-- certificate_renewals
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS certificate_renewals (
    id             TEXT PRIMARY KEY,
    certificate_id TEXT NOT NULL REFERENCES certificates (id) ON DELETE CASCADE,
    common_name    TEXT NOT NULL DEFAULT '',
    source         TEXT NOT NULL DEFAULT ''
                   CHECK (source IN ('imported', 'self-signed', 'acme')),
    trigger        TEXT NOT NULL DEFAULT 'manual'
                   CHECK (trigger IN ('scheduler', 'manual', 'api')),
    outcome        TEXT NOT NULL
                   CHECK (outcome IN ('success', 'failed', 'skipped')),
    message        TEXT NOT NULL DEFAULT '',
    not_before     TIMESTAMPTZ,
    not_after      TIMESTAMPTZ,
    days_added     INTEGER NOT NULL DEFAULT 0,
    actor          TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- History for one certificate, newest first.
CREATE INDEX IF NOT EXISTS idx_certificate_renewals_certificate_id
    ON certificate_renewals (certificate_id);

-- Global feed: GET /api/v1/certificates/renewals?limit=&offset=
CREATE INDEX IF NOT EXISTS idx_certificate_renewals_created_at
    ON certificate_renewals (created_at DESC);

-- Filtering the history by result (success / failed / skipped).
CREATE INDEX IF NOT EXISTS idx_certificate_renewals_outcome
    ON certificate_renewals (outcome);

COMMIT;
