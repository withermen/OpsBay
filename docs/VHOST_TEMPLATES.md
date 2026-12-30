# OpsBay vhost templates

`GET /api/v1/domains/{id}/vhost` renders a ready-to-drop virtual-host configuration
from a stored `Domain` record. Two template engines are supported — **nginx**
(default) and **caddy** — selected with the `server` query parameter.

The endpoint is a pure renderer: it returns the config as text in the JSON response
(`config`, plus `filename`, `warnings` and a structural `validation` result). It does
**not** write files and does **not** touch a running web server. Writing and reloading
only happens when `OPSBAY_WEBSERVER_RELOAD_ENABLED=true`; the default is `false`
(dry-run), so a mis-generated config can never take down a live site.

See [`API_CONTRACT.md`](API_CONTRACT.md#web-server-config-generator) for the full
request/response contract.

## Inputs

| Source | Used for |
| --- | --- |
| `domain.name` | `server_name` / site address, log file names, config filename |
| `domain.document_root` | `root` / `document root` |
| `domain.php_version` | PHP-FPM socket when set (`8.3` → `/run/php/php8.3-fpm.sock`) |
| `domain.ssl_enabled` | default for the TLS block / `tls` directive |
| `?https=1\|0` | overrides `ssl_enabled` |
| `?proxy=` | render a reverse-proxy site instead of PHP/static |
| `?aliases=` | extra hostnames (max 20) |
| `?body_size=` | max request body size (default `32m`) |

## nginx template

The generated file is one `server { ... }` block (two when HTTPS is forced: an
HTTP block that 301-redirects to HTTPS, plus the TLS block).

Contents:

- **`listen`** — `listen 80;` for plain HTTP, `listen 443 ssl;` (plus `http2`) for the
  TLS block. IPv6 listeners are emitted alongside.
- **`server_name`** — the domain name followed by any `aliases`, space-separated.
- **`root`** — the domain's `document_root`.
- **`index`** — `index index.php index.html index.htm;`
- **`client_max_body_size`** — from `body_size` (default `32m`).
- **Access/error logs** — `/var/log/nginx/<domain>.access.log` and
  `/var/log/nginx/<domain>.error.log`.
- **Static asset caching** — a `location` block matching common static extensions
  (`css|js|png|jpg|jpeg|gif|ico|svg|webp|woff|woff2|ttf|eot`) with
  `expires 30d;` and `access_log off;`.
- **gzip** — `gzip on;` with the usual text/JSON/JS/CSS types.
- **`try_files`** — `try_files $uri $uri/ /index.php?$query_string;` in the PHP
  location (or `try_files $uri $uri/ =404;` for a static site).
- **PHP-FPM** — when `php_version` is set, a `location ~ \.php$` block with
  `fastcgi_pass unix:/run/php/php<ver>-fpm.sock;` plus the standard
  `fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;` set.
  When no PHP version is set, no PHP location is emitted and a warning is returned
  (`"PHP is not enabled for this domain; rendering a static site block."`).
- **Reverse proxy** — when `?proxy=` is given, a `location /` block with
  `proxy_pass http://127.0.0.1:3000;` and the usual
  `proxy_set_header Host $host;` / `X-Real-IP` / `X-Forwarded-For` /
  `X-Forwarded-Proto` headers, instead of the PHP/static handling.
- **HTTPS redirect** — when HTTPS is forced, the port-80 block contains
  `return 301 https://$host$request_uri;`.

### Example — nginx, PHP 8.3, HTTPS

```nginx
# OpsBay generated vhost — domain example.com (nginx)
# generated_at: 2026-01-01T00:00:00Z

server {
    listen 80;
    listen [::]:80;
    server_name example.com www.example.com;

    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name example.com www.example.com;

    root /var/www/example.com;
    index index.php index.html index.htm;

    client_max_body_size 32m;

    access_log /var/log/nginx/example.com.access.log;
    error_log  /var/log/nginx/example.com.error.log;

    gzip on;
    gzip_types text/plain text/css application/json application/javascript text/xml application/xml;

    location ~* \.(css|js|png|jpg|jpeg|gif|ico|svg|webp|woff|woff2|ttf|eot)$ {
        expires 30d;
        access_log off;
    }

    location / {
        try_files $uri $uri/ /index.php?$query_string;
    }

    location ~ \.php$ {
        include fastcgi_params;
        fastcgi_pass unix:/run/php/php8.3-fpm.sock;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
    }
}
```

### Example — nginx reverse proxy

```nginx
# OpsBay generated vhost — domain app.example.com (nginx, reverse proxy)

server {
    listen 80;
    listen [::]:80;
    server_name app.example.com;

    client_max_body_size 32m;

    access_log /var/log/nginx/app.example.com.access.log;
    error_log  /var/log/nginx/app.example.com.error.log;

    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

## Caddy template

Caddy's config is a single site block keyed by the domain name.

Contents:

- **Site address** — `example.com, www.example.com { ... }` (the domain plus aliases).
- **`root * <document_root>`** — the document root.
- **`php_fastcgi unix//run/php/php<ver>-fpm.sock`** — emitted when `php_version` is
  set. Omitted for a static site (with the same warning as nginx).
- **`file_server`** — serves the static files from the root.
- **`encode gzip`** — response compression.
- **`reverse_proxy`** — replaces `php_fastcgi` + `file_server` when `?proxy=` is given.
- **`tls`** — emitted when HTTPS is forced (or `ssl_enabled` is true); Caddy then
  provisions the certificate automatically.
- **`request_body { max_size <body_size> }`** — from the `body_size` parameter.
- **Logs** — access/error log directives pointing at `/var/log/caddy/<domain>.log`.

### Example — caddy, PHP 8.3, HTTPS

```caddyfile
# OpsBay generated vhost — domain example.com (caddy)
# generated_at: 2026-01-01T00:00:00Z

example.com, www.example.com {
	root * /var/www/example.com

	tls

	encode gzip
	request_body {
		max_size 32m
	}

	php_fastcgi unix//run/php/php8.3-fpm.sock
	file_server

	log {
		output file /var/log/caddy/example.com.log
	}
}
```

### Example — caddy reverse proxy

```caddyfile
# OpsBay generated vhost — domain app.example.com (caddy, reverse proxy)

app.example.com {
	reverse_proxy http://127.0.0.1:3000

	encode gzip
	request_body {
		max_size 32m
	}

	log {
		output file /var/log/caddy/app.example.com.log
	}
}
```

## Validation

Every rendered config is checked structurally before it is returned. The result is
attached to the response as `validation`:

```json
{ "ok": true, "issues": [] }
```

Each issue is `{ "severity": "error" | "warn", "line": 0, "message": "..." }`.
`ok` is `true` only when no `error`-severity issue is present. Warnings (for example
"PHP is not enabled for this domain") are also surfaced in the top-level `warnings`
array and do not fail the request.

## Security posture

- **Everything user-controlled is validated before it is rendered.** The domain name,
  document root, aliases and proxy URL are checked against the same rules the rest of
  the API uses (hostname regex, absolute traversal-free path, `http(s)://host[:port]`
  proxy form, DNS-name aliases capped at 20). A value that does not match — including
  one carrying config-injection characters such as `;`, `{`, `}`, newlines, quotes or
  `$` — is rejected with **400 `invalid_input`** and never reaches a template.
- **`body_size` is pattern-checked** (`^[0-9]{1,6}[kKmMgG]?$`), so it cannot smuggle
  directives into the rendered file.
- **No shell interpolation.** Templates are rendered with Go's text templating from
  already-validated values; nothing is passed to a shell.
- **Dry-run by default.** `OPSBAY_WEBSERVER_RELOAD_ENABLED` defaults to `false`.
  Unless it is explicitly set to `true`, OpsBay never writes a config file to
  `/etc/nginx/conf.d` or `/etc/caddy/sites` and never reloads a real web server —
  the endpoint only returns text.
- **Read-only discovery.** `GET /api/v1/webserver/status` only looks the binaries up on
  `PATH` (or the `OPSBAY_NGINX_BIN` / `OPSBAY_CADDY_BIN` overrides) and reads
  `<bin> version`; it never mutates anything.
