# OpsBay

**A modern, self-hosted web hosting & server control panel** — an open-source alternative to cPanel / Plesk / 1Panel / CyberPanel.

Built as a single Go binary that serves both the REST API and the React control panel UI on one port (`2082`).

```
┌──────────────────────────────────────────────────────────────┐
│  OpsBay  (single binary on 0.0.0.0:2082)                     │
│                                                              │
│  /            → React + TS + Vite SPA (web/dist)             │
│  /api/v1/*    → REST API (auth, domains, vhost generator,    │
│                 metrics, audit, users, processes, files)     │
│  /api/v1/ws/metrics → live telemetry WebSocket stream        │
│  /health      → liveness/readiness probe                     │
│                                                              │
│  internal/api        HTTP handlers, middleware, RBAC, WS hub │
│  internal/service    business logic + audit trail            │
│  internal/repository Store interface                        │
│                      ├── memory.go    (in-memory, default)   │
│                      └── postgres.go  (pgx pool)             │
│  internal/auth       Argon2id hashing + HS256 JWT sessions   │
│  internal/sysagent   /proc telemetry (CPU, mem, disk, net)   │
│                      + process explorer collector            │
│  internal/certs      X.509 PEM parsing, self-signed issuance │
│  internal/files      jailed file manager + archive handling │
│  internal/domain     entities + validation rules             │
│  internal/config     env-driven configuration                │
└──────────────────────────────────────────────────────────────┘
```

## Features

- **Cron & scheduled tasks** — store 5-field cron jobs, validate expressions with a live
  next-run preview, run jobs on demand, and inspect execution history with captured
  stdout/stderr (capped at 64 KiB per stream). An in-process scheduler fires due jobs once
  per matching minute; `OPSBAY_CRON_EXEC_ENABLED=false` puts it in read-only mode. See
  [`docs/CRON.md`](docs/CRON.md).
- **SSL / TLS certificate manager** — import PEM bundles, issue self-signed certificates
  (real ECDSA P-256 via `crypto/x509`), track expiry with derived `valid` / `expiring` /
  `expired` status, renew self-signed certs, and register ACME HTTP-01 challenges served
  publicly at `/.well-known/acme-challenge/{token}`. Private keys are never returned by
  the API. See [`docs/CERTIFICATES.md`](docs/CERTIFICATES.md).
- **File manager** — browse, upload, download, edit, rename, chmod, compress and extract
  files under a single jailed root (`OPSBAY_FILES_ROOT`). Paths are relative to the root and
  anything that escapes it — `..`, absolute paths, NUL bytes or symlinks pointing outside —
  is refused; archive extraction rejects zip-slip / tar path-traversal entries. `viewer` is
  read-only and every mutation is audited. See [`docs/FILES.md`](docs/FILES.md).
- **Web server config generator** — renders Nginx or Caddy virtual-host configs from a
  domain record (`GET /api/v1/domains/{id}/vhost`), with a structural validator and a
  safe reload hook (`GET /api/v1/webserver/status`). Dry-run by default: OpsBay never
  writes to or reloads a real web server unless `OPSBAY_WEBSERVER_RELOAD_ENABLED=true`.
  See [`docs/VHOST_TEMPLATES.md`](docs/VHOST_TEMPLATES.md).
- Domain management with hostname / document-root / PHP-version validation.
- Live host telemetry (CPU, memory, disk, network) over a WebSocket stream.
- `/proc`-backed process explorer with sorting and filtering.
- RBAC (`admin` / `operator` / `viewer`), JWT sessions with real revocation, audit trail.
- Dual repository layer: PostgreSQL or an in-memory store for previews and CI.

## Quick start

```bash
# 1. Build the frontend
npm --prefix web install
npm --prefix web run build

# 2. Run the server (in-memory store, no database required)
go run ./cmd/opsbay
# → http://127.0.0.1:2082

# Or build the binary
go build -o /tmp/opsbay ./cmd/opsbay && PORT=2082 /tmp/opsbay
```

