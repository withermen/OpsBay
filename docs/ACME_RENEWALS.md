# OpsBay certificate auto-renewal

OpsBay renews certificates on its own. A background scheduler sweeps the
`certificates` table, and every certificate it looks at produces exactly one row
in `certificate_renewals` (see `migrations/0005_certificate_renewals.up.sql`) so
the history of what happened — and why — is always auditable.

Three pieces make this up:

- the **renewal policy** (which certificates are due),
- the **scheduler** (an in-process goroutine that runs the sweep),
- the **ACME client** (`internal/acme`, a real RFC 8555 HTTP-01 client).

See [`CERTIFICATES.md`](CERTIFICATES.md) for the certificate store itself and
[`API_CONTRACT.md`](API_CONTRACT.md#certificates-ssltls) for the condensed
endpoint table.

## Renewal policy

A certificate is **due** for auto-renewal when **all** of these hold:

| Condition | Meaning |
| --- | --- |
| `auto_renew = true` | the operator opted this certificate in |
| `source` is `self-signed` or `acme` | OpsBay can actually re-issue it |
| `days_left <= window` | it is close enough to expiry |

`window` defaults to **30 days** and is set with the
`OPSBAY_RENEWAL_WINDOW_DAYS` environment variable. A per-request `window_days`
on `POST /api/v1/certificates/renewals/run` overrides it for that sweep only.

Certificates with `source = imported` are **never** auto-renewed — OpsBay does
not hold the issuing key and cannot re-issue them. They are still *considered*
by a sweep and recorded with `outcome = "skipped"`, so the history explains why
nothing happened instead of silently omitting them.

A certificate that is not due (outside the window, or `auto_renew = false`) is
not touched by the sweep and gets no row.

## The scheduler

An in-process goroutine started by the server. It runs a sweep every
`OPSBAY_RENEWAL_INTERVAL_MINUTES`:

- default **60** minutes,
- **`0` disables the scheduler** entirely (the API endpoints keep working).

Each sweep:

1. loads the certificates that are candidates (see [Renewal policy](#renewal-policy)),
2. attempts each one, and
3. writes **one `certificate_renewals` row per certificate it considers** and
   **one audit event** (`certificate.renewal_run`) summarising the sweep.

Sweeps are serialised — a sweep that is still running is never overlapped by the
next tick. The scheduler's rows carry `trigger = "scheduler"` and
`actor = "scheduler"`.

## The ACME client (`internal/acme`)

A real **RFC 8555** client using the **HTTP-01** challenge. It is not a stub: it
talks to a live ACME directory.

Flow:

1. **newAccount** — `POST` to the directory's `newAccount` URL.
2. **newOrder** — request an order for the certificate's `common_name` / `sans`.
3. **authz** — fetch the authorizations for the order.
4. **http-01 challenge** — pick the `http-01` challenge and register its token
   with OpsBay's challenge store.
5. **poll** — poll the authorization until it is `valid` (or fails).
6. **finalize (CSR)** — build a CSR for the identifiers and finalize the order.
7. **download certificate chain** — fetch the issued PEM chain from the order's
   `certificate` URL and store it.

Crypto details:

- **ES256 JWS** — every request is a flattened JWS signed with the account's
  P-256 ECDSA key.
- **Per-request nonce** — nonces come from the `Replay-Nonce` header of the
  previous response (and are fetched from `newNonce` when there is none).
  Nonces are **single-use**; a `badNonce` error triggers one retry with a fresh
  nonce.
- **RFC 7638 JWK thumbprint** — the key authorization is
  `<token>.<thumbprint>`, where the thumbprint is the base64url SHA-256 of the
  account key's canonical JWK.

Enabling it:

- The client is **only enabled when `OPSBAY_ACME_DIRECTORY_URL` is set**, e.g.

  ```
  OPSBAY_ACME_DIRECTORY_URL=https://acme-staging-v02.api.letsencrypt.org/directory
  ```

- When it is **not** set, ACME renewal fails with **409 `acme_not_configured`**
  and the certificate is recorded with `outcome = "failed"`.

The HTTP-01 token is served by OpsBay's public
`GET /.well-known/acme-challenge/{token}` endpoint (no authentication — the ACME
server must be able to fetch it anonymously).

## REST API

All `/api/v1/certificates*` endpoints require authentication. Reads are open to
any authenticated role; mutations require **`admin` or `operator`**.

### `GET /api/v1/certificates/renewals?certificate_id=&limit=&offset=`

The renewal history, newest first.

All parameters are optional: `certificate_id` filters to one certificate,
`limit` / `offset` paginate.

200 →
```json
{
  "items": [ { "id": "rn_9f2a1b7c3d4e5f60", "certificate_id": "c_9f2a1b7c3d4e5f60", "...": "..." } ],
  "total": 12,
  "limit": 50,
  "offset": 0
}
```

`total` is the number of records matching the filter, not the page size.

### `POST /api/v1/certificates/renewals/run` (admin | operator)

Runs a renewal sweep immediately, exactly like one scheduler tick.

Request (the body is optional):
```json
{ "window_days": 30 }
```

200 →
```json
{
  "ran_at": "2026-01-01T00:00:00Z",
  "window_days": 30,
  "scanned": 4,
  "renewed": 1,
  "failed": 0,
  "skipped": 2,
  "items": [ { "id": "rn_9f2a1b7c3d4e5f60", "...": "..." } ]
}
```

- `ran_at` is when the sweep started.
- `window_days` is the window actually used (the request value, or the default).
- `scanned` is the number of certificates considered; `renewed` + `failed` +
  `skipped` counts the outcomes.
- `items` are the `RenewalRecord`s written by this sweep.

### `POST /api/v1/certificates/{id}/auto-renew` (admin | operator)

Turns the `auto_renew` flag on or off for one certificate.

Request:
```json
{ "enabled": true }
```

200 → `{ "certificate": Certificate }`

Errors: 404 `not_found`, 400 `invalid_input`, 403 `forbidden`.

### `POST /api/v1/certificates/{id}/renew` (admin | operator)

Renews a certificate in place, immediately. No request body.

200 → `{ "certificate": Certificate, "cert_pem": "..." }`

This now also renews **ACME** certificates when ACME is configured: the ACME
client obtains a fresh certificate for the same identifiers and the stored
certificate is updated in place. When ACME is not configured the endpoint still
returns **409 `acme_not_configured`**.

`self-signed` renewal generates a fresh ECDSA P-256 key and certificate;
`imported` certificates remain **409 `renew_unsupported`**.

## The `RenewalRecord` object

```json
{
  "id": "rn_9f2a1b7c3d4e5f60",
  "certificate_id": "c_9f2a1b7c3d4e5f60",
  "common_name": "example.com",
  "source": "acme",
  "trigger": "scheduler",
  "outcome": "success",
  "message": "renewed via ACME",
  "not_before": "2026-01-01T00:00:00Z",
  "not_after": "2026-04-01T00:00:00Z",
  "days_added": 90,
  "actor": "scheduler",
  "created_at": "2026-01-01T00:00:00Z"
}
```

| Field | Type | Notes |
| --- | --- | --- |
| `id` | string | Application-generated id (`rn_…`) |
| `certificate_id` | string | The certificate this attempt was for; cascade-deleted with it |
| `common_name` | string | The certificate's common name **at the time of the attempt** |
| `source` | string | `imported` \| `self-signed` \| `acme`, also as of the attempt |
| `trigger` | string | `scheduler` \| `manual` \| `api` |
| `outcome` | string | `success` \| `failed` \| `skipped` |
| `message` | string | Human-readable result or failure detail; `""` when there is none |
| `not_before` | RFC 3339 \| null | Start of the **new** certificate's validity; `null` unless `outcome = success` |
| `not_after` | RFC 3339 \| null | End of the new certificate's validity; `null` unless `outcome = success` |
| `days_added` | int | Days the new `not_after` extends beyond the previous one; `0` for failed / skipped |
| `actor` | string | Username that triggered the attempt, or `scheduler` |
| `created_at` | RFC 3339 | When the attempt ran |

Records are **append-only**: a row is written once and never updated.

## Security notes

- **Private keys never leave the server.** ACME account keys and certificate
  private keys are generated, used and stored server-side; no endpoint returns
  them.
- **Nonces are single-use.** Every JWS request consumes exactly one
  `Replay-Nonce`, so a captured request cannot be replayed.
- **The ACME account key is generated in memory per process** when no key file
  is configured — it is never written to disk in that mode. Configure a key file
  to keep a stable account across restarts.
- **Every renewal attempt is audited.** Each sweep writes a
  `certificate.renewal_run` audit event, and each individual attempt is recorded
  in `certificate_renewals` with its trigger and actor.
- **The HTTP-01 token is looked up exactly**, never used to build a filesystem
  path, so the public challenge endpoint cannot be used to read files.
