package webserver

import (
	"fmt"
	"strings"
)

// renderNginx builds an nginx server block for the vhost.
func renderNginx(o Options) (string, error) {
	var b strings.Builder
	hosts := strings.Join(o.Hostnames(), " ")

	b.WriteString("# OpsBay generated virtual host — do not edit by hand.\n")
	fmt.Fprintf(&b, "# domain: %s\n", o.Domain)
	fmt.Fprintf(&b, "# engine: nginx\n")
	fmt.Fprintf(&b, "# generated: %s\n", o.GeneratedAt.UTC().Format("2006-01-02T15:04:05Z"))
	b.WriteString("\n")

	// ---- HTTP (port 80) ----
	if o.SSL {
		b.WriteString("server {\n")
		b.WriteString("    listen 80;\n")
		b.WriteString("    listen [::]:80;\n")
		fmt.Fprintf(&b, "    server_name %s;\n", hosts)
		b.WriteString("    return 301 https://$host$request_uri;\n")
		b.WriteString("}\n\n")
	} else {
		writeNginxSite(&b, o, hosts, 80, false)
		b.WriteString("\n")
	}

	// ---- HTTPS (port 443) ----
	if o.SSL {
		writeNginxSite(&b, o, hosts, 443, true)
		b.WriteString("\n")
	}

	return b.String(), nil
}

// writeNginxSite writes one nginx server block for the given port.
func writeNginxSite(b *strings.Builder, o Options, hosts string, port int, tls bool) {
	b.WriteString("server {\n")
	fmt.Fprintf(b, "    listen %d;\n", port)
	fmt.Fprintf(b, "    listen [::]:%d;\n", port)
	if tls {
		b.WriteString("    http2 on;\n")
	}
	fmt.Fprintf(b, "    server_name %s;\n", hosts)
	b.WriteString("\n")
	if tls {
		fmt.Fprintf(b, "    ssl_certificate     /etc/letsencrypt/live/%s/fullchain.pem;\n", o.Domain)
		fmt.Fprintf(b, "    ssl_certificate_key /etc/letsencrypt/live/%s/privkey.pem;\n", o.Domain)
		b.WriteString("    ssl_protocols TLSv1.2 TLSv1.3;\n")
		b.WriteString("    ssl_prefer_server_ciphers off;\n")
		b.WriteString("    ssl_session_cache shared:SSL:10m;\n")
		b.WriteString("    ssl_session_timeout 1d;\n")
		b.WriteString("    add_header Strict-Transport-Security \"max-age=31536000; includeSubDomains\" always;\n")
		b.WriteString("\n")
	}
	fmt.Fprintf(b, "    root %s;\n", o.DocumentRoot)
	b.WriteString("    index index.php index.html index.htm;\n")
	fmt.Fprintf(b, "    client_max_body_size %s;\n", o.BodySize)
	b.WriteString("\n")
	fmt.Fprintf(b, "    access_log /var/log/nginx/%s.access.log;\n", o.Domain)
	fmt.Fprintf(b, "    error_log  /var/log/nginx/%s.error.log warn;\n", o.Domain)
	b.WriteString("\n")
	b.WriteString("    add_header X-Content-Type-Options \"nosniff\" always;\n")
	b.WriteString("    add_header X-Frame-Options \"SAMEORIGIN\" always;\n")
	b.WriteString("    add_header Referrer-Policy \"strict-origin-when-cross-origin\" always;\n")
	b.WriteString("\n")
	b.WriteString("    gzip on;\n")
	b.WriteString("    gzip_vary on;\n")
	b.WriteString("    gzip_min_length 1024;\n")
	b.WriteString("    gzip_types text/plain text/css text/javascript application/javascript application/json application/xml image/svg+xml;\n")
	b.WriteString("\n")
	b.WriteString("    location = /favicon.ico { access_log off; log_not_found off; }\n")
	b.WriteString("    location = /robots.txt  { access_log off; log_not_found off; }\n")
	b.WriteString("\n")
	b.WriteString("    location ~ /\\.(?!well-known) { deny all; }\n")
	b.WriteString("\n")

	switch {
	case o.Proxy != "":
		b.WriteString("    location / {\n")
		b.WriteString("        proxy_pass " + o.Proxy + ";\n")
		b.WriteString("        proxy_http_version 1.1;\n")
		b.WriteString("        proxy_set_header Host $host;\n")
		b.WriteString("        proxy_set_header X-Real-IP $remote_addr;\n")
		b.WriteString("        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n")
		b.WriteString("        proxy_set_header X-Forwarded-Proto $scheme;\n")
		b.WriteString("        proxy_set_header Upgrade $http_upgrade;\n")
		b.WriteString("        proxy_set_header Connection \"upgrade\";\n")
		b.WriteString("        proxy_read_timeout 60s;\n")
		b.WriteString("        proxy_buffering off;\n")
		b.WriteString("    }\n")
	case o.PHPVersion != "":
		b.WriteString("    location / {\n")
		b.WriteString("        try_files $uri $uri/ /index.php?$query_string;\n")
		b.WriteString("    }\n")
		b.WriteString("\n")
		b.WriteString("    location ~ \\.php$ {\n")
		fmt.Fprintf(b, "        fastcgi_pass unix:/run/php/php%s-fpm.sock;\n", o.PHPVersion)
		b.WriteString("        fastcgi_index index.php;\n")
		b.WriteString("        include fastcgi_params;\n")
		b.WriteString("        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;\n")
		b.WriteString("        fastcgi_read_timeout 60s;\n")
		b.WriteString("    }\n")
	default:
		b.WriteString("    location / {\n")
		b.WriteString("        try_files $uri $uri/ =404;\n")
		b.WriteString("    }\n")
	}

	b.WriteString("\n")
	b.WriteString("    location ~* \\.(?:css|js|mjs|jpg|jpeg|png|gif|ico|svg|webp|avif|woff|woff2|ttf|eot)$ {\n")
	b.WriteString("        expires 30d;\n")
	b.WriteString("        access_log off;\n")
	b.WriteString("        add_header Cache-Control \"public, max-age=2592000, immutable\";\n")
	b.WriteString("        try_files $uri =404;\n")
	b.WriteString("    }\n")
	b.WriteString("}\n")

}