Default credentials: **`admin` / `opsbay`** (override with `OPSBAY_ADMIN_USERNAME` / `OPSBAY_ADMIN_PASSWORD`).

### Preview helper

```bash
./scripts/restart-preview.sh   # builds backend + frontend, restarts on :2082, waits for /health
```

### With PostgreSQL

```bash
cp .env.example .env
docker compose up -d postgres
psql "$DATABASE_URL" -f migrations/0001_init.up.sql
DATABASE_URL="$DATABASE_URL" go run ./cmd/opsbay
```

When `DATABASE_URL` is unset (or unreachable) OpsBay transparently falls back to the in-memory
store so the panel always boots — useful for previews, CI and tests.

## Configuration

| Env var | Default | Purpose |
| --- | --- | --- |
| `PORT` | `2082` | HTTP listen port |
| `HOST` | `0.0.0.0` | HTTP bind address |
| `DATABASE_URL` | *(empty → in-memory)* | PostgreSQL DSN |
| `OPSBAY_JWT_SECRET` | dev value | HMAC secret for session tokens |
| `OPSBAY_TOKEN_TTL_HOURS` | `24` | Session token lifetime |
| `OPSBAY_ADMIN_USERNAME` | `admin` | Seeded admin username |
| `OPSBAY_ADMIN_PASSWORD` | `opsbay` | Seeded admin password |
| `OPSBAY_WEB_DIR` | `web/dist` | Built frontend directory |
| `OPSBAY_METRICS_INTERVAL_SECONDS` | `5` | Telemetry sampling interval |
| `OPSBAY_WEBSERVER_RELOAD_ENABLED` | `false` | Allow writing vhost configs and reloading the real web server. Off = dry-run only |
| `OPSBAY_NGINX_BIN` | `nginx` | Nginx binary name or absolute path |
| `OPSBAY_CADDY_BIN` | `caddy` | Caddy binary name or absolute path |
| `OPSBAY_NGINX_SITES_DIR` | `/etc/nginx/conf.d` | Nginx vhost drop-in directory |
| `OPSBAY_CADDY_SITES_DIR` | `/etc/caddy/sites` | Caddy site directory |
| `OPSBAY_FILES_ROOT` | `/tmp/opsbay-data/files` | File-manager root. Every `/api/v1/files*` path is resolved inside it; anything that escapes is refused |

## API

See [`docs/API_CONTRACT.md`](docs/API_CONTRACT.md). Summary:

| Method | Path | Role |
| --- | --- | --- |
| `GET` | `/health` | public |
| `POST` | `/api/v1/auth/login` | public |
| `POST` | `/api/v1/auth/logout` | public |
| `GET` | `/api/v1/auth/me` | any authenticated |
| `GET` | `/api/v1/overview` | any authenticated |
| `GET` | `/api/v1/metrics/current`, `/api/v1/metrics/history` | any authenticated |
| `GET` | `/api/v1/ws/metrics` (WebSocket, `?token=`) | any authenticated |
| `GET` | `/api/v1/processes` (process explorer) | any authenticated |
| `GET` | `/api/v1/domains`, `/api/v1/domains/{id}` | any authenticated |
| `GET` | `/api/v1/domains/{id}/vhost` (nginx/caddy config generator) | any authenticated |
| `POST` | `/api/v1/domains/{id}/vhost/apply` (install + reload, dry-run by default) | `admin`, `operator` |
| `GET` | `/api/v1/webserver/status` | any authenticated |
| `GET` | `/api/v1/certificates`, `/api/v1/certificates/summary`, `/api/v1/certificates/{id}` | any authenticated |
| `POST` | `/api/v1/certificates` (import PEM), `/api/v1/certificates/self-signed` | `admin`, `operator` |
| `POST` | `/api/v1/certificates/{id}/renew`, `/api/v1/certificates/{id}/challenge` | `admin`, `operator` |
| `DELETE` | `/api/v1/certificates/{id}` | `admin`, `operator` |
| `GET` | `/.well-known/acme-challenge/{token}` (ACME HTTP-01 responder) | public |
| `GET` | `/api/v1/files`, `/api/v1/files/stat`, `/api/v1/files/content` | any authenticated |
| `GET` | `/api/v1/files/download`, `/api/v1/files/usage` | any authenticated |
| `PUT` | `/api/v1/files/content` (write text file) | `admin`, `operator` |
| `POST` | `/api/v1/files/mkdir`, `/api/v1/files/rename`, `/api/v1/files/chmod` | `admin`, `operator` |
| `POST` | `/api/v1/files/upload`, `/api/v1/files/compress`, `/api/v1/files/extract` | `admin`, `operator` |
| `DELETE` | `/api/v1/files?path=&recursive=1` | `admin`, `operator` |
| `POST`/`PATCH`/`DELETE` | `/api/v1/domains[/{id}]` | `admin`, `operator` |
| `GET` | `/api/v1/audit` | any authenticated |
| `GET`/`POST` | `/api/v1/users` | `admin` only |

