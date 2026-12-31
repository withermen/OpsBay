# OpsBay file manager

The file manager gives the panel a jailed view of a single directory tree on the
host and exposes it through `/api/v1/files*`. Everything it can touch lives under
one **file-manager root** — by default `/tmp/opsbay-data/files`, overridable with
`OPSBAY_FILES_ROOT` — and OpsBay refuses any path that resolves outside it.

Five things live here:

- **Browsing** — list a directory (`GET /api/v1/files`), stat a single entry
  (`GET /api/v1/files/stat`) and measure a subtree (`GET /api/v1/files/usage`).
- **Text editing** — read a file into the editor (`GET /api/v1/files/content`)
  and write it back (`PUT /api/v1/files/content`), with `truncated` / `binary`
  flags so the UI never saves a file it could not fully read.
- **Directory operations** — `mkdir`, `rename`, `chmod` and `delete`
  (recursive delete requires `recursive=1`).
- **Transfer** — multipart upload (`POST /api/v1/files/upload`) and raw-byte
  download (`GET /api/v1/files/download`).
- **Archives** — `compress` into `tar.gz` or `zip`, and `extract` with
  zip-slip / tar path-traversal rejection.

See [`API_CONTRACT.md`](API_CONTRACT.md#file-manager) for the condensed endpoint
table.

## Configuration

| Env var | Default | Purpose |
| --- | --- | --- |
| `OPSBAY_FILES_ROOT` | `/tmp/opsbay-data/files` | The **file-manager root**. Every path in the API is resolved relative to this directory and nothing outside it is reachable |

The root is created on first use if it does not exist. All paths in requests and
responses are **relative to the root** — `""` means the root itself, `"sites"`
means `<root>/sites`, `"sites/index.html"` means `<root>/sites/index.html`.
Absolute paths in requests are rejected with `400 invalid_path`.

## The `FileEntry` object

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

| Field | Type | Notes |
| --- | --- | --- |
| `name` | string | Base name of the entry (no directory part) |
| `path` | string | Path **relative to the file-manager root**; never absolute, never contains `..` |
| `is_dir` | bool | `true` for directories |
| `is_symlink` | bool | `true` when the entry itself is a symlink. A symlink is reported, not followed, when it would leave the root |
| `size` | int | Size in bytes; `0` for directories |
| `mode` | string | Permission bits as a 4-digit octal string, e.g. `"0644"`, `"0755"` |
| `mod_time` | RFC 3339 | Last modification time |
| `ext` | string | Lowercased extension **including the dot** (`".html"`), or `""` when the name has none |

## Endpoints

All `/api/v1/files*` endpoints require authentication. Reads are open to any
authenticated role; every mutation requires **`admin` or `operator`** (`viewer`
gets 403 `forbidden`).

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

### `GET /api/v1/files?path=&hidden=1`

Lists a directory. `path` defaults to `""` (the root). Hidden entries (leading
`.` ) are omitted unless `hidden=1`.

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  'http://127.0.0.1:2082/api/v1/files?path=sites&hidden=1'
```

200 →
```json
{
  "path": "sites",
  "root": "/tmp/opsbay-data/files",
  "parent": "",
  "entries": [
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
  ],
  "total": 1
}
```

- `root` is the resolved absolute file-manager root, so the UI can show where the
  jail sits.
- `parent` is the parent path **relative to the root**, or `""` when `path` is
  already the root (the UI disables "up" in that case).
- `total` is the number of entries returned.

Errors: 400 `invalid_path`, 404 `not_found`.

### `GET /api/v1/files/stat?path=`

Metadata for a single entry.

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  'http://127.0.0.1:2082/api/v1/files/stat?path=sites/index.html'
```

200 → `{ "entry": FileEntry }`
404 `not_found` when the path does not exist.

### `GET /api/v1/files/content?path=`

Reads a file for the editor.

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  'http://127.0.0.1:2082/api/v1/files/content?path=sites/index.html'
```

200 →
```json
{
  "path": "sites/index.html",
  "content": "<!doctype html>\n<h1>Hello</h1>\n",
  "size": 1024,
  "truncated": false,
  "binary": false,
  "mode": "0644",
  "mod_time": "2026-01-01T00:00:00Z"
}
```

- `size` is the full on-disk size in bytes.
- `truncated` is `true` when the file is larger than the read cap and `content`
  holds only the leading part.
- `binary` is `true` when the content is not valid UTF-8 text; `content` is then
  empty.
- **When either flag is `true` the UI must not save** — writing the buffer back
  would destroy the rest of the file.

Errors: 400 `invalid_path`, 404 `not_found`, 413 `too_large`.

### `PUT /api/v1/files/content` (admin | operator)

Writes a text file. Creates the file when it does not exist.

Request:
```json
{ "path": "sites/index.html", "content": "<!doctype html>\n<h1>Hello</h1>\n" }
```

```bash
curl -s -X PUT -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"path":"sites/notes.txt","content":"hello\n"}' \
  'http://127.0.0.1:2082/api/v1/files/content'
