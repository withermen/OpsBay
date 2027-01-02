# OpsBay certificates (SSL/TLS)

The certificate store keeps every TLS certificate OpsBay knows about in one
`certificates` table (see `migrations/0003_certificates.up.sql`) and exposes it
through `/api/v1/certificates`. Four things live here:

- **Imported PEM certificates** — paste an existing `cert` + `key` pair (or a
  cert on its own) and OpsBay parses it, derives the metadata and stores it.
- **Self-signed issuance** — OpsBay generates an **ECDSA P-256** key and a
  self-signed leaf certificate for a common name plus SANs, and stores both.
- **ACME HTTP-01 challenge responder** — OpsBay registers a token and serves the
  matching key authorization at
  `GET /.well-known/acme-challenge/{token}` (public, no auth) so an ACME server
  can validate domain control.
- **Expiry monitoring** — every certificate carries `not_before` / `not_after`
  and a derived `status`, so the dashboard can list what is expiring soon.

See [`API_CONTRACT.md`](API_CONTRACT.md#certificates-ssltls) for the condensed
endpoint table.

## The `Certificate` object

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

| Field | Type | Notes |
| --- | --- | --- |
| `id` | string | Application-generated id (`c_…`) |
| `domain_id` | string | Owning domain id, or `""`. **Not** a foreign key — a certificate may exist without a domain |
| `common_name` | string | Subject CN of the leaf certificate |
| `sans` | string[] | Subject alternative names; lowercase, deduplicated, always includes `common_name` |
| `issuer` | string | Issuer CN as it appears in the certificate |
| `serial` | string | Serial number, lowercase hex |
| `key_type` | string | e.g. `ecdsa-p256`, `rsa-2048` |
| `fingerprint` | string | **SHA-256 hex of the DER-encoded leaf certificate**; unique |
| `not_before` | RFC 3339 | Start of the validity window |
| `not_after` | RFC 3339 | End of the validity window |
| `status` | string | `valid` \| `expiring` \| `expired` \| `pending` |
| `source` | string | `imported` \| `self-signed` \| `acme` |
| `auto_renew` | bool | Marks the certificate as eligible for renewal |
| `created_at` / `updated_at` | RFC 3339 | Row timestamps |
| `days_left` | int | **Derived, not persisted** — whole days until `not_after`, negative once expired, `0` while `pending` |

`cert_pem` and `key_pem` are stored in the table but **are not part of the
`Certificate` JSON object** — see [Notes](#notes).

## Status rules

| Status | When |
| --- | --- |
| `expired` | `not_after` is in the past |
| `expiring` | fewer than **30 days** remain until `not_after` |
| `valid` | otherwise (more than 30 days remain) |
| `pending` | an ACME order is still outstanding — the certificate is not usable yet |

`expired` wins over `expiring`, and both win over `valid`. `pending` is set by
the ACME flow and is not derived from the dates.

## Endpoints

All `/api/v1/certificates*` endpoints require authentication. Reads are open to
any authenticated role; every mutation requires **`admin` or `operator`**
(`viewer` gets 403 `forbidden`).

### `GET /api/v1/certificates?status=&domain_id=`

Lists certificates. Both filters are optional; `status` accepts `valid`,
`expiring`, `expired` or `pending`, `domain_id` matches exactly.

200 →
```json
{
  "items": [ { "id": "cert_9f2a1b7c3d4e5f60", "common_name": "example.com", "...": "..." } ],
  "total": 1
}
```

`total` is the number of certificates matching the filters.

### `GET /api/v1/certificates/summary`

Counts for the dashboard.

200 →
```json
{
  "total": 4,
  "valid": 2,
  "expiring": 1,
  "expired": 1,
  "pending": 0,
  "challenges": 1,
  "next_expiry": "2026-02-15T00:00:00Z"
}
```

- `challenges` is the number of ACME HTTP-01 challenges currently registered and
  not yet expired.
- `next_expiry` is the earliest `not_after` among certificates that have not yet
  expired, or `null` when there is none.

### `GET /api/v1/certificates/{id}`

200 → `{ "certificate": Certificate }`
404 `not_found` for an unknown id.

### `POST /api/v1/certificates` (admin | operator)

Imports an existing certificate.

Request:
```json
{
  "domain_id": "d_ab12cd34ef56ab78",
  "common_name": "example.com",
  "sans": ["example.com", "www.example.com"],
  "cert_pem": "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n",
  "key_pem": "-----BEGIN PRIVATE KEY-----\n...\n-----END PRIVATE KEY-----\n",
  "auto_renew": false
}
```

`domain_id`, `sans`, `key_pem` and `auto_renew` are optional. `common_name` and
`cert_pem` are required.

201 →
```json
{ "certificate": { "id": "cert_9f2a1b7c3d4e5f60", "source": "imported", "...": "..." } }
```

Errors:
- **409 `conflict`** — a certificate with the same `fingerprint` is already
  stored (the fingerprint is unique).
- **422 `unprocessable_certificate`** — the PEM cannot be parsed, or the private
  key does not match the certificate's public key.
- 400 `invalid_input` — missing `common_name` / `cert_pem`, or a malformed
  `domain_id` / `sans` entry.
- 403 `forbidden` — `viewer` role.

`issuer`, `serial`, `key_type`, `not_before` and `not_after` are read from the
certificate itself, not from the request.

### `POST /api/v1/certificates/self-signed` (admin | operator)

Issues a new self-signed certificate with an **ECDSA P-256** key generated
server-side.

Request:
```json
{
  "domain_id": "d_ab12cd34ef56ab78",
  "common_name": "example.com",
  "sans": ["www.example.com"],
  "days": 90
}
```

`domain_id`, `sans` and `days` are optional; `days` defaults to 90.
`common_name` is required.

201 →
```json
{
  "certificate": { "id": "cert_9f2a1b7c3d4e5f60", "source": "self-signed", "key_type": "ECDSA P-256", "...": "..." },
  "cert_pem": "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n"
}
```

The response carries the certificate PEM so it can be installed immediately.
**The private key is stored server-side and never returned** — not here, not
anywhere else in the API.

### `POST /api/v1/certificates/{id}/renew` (admin | operator)

Renews a stored certificate in place. No request body.

200 → `{ "certificate": Certificate, "cert_pem": "..." }`

Behaviour depends on `source`:
- `self-signed` — a fresh ECDSA P-256 key and certificate are generated for the
  same `common_name` / `sans`; `not_before`, `not_after`, `serial`, `key_type`
  and `fingerprint` are updated.
- `imported` — **409 `renew_unsupported`**. OpsBay cannot re-issue a certificate
  it did not issue; re-import it instead.
- `acme` — **409 `acme_not_configured`** when no ACME account/directory is
  configured for this deployment.

Errors: 404 `not_found`, 403 `forbidden`.

### `POST /api/v1/certificates/{id}/challenge` (admin | operator)

Registers an ACME **HTTP-01** challenge for the certificate. No request body.

200 →
```json
{
  "certificate_id": "c_9f2a1b7c3d4e5f60",
  "token": "LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEuX0",
  "key_authorization": "LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEuX0.9jg46WB3rR_AHD-EBXdN7cBkH1WOu0tA3M9fm21mqTI",
  "path": "/.well-known/acme-challenge/LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEuX0",
  "expires_at": "2026-01-01T01:00:00Z"
}
```

- `token` is the ACME challenge token; `key_authorization` is
  `<token>.<thumbprint>` of the ACME account key.
- `path` is the URL path where the responder serves the key authorization.
- `expires_at` is when the challenge stops being served.

Errors: 404 `not_found`, 403 `forbidden`.

### `DELETE /api/v1/certificates/{id}` (admin | operator)

200 → `{ "ok": true }`
404 `not_found` for an unknown id. Any pending challenges for the certificate are
dropped with it.

### `GET /.well-known/acme-challenge/{token}` (public)

The ACME HTTP-01 responder. **No authentication** — the ACME server must be able
to fetch this anonymously.

- 200, `Content-Type: text/plain` → the `key_authorization` string for the token.
- 404 when the token is unknown or its challenge has expired.

The token is looked up exactly; no filesystem path is derived from it, so the
endpoint cannot be used to read files.

## Notes

- **The private key is never returned by the API.** `key_pem` is write-only: it
  is accepted on import, stored, and used for renewal, but it is not part of the
  `Certificate` JSON object and no endpoint echoes it back.
- **`fingerprint` is the SHA-256 of the DER-encoded leaf certificate**, lowercase
  hex. It is unique across the table, so importing the same certificate twice is
  a 409 `conflict`.
- **SANs are normalised**: lowercased, deduplicated, and `common_name` is always
  included in the list even when the caller omits it.
- **`domain_id` is not a foreign key.** Certificates can be imported before the
  domain exists or without one at all, and deleting a domain never deletes its
  certificates.
- **Status is derived, not trusted.** `expired` / `expiring` / `valid` follow
  from `not_after` (see [Status rules](#status-rules)); only `pending` is set by
  the ACME flow.

## Audit actions

Every mutation writes an audit event (see `GET /api/v1/audit`):

| Action | Written by |
| --- | --- |
| `certificate.import` | `POST /api/v1/certificates` |
| `certificate.self_signed` | `POST /api/v1/certificates/self-signed` |
| `certificate.renew` | `POST /api/v1/certificates/{id}/renew` |
| `certificate.delete` | `DELETE /api/v1/certificates/{id}` |
| `certificate.challenge` | `POST /api/v1/certificates/{id}/challenge` |

The `target` of each event is the certificate's `common_name`.

## Auto-renewal

Certificates can be renewed automatically. A background scheduler sweeps the
table every `OPSBAY_RENEWAL_INTERVAL_MINUTES` (default 60, `0` disables it) and
renews any certificate that is **due**: `auto_renew = true`, a renewable
`source` (`self-signed` or `acme`) and `days_left <= window` (default 30 days,
`OPSBAY_RENEWAL_WINDOW_DAYS`). `imported` certificates are never auto-renewed —
they are recorded as `skipped`.

Every attempt is written to the `certificate_renewals` history table
(`migrations/0005_certificate_renewals.up.sql`) and exposed through:

- `GET /api/v1/certificates/renewals` — the renewal history,
- `POST /api/v1/certificates/renewals/run` — run a sweep now,
- `POST /api/v1/certificates/{id}/auto-renew` — toggle `auto_renew`.

`POST /api/v1/certificates/{id}/renew` also renews `acme` certificates when an
ACME directory is configured (`OPSBAY_ACME_DIRECTORY_URL`); otherwise it still
returns 409 `acme_not_configured`.

See [`ACME_RENEWALS.md`](ACME_RENEWALS.md) for the full policy, the scheduler
behaviour, the RFC 8555 ACME client, the API contract and the `RenewalRecord`
object. Each sweep writes a `certificate.renewal_run` audit event.
