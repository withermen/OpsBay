package webserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opsbay/opsbay/internal/domain"
)

func baseOptions() Options {
	return Options{
		Domain:       "example.com",
		DocumentRoot: "/var/www/example.com",
		PHPVersion:   "8.3",
		GeneratedAt:  time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func TestParseServer(t *testing.T) {
	cases := []struct {
		in   string
		want Server
		err  bool
	}{
		{"", ServerNginx, false},
		{"nginx", ServerNginx, false},
		{"NGINX", ServerNginx, false},
		{" caddy ", ServerCaddy, false},
		{"apache", "", true},
	}
	for _, tc := range cases {
		got, err := ParseServer(tc.in)
		if tc.err {
			if err == nil {
				t.Fatalf("ParseServer(%q): expected error", tc.in)
			}
			if !errors.Is(err, domain.ErrInvalid) {
				t.Fatalf("ParseServer(%q): want ErrInvalid, got %v", tc.in, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseServer(%q): unexpected error %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseServer(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseAliases(t *testing.T) {
	got, err := ParseAliases("www.example.com, example.net ;WWW.EXAMPLE.COM")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 || got[0] != "www.example.com" || got[1] != "example.net" {
		t.Fatalf("unexpected aliases: %#v", got)
	}
	if _, err := ParseAliases("not a host"); err == nil {
		t.Fatal("expected error for invalid alias")
	}
	if _, err := ParseAliases("bad_host.example.com"); err == nil {
		t.Fatal("expected error for underscore hostname")
	}
	many := make([]string, 0, MaxAliases+2)
	for i := 0; i < MaxAliases+2; i++ {
		many = append(many, "a"+string(rune('a'+i%26))+string(rune('a'+i/26))+"x.example.com")
	}
	if _, err := ParseAliases(strings.Join(many, ",")); err == nil {
		t.Fatal("expected error when exceeding MaxAliases")
	}
}

func TestNormalizeRejectsUnsafeInput(t *testing.T) {
	base := baseOptions()
	cases := map[string]func(*Options){
		"bad domain":        func(o *Options) { o.Domain = "not a domain" },
		"relative root":     func(o *Options) { o.DocumentRoot = "var/www" },
		"traversal root":    func(o *Options) { o.DocumentRoot = "/var/www/../../etc" },
		"injection in root": func(o *Options) { o.DocumentRoot = "/var/www/x; include /etc/passwd" },
		"brace in root":     func(o *Options) { o.DocumentRoot = "/var/www/{x}" },
		"bad php":           func(o *Options) { o.PHPVersion = "8" },
		"bad proxy":         func(o *Options) { o.Proxy = "127.0.0.1:3000" },
		"proxy injection":   func(o *Options) { o.Proxy = "http://127.0.0.1:3000; include /etc/passwd" },
		"bad body size":     func(o *Options) { o.BodySize = "32 megabytes" },
	}
	for name, mutate := range cases {
		o := base
		mutate(&o)
		if err := Normalize(&o); err == nil {
			t.Fatalf("%s: expected validation error", name)
		} else if !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("%s: want ErrInvalid, got %v", name, err)
		}
	}
}

func TestNormalizeDefaults(t *testing.T) {
	o := Options{Domain: " Example.COM ", DocumentRoot: "/var/www/example.com", Aliases: []string{"example.com", "www.example.com"}}
	if err := Normalize(&o); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if o.Domain != "example.com" {
		t.Fatalf("domain not normalised: %q", o.Domain)
	}
	if o.BodySize != DefaultBodySize {
		t.Fatalf("body size default = %q", o.BodySize)
	}
	if o.GeneratedAt.IsZero() {
		t.Fatal("GeneratedAt not defaulted")
	}
	if len(o.Aliases) != 1 || o.Aliases[0] != "www.example.com" {
		t.Fatalf("aliases not de-duplicated against the primary domain: %#v", o.Aliases)
	}
}

func TestRenderNginxPHPSite(t *testing.T) {
	o := baseOptions()
	o.Aliases = []string{"www.example.com"}
	o.SSL = true
	o.BodySize = "64m"

	r, err := Render(ServerNginx, o)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if r.Filename != "example.com.conf" {
		t.Fatalf("filename = %q", r.Filename)
	}
	if !r.Validation.OK {
		t.Fatalf("expected valid config, issues: %#v", r.Validation.Issues)
	}
	for _, want := range []string{
		"listen 80;",
		"listen 443;",
		"server_name example.com www.example.com;",
		"root /var/www/example.com;",
		"client_max_body_size 64m;",
		"fastcgi_pass unix:/run/php/php8.3-fpm.sock;",
		"ssl_certificate     /etc/letsencrypt/live/example.com/fullchain.pem;",
		"return 301 https://$host$request_uri;",
		"try_files $uri $uri/ /index.php?$query_string;",
	} {
		if !strings.Contains(r.Config, want) {
			t.Errorf("config missing %q\n%s", want, r.Config)
		}
	}
	if strings.Contains(r.Config, "proxy_pass") {
		t.Error("PHP site must not contain proxy_pass")
	}
}

func TestRenderNginxStaticSite(t *testing.T) {
	o := baseOptions()
	o.PHPVersion = ""
	r, err := Render(ServerNginx, o)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !r.Validation.OK {
		t.Fatalf("expected valid config, issues: %#v", r.Validation.Issues)
	}
	if strings.Contains(r.Config, "fastcgi_pass") {
		t.Error("static site must not reference fastcgi_pass")
	}
	if !strings.Contains(r.Config, "try_files $uri $uri/ =404;") {
		t.Errorf("static site missing try_files fallback:\n%s", r.Config)
	}
	if len(r.Warnings) == 0 {
		t.Error("expected a warning about PHP being disabled")
	}
}

func TestRenderNginxProxySite(t *testing.T) {
	o := baseOptions()
	o.PHPVersion = ""
	o.Proxy = "http://127.0.0.1:3000"
	r, err := Render(ServerNginx, o)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !r.Validation.OK {
		t.Fatalf("expected valid config, issues: %#v", r.Validation.Issues)
	}
	if !strings.Contains(r.Config, "proxy_pass http://127.0.0.1:3000;") {
		t.Errorf("missing proxy_pass:\n%s", r.Config)
	}
	if !strings.Contains(r.Config, "proxy_set_header Upgrade $http_upgrade;") {
		t.Errorf("missing websocket upgrade header:\n%s", r.Config)
	}
	if strings.Contains(r.Config, "fastcgi_pass") {
		t.Error("proxy site must not contain fastcgi_pass")
	}
}

func TestRenderCaddy(t *testing.T) {
	o := baseOptions()
	o.Aliases = []string{"www.example.com"}
	r, err := Render(ServerCaddy, o)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if r.Filename != "example.com.caddy" {
		t.Fatalf("filename = %q", r.Filename)
	}
	if !r.Validation.OK {
		t.Fatalf("expected valid config, issues: %#v", r.Validation.Issues)
	}
	for _, want := range []string{
		"http://example.com, www.example.com {",
		"root * /var/www/example.com",
		"php_fastcgi unix//run/php/php8.3-fpm.sock",
		"file_server",
		"encode gzip zstd",
	} {
		if !strings.Contains(r.Config, want) {
			t.Errorf("caddy config missing %q\n%s", want, r.Config)
		}
	}

	// HTTPS variant drops the http:// scheme so Caddy issues a certificate.
	o.SSL = true
	r2, err := Render(ServerCaddy, o)
	if err != nil {
		t.Fatalf("Render https: %v", err)
	}
	if strings.HasPrefix(r2.Config, "#") && strings.Contains(r2.Config, "http://example.com") {
		t.Error("https caddy site must not force the http:// scheme")
	}
	if !strings.Contains(r2.Config, "\nexample.com, www.example.com {") {
		t.Errorf("expected bare host addresses for TLS:\n%s", r2.Config)
	}
}

func TestRenderCaddyProxy(t *testing.T) {
	o := baseOptions()
	o.PHPVersion = ""
	o.Proxy = "http://127.0.0.1:8080"
	r, err := Render(ServerCaddy, o)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !r.Validation.OK {
		t.Fatalf("expected valid config, issues: %#v", r.Validation.Issues)
	}
	if !strings.Contains(r.Config, "reverse_proxy http://127.0.0.1:8080") {
		t.Errorf("missing reverse_proxy:\n%s", r.Config)
	}
	if strings.Contains(r.Config, "file_server") {
		t.Error("proxy site must not serve files")
	}
}

func TestValidateConfigCatchesStructuralErrors(t *testing.T) {
	cases := []struct {
		name   string
		server Server
		config string
		want   string
	}{
		{
			name:   "unclosed block",
			server: ServerNginx,
			config: "server {\n    listen 80;\n    server_name a.com;\n    root /var/www/a;\n",
			want:   "unclosed block",
		},
		{
			name:   "missing semicolon",
			server: ServerNginx,
			config: "server {\n    listen 80\n    server_name a.com;\n    root /var/www/a;\n}\n",
			want:   "semicolon",
		},
		{
			name:   "unterminated quote",
			server: ServerNginx,
			config: "server {\n    listen 80;\n    server_name a.com;\n    root /var/www/a;\n    add_header X-Test \"oops;\n}\n",
			want:   "unterminated double quote",
		},
		{
			name:   "no server block",
			server: ServerNginx,
			config: "# just a comment\n",
			want:   "no server block",
		},
		{
			name:   "stray closing brace",
			server: ServerNginx,
			config: "server {\n    listen 80;\n    server_name a.com;\n    root /var/www/a;\n}\n}\n",
			want:   "unexpected closing brace",
		},
		{
			name:   "empty config",
			server: ServerNginx,
			config: "   \n",
			want:   "config is empty",
		},
		{
			name:   "caddy missing site block",
			server: ServerCaddy,
			config: "# nothing here\n",
			want:   "no site block",
		},
		{
			name:   "caddy unclosed",
			server: ServerCaddy,
			config: "http://a.com {\n    root * /var/www/a\n    file_server\n",
			want:   "unclosed block",
		},
	}
	for _, tc := range cases {
		v := ValidateConfig(tc.server, tc.config)
		if v.OK {
			t.Fatalf("%s: expected invalid, got OK", tc.name)
		}
		found := false
		for _, is := range v.Issues {
			if strings.Contains(strings.ToLower(is.Message), strings.ToLower(tc.want)) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%s: no issue containing %q; got %#v", tc.name, tc.want, v.Issues)
		}
	}
}

func TestValidateConfigAcceptsRenderedOutput(t *testing.T) {
	variants := []Options{
		{Domain: "a.com", DocumentRoot: "/var/www/a", PHPVersion: "8.2"},
		{Domain: "b.com", DocumentRoot: "/var/www/b", SSL: true},
		{Domain: "c.com", DocumentRoot: "/var/www/c", Proxy: "http://127.0.0.1:9000"},
		{Domain: "d.com", DocumentRoot: "/var/www/d", Aliases: []string{"www.d.com", "cdn.d.com"}, SSL: true, PHPVersion: "8.3"},
	}
	for _, o := range variants {
		for _, srv := range []Server{ServerNginx, ServerCaddy} {
			r, err := Render(srv, o)
			if err != nil {
				t.Fatalf("Render(%s, %s): %v", srv, o.Domain, err)
			}
			if !r.Validation.OK {
				t.Fatalf("Render(%s, %s) produced invalid config: %#v", srv, o.Domain, r.Validation.Issues)
			}
		}
	}
}

func TestValidateConfigWarnsOnMissingListen(t *testing.T) {
	cfg := "server {\n    server_name a.com;\n    root /var/www/a;\n}\n"
	v := ValidateConfig(ServerNginx, cfg)
	if !v.OK {
		t.Fatalf("warning-only config should be OK, got %#v", v.Issues)
	}
	if len(v.Issues) == 0 || v.Issues[0].Severity != SeverityWarn {
		t.Fatalf("expected a warn issue, got %#v", v.Issues)
	}
}

func TestCaddySize(t *testing.T) {
	cases := map[string]string{"32m": "32MB", "1G": "1GB", "512k": "512KB", "1024": "1024", "": ""}
	for in, want := range cases {
		if got := CaddySize(in); got != want {
			t.Errorf("CaddySize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOptionsHelpers(t *testing.T) {
	o := Options{Domain: "My-Site.example.com", Proxy: "http://127.0.0.1:3000/app"}
	if got := o.Slug(); got != "my_site_example_com" {
		t.Errorf("Slug = %q", got)
	}
	if got := o.ProxyHost(); got != "127.0.0.1:3000" {
		t.Errorf("ProxyHost = %q", got)
	}
	o2 := Options{Domain: "a.com", Aliases: []string{"www.a.com"}}
	if h := o2.Hostnames(); len(h) != 2 || h[0] != "a.com" || h[1] != "www.a.com" {
		t.Errorf("Hostnames = %#v", h)
	}
}

func TestManagerStatusReportsReloadFlag(t *testing.T) {
	m := NewManager(ManagerOptions{ReloadEnabled: false, NginxBin: "definitely-not-installed-xyz"})
	st := m.Status()
	if st.ReloadEnabled {
		t.Error("reload should be disabled by default")
	}
	if len(st.Servers) != 2 {
		t.Fatalf("expected 2 servers, got %d", len(st.Servers))
	}
	for _, s := range st.Servers {
		if s.Available {
			t.Errorf("server %s should not be available", s.Name)
		}
		if s.ConfigDir == "" {
			t.Errorf("server %s missing config_dir", s.Name)
		}
	}
}

func TestManagerApplyRefusesWhenDisabled(t *testing.T) {
	m := NewManager(ManagerOptions{ReloadEnabled: false})
	r, err := Render(ServerNginx, baseOptions())
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if _, err := m.Apply(context.Background(), r); !errors.Is(err, ErrReloadDisabled) {
		t.Fatalf("want ErrReloadDisabled, got %v", err)
	}
}

func TestManagerApplyRefusesInvalidConfig(t *testing.T) {
	m := NewManager(ManagerOptions{ReloadEnabled: true})
	bad := &Rendered{Server: ServerNginx, Filename: "x.conf", Config: "server {"}
	if _, err := m.Apply(context.Background(), bad); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestManagerApplyMissingBinary(t *testing.T) {
	m := NewManager(ManagerOptions{
		ReloadEnabled: true,
		NginxBin:      "definitely-not-installed-xyz",
		NginxSitesDir: t.TempDir(),
	})
	r, err := Render(ServerNginx, baseOptions())
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if _, err := m.Apply(context.Background(), r); !errors.Is(err, ErrServerUnavailable) {
		t.Fatalf("want ErrServerUnavailable, got %v", err)
	}
}

// TestManagerApplyWithFakeBinary exercises the full write -> test -> reload
// sequence against a stub binary that records its arguments.
func TestManagerApplyWithFakeBinary(t *testing.T) {
	dir := t.TempDir()
	sites := filepath.Join(dir, "sites")
	logPath := filepath.Join(dir, "calls.log")
	bin := filepath.Join(dir, "fake-nginx")
	script := "#!/bin/sh\necho \"$@\" >> " + logPath + "\nexit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}

	m := NewManager(ManagerOptions{
		ReloadEnabled: true,
		NginxBin:      bin,
		NginxSitesDir: sites,
	})
	r, err := Render(ServerNginx, baseOptions())
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	res, err := m.Apply(context.Background(), r)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !res.Written || !res.Tested || !res.Reloaded {
		t.Fatalf("unexpected result: %#v", res)
	}
	installed, err := os.ReadFile(filepath.Join(sites, "example.com.conf"))
	if err != nil {
		t.Fatalf("installed config missing: %v", err)
	}
	if string(installed) != r.Config {
		t.Error("installed config differs from rendered config")
	}
	calls, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read call log: %v", err)
	}
	if !strings.Contains(string(calls), "-t") || !strings.Contains(string(calls), "-s reload") {
		t.Fatalf("expected test + reload calls, got %q", string(calls))
	}
	// No temp files left behind.
	entries, _ := os.ReadDir(sites)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".opsbay-") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}

// TestManagerApplyRollsBackOnFailedTest ensures a config that fails the engine's
// own test is removed again.
func TestManagerApplyRollsBackOnFailedTest(t *testing.T) {
	dir := t.TempDir()
	sites := filepath.Join(dir, "sites")
	bin := filepath.Join(dir, "fake-nginx")
	script := "#!/bin/sh\nif [ \"$1\" = \"-t\" ]; then echo 'nginx: configuration file test failed' >&2; exit 1; fi\nexit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	m := NewManager(ManagerOptions{ReloadEnabled: true, NginxBin: bin, NginxSitesDir: sites})
	r, err := Render(ServerNginx, baseOptions())
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	res, err := m.Apply(context.Background(), r)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
	if res == nil || res.Written {
		t.Fatalf("expected rollback, got %#v", res)
	}
	if _, statErr := os.Stat(filepath.Join(sites, "example.com.conf")); !os.IsNotExist(statErr) {
		t.Errorf("config file should have been removed after a failed test (err=%v)", statErr)
	}
}