```

200 → `{ "entry": FileEntry, "created": false }`

- `created` is `true` when the write created a new file, `false` when an existing
  file was overwritten.
- The write is capped; a body over the limit is refused with 413 `too_large`
  before anything is written.

Errors: 400 `invalid_path`, 404 `not_found` (missing parent directory),
409 `conflict` (the path is a directory), 413 `too_large`, 403 `forbidden`.

### `POST /api/v1/files/mkdir` (admin | operator)

Request: `{ "path": "sites/assets" }`

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"path":"sites/assets"}' \
  'http://127.0.0.1:2082/api/v1/files/mkdir'
```

201 → `{ "entry": FileEntry }`
Errors: 400 `invalid_path`, 409 `conflict` (already exists), 403 `forbidden`.

### `POST /api/v1/files/rename` (admin | operator)

Moves or renames an entry. Both paths are relative to the root.

Request: `{ "from": "sites/notes.txt", "to": "sites/notes-old.txt" }`

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"from":"sites/notes.txt","to":"sites/notes-old.txt"}' \
  'http://127.0.0.1:2082/api/v1/files/rename'
```

200 → `{ "entry": FileEntry }` (the entry at its **new** path)
Errors: 400 `invalid_path`, 404 `not_found` (source missing), 409 `conflict`
(destination exists), 403 `forbidden`.

### `POST /api/v1/files/chmod` (admin | operator)

Request: `{ "path": "sites/run.sh", "mode": "0755" }`

`mode` is an **octal string**, not a number — `"0644"`, `"0755"`, `"0600"`.

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"path":"sites/run.sh","mode":"0755"}' \
  'http://127.0.0.1:2082/api/v1/files/chmod'
```

200 → `{ "entry": FileEntry }` with the new `mode`
Errors: 400 `invalid_path`, 404 `not_found`, 403 `forbidden`.

### `DELETE /api/v1/files?path=&recursive=1` (admin | operator)

```bash
curl -s -X DELETE -H "Authorization: Bearer $TOKEN" \
  'http://127.0.0.1:2082/api/v1/files?path=sites/old&recursive=1'
```

200 → `{ "ok": true }`

Deleting a **non-empty directory without `recursive=1`** returns
**409 `directory_not_empty`** and removes nothing — the UI asks for confirmation
and retries with `recursive=1`.

Errors: 400 `invalid_path`, 404 `not_found`, 409 `directory_not_empty`,
403 `forbidden`.

### `POST /api/v1/files/upload?path=<dir>` (admin | operator)

`multipart/form-data` with a **repeated `file` form field** — one part per file.
`path` is the destination directory relative to the root (`""` = root).

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -F 'file=@./index.html' -F 'file=@./style.css' \
  'http://127.0.0.1:2082/api/v1/files/upload?path=sites'
```

201 →
```json
{
  "uploaded": [ { "name": "index.html", "path": "sites/index.html", "...": "..." } ],
  "total": 2
}
```

- `uploaded` lists a `FileEntry` per accepted part; `total` is how many were
  stored.
- A part over the size cap is refused with **413 `too_large`** and nothing from
  that request is kept.

Errors: 400 `invalid_path`, 404 `not_found` (destination directory missing),
413 `too_large`, 403 `forbidden`.

### `GET /api/v1/files/download?path=`

Streams the raw bytes of a file with
`Content-Disposition: attachment; filename="…"`.

```bash
curl -s -H "Authorization: Bearer $TOKEN" -OJ \
  'http://127.0.0.1:2082/api/v1/files/download?path=sites/index.html'
