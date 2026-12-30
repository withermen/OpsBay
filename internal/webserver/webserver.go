// Package webserver renders, validates and (optionally) reloads web server
// virtual-host configuration for the domains managed by OpsBay.
//
// The package is deliberately side-effect free by default: rendering and
// validation never touch the filesystem. Only Manager.Reload talks to the host
// and it refuses to do anything unless reloads were explicitly enabled through
// configuration (OPSBAY_WEBSERVER_RELOAD_ENABLED=true).
package webserver

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/opsbay/opsbay/internal/domain"
)

// Server identifies a supported web server engine.
type Server string

// Supported engines.
const (
	ServerNginx Server = "nginx"
	ServerCaddy Server = "caddy"
)

// Defaults and limits.
const (
	DefaultBodySize = "32m"
	MaxAliases      = 20
	MaxConfigBytes  = 64 * 1024
)

// Issue severities reported by the structural validator.
const (
	SeverityError = "error"
	SeverityWarn  = "warn"
)

// ErrInvalidConfig is returned when a rendered config fails validation or when
// a config file cannot be installed safely.
var ErrInvalidConfig = errors.New("invalid web server config")

var (
	bodySizeRe = regexp.MustCompile(`^[0-9]{1,6}[kKmMgG]?$`)
	proxyRe    = regexp.MustCompile(`^https?://[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:\d{1,5})?(/[A-Za-z0-9._~%/-]*)?$`)
	slugRe     = regexp.MustCompile(`[^a-z0-9]+`)
	// safePathRe keeps document roots free of characters that could terminate
	// or inject a directive into a generated config file.
	safePathRe = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
)

// Options describes the virtual host that should be rendered.
type Options struct {
	// Domain is the primary hostname, e.g. "example.com".
	Domain string
	// DocumentRoot is the absolute directory served for this host.
	DocumentRoot string
	// PHPVersion is a value like "8.3"; empty renders a static-only site.
	PHPVersion string
	// SSL forces TLS: nginx gets a 443 block plus a 301 redirect, Caddy gets
	// automatic HTTPS addresses.
	SSL bool
	// Aliases are additional hostnames served by the same vhost.
	Aliases []string
	// Proxy, when set, renders a reverse-proxy site instead of a PHP site.
	Proxy string
	// BodySize is the max request body, e.g. "32m".
	BodySize string
	// GeneratedAt is stamped into the config header comment.
	GeneratedAt time.Time
}

// Issue is a single problem found by the structural validator.
type Issue struct {
	Severity string `json:"severity"`
	Line     int    `json:"line"`
	Message  string `json:"message"`
}

// Validation is the outcome of a structural config check.
type Validation struct {
	OK     bool    `json:"ok"`
	Issues []Issue `json:"issues"`
}

// Rendered is a generated virtual host plus its validation report.
type Rendered struct {
	Server     Server     `json:"server"`
	Filename   string     `json:"filename"`
	Config     string     `json:"config"`
	Warnings   []string   `json:"warnings"`
	Validation Validation `json:"validation"`
}

// ParseServer normalises a server identifier. An empty value means nginx.
func ParseServer(raw string) (Server, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(ServerNginx):
		return ServerNginx, nil
	case string(ServerCaddy):
		return ServerCaddy, nil
	default:
		return "", fmt.Errorf("%w: unsupported server %q (want nginx or caddy)", domain.ErrInvalid, raw)
	}
}

// ParseAliases splits a comma/whitespace separated alias list, validates every
// entry as a DNS hostname and removes duplicates.
func ParseAliases(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == ';'
	})
	seen := make(map[string]struct{}, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		name := strings.ToLower(strings.TrimSpace(f))
		if name == "" {
			continue
		}
		if err := domain.ValidateHostname(name); err != nil {
			return nil, fmt.Errorf("%w: alias %q is not a valid hostname", domain.ErrInvalid, name)
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
		if len(out) > MaxAliases {
			return nil, fmt.Errorf("%w: at most %d aliases are allowed", domain.ErrInvalid, MaxAliases)
		}
	}
	return out, nil
}

