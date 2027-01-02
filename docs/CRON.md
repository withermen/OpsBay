# OpsBay Cron & Scheduled Tasks

OpsBay runs scheduled shell commands on the host. A job is a **5-field cron
schedule** plus the **command** to run; every execution produces exactly one row
in `cron_runs` (see `migrations/0006_cron_jobs.up.sql`) so the history of what
ran, when, and what it printed is always auditable.

Three pieces make this up:

- the **expression parser** (`internal/cron`, a dependency-free 5-field cron
  parser, validator and next-fire calculator),
- the **scheduler** (an in-process ticker that fires matching jobs), and
- the **executor** (`/bin/sh -c` with a per-job timeout and capped output).

See [`API_CONTRACT.md`](API_CONTRACT.md#cron--scheduled-tasks) for the condensed
endpoint table.

## Cron syntax

OpsBay implements standard **Vixie cron** 5-field syntax:

| Field | Position | Allowed values |
| --- | --- | --- |
| minute | 1 | `0-59` |
| hour | 2 | `0-23` |
| day of month | 3 | `1-31` |
| month | 4 | `1-12` or `JAN`-`DEC` |
| day of week | 5 | `0-6` or `SUN`-`SAT`; **`7` is also accepted as Sunday** |

Each field is a **comma-separated list** of items. An item is one of:

| Form | Meaning |
| --- | --- |
| `n` | a single value |
| `a-b` | an inclusive range (`a` must not be greater than `b`) |
| `*` | every value in the field's range |
| `*/n` | every `n`-th value across the whole range |
| `a-b/n` | every `n`-th value inside the range |
| `a/n` | from `a` to the field maximum, every `n` — `5/15` in the minute field means `5,20,35,50` |

Month and weekday names are **case-insensitive** (`jan`, `Jan`, `JAN` are the
same). Names may be used anywhere a number may be used, including inside ranges
and lists (`MON-FRI`, `JAN,MAR,DEC`).

### Day-of-month / day-of-week semantics

When **both** the day-of-month and the day-of-week fields are restricted
(neither is a bare `*`), a day matches if **either** field matches — the classic
cron rule. `0 0 1 * MON` therefore fires on the 1st of the month *and* on every
Monday. When at least one of the two fields is `*`, both must match (i.e. the
restricted one decides).

### Normalization

Every expression is stored **normalized**: ranges, steps and names are expanded
into explicit comma lists, and a field that covers its whole range is rendered
as `*`. `*/15 9-10 * * MON-FRI` is stored as
`0,15,30,45 9,10 * * 1,2,3,4,5`. The normalized form is what the API returns in
`schedule` and what `POST /api/v1/cron/validate` reports as `normalized`.

### Examples

| Expression | Meaning |
| --- | --- |
| `* * * * *` | every minute |
| `*/5 * * * *` | every 5 minutes |
| `0 * * * *` | at minute 0 of every hour |
| `0 3 * * *` | daily at 03:00 |
| `30 4 * * 1-5` | 04:30, Monday to Friday |
| `0 0 1 * *` | midnight on the first day of every month |
| `0 0 * * 7` / `0 0 * * SUN` | midnight every Sunday (`7` = Sunday) |
| `15 2 * JAN,JUL *` | 02:15 on every day of January and July |
| `0 9-17/2 * * MON-FRI` | 09:00, 11:00, 13:00, 15:00 and 17:00, weekdays |
| `*/10 8-18 * * *` | every 10 minutes between 08:00 and 18:59 |

Expressions that are well-formed but can never fire (`0 0 31 2 *` — 31 February)
are rejected: the parser searches at most **5 years** ahead for the next fire
time and reports an error instead of looping.

## Validation endpoint

The UI validates as the operator types; the same rules apply on create/update.

### `POST /api/v1/cron/validate`

Request: `{ "schedule": "*/5 * * * *" }`

200 →
```json
{
  "valid": true,
  "normalized": "0,5,10,15,20,25,30,35,40,45,50,55 * * * *",
  "error": "",
  "next_runs": ["2026-01-01T00:05:00Z", "2026-01-01T00:10:00Z"]
}
```

- `valid` is `false` for a malformed or unsatisfiable expression; `error` then
  carries the reason and `normalized` / `next_runs` are empty.
- `next_runs` holds up to **5** upcoming fire times, in UTC, computed from now.
- This endpoint never mutates anything and is open to any authenticated role.

## Job lifecycle

| Action | Endpoint | Auth |
| --- | --- | --- |
| list | `GET /api/v1/cron/jobs` | any authenticated |
| create | `POST /api/v1/cron/jobs` | `admin`, `operator` |
| read | `GET /api/v1/cron/jobs/{id}` | any authenticated |
| update | `PATCH /api/v1/cron/jobs/{id}` | `admin`, `operator` |
| delete | `DELETE /api/v1/cron/jobs/{id}` | `admin`, `operator` |
| run now | `POST /api/v1/cron/jobs/{id}/run` | `admin`, `operator` |

**Create** requires `name`, `schedule` and `command`. `description`,
`working_dir`, `timeout_seconds` (default **60**) and `enabled` (default `true`)
are optional. Job names are unique **case-insensitively** — a duplicate is
**409 `conflict`**. `created_by` records the authenticated username.

**Update** is a partial `PATCH`: only the fields present in the body change.
The merged job is re-validated as a whole, so a `PATCH` that changes `schedule`
to something invalid is rejected and the stored job is left untouched.
`updated_at` is bumped on every successful update.

**Enable / disable** is a `PATCH` with `{ "enabled": false }`. A disabled job
keeps its schedule, history and counters but is skipped by the scheduler and
reports `next_run_at: null`.

**Delete** removes the job **and its entire run history** — `cron_runs.job_id`
is a foreign key with `ON DELETE CASCADE`.

## Manual run-now

`POST /api/v1/cron/jobs/{id}/run` executes the job immediately, outside the
schedule, and returns the resulting run record. The run is recorded with
`trigger: "manual"` and `actor: <username>`.

- A job may be run manually **even when `enabled` is `false`** — disabling a job
  stops it from being *scheduled*, it does not make it unrunnable. This is how
  an operator tests a job before enabling it.
- The same timeout, output caps and counters apply as for a scheduled run.
- The response is the finished run, including `status`, `exit_code`, `stdout`
  and `stderr`. A non-zero exit code is **not** an HTTP error: the request
  succeeded, the job failed. Check `run.status`.

## Execution model

- The command is run through **`/bin/sh -c <command>`**, so shell syntax
  (`&&`, pipes, redirection, `$VAR`, globs) works. It is not an argv vector.
- When `working_dir` is non-empty, it is the process's working directory;
  otherwise the server's own working directory is used.
- Each run is bounded by the job's **`timeout_seconds`** (default **60**,
  maximum **3600**). On expiry the process group is killed and the run is
  recorded with `status: "timeout"`.