Auth: `Authorization: Bearer <jwt>` (an `opsbay_session` HttpOnly cookie is also accepted).

## RBAC

| Role | Capabilities |
| --- | --- |
| `admin` | everything, including user management |
| `operator` | read everything, create/update/delete domains |
| `viewer` | read-only |

## Security posture

- Argon2id password hashing (64 MiB, t=1, p=4) with per-password salts and constant-time verification.
- HS256 JWT session tokens with server-side session records → real revocation on logout.
- Role checks enforced server-side via middleware on every mutating route.
- Strict JSON decoding (`DisallowUnknownFields`, 1 MiB body cap).
- Input validation: hostname regex, absolute + traversal-free document roots, PHP version, roles.
- File-manager paths are resolved inside a single root jail (`OPSBAY_FILES_ROOT`): `..`, NUL
  bytes, absolute paths and symlinks that escape the root are rejected, archive entries are
  validated before extraction (no zip-slip), and reads / writes / uploads are size-capped.
- Security headers (`nosniff`, `X-Frame-Options: DENY`, referrer policy, permissions policy).
- No shell interpolation anywhere; the system agent reads `/proc` and `/sys` directly.
- Generated web server configs are validated before rendering (domain, document root,
  aliases, proxy URL, body size) and rejected if they contain config-injection
  characters; reload is dry-run unless explicitly enabled.
- Audit trail for logins, failures, domain and user mutations.

## Development

```bash
go vet ./...                 # static analysis
go test ./...                # unit + HTTP integration tests
npm --prefix web run build   # typecheck + production bundle
make preview                 # rebuild & restart on :2082
```

## Roadmap

Day 1 ships the platform core: Go API server, layered architecture, dual repository layer
(PostgreSQL + in-memory), RBAC/JWT auth, audit log, live host telemetry, a live WebSocket
telemetry stream with real-time dashboard charts, a `/proc`-backed process explorer and the
React control panel.

The Nginx/Caddy vhost generator landed next: `GET /api/v1/domains/{id}/vhost` renders a
validated virtual-host config and `GET /api/v1/webserver/status` reports what OpsBay can
see on the host.

The certificate manager landed next: `GET /api/v1/certificates` lists imported,
self-signed and ACME certificates with expiry monitoring, and
`GET /.well-known/acme-challenge/{token}` answers HTTP-01 validation requests.

The file manager landed next: `/api/v1/files*` browses, uploads, downloads, edits,
renames, chmods, compresses and extracts files under a single jailed root, with a
`/files` page in the control panel.

Remaining milestones: ACME account/order automation, database manager,
cron manager, firewall manager, backups, Docker app store, DNS zone editor and 2FA.
