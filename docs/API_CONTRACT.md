# OpsBay API Contract (v1) — Day 1

Base URL: `http://127.0.0.1:2082`
API prefix: `/api/v1`
Auth: `Authorization: Bearer <token>` (also accepted: cookie `opsbay_session`).

All JSON. Errors: `{"error":{"code":"string","message":"string"}}` with proper HTTP status.

## Endpoint index

| Method | Path | Auth |
| --- | --- | --- |
| `GET` | `/health` | public |
| `POST` | `/api/v1/auth/login` | public |
| `POST` | `/api/v1/auth/logout` | public |
| `GET` | `/api/v1/auth/me` | any authenticated |
| `GET` | `/api/v1/overview` | any authenticated |
| `GET` | `/api/v1/metrics/current`, `/api/v1/metrics/history` | any authenticated |
| `GET` | `/api/v1/ws/metrics` (WebSocket, `?token=`) | any authenticated |
| `GET` | `/api/v1/processes` | any authenticated |
| `GET` | `/api/v1/domains`, `/api/v1/domains/{id}` | any authenticated |
| `POST`/`PATCH`/`DELETE` | `/api/v1/domains[/{id}]` | `admin`, `operator` |
| `GET` | `/api/v1/domains/{id}/vhost` (web server config generator) | any authenticated |
| `POST` | `/api/v1/domains/{id}/vhost/apply` (install + reload, dry-run by default) | `admin`, `operator` |
| `GET` | `/api/v1/webserver/status` | any authenticated |
| `GET` | `/api/v1/files`, `/api/v1/files/stat`, `/api/v1/files/content` | any authenticated |
| `GET` | `/api/v1/files/download`, `/api/v1/files/usage` | any authenticated |
| `PUT` | `/api/v1/files/content` (write text file) | `admin`, `operator` |
| `POST` | `/api/v1/files/mkdir`, `/api/v1/files/rename`, `/api/v1/files/chmod` | `admin`, `operator` |
| `POST` | `/api/v1/files/upload`, `/api/v1/files/compress`, `/api/v1/files/extract` | `admin`, `operator` |
| `DELETE` | `/api/v1/files?path=&recursive=1` | `admin`, `operator` |
| `GET` | `/api/v1/audit` (`?limit=&offset=&actor=&action=&q=`) | any authenticated |
| `GET`/`POST` | `/api/v1/users` | `admin` only |
| `GET` | `/api/v1/auth/2fa` | any authenticated |
| `POST` | `/api/v1/auth/2fa/setup`, `/api/v1/auth/2fa/enable`, `/api/v1/auth/2fa/disable` | any authenticated |
| `GET` | `/api/v1/api-keys` | any authenticated |
| `POST` | `/api/v1/api-keys` | any authenticated |
| `DELETE` | `/api/v1/api-keys/{id}` | key owner or `admin` |

## Public

### `GET /health`
200 →
```json
{ "status": "ok", "service": "opsbay", "version": "0.1.0", "time": "2025-01-01T00:00:00Z" }
```

### `POST /api/v1/auth/login`
Request: `{ "username": "admin", "password": "opsbay" }`
200 →
```json
{
  "token": "<jwt>",
  "expires_at": "2025-01-02T00:00:00Z",
  "user": { "id": "u_1", "username": "admin", "email": "admin@opsbay.local", "role": "admin" }
}
```
401 on bad credentials. Default seeded admin: `admin` / `opsbay` (role `admin`).

### `POST /api/v1/auth/logout`
200 → `{ "ok": true }`

## Authenticated

### `GET /api/v1/auth/me`
200 → `{ "user": { "id": "u_1", "username": "admin", "email": "admin@opsbay.local", "role": "admin" } }`

### `GET /api/v1/overview`
200 →
```json
{
  "host": {
    "hostname": "opsbay-node-1",
    "os": "linux",
    "kernel": "6.x",
    "uptime_seconds": 12345,
    "load_avg": [0.12, 0.34, 0.56]
  },
  "metrics": {
    "cpu_percent": 12.5,
    "mem_used_bytes": 123456,
    "mem_total_bytes": 987654,
    "disk_used_bytes": 123456,
    "disk_total_bytes": 987654,
    "net_rx_bytes": 1000,
    "net_tx_bytes": 2000,
    "timestamp": "2025-01-01T00:00:00Z"
  },
  "counts": { "domains": 2, "users": 1, "audit_events": 5 },
  "recent_audit": [ { "id": "a_1", "actor": "admin", "action": "domain.create", "target": "example.com", "ip": "127.0.0.1", "created_at": "2025-01-01T00:00:00Z" } ]
}
```

### `GET /api/v1/metrics/current`
200 → the `metrics` object above.