- **stdout and stderr are captured separately** and each is capped at
  `OPSBAY_CRON_MAX_OUTPUT_KB` (default **64 KiB**). If either stream hits the
  cap, `truncated` is set to `true` on the run so the UI can say the log is
  partial rather than silently showing a fragment.
- Run `status` is derived from the outcome:

  | `status` | Meaning |
  | --- | --- |
  | `success` | the command exited with code `0` |
  | `failed` | the command exited with a non-zero `exit_code` |
  | `timeout` | the command was killed after `timeout_seconds` |

- `duration_ms` is the wall-clock duration; `started_at` / `finished_at` bound
  the execution.
- After every run the job's denormalised counters are updated:
  `last_run_at`, `last_status`, `last_duration_ms`, `run_count` and (for
  `failed` / `timeout`) `fail_count`.

## Scheduler behaviour

The scheduler is an **in-process ticker** started by the server.

- It wakes every **`OPSBAY_CRON_TICK_SECONDS`** (default **30** seconds).
- On each tick it loads the **enabled** jobs, and fires every job whose schedule
  **matches the current minute**.
- Each job fires **at most once per matching minute**: the scheduler remembers
  the last minute a job fired, so a 30-second tick does not double-run a job and
  a restart within the same minute does not re-fire it.
- Runs are serialised per job — a job that is still executing is never
  overlapped by the next tick.