```

Download is a read, so `viewer` may call it. Errors: 400 `invalid_path`,
404 `not_found`.

### `POST /api/v1/files/compress` (admin | operator)

Packs one or more entries into a new archive.

Request:
```json
{ "paths": ["sites/index.html", "sites/style.css"], "dest": "sites/site.zip", "format": "zip" }
```

`format` is `"tar.gz"` or `"zip"`.

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"paths":["sites/index.html","sites/style.css"],"dest":"sites/site.zip","format":"zip"}' \
  'http://127.0.0.1:2082/api/v1/files/compress'
```

201 → `{ "entry": FileEntry }` (the archive that was created)
Errors: 400 `invalid_path`, 400 `unsupported_archive` (unknown `format`),
404 `not_found` (a source path is missing), 409 `conflict` (`dest` exists),
403 `forbidden`.

### `POST /api/v1/files/extract` (admin | operator)

Unpacks a `.zip` or `.tar.gz` archive.

Request: `{ "path": "sites/site.zip", "dest": "sites/unpacked" }`

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"path":"sites/site.zip","dest":"sites/unpacked"}' \
  'http://127.0.0.1:2082/api/v1/files/extract'
```

200 → `{ "extracted": 12, "dest": "sites/unpacked" }`

- `extracted` is the number of entries written.
- **Every archive entry path is validated before anything is written.** An entry
  that would land outside `dest` (a `../` component, an absolute path, or a
  symlink pointing out of the tree — "zip-slip" / tar path traversal) is rejected
  and the whole call fails with **422 `invalid_archive`**; no partial tree is
  left behind.

Errors: 400 `invalid_path`, 400 `unsupported_archive`, 404 `not_found`,
422 `invalid_archive`, 403 `forbidden`.

### `GET /api/v1/files/usage?path=`

Recursive size accounting for a subtree, used by the directory header in the UI.

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  'http://127.0.0.1:2082/api/v1/files/usage?path=sites'
```

200 → `{ "path": "sites", "files": 42, "dirs": 5, "bytes": 1048576 }`

- `files` / `dirs` are counts **below** `path`; `bytes` is the total size of the
  files.

Errors: 400 `invalid_path`, 404 `not_found`.

## Error codes

Errors use the standard envelope
`{"error":{"code":"string","message":"string"}}`.

| Code | HTTP | When |
| --- | --- | --- |
| `invalid_path` | 400 | The path is absolute, contains `..` or a NUL byte, is otherwise malformed, or resolves outside the file-manager root |
| `not_found` | 404 | The path does not exist |
| `conflict` | 409 | The destination already exists (`mkdir`, `rename`, `compress`) or a file write targets a directory |
| `directory_not_empty` | 409 | `DELETE` on a non-empty directory without `recursive=1` |
| `too_large` | 413 | A read, write or upload exceeds its size cap |
| `unsupported_archive` | 400 | `format` is not `tar.gz` / `zip`, or the archive type cannot be extracted |
| `invalid_archive` | 422 | An archive entry failed path validation (zip-slip / tar traversal) |
| `forbidden` | 403 | `viewer` role attempted a mutation |

## Security model

- **Root jail.** Every path is joined to `OPSBAY_FILES_ROOT` and resolved with
  `filepath.Clean` + symlink resolution; the result must still be inside the root
  or the call fails with `invalid_path`. The jail is re-checked after symlink
  resolution, so a symlink pointing at `/etc/passwd` is not readable.
- **Traversal rejection.** `..` segments, absolute paths and NUL bytes are
  rejected outright — they never reach the filesystem.
- **Symlink-escape rejection.** Symlinks are reported (`is_symlink`) but a target
  outside the root is refused for reads, writes, deletes and archive extraction.
- **Zip-slip / tar traversal.** Archive entries are validated one by one before
  extraction; a single bad entry fails the whole call with `invalid_archive`.
- **Size caps.** Reads (`GET /content`), writes (`PUT /content`) and uploads are
  all capped; over-limit reads return `truncated: true`, over-limit writes and
  uploads return `413 too_large`.
- **RBAC.** `viewer` is read-only; `admin` and `operator` may mutate. Enforced
  server-side by middleware on every mutating route.