### `GET /api/v1/metrics/history?points=60`
200 → `{ "items": [ { ...metrics... } ] }`

### `GET /api/v1/ws/metrics` (WebSocket, live telemetry)
Auth: `?token=<jwt>` query parameter (browsers cannot set headers on WebSocket
handshakes). `Authorization: Bearer` and the `opsbay_session` cookie also work.
Invalid/missing token → HTTP 401 before the upgrade.

Server → client JSON frames:
```json
{ "type": "snapshot", "data": { "host": HostInfo, "metrics": Metrics, "history": [Metrics] } }
{ "type": "metrics",  "data": Metrics }
{ "type": "pong" }
```
- `snapshot` is sent immediately after the handshake; `history` holds up to 60
  most recent samples, oldest first.
- `metrics` is pushed on every sampler tick (default every 5s).
- Client may send `{ "type": "ping" }` and receives `{ "type": "pong" }`.
- Server also sends RFC 6455 ping frames every 25s; a client that stops
  responding is dropped after 60s. Slow consumers skip samples (never block).
- `/health` reports `ws_clients`: the number of live subscribers.

## Process explorer

### `GET /api/v1/processes?limit=100&sort=cpu|mem|pid|name&q=<substr>&state=R|S|D|Z|T`
Reads the host `/proc` table. 200 →
```json
{
  "items": [
    {
      "pid": 1234, "ppid": 1, "name": "nginx", "user": "www-data", "state": "S",
      "threads": 4, "cpu_percent": 0.5, "mem_percent": 1.2,
      "rss_bytes": 20480000, "vsz_bytes": 300000000,
      "started_at": "2025-01-01T00:00:00Z", "cmdline": "nginx: worker process"
    }
  ],
  "total": 231,
  "host": HostInfo
}
```
- `total` is the number of processes matching the filters before `limit` is applied.
- `sort` defaults to `cpu` (descending); `mem` sorts by RSS descending, `pid`
  and `name` ascend. Unknown sort values fall back to `cpu`.
- `q` is a case-insensitive substring match against name and cmdline.
- `state` filters on the single-letter Linux process state.
- `cpu_percent` is a delta between consecutive listings (first call falls back to
  the process lifetime average, like `top`).

## Domains

Domain object:
```json
{
  "id": "d_1",
  "name": "example.com",
  "document_root": "/var/www/example.com",
  "php_version": "8.3",
  "ssl_enabled": true,
  "status": "active",
  "created_at": "2025-01-01T00:00:00Z",
  "updated_at": "2025-01-01T00:00:00Z"
}
```

- `GET /api/v1/domains` → `{ "items": [Domain], "total": 1 }`
- `POST /api/v1/domains` body `{ "name": "example.com", "document_root": "/var/www/example.com", "php_version": "8.3", "ssl_enabled": false }` → 201 `{ "domain": Domain }`
  - Validation: `name` valid hostname, `document_root` absolute path with no `..`. 409 on duplicate.
- `GET /api/v1/domains/{id}` → `{ "domain": Domain }`
- `PATCH /api/v1/domains/{id}` body any subset → 200 `{ "domain": Domain }`
- `DELETE /api/v1/domains/{id}` → 200 `{ "ok": true }`

## Users (admin only)

User object: `{ "id", "username", "email", "role", "created_at" }`

- `GET /api/v1/users` → `{ "items": [User], "total": 1 }`
- `POST /api/v1/users` body `{ "username", "email", "password", "role" }` → 201 `{ "user": User }`

## Audit log

- `GET /api/v1/audit?limit=50` → `{ "items": [AuditEvent], "total": 5 }`
  AuditEvent: `{ "id", "actor", "action", "target", "ip", "created_at" }`