- Scheduled runs are recorded with `trigger: "schedule"` and
  `actor: "scheduler"`.
- **`OPSBAY_CRON_EXEC_ENABLED=false`** disables execution entirely: the ticker
  still runs but fires nothing. This is the safe default for a staging panel —
  the REST API, validation, job CRUD and manual `run` keep working.
- `next_run_at` on a job is **computed on read** from its schedule (and is
  `null` when the job is disabled); it is not stored.

| Variable | Default | Meaning |
| --- | --- | --- |
| `OPSBAY_CRON_EXEC_ENABLED` | `true` | Master switch for scheduled execution |
| `OPSBAY_CRON_TICK_SECONDS` | `30` | How often the scheduler wakes to look for due jobs |
| `OPSBAY_CRON_MAX_OUTPUT_KB` | `64` | Per-stream cap on captured stdout / stderr |

## Run history

`GET /api/v1/cron/runs?job_id=&status=&limit=&offset=` returns the execution
history, **newest first** (`started_at DESC`).

- `job_id` filters to one job; `status` filters to `success`, `failed` or
  `timeout`; `limit` / `offset` paginate (`limit` defaults to 50, max 500).
- `total` is the number of runs matching the **filters**, before `limit` and
  `offset` — the correct value for pagination.
- `GET /api/v1/cron/runs/{id}` returns one run, including its captured output.
- **Retention:** history is append-only and is never rewritten. Rows live until
  the job is deleted (which cascades) — there is no automatic pruning, so size
  the `limit` on the UI side and prune with SQL if a chatty job fills the table.
- Backed by `idx_cron_runs_job_id_started_at`, `idx_cron_runs_started_at` and
  `idx_cron_runs_status`.

## Audit events

Every mutation and every manual run writes an audit event:

| Action | Written when |
| --- | --- |
| `cron.job.create` | a job is created |
| `cron.job.update` | a job is patched (including enable/disable) |
| `cron.job.delete` | a job is deleted |
| `cron.job.run` | a job is run manually |
| `cron.job.enable` | a job is switched on |
| `cron.job.disable` | a job is switched off |

Scheduled executions are recorded in `cron_runs` with `actor: "scheduler"`
rather than as audit events, so a once-a-minute job does not flood the audit
log. Query them with `GET /api/v1/audit?action=cron.` (the `action` filter is a
prefix match).

## RBAC

| Role | Permissions |
| --- | --- |
| `admin` | full: create, update, enable/disable, delete, run now |
| `operator` | full: create, update, enable/disable, delete, run now |
| `viewer` | read-only: list jobs, read a job, list/read runs, validate, summary |

A `viewer` attempting any mutation receives **403 `forbidden`**. The same rules
apply to API keys: a key's effective role may be narrower than its owner's but
never wider.

## Security notes

- **Commands run as the OpsBay server user.** A cron job is arbitrary code
  execution on the host by design — treat `admin` / `operator` as equivalent to
  shell access and grant them accordingly.
- **Every mutation is audited** with the acting username, and every run records
  its `actor` and `trigger`.
- **Output is capped** at 64 KiB per stream, so a runaway job cannot exhaust
  memory or the database with its log.
- **Timeouts are mandatory**: no job can run unbounded, and the maximum is 3600
  seconds.
- **Control characters are rejected** in `name` and `command`, and job names are
  length-capped (120 characters) — commands are capped at 4096 characters.
- **`OPSBAY_CRON_EXEC_ENABLED=false`** is the kill switch for scheduled
  execution; use it on any environment that should not run host commands.

## Object shapes

The full `CronJob` and `CronRun` JSON shapes, with example payloads for every
endpoint, live in
[`API_CONTRACT.md`](API_CONTRACT.md#cron--scheduled-tasks). Two fields are worth
calling out here:

- `next_run_at` is **computed on read** from `schedule`; it is `null` for a
  disabled job and is never stored in the database.
- `last_status` is `""` for a job that has never run, otherwise `success`,
  `failed` or `timeout`.

Run rows are **append-only**: written once when the execution finishes and never
updated. `job_name` is denormalised so the history stays readable after the job
is renamed.