- **Audit trail.** Every mutation writes an audit event (see
  [Audit actions](#audit-actions)).
- **No shell.** Archives are built and unpacked with Go's own `archive/tar`,
  `archive/zip` and `compress/gzip` — no `tar`/`zip` subprocess, no shell
  interpolation.

## Audit actions

Every mutation writes an audit event (see `GET /api/v1/audit`):

| Action | Written by |
| --- | --- |
| `file.write` | `PUT /api/v1/files/content` |
| `file.mkdir` | `POST /api/v1/files/mkdir` |
| `file.rename` | `POST /api/v1/files/rename` |
| `file.chmod` | `POST /api/v1/files/chmod` |
| `file.delete` | `DELETE /api/v1/files` |
| `file.upload` | `POST /api/v1/files/upload` |
| `file.download` | `GET /api/v1/files/download` |
| `file.compress` | `POST /api/v1/files/compress` |
| `file.extract` | `POST /api/v1/files/extract` |

The `target` of each event is the affected path, relative to the file-manager
root.

## The `/files` page

The React control panel exposes the module at **`/files`** (sidebar → *Files*).
It is a single page with a directory listing, a toolbar and a set of modals.

**Breadcrumbs.** The top bar shows the current path as clickable breadcrumbs
starting at the file-manager root (`Files / sites / assets`). The root crumb is
always present; clicking any crumb navigates to that directory. The `root` field
of the listing response is shown as a hint so operators can see which host
directory the jail maps to. A "hidden files" toggle maps to `hidden=1`.

**Listing.** A table of the current directory: name (with a folder/file icon and
a symlink marker when `is_symlink` is set), size, mode and modification time.
Directories sort first and open on click. A per-row menu offers *Edit*,
*Rename*, *Chmod*, *Download* and *Delete*; the header shows the recursive usage
from `GET /api/v1/files/usage`.

**Upload.** The *Upload* button opens a file picker (multi-select). Selected
files are sent as a `multipart/form-data` request with one `file` part each to
`POST /api/v1/files/upload?path=<current dir>`. Progress is shown per batch and
the listing refreshes when it finishes. A `413 too_large` is surfaced as a toast
naming the cap.

**Editor.** Clicking a text file opens a full-screen editor backed by
`GET /api/v1/files/content`. Saving issues `PUT /api/v1/files/content` and
reports whether the file was created or overwritten. When the response carries
`truncated: true` or `binary: true` the editor opens **read-only** with a banner
explaining that the file cannot be safely saved from the browser.

**Chmod.** *Chmod* opens a small modal with the current `mode` pre-filled and
validates that the input is a 4-digit octal string before posting to
`POST /api/v1/files/chmod`.

**Compress / Extract.** Multi-select in the listing enables *Compress*: a modal
asks for the destination archive name and the format (`tar.gz` or `zip`) and
posts to `POST /api/v1/files/compress`. *Extract* appears on archive rows and
asks for a destination directory, posting to `POST /api/v1/files/extract`; an
`invalid_archive` response is shown as a blocking error naming the offending
entry.

**Delete.** Deleting a directory first calls `DELETE` without `recursive`. On
`409 directory_not_empty` the UI re-prompts with a clear "delete N items
recursively" confirmation and retries with `recursive=1`.

**Viewer role.** For `viewer` accounts every mutating control (upload, editor
save, mkdir, rename, chmod, delete, compress, extract) is hidden or disabled;
browse, download and usage remain available.

## Limitations / next steps

- **Single local root.** There is one jail configured by `OPSBAY_FILES_ROOT` and
  it is always local disk. No S3 / SFTP / remote-storage backend yet, and no
  per-domain document-root binding — the tree is flat under the root.
- **No chroot syscall.** Isolation is path validation in Go, not an OS-level
  `chroot` or mount namespace. OpsBay resolves and re-checks every path, but the
  process itself still runs with the privileges it was started with; run the
  panel as an unprivileged user and keep the root owned accordingly.
- **Text-only editor.** The editor reads and writes UTF-8 text. Binary files
  (`binary: true`) and files over the read cap (`truncated: true`) are
  read-only; there is no hex view, no image preview and no diff.
- **No streaming/chunked uploads.** Uploads are capped in a single request; there
  is no resumable upload for very large files.
- **No trash / undo.** Deletes are immediate and unrecoverable; `recursive=1`
  removes a whole subtree in one go.
- **Archives are `tar.gz` and `zip` only** — no `.tar.bz2`, `.xz` or `.7z`.
- **No file locking or conflict detection.** Two operators saving the same file
  last-write-wins; `mod_time` is returned so the UI can warn, but there is no
  optimistic lock.
- **Next steps:** S3-compatible backend, per-domain document-root shortcuts,
  chunked uploads, file search, and a trash/restore flow.