The endpoint also supports `offset`, `actor`, `action` and `q` filtering and
returns the pagination envelope `{ "items", "total", "limit", "offset" }` — see
[Audit log (filtered)](#audit-log-filtered).

## Web server config generator

Renders an Nginx or Caddy virtual-host config from a stored `Domain` record, validates
the result structurally, and exposes a safe reload hook. Generation is always
side-effect free: OpsBay never writes to or reloads a real web server unless
`OPSBAY_WEBSERVER_RELOAD_ENABLED=true` (default `false` = dry-run only).

Both endpoints require authentication; any role (`admin`, `operator`, `viewer`) may call them.

### `GET /api/v1/domains/{id}/vhost`

Query params (all optional):

| Param | Values | Default | Meaning |
| --- | --- | --- | --- |
| `server` | `nginx` \| `caddy` | `nginx` | Template engine to render with |
| `https` | `1`/`true` \| `0`/`false` | derived from the domain's `ssl_enabled` flag | Force (or suppress) the TLS server block |
| `proxy` | upstream URL, e.g. `http://127.0.0.1:3000` | *(none)* | Render a reverse-proxy site instead of a PHP/static site. Must match `http(s)://host[:port]` |
| `aliases` | comma-separated extra hostnames, e.g. `www.example.com,example.net` | *(none)* | Additional `server_name` entries. Each validated as a DNS name, max 20 |
| `body_size` | max request body size, e.g. `32m` | `32m` | Pattern `^[0-9]{1,6}[kKmMgG]?$` |

200 →
```json
{
  "domain_id": "d_ab12cd34ef56ab78",
  "domain": "example.com",
  "server": "nginx",
  "filename": "example.com.conf",
  "config": "# OpsBay generated vhost ...\nserver {\n ... \n}\n",
  "warnings": ["PHP is not enabled for this domain; rendering a static site block."],
  "validation": { "ok": true, "issues": [] },
  "generated_at": "2026-01-01T00:00:00Z"
}
```

- `filename` is the suggested file name for the rendered config (e.g. `example.com.conf`).
- `warnings` is a list of human-readable notes; it is empty when nothing is worth flagging.
- `validation` is the result of a structural check of the generated text.
  `validation.issues` items are `{ "severity": "error" | "warn", "line": 0, "message": "..." }`
  and `validation.ok` is `true` when no `error`-severity issue was found.
- `generated_at` is the RFC 3339 timestamp of the render.

Errors:
- 400 `invalid_input` — bad `server` name, malformed `proxy` URL, invalid `aliases`
  entry (or more than 20), or a `body_size` that does not match the pattern.
- 404 `not_found` — unknown domain id.
- 401 `unauthorized` — missing/invalid session.

### `POST /api/v1/domains/{id}/vhost/apply` (admin | operator)

Installs the rendered config into the engine's sites directory, runs the engine's
own config test (`nginx -t` / `caddy validate`) and reloads it.

Accepts the same query parameters as the preview endpoint (`server`, `https`,
`proxy`, `aliases`, `body_size`). No request body.

**Guarded by default.** Unless `OPSBAY_WEBSERVER_RELOAD_ENABLED=true` the endpoint
refuses with `409 reload_disabled` and touches nothing on the host.

200 →
```json
{
  "filename": "example.com.conf",
  "result": {
    "server": "nginx",
    "path": "/etc/nginx/conf.d/example.com.conf",
    "written": true,
    "tested": true,
    "reloaded": true,
    "output": "nginx: configuration file /etc/nginx/nginx.conf test is successful",
    "applied_at": "2026-01-01T00:00:00Z"
  }
}
```

Safety behaviour:
- The config is written atomically (temp file + `fsync` + `rename`, mode `0644`).
- Subprocesses are invoked with argument arrays and a 10s timeout — never a shell.
- If the engine's config test fails the newly written file is **removed again**
  (rollback) and the call returns `422 invalid_config`.
- A config that fails OpsBay's own structural validator is never written.

Errors: `409 reload_disabled`, `412 server_unavailable` (binary not on PATH),
`422 invalid_config` (structural check or engine config test failed),
`400 invalid_input`, `404 not_found`, `403 forbidden` (viewer role).
Success is recorded in the audit log as `vhost.apply`.

### `GET /api/v1/webserver/status`

Reports which web servers OpsBay can see on this host and whether real reloads are enabled.

200 →
```json
{
  "reload_enabled": false,
  "servers": [
    { "name": "nginx", "available": false, "path": "", "version": "", "config_dir": "/etc/nginx/conf.d" },
    { "name": "caddy", "available": false, "path": "", "version": "", "config_dir": "/etc/caddy/sites" }
  ]
}
```

- `available` is `true` when the binary is found on `PATH` (or via the
  `OPSBAY_NGINX_BIN` / `OPSBAY_CADDY_BIN` env override).
- `path` is the resolved binary path, empty when not available.
- `version` is the first line of `<bin> version`, empty when not available.
- `config_dir` is the directory OpsBay would drop generated configs into.
- `reload_enabled` reflects `OPSBAY_WEBSERVER_RELOAD_ENABLED` (default `false` =
  dry-run only).

Errors: 401 `unauthorized`.

### Web server environment variables

| Env var | Default | Purpose |
| --- | --- | --- |
| `OPSBAY_WEBSERVER_RELOAD_ENABLED` | `false` | Allow OpsBay to write config files and reload the real web server. Off = dry-run only |
| `OPSBAY_NGINX_BIN` | `nginx` | Nginx binary name or absolute path |
| `OPSBAY_CADDY_BIN` | `caddy` | Caddy binary name or absolute path |
| `OPSBAY_NGINX_SITES_DIR` | `/etc/nginx/conf.d` | Nginx vhost drop-in directory |
| `OPSBAY_CADDY_SITES_DIR` | `/etc/caddy/sites` | Caddy site directory |

See [`VHOST_TEMPLATES.md`](VHOST_TEMPLATES.md) for what the generated templates contain.

## Frontend routing (client-side)
- `/login`, `/` (dashboard, live WebSocket telemetry), `/domains`, `/files`, `/processes`, `/audit`, `/users`, `/settings`
- Login screen posts to `/api/v1/auth/login`, stores token in `localStorage` key `opsbay_token`, sends `Authorization: Bearer`.
- Unauthenticated users hitting protected routes are redirected to `/login`.
- Branding: **OpsBay** (dark-first engineering UI, light theme toggle, accent `#3b82f6`).

## Certificates (SSL/TLS)

The certificate store holds imported PEM certificates, OpsBay-issued self-signed
certificates (ECDSA P-256) and ACME HTTP-01 orders. Reads are open to any
authenticated role; every mutation requires `admin` or `operator`.

| Method | Path | Auth |
| --- | --- | --- |
| `GET` | `/api/v1/certificates?status=&domain_id=` | any authenticated |
| `GET` | `/api/v1/certificates/summary` | any authenticated |
| `GET` | `/api/v1/certificates/{id}` | any authenticated |
| `POST` | `/api/v1/certificates` (import PEM) | `admin`, `operator` |
| `POST` | `/api/v1/certificates/self-signed` | `admin`, `operator` |
| `POST` | `/api/v1/certificates/{id}/renew` | `admin`, `operator` |
| `POST` | `/api/v1/certificates/{id}/challenge` | `admin`, `operator` |
| `DELETE` | `/api/v1/certificates/{id}` | `admin`, `operator` |
| `GET` | `/.well-known/acme-challenge/{token}` (ACME HTTP-01 responder) | public |

Certificate object:
```json
{
  "id": "cert_9f2a1b7c3d4e5f60",
  "domain_id": "d_ab12cd34ef56ab78",
  "common_name": "example.com",
  "sans": ["example.com", "www.example.com"],
  "issuer": "example.com",
  "serial": "1a2b3c4d5e6f7081",
  "key_type": "ECDSA P-256",
  "fingerprint": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
  "not_before": "2026-01-01T00:00:00Z",
  "not_after": "2026-04-01T00:00:00Z",
  "status": "valid",
  "source": "self-signed",
  "auto_renew": true,
  "created_at": "2026-01-01T00:00:00Z",
  "updated_at": "2026-01-01T00:00:00Z",
  "days_left": 90
}
```

- `GET /api/v1/certificates?status=&domain_id=` → `{ "items": [Certificate], "total": 1 }`
- `GET /api/v1/certificates/summary` → `{ "total", "valid", "expiring", "expired", "pending", "challenges", "next_expiry" }`
- `GET /api/v1/certificates/{id}` → `{ "certificate": Certificate }`
- `POST /api/v1/certificates` body `{ "domain_id", "common_name", "sans", "cert_pem", "key_pem", "auto_renew" }` → 201 `{ "certificate": Certificate }`
  - 409 `conflict` on duplicate `fingerprint`; 422 `unprocessable_certificate` when the PEM cannot be parsed or the key does not match the certificate.
- `POST /api/v1/certificates/self-signed` body `{ "domain_id", "common_name", "sans", "days" }` → 201 `{ "certificate": Certificate, "cert_pem": "..." }`
- `POST /api/v1/certificates/{id}/renew` → 200 `{ "certificate": Certificate, "cert_pem": "..." }`
  - 409 `renew_unsupported` for `source: "imported"`; 409 `acme_not_configured` for `source: "acme"`.
- `POST /api/v1/certificates/{id}/challenge` → 200 `{ "certificate_id", "token", "key_authorization", "path", "expires_at" }`
- `DELETE /api/v1/certificates/{id}` → 200 `{ "ok": true }`
- `GET /.well-known/acme-challenge/{token}` (public) → 200 `text/plain` key authorization, 404 when the token is unknown or expired.

Status rules: `expired` when `not_after` is in the past, `expiring` when fewer than
30 days remain, otherwise `valid`; `pending` while an ACME order is outstanding.

Notes: the private key is never returned by the API; `fingerprint` is the SHA-256
of the DER-encoded leaf certificate; SANs are lowercase, deduplicated and always
include the common name; `domain_id` is not a foreign key.

Audit actions: `certificate.import`, `certificate.self_signed`,
`certificate.renew`, `certificate.delete`, `certificate.challenge`.

See [`CERTIFICATES.md`](CERTIFICATES.md) for the full reference.

## File Manager

A jailed view of one directory tree on the host, rooted at `OPSBAY_FILES_ROOT`
(default `/tmp/opsbay-data/files`). All paths are **relative to the root**
(`""` = root); OpsBay refuses any path that escapes the root, including via
symlinks. Reads are open to any authenticated role; every mutation requires
`admin` or `operator`.

| Method | Path | Auth |
| --- | --- | --- |
| `GET` | `/api/v1/files?path=&hidden=1` | any authenticated |
| `GET` | `/api/v1/files/stat?path=` | any authenticated |
| `GET` | `/api/v1/files/content?path=` | any authenticated |
| `GET` | `/api/v1/files/download?path=` | any authenticated |
| `GET` | `/api/v1/files/usage?path=` | any authenticated |
| `PUT` | `/api/v1/files/content` | `admin`, `operator` |
| `POST` | `/api/v1/files/mkdir` | `admin`, `operator` |
| `POST` | `/api/v1/files/rename` | `admin`, `operator` |
| `POST` | `/api/v1/files/chmod` | `admin`, `operator` |
| `DELETE` | `/api/v1/files?path=&recursive=1` | `admin`, `operator` |
| `POST` | `/api/v1/files/upload?path=<dir>` | `admin`, `operator` |
| `POST` | `/api/v1/files/compress` | `admin`, `operator` |
| `POST` | `/api/v1/files/extract` | `admin`, `operator` |

FileEntry object:
```json
{
  "name": "index.html",
  "path": "sites/index.html",
  "is_dir": false,
  "is_symlink": false,
  "size": 1024,
  "mode": "0644",
  "mod_time": "2026-01-01T00:00:00Z",
  "ext": ".html"
}
```

- `GET /api/v1/files?path=&hidden=1` → `{ "path", "root", "parent", "entries": [FileEntry], "total" }`
  - `root` is the resolved absolute file-manager root; `parent` is the parent path relative to it (`""` at the root); hidden entries are omitted unless `hidden=1`.
- `GET /api/v1/files/stat?path=` → `{ "entry": FileEntry }`
- `GET /api/v1/files/content?path=` → `{ "path", "content", "size", "truncated", "binary", "mode", "mod_time" }`
  - Text reads are capped; `truncated` / `binary` tell the UI not to save.
- `PUT /api/v1/files/content` body `{ "path", "content" }` → 200 `{ "entry": FileEntry, "created": false }`
- `POST /api/v1/files/mkdir` body `{ "path" }` → 201 `{ "entry": FileEntry }`
- `POST /api/v1/files/rename` body `{ "from", "to" }` → 200 `{ "entry": FileEntry }`
- `POST /api/v1/files/chmod` body `{ "path", "mode" }` (octal string like `"0644"`) → 200 `{ "entry": FileEntry }`
- `DELETE /api/v1/files?path=&recursive=1` → 200 `{ "ok": true }`
  - Deleting a non-empty directory without `recursive=1` → 409 `directory_not_empty`.
- `POST /api/v1/files/upload?path=<dir>` multipart/form-data, repeated form field `file` → 201 `{ "uploaded": [FileEntry], "total" }`
  - Size cap → 413 `too_large`.
- `GET /api/v1/files/download?path=` → raw bytes with `Content-Disposition: attachment`
- `POST /api/v1/files/compress` body `{ "paths": string[], "dest", "format": "tar.gz"|"zip" }` → 201 `{ "entry": FileEntry }`
- `POST /api/v1/files/extract` body `{ "path", "dest" }` → 200 `{ "extracted", "dest" }`
  - Zip-slip / tar path traversal entries are rejected → 422 `invalid_archive`.
- `GET /api/v1/files/usage?path=` → `{ "path", "files", "dirs", "bytes" }`

Error codes: `invalid_path` (400), `not_found` (404), `conflict` (409),
`directory_not_empty` (409), `too_large` (413), `unsupported_archive` (400),
`invalid_archive` (422), plus `forbidden` (403) for `viewer` mutations.

Security model: root-jailed path resolution, `..` / NUL rejection,
symlink-escape rejection, size caps on reads / writes / uploads, archive entry
path validation, RBAC (`viewer` read-only), full audit trail.

Audit actions: `file.write`, `file.mkdir`, `file.rename`, `file.chmod`,
`file.delete`, `file.upload`, `file.download`, `file.compress`, `file.extract`.

See [`FILES.md`](FILES.md) for the full reference.

## API keys and two-factor authentication

Long-lived API keys for automation and TOTP second-factor logins. Schema:
`migrations/0004_api_keys_totp.up.sql`. Full security discussion:
[`SECURITY.md`](SECURITY.md).

**API keys are accepted anywhere a bearer token is accepted.** A key may be sent
either as `Authorization: Bearer opsbay_ak_<40 hex chars>` or as
`X-API-Key: opsbay_ak_<40 hex chars>`. The key's effective role is its own
`role`, which may be narrower than — but never wider than — its owner's role.

| Method | Path | Auth |
| --- | --- | --- |
| `GET` | `/api/v1/api-keys` | any authenticated |
| `POST` | `/api/v1/api-keys` | any authenticated |
| `DELETE` | `/api/v1/api-keys/{id}` | key owner or `admin` |
| `GET` | `/api/v1/auth/2fa` | any authenticated |
| `POST` | `/api/v1/auth/2fa/setup` | any authenticated |
| `POST` | `/api/v1/auth/2fa/enable` | any authenticated |
| `POST` | `/api/v1/auth/2fa/disable` | any authenticated |

### The `ApiKey` object

```json
{
  "id": "ak_7c1f0a9b2d3e4f50",
  "name": "ci-deploy",
  "prefix": "opsbay_ak_7c",
  "role": "operator",
  "user_id": "u_1",
  "username": "admin",
  "created_at": "2026-01-01T00:00:00Z",
  "last_used_at": "2026-01-02T03:04:05Z",
  "expires_at": "2026-04-01T00:00:00Z",
  "revoked_at": null,
  "active": true
}
```

| Field | Type | Notes |
| --- | --- | --- |
| `id` | string | Application-generated id (`ak_…`) |
| `name` | string | Human label, e.g. `ci-deploy` |
| `prefix` | string | **First 12 characters of the secret** (`opsbay_ak_` + 2 hex chars). A display label, not a credential |
| `role` | string | `admin` \| `operator` \| `viewer` — the key's effective role, never wider than the owner's |
| `user_id` | string | Owner id; foreign key to `users` with `ON DELETE CASCADE` |
| `username` | string | Owner username, snapshotted at creation for display |
| `created_at` | RFC 3339 | Creation time |
| `last_used_at` | RFC 3339 \| null | Updated on every successful key authentication; `null` while unused |
| `expires_at` | RFC 3339 \| null | Optional expiry; `null` = never expires |
| `revoked_at` | RFC 3339 \| null | Set when revoked; `null` while live |
| `active` | bool | **Derived, not persisted** — `true` when `revoked_at` is `null` and `expires_at` is `null` or in the future |

The secret itself is **never** part of this object and is not recoverable after
creation. Only its SHA-256 hash is stored (`api_keys.key_hash`, unique).

### `GET /api/v1/api-keys`

Lists the caller's own keys (`admin` sees all keys).

200 →
```json
{ "items": [ApiKey], "total": 2 }
```

Errors: 401 `unauthorized`.

### `POST /api/v1/api-keys`

Request:
```json
{ "name": "ci-deploy", "role": "operator", "expires_in_days": 90 }
```

- `name` is required (1–64 characters, no control characters).
- `role` is optional; it defaults to the caller's own role and **must not exceed
  it** — an `operator` asking for `admin` is rejected.
- `expires_in_days` is optional; `0` or omitted means the key never expires
  (maximum 3650 days). It is stored as `expires_at` on the key.

201 →
```json
{
  "api_key": { ...ApiKey... },
  "secret": "opsbay_ak_9f86d081884c7d659a2feaa0c55ad015a3bf4f"
}
```

- `secret` is the full key (`opsbay_ak_` + 40 hex chars) and is returned
  **exactly once**, in this response only. Store it now — OpsBay keeps just the
  SHA-256 hash.

Errors: 400 `invalid_body` (malformed JSON), 400 `invalid_input` (bad name, bad
role, bad expiry, or a role wider than the caller's), 401 `unauthorized`.
Audit action: `api_key.create`.

### `DELETE /api/v1/api-keys/{id}`

Revokes a key by setting `revoked_at`. The row is kept so the audit trail still
resolves; a revoked key fails authentication immediately.

200 → `{ "ok": true }`

Errors: 404 `not_found` (unknown id), 403 `forbidden` (another user's key and
the caller is not `admin`), 401 `unauthorized`.
Audit action: `api_key.revoke`.

### `GET /api/v1/auth/2fa`

Reports the caller's two-factor status.

200 →
```json
{ "enabled": true, "pending": false }
```

- `enabled` mirrors `users.totp_enabled`.
- `pending` is `true` when a setup secret is waiting to be confirmed.
- The TOTP secret, the pending secret and the recovery-code hashes are never
  returned.

Errors: 401 `unauthorized`.

### `POST /api/v1/auth/2fa/setup`

Generates a new TOTP secret (base32, RFC 6238 / HMAC-SHA1 / 6 digits / 30s
period) plus 10 single-use recovery codes, and stores the secret as the
*pending* secret. 2FA is not active until a code is confirmed via `enable`.

No request body. 200 →
```json
{
  "secret": "JBSWY3DPEHPK3PXP",
  "otpauth_url": "otpauth://totp/OpsBay:admin?algorithm=SHA1&digits=6&issuer=OpsBay&period=30&secret=JBSWY3DPEHPK3PXP",
  "recovery_codes": ["k7m2-q9x4", "... 10 codes ..."]
}
```

- `otpauth_url` is the provisioning URI to render as a QR code.
- `recovery_codes` are shaped `xxxx-xxxx` and are returned **exactly once**.
  Only their SHA-256 hex hashes are stored (`users.recovery_code_hashes`).

Errors: 409 `already_enabled` (2FA is already active — disable it first),
401 `unauthorized`. Audit action: `auth.2fa_setup`.

### `POST /api/v1/auth/2fa/enable`

Confirms the pending secret with a live code and activates 2FA.

Request: `{ "code": "123456" }`

200 →
```json
{ "ok": true, "recovery_codes": ["k7m2-q9x4", "... 10 codes ..."] }
```

- `recovery_codes` are returned **exactly once**. Redeeming a code deletes its
  hash from `users.recovery_code_hashes`, so a code cannot be replayed.
- Codes are accepted with ±1 step (30s) of clock skew.

Errors: 400 `invalid_body`, 422 `invalid_totp` (the code did not verify), 409
`no_pending_setup` (call `setup` first), 401 `unauthorized`.
Audit action: `auth.2fa_enable`.

### `POST /api/v1/auth/2fa/disable`

Turns 2FA off and clears the secret, the pending secret and all recovery codes.

Request: `{ "password": "opsbay" }` — the account password is re-checked, so a
hijacked session cannot silently remove the second factor.

200 → `{ "ok": true }`

Errors: 400 `invalid_body`, 401 `invalid_credentials` (wrong password),
409 `not_enabled` (2FA is not active), 401 `unauthorized`.
Audit action: `auth.2fa_disable`.

### `POST /api/v1/auth/login` (with 2FA)

The login body is extended with an optional `totp` field:

```json
{ "username": "admin", "password": "opsbay", "totp": "123456" }
```

- `totp` accepts a 6-digit TOTP code or one unused recovery code.
- The password is always verified first; `totp` is only consulted when the
  account has `totp_enabled = true`.
- On success the response is unchanged: `{ "token", "expires_at", "user" }`,
  plus the `opsbay_session` cookie.

2FA-related error codes (both HTTP 401):

| Code | Meaning |
| --- | --- |
| `totp_required` | The account has 2FA enabled and the request carried no `totp` value. Re-submit the same body with `totp` filled in |
| `invalid_totp` | A `totp` value was supplied but did not verify (wrong code, stale step, or an already-used recovery code) |

Existing errors are unchanged: 401 `invalid_credentials` for a bad
username/password, 400 `invalid_body` for malformed JSON.

## Audit log (filtered)

`GET /api/v1/audit` supports pagination and filtering. Any authenticated role
may call it.

| Param | Default | Meaning |
| --- | --- | --- |
| `limit` | `50` | Page size, clamped to 1–500 |
| `offset` | `0` | Number of matching events to skip |
| `actor` | *(none)* | Exact match on `actor` (username) |
| `action` | *(none)* | **Prefix** match on `action`, e.g. `file.` returns every file-manager action |
| `q` | *(none)* | Case-insensitive **substring** match across `actor`, `action`, `target` and `ip` |

200 →
```json
{
  "items": [
    {
      "id": "a_1",
      "actor": "admin",
      "action": "file.write",
      "target": "sites/index.html",
      "ip": "127.0.0.1",
      "created_at": "2026-01-01T00:00:00Z"
    }
  ],
  "total": 42,
  "limit": 50,
  "offset": 0
}
```

- `total` is the number of events matching the **filters**, before `limit` and
  `offset` are applied — so it is the correct value for pagination, not the
  unfiltered table size.
- Items are newest-first (`created_at DESC`).
- Filters combine with AND: `?actor=admin&action=file.&q=index` returns only
  admin's file-manager events mentioning `index`.

Errors: 401 `unauthorized`. Backed by `idx_audit_events_created_at`,
`idx_audit_events_actor` and `idx_audit_events_action`
(`migrations/0004_api_keys_totp.up.sql`).

---

## Cron & scheduled tasks

Scheduled task manager: store 5-field cron jobs, validate expressions, run jobs
on demand, and inspect execution history with captured stdout/stderr. See
[`docs/CRON.md`](CRON.md) for the full reference.

### CronJob

```json
{
  "id": "cj_9f2a1b7c3d4e5f60",
  "name": "nightly backup",
  "description": "dumps the database",
  "schedule": "0 3 * * *",
  "command": "pg_dump opsbay | gzip > /backups/opsbay.gz",
  "working_dir": "/srv",
  "timeout_seconds": 120,
  "enabled": true,
  "created_by": "admin",
  "created_at": "2027-01-02T03:00:00Z",
  "updated_at": "2027-01-02T03:00:00Z",
  "last_run_at": "2027-01-02T03:00:02Z",
  "last_status": "success",
  "last_duration_ms": 1840,
  "run_count": 12,
  "fail_count": 1,
  "next_run_at": "2027-01-03T03:00:00Z"
}
```

`last_status` is `""` (never run), `success`, `failed` or `timeout`.
`next_run_at` is computed on read and is `null` for a disabled job.

### CronRun

```json
{
  "id": "cr_1a2b3c4d5e6f7a8b",
  "job_id": "cj_9f2a1b7c3d4e5f60",
  "job_name": "nightly backup",
  "trigger": "manual",
  "status": "success",
  "exit_code": 0,
  "started_at": "2027-01-02T03:00:00Z",
  "finished_at": "2027-01-02T03:00:02Z",
  "duration_ms": 1840,
  "stdout": "dumped 4213 rows\n",
  "stderr": "",
  "truncated": false,
  "actor": "admin"
}
```

`trigger` is `schedule` (fired by the scheduler, `actor` = `scheduler`) or
`manual` (run-now, `actor` = the calling username). Each stream is capped at
64 KiB; `truncated` is true when either stream overflowed.

### `GET /api/v1/cron/jobs`

Any authenticated role. Returns `{ "items": [CronJob], "total": 2 }`, ordered by
name (case-insensitive).

### `POST /api/v1/cron/jobs`

Roles: admin, operator.

```json
{
  "name": "nightly backup",
  "schedule": "0 3 * * *",
  "command": "pg_dump opsbay | gzip > /backups/opsbay.gz",
  "description": "dumps the database",
  "working_dir": "/srv",
  "timeout_seconds": 120,
  "enabled": true
}
```

Only `name`, `schedule` and `command` are required; `timeout_seconds` defaults
to 60 (max 3600) and `enabled` to true. The schedule is validated and stored in
canonical form. Returns `201 { "job": CronJob }`.

Errors: `400 invalid_input` (missing field / timeout out of range),
`400 invalid_schedule` (unparseable or unsatisfiable expression),
`409 conflict` (a job with that name already exists).

### `GET /api/v1/cron/jobs/{id}`

Any authenticated role. Returns `{ "job": CronJob }`; `404 not_found`.

### `PATCH /api/v1/cron/jobs/{id}`

Roles: admin, operator. Partial update — send only the fields to change:

```json
{ "enabled": false }
```

Returns `{ "job": CronJob }`. Toggling `enabled` writes a
`cron.job.enable` / `cron.job.disable` audit event; other edits write
`cron.job.update`.

### `DELETE /api/v1/cron/jobs/{id}`

Roles: admin, operator. Deletes the job **and its run history** (cascade).
Returns `{ "ok": true }`; `404 not_found`.

### `POST /api/v1/cron/jobs/{id}/run`

Roles: admin, operator. Executes the job immediately (no request body) and
returns the finished run: `{ "run": CronRun }`. The request blocks until the
command completes or its timeout expires.

Errors: `409 cron_exec_disabled` (execution is turned off server-side),
`409 job_running` (the job is already executing), `404 not_found`.

### `GET /api/v1/cron/runs`

Any authenticated role. Query params: `job_id`, `status`
(`success|failed|timeout`), `limit` (default 50, max 500), `offset`.

```json
{ "items": [CronRun], "total": 12, "limit": 50, "offset": 0 }
```

Newest-first. `total` counts matches before limit/offset. An unknown `status`
yields `400 invalid_input`.

### `GET /api/v1/cron/runs/{id}`

Any authenticated role. Returns `{ "run": CronRun }`; `404 not_found`.

### `POST /api/v1/cron/validate`

Any authenticated role. Body `{ "schedule": "*/30 * * * *" }`. Always `200`:

```json
{
  "valid": true,
  "normalized": "0,30 * * * *",
  "error": "",
  "next_runs": ["2027-01-02T03:30:00Z", "2027-01-02T04:00:00Z"]
}
```

On failure `valid` is false, `error` explains why, and `next_runs` is `[]`.

### `GET /api/v1/cron/summary`

Any authenticated role.

```json
{
  "total_jobs": 3,
  "enabled_jobs": 2,
  "total_runs": 18,
  "failed_runs": 2,
  "next_run_at": "2027-01-03T03:00:00Z"
}
```

`failed_runs` counts both `failed` and `timeout` runs. `next_run_at` is the
earliest upcoming fire time across enabled jobs (`null` when none).

### Audit events

`cron.job.create`, `cron.job.update`, `cron.job.enable`, `cron.job.disable`,
`cron.job.delete`, `cron.job.run` — target is the job name.
