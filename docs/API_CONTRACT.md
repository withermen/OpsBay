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
| `GET` | `/api/v1/audit` | any authenticated |
| `GET`/`POST` | `/api/v1/users` | `admin` only |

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