// Normalize validates the options and fills in defaults. It is the single
// trust boundary between user input and the config templates.
func Normalize(o *Options) error {
	o.Domain = strings.ToLower(strings.TrimSpace(o.Domain))
	if err := domain.ValidateHostname(o.Domain); err != nil {
		return err
	}
	o.DocumentRoot = strings.TrimSpace(o.DocumentRoot)
	if err := domain.ValidateDocumentRoot(o.DocumentRoot); err != nil {
		return err
	}
	if !safePathRe.MatchString(o.DocumentRoot) {
		return fmt.Errorf("%w: document_root contains characters that are unsafe in a web server config", domain.ErrInvalid)
	}
	o.PHPVersion = strings.TrimSpace(o.PHPVersion)
	if err := domain.ValidatePHPVersion(o.PHPVersion); err != nil {
		return err
	}
	o.Proxy = strings.TrimSpace(o.Proxy)
	if o.Proxy != "" && !proxyRe.MatchString(o.Proxy) {
		return fmt.Errorf("%w: proxy must look like http://127.0.0.1:3000", domain.ErrInvalid)
	}
	o.BodySize = strings.TrimSpace(o.BodySize)
	if o.BodySize == "" {
		o.BodySize = DefaultBodySize
	}
	if !bodySizeRe.MatchString(o.BodySize) {
		return fmt.Errorf("%w: body_size must look like 32m", domain.ErrInvalid)
	}
	if len(o.Aliases) > MaxAliases {
		return fmt.Errorf("%w: at most %d aliases are allowed", domain.ErrInvalid, MaxAliases)
	}
	clean := make([]string, 0, len(o.Aliases))
	seen := make(map[string]struct{}, len(o.Aliases))
	for _, a := range o.Aliases {
		name := strings.ToLower(strings.TrimSpace(a))
		if name == "" || name == o.Domain {
			continue
		}
		if err := domain.ValidateHostname(name); err != nil {
			return fmt.Errorf("%w: alias %q is not a valid hostname", domain.ErrInvalid, name)
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		clean = append(clean, name)
	}
	o.Aliases = clean
	if o.GeneratedAt.IsZero() {
		o.GeneratedAt = time.Now().UTC()
	}
	return nil
}

// Render produces the config file for the requested engine.
func Render(server Server, o Options) (*Rendered, error) {
	if err := Normalize(&o); err != nil {
		return nil, err
	}
	var (
		cfg      string
		filename string
		warnings []string
		err      error
	)
	switch server {
	case ServerNginx:
		cfg, err = renderNginx(o)
		filename = o.Domain + ".conf"
	case ServerCaddy:
		cfg, err = renderCaddy(o)
		filename = o.Domain + ".caddy"
		if o.BodySize != DefaultBodySize {
			warnings = append(warnings, "body_size is an nginx-only option; Caddy uses its own request body limits.")
		}
	default:
		return nil, fmt.Errorf("%w: unsupported server %q", domain.ErrInvalid, server)
	}
	if err != nil {
		return nil, err
	}
	if !o.SSL && o.Proxy == "" && o.PHPVersion == "" {
		warnings = append(warnings, "PHP is not enabled for this domain; rendering a static-only site block.")
	}
	if o.SSL {
		warnings = append(warnings, "TLS certificate paths assume a Let's Encrypt lineage at /etc/letsencrypt/live/"+o.Domain+"/.")
	}
	if o.Proxy != "" && o.PHPVersion != "" {
		warnings = append(warnings, "A reverse proxy target is set, so the PHP-FPM block is omitted.")
	}
	if warnings == nil {
		warnings = []string{}
	}
	return &Rendered{
		Server:     server,
		Filename:   filename,
		Config:     cfg,
		Warnings:   warnings,
		Validation: ValidateConfig(server, cfg),
	}, nil
}

// Hostnames returns the primary domain followed by its aliases.
func (o Options) Hostnames() []string {
	out := make([]string, 0, 1+len(o.Aliases))
	out = append(out, o.Domain)
	out = append(out, o.Aliases...)
	return out
}

// Slug is a config-safe identifier derived from the domain name.
func (o Options) Slug() string {
	s := slugRe.ReplaceAllString(strings.ToLower(o.Domain), "_")
	return strings.Trim(s, "_")
}

// ProxyHost strips the scheme from the proxy target (used by nginx upstreams).
func (o Options) ProxyHost() string {
	p := o.Proxy
	p = strings.TrimPrefix(p, "http://")
	p = strings.TrimPrefix(p, "https://")
	if i := strings.IndexByte(p, '/'); i >= 0 {
		p = p[:i]
	}
	return p
}

// CaddySize converts an nginx-style size ("32m") into a Caddy size ("32MB").
func CaddySize(size string) string {
	if size == "" {
		return ""
	}
	unit := ""
	digits := size
	switch last := size[len(size)-1]; last {
	case 'k', 'K':
		unit, digits = "KB", size[:len(size)-1]
	case 'm', 'M':
		unit, digits = "MB", size[:len(size)-1]
	case 'g', 'G':
		unit, digits = "GB", size[:len(size)-1]
	}
	return digits + unit
}
