# OpsBay API Contract (v1) — Day 1

Base URL: `http://127.0.0.1:2082`
API prefix: `/api/v1`
Auth: `Authorization: Bearer <token>` (also accepted: cookie `opsbay_session`).

All JSON. Errors: `{"error":{"code":"string","message":"string"}}` with proper HTTP status.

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

## Frontend routing (client-side)
- `/login`, `/` (dashboard, live WebSocket telemetry), `/domains`, `/processes`, `/audit`, `/users`, `/settings`
- Login screen posts to `/api/v1/auth/login`, stores token in `localStorage` key `opsbay_token`, sends `Authorization: Bearer`.
- Unauthenticated users hitting protected routes are redirected to `/login`.
- Branding: **OpsBay** (dark-first engineering UI, light theme toggle, accent `#3b82f6`).
