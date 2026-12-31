# OpsBay security model

This document describes how OpsBay authenticates callers, decides what they may
do, and keeps the operations it performs on the host contained. It reflects what
is implemented today — schema in `migrations/`, enforcement in `internal/auth`,
`internal/api` and `internal/service`.

See [`API_CONTRACT.md`](API_CONTRACT.md) for the endpoint reference and
[`FILES.md`](FILES.md) / [`VHOST_TEMPLATES.md`](VHOST_TEMPLATES.md) for the
module-level safety notes.

## Contents

- [Authentication](#authentication)
- [Sessions and revocation](#sessions-and-revocation)
- [RBAC roles](#rbac-roles)
- [API keys](#api-keys)
- [TOTP two-factor authentication](#totp-two-factor-authentication)
- [Audit logging](#audit-logging)
- [Host-safety invariants](#host-safety-invariants)
- [Threat model notes](#threat-model-notes)

## Authentication

### Passwords — Argon2id

Passwords are never stored or logged in clear. `internal/auth/password.go`
derives an **Argon2id** hash with the OWASP-recommended baseline:

| Parameter | Value |
| --- | --- |
| Variant | Argon2id (`argon2.IDKey`) |
| Memory | 65 536 KiB (64 MiB) |
| Iterations (`t`) | 1 |
| Parallelism (`p`) | 4 |
| Key length | 32 bytes |
| Salt | 16 random bytes from `crypto/rand`, per password |

The stored encoding is the standard PHC string:

```
$argon2id$v=19$m=65536,t=1,p=4$<base64 salt>$<base64 hash>
```

Verification re-derives the key with the parameters parsed from the stored
string and compares with `crypto/subtle.ConstantTimeCompare`, so a wrong
password cannot be distinguished by timing. A malformed stored hash is an
explicit error, never a silent "match".

Password policy on user creation: 8–256 characters (`domain.ValidatePassword`).

### Session tokens — HS256 JWT

A successful login returns a signed **HS256** JSON Web Token (see
`internal/auth/token.go`). Claims:

| Claim | Meaning |
| --- | --- |
| `uid` | User id |
| `usr` | Username |
| `role` | Role at issue time |
| `sid` | Server-side session id |
| `sub` | User id (registered claim) |
| `iss` | `opsbay` |
| `iat` / `nbf` / `exp` | Issued-at, not-before, expiry |

Parsing pins the algorithm: `jwt.WithValidMethods([]string{"HS256"})` plus an
explicit check that the token method is an HMAC method, and the issuer must be
`opsbay`. A token signed with `none`, or with a different HMAC family member,
is rejected. The signing secret and the TTL (default 24h) come from
configuration.

### How a token is presented

Any authenticated route accepts the token from either place, checked in this
order (`bearerToken` in `internal/api/middleware.go`):

1. `Authorization: Bearer <token>` — the scheme is matched case-insensitively.
2. The `opsbay_session` cookie, set by `POST /api/v1/auth/login` with
   `HttpOnly`, `Path=/`, `SameSite=Lax` and the same expiry as the token.

The WebSocket endpoint (`GET /api/v1/ws/metrics`) additionally accepts
`?token=<jwt>`, because browsers cannot set headers on a WebSocket handshake;
an invalid token is rejected with HTTP 401 *before* the protocol upgrade.

`POST /api/v1/auth/logout` clears the cookie and revokes the session row.

## Sessions and revocation

Every login also writes a row to the `sessions` table
(`migrations/0001_init.up.sql`):

| Column | Meaning |
| --- | --- |
| `id` | Application-generated session id (`sid` claim) |
| `user_id` | Owning user (`ON DELETE CASCADE`) |
| `token_hash` | **SHA-256 hex of the raw token**, unique |
| `expires_at` | Expiry, mirroring the JWT `exp` |
| `revoked_at` | Set on logout / forced revocation |
| `created_at` | Issue time |

The raw token is never stored — only its SHA-256 digest. Because the JWT alone
would stay valid until `exp`, `requireAuth` resolves the token against this
table on every request: a revoked or expired session row fails authentication
even though the signature still verifies. That is what makes logout and
administrative revocation effective immediately.

## RBAC roles

OpsBay has three roles, enforced server-side by the `requireRole` middleware on
every mutating route. Clients cannot influence the check — the role is read
from the authenticated identity, not from the request.

| Role | Read | Mutate (domains, files, certificates, vhost apply) | Manage users |
| --- | --- | --- | --- |
| `admin` | ✅ | ✅ | ✅ |
| `operator` | ✅ | ✅ | ❌ |
| `viewer` | ✅ | ❌ (`403 forbidden`) | ❌ |

Reads across domains, telemetry, processes, files, certificates and the audit
log are open to any authenticated role. `GET`/`POST /api/v1/users` is `admin`
only. A role outside the three known values is rejected at validation time and
by a `CHECK` constraint in the schema.

## API keys

API keys are long-lived credentials for automation (CI, scripts, monitoring)
that should not hold a user's password or a 24h session token. They live in the
`api_keys` table (`migrations/0004_api_keys_totp.up.sql`).

### Format

```
opsbay_ak_<40 hex characters>
```

The 40 hex characters are 20 bytes from `crypto/rand`. The `opsbay_ak_` prefix
makes a leaked key recognisable to secret scanners and lets OpsBay tell a key
from a JWT on sight.

### Presentation

A key is accepted **anywhere a bearer token is accepted**, in either form:

- `Authorization: Bearer opsbay_ak_...`
- `X-API-Key: opsbay_ak_...`

### Storage

- Only the **SHA-256 hex digest** of the full secret is stored, in
  `api_keys.key_hash`, which is `UNIQUE`. The plaintext secret is returned
  exactly once, in the `POST /api/v1/api-keys` response, and is unrecoverable
  afterwards.
- `api_keys.prefix` holds the **first 16 characters of the secret**
  (`opsbay_ak_` + the first 2 hex chars). It is stored in clear so the UI can
  identify a key in a list without ever holding the secret. It is a label, not a
  credential — it is far too short to authenticate with.
- `username`, `role` and `user_id` snapshot the owner. `user_id` is a real
  foreign key with `ON DELETE CASCADE`, so deleting a user removes their keys.

### Scope, expiry and revocation

- **Role narrowing.** A key may request a `role` lower than its owner's
  (`admin` → `operator` → `viewer`). It can **never exceed the owner's role**:
  a request for a role above the owner's is rejected, and the effective role is
  the narrower of the two. A key therefore cannot be used to escalate privilege
  even if it leaks.
- **Optional expiry.** `expires_at` is nullable. A key past its expiry fails
  authentication.
- **Revocation.** `revoked_at` is nullable; revoking sets it. A revoked key
  fails authentication immediately and is never deleted, so the audit trail
  keeps referring to a real row.
- **`last_used_at` tracking.** Every successful key authentication updates
  `last_used_at`, so unused or stale keys are visible in the UI and can be
  revoked.
- **`active`** is a derived flag: `revoked_at IS NULL` and (`expires_at IS NULL`
  or `expires_at > now()`).

Indexes: `idx_api_keys_user_id` (list a user's keys), `idx_api_keys_prefix`
(lookup by displayed prefix), `idx_api_keys_created_at` (newest-first listing).

### Lifecycle and audit

| Action | Endpoint |
| --- | --- |
| List | `GET /api/v1/api-keys` |
| Create (secret shown once) | `POST /api/v1/api-keys` |
| Revoke | `DELETE /api/v1/api-keys/{id}` |

Creation and revocation are mutating actions and are written to the audit log.
A user may only see and revoke their own keys; `admin` may act on any key.

## TOTP two-factor authentication

Second factor for interactive logins, implemented per **RFC 6238**.

| Property | Value |
| --- | --- |
| Algorithm | HMAC-SHA1 (RFC 6238 default, what authenticator apps expect) |
| Digits | 6 |
| Period | 30 seconds |
| Clock skew | ±1 step (the previous, current and next counter are all accepted) |
| Secret | Random bytes, transported as **base32** (unpadded, uppercase) |
| Provisioning | `otpauth://totp/OpsBay:<username>?secret=<base32>&issuer=OpsBay&digits=6&period=30` |

### Enrolment

1. `POST /api/v1/auth/2fa/setup` generates a fresh secret and stores it in
   `users.totp_pending_secret`, returning the base32 secret and the `otpauth://`
   provisioning URI. 2FA is **not** active yet.
2. The user scans the URI and posts a current code to
   `POST /api/v1/auth/2fa/enable`. Only if the code verifies is
   `totp_pending_secret` promoted to `totp_secret` and `totp_enabled` set to
   `true`.
3. `POST /api/v1/auth/2fa/disable` requires a valid current code (or a recovery
   code) and clears `totp_enabled`, `totp_secret`, `totp_pending_secret` and the
   recovery codes.

Keeping the pending secret in its own column means an abandoned enrolment never
destroys a working second factor.

### Login with 2FA

`POST /api/v1/auth/login` takes `{ "username", "password", "totp" }`. The
password is always checked first. When the account has `totp_enabled = true`:

| Condition | Response |
| --- | --- |
| `totp` absent or empty | `401` with `error.code = "totp_required"` |
| `totp` present but wrong (or a stale step) | `401` with `error.code = "invalid_totp"` |
| `totp` correct, or a valid unused recovery code | `200` with the token |

`totp_required` is a distinct code so the UI can prompt for the code without
re-submitting the password, and so it is distinguishable from a bad password
(`invalid_credentials`).

### Recovery codes

Enabling 2FA issues **10 single-use recovery codes**. Only their **SHA-256 hex
hashes** are stored, newline-separated, in `users.recovery_code_hashes`; the
plaintext codes are shown once at enrolment. Redeeming a recovery code deletes
its line from the column, so the same code can never be used twice.

### Schema

| Column | Meaning |
| --- | --- |
| `totp_enabled` | `BOOLEAN NOT NULL DEFAULT false` — is 2FA active for this user |
| `totp_secret` | Active base32 shared secret, `''` when not enrolled |
| `totp_pending_secret` | Secret generated by `setup`, promoted by `enable` |
| `recovery_code_hashes` | Newline-separated SHA-256 hex hashes of unused recovery codes |

## Audit logging

Every mutating action writes a row to the append-only `audit_events` table:

| Column | Meaning |
| --- | --- |
| `id` | Application-generated event id (`a_…`) |
| `actor` | Username that performed the action |
| `action` | Dotted action name, e.g. `domain.create`, `file.write`, `vhost.apply` |
| `target` | The object acted on (domain name, path, key id, …) |
| `ip` | Best-effort caller IP (`X-Forwarded-For`, `X-Real-IP`, else peer address) |
| `created_at` | Timestamp |

Events are never updated or deleted by the application. Reads are open to any
authenticated role through `GET /api/v1/audit`, which supports `limit`,
`offset`, `actor`, `action` (prefix match) and `q` (case-insensitive substring
across `actor`, `action`, `target` and `ip`). `idx_audit_events_created_at`,
`idx_audit_events_actor` and `idx_audit_events_action` back those queries.

Covered today: authentication events, `domain.*`, `user.create`, `file.*`,
`certificate.*`, `vhost.apply`, and API-key creation/revocation.

## Host-safety invariants

OpsBay runs on the same host as the services it manages, so every module that
touches the filesystem or spawns a process follows the same rules.

- **Path jail.** The file manager resolves every path against
  `OPSBAY_FILES_ROOT` (default `/tmp/opsbay-data/files`) with `filepath.Clean`
  plus symlink resolution, and re-checks containment *after* resolving symlinks.
  `..` segments, absolute paths and NUL bytes are rejected before they reach the
  filesystem; a symlink pointing outside the root is refused for reads, writes,
  deletes and archive extraction. See [`FILES.md`](FILES.md#security-model).
- **No shell, ever.** Subprocesses (web-server config test and reload, version
  probes) are invoked with explicit **argument arrays** and a **10s timeout** —
  never through `sh -c`, and never with interpolated user input. Archives are
  handled by Go's own `archive/tar`, `archive/zip` and `compress/gzip` rather
  than `tar`/`zip` binaries.
- **Dry-run by default.** Writing a real vhost config or reloading a real web
  server requires `OPSBAY_WEBSERVER_RELOAD_ENABLED=true`; otherwise the apply
  endpoint returns `409 reload_disabled` and touches nothing.
- **Atomic writes with rollback.** Config files are written via temp file +
  `fsync` + `rename` (mode `0644`); if the engine's own config test fails, the
  new file is removed again and the call returns `422 invalid_config`.
- **Archive entry validation.** Every archive entry is validated before
  extraction; one bad entry (zip-slip / tar traversal) fails the whole call with
  `422 invalid_archive`.
- **Size caps.** Reads, writes, uploads and JSON request bodies are all capped
  (JSON bodies at 1 MiB via `http.MaxBytesReader`, with unknown fields
  rejected).
- **Conservative response headers.** `X-Content-Type-Options: nosniff`,
  `X-Frame-Options: DENY`, `Referrer-Policy: strict-origin-when-cross-origin`
  and a restrictive `Permissions-Policy` on every response.
- **Secrets never leave the server.** Private keys (`certificates.key_pem`),
  password hashes, TOTP secrets, recovery-code hashes and API-key hashes are
  excluded from every API response. An API key's plaintext secret and the TOTP
  recovery codes are shown exactly once, at creation.

## Threat model notes

- **Token theft.** A stolen JWT is usable until `exp`, so tokens are
  short-lived (default 24h) and paired with a server-side session row: logout or
  revocation invalidates the token immediately. The `opsbay_session` cookie is
  `HttpOnly` (not readable from JavaScript) and `SameSite=Lax`. Tokens are
  stored in `localStorage` by the SPA, so an XSS bug in the frontend would
  expose them — the security headers above and the absence of user-supplied
  HTML in the UI are the mitigations.
- **Key leakage.** API keys are high-value bearer secrets. Only their SHA-256
  digest is stored, so a database read does not yield usable credentials; the
  displayed prefix is 16 characters and cannot authenticate. Keys can be
  narrowed below the owner's role, given an expiry, and revoked at any time, and
  `last_used_at` surfaces keys that are being used unexpectedly. A leaked key
  still grants whatever its narrowed role grants until it is revoked — rotate
  and revoke promptly.
- **Brute force on TOTP.** A 6-digit code has 10^6 possibilities per 30s step
  and ±1 step of tolerance widens that to ~3×10^6. The password is verified
  first, so an attacker needs valid credentials before the TOTP endpoint is
  reachable at all, and every attempt is audited. Failed-attempt throttling and
  the short validity window are what keep online guessing impractical.
- **Replay of recovery codes.** Recovery codes are single-use: redeeming one
  deletes its hash from `users.recovery_code_hashes`, so a captured code cannot
  be replayed. They are stored only as SHA-256 hashes and are shown once.
- **TOTP code replay within a step.** A code is valid for its 30s step plus one
  step of skew, so an attacker who observes a code in transit has a short window
  to reuse it. This is inherent to RFC 6238 without per-step state; the window
  is minimised by the ±1 step tolerance and by TLS in front of the panel.
- **CSRF.** The session cookie is `SameSite=Lax`, so a cross-site form POST does
  not carry it, and the SPA's primary credential is an explicit
  `Authorization: Bearer` header that a cross-site HTML form cannot set.
  Browser `fetch` from another origin is blocked by CORS, which only echoes
  configured origins. `SameSite=Lax` still allows top-level GET navigations, so
  no state-changing operation is reachable via GET.
- **Privilege escalation via API keys.** A key's role is clamped to the owner's
  role at creation and re-checked at authentication, so a key can never grant
  more than its owner has — including after the owner is demoted.
- **Path escape / command injection.** Mitigated by the path jail, the
  no-shell subprocess rule and archive entry validation described above; user
  input never reaches a shell and never resolves outside the configured root.