// renderCaddy builds a Caddyfile site block for the vhost.
func renderCaddy(o Options) (string, error) {
	var b strings.Builder
	hosts := strings.Join(o.Hostnames(), ", ")

	b.WriteString("# OpsBay generated virtual host — do not edit by hand.\n")
	fmt.Fprintf(&b, "# domain: %s\n", o.Domain)
	b.WriteString("# engine: caddy\n")
	fmt.Fprintf(&b, "# generated: %s\n", o.GeneratedAt.UTC().Format("2006-01-02T15:04:05Z"))
	b.WriteString("\n")

	if o.SSL {
		fmt.Fprintf(&b, "%s {\n", hosts)
	} else {
		fmt.Fprintf(&b, "http://%s {\n", hosts)
	}

	if o.Proxy != "" {
		fmt.Fprintf(&b, "    reverse_proxy %s\n", o.Proxy)
	} else {
		fmt.Fprintf(&b, "    root * %s\n", o.DocumentRoot)
		if o.PHPVersion != "" {
			fmt.Fprintf(&b, "    php_fastcgi unix//run/php/php%s-fpm.sock\n", o.PHPVersion)
		}
		b.WriteString("    file_server\n")
	}

	b.WriteString("    encode gzip zstd\n")
	b.WriteString("\n")
	b.WriteString("    header {\n")
	b.WriteString("        X-Content-Type-Options \"nosniff\"\n")
	b.WriteString("        X-Frame-Options \"SAMEORIGIN\"\n")
	b.WriteString("        Referrer-Policy \"strict-origin-when-cross-origin\"\n")
	b.WriteString("    }\n")
	b.WriteString("\n")
	b.WriteString("    log {\n")
	fmt.Fprintf(&b, "        output file /var/log/caddy/%s.access.log\n", o.Domain)
	b.WriteString("        format json\n")
	b.WriteString("    }\n")
	b.WriteString("}\n")
	return b.String(), nil
}
