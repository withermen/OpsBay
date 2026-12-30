package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// createTestDomain creates a domain through the API and returns its id.
func (e *testEnv) createTestDomain(t *testing.T, name, root, php string, ssl bool) string {
	t.Helper()
	rec := e.do(t, http.MethodPost, "/api/v1/domains", e.admin, map[string]any{
		"name":          name,
		"document_root": root,
		"php_version":   php,
		"ssl_enabled":   ssl,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create domain: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Domain struct {
			ID string `json:"id"`
		} `json:"domain"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode domain: %v", err)
	}
	if out.Domain.ID == "" {
		t.Fatal("empty domain id")
	}
	return out.Domain.ID
}

func TestDomainVHostNginxDefault(t *testing.T) {
	env := newTestEnv(t)
	id := env.createTestDomain(t, "vhost-nginx.example.com", "/var/www/vhost-nginx", "8.3", false)

	rec := env.do(t, http.MethodGet, "/api/v1/domains/"+id+"/vhost", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out vhostResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.DomainID != id || out.Domain != "vhost-nginx.example.com" {
		t.Fatalf("unexpected identity: %#v", out)
	}
	if out.Server != "nginx" {
		t.Errorf("server = %q, want nginx", out.Server)
	}
	if out.Filename != "vhost-nginx.example.com.conf" {
		t.Errorf("filename = %q", out.Filename)
	}
	if !out.Validation.OK {
		t.Errorf("expected valid config, issues: %#v", out.Validation.Issues)
	}
	if !strings.Contains(out.Config, "fastcgi_pass unix:/run/php/php8.3-fpm.sock;") {
		t.Errorf("missing php-fpm directive:\n%s", out.Config)
	}
	if out.GeneratedAt.IsZero() {
		t.Error("generated_at not set")
	}
	if out.Warnings == nil {
		t.Error("warnings must be a JSON array, not null")
	}
}

func TestDomainVHostCaddyWithOptions(t *testing.T) {
	env := newTestEnv(t)
	id := env.createTestDomain(t, "vhost-caddy.example.com", "/var/www/vhost-caddy", "", false)

	path := "/api/v1/domains/" + id + "/vhost?server=caddy&https=1&aliases=www.vhost-caddy.example.com&proxy=http://127.0.0.1:3000"
	rec := env.do(t, http.MethodGet, path, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out vhostResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Server != "caddy" {
		t.Errorf("server = %q", out.Server)
	}
	if out.Filename != "vhost-caddy.example.com.caddy" {
		t.Errorf("filename = %q", out.Filename)
	}
	if !out.Validation.OK {
		t.Fatalf("expected valid config, issues: %#v", out.Validation.Issues)
	}
	if !strings.Contains(out.Config, "reverse_proxy http://127.0.0.1:3000") {
		t.Errorf("missing reverse_proxy:\n%s", out.Config)
	}
	if !strings.Contains(out.Config, "www.vhost-caddy.example.com") {
		t.Errorf("missing alias:\n%s", out.Config)
	}
	if strings.Contains(out.Config, "http://vhost-caddy.example.com") {
		t.Errorf("https=1 should drop the http:// scheme:\n%s", out.Config)
	}
}

func TestDomainVHostHTTPSOverride(t *testing.T) {
	env := newTestEnv(t)
	id := env.createTestDomain(t, "vhost-tls.example.com", "/var/www/vhost-tls", "", true)

	// Domain has ssl_enabled=true -> 443 block by default.
	rec := env.do(t, http.MethodGet, "/api/v1/domains/"+id+"/vhost", env.admin, nil)
	var on vhostResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &on); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.Contains(on.Config, "listen 443;") {
		t.Errorf("expected TLS block:\n%s", on.Config)
	}

	// Explicit https=0 disables it.
	rec = env.do(t, http.MethodGet, "/api/v1/domains/"+id+"/vhost?https=0", env.admin, nil)
	var off vhostResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &off); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if strings.Contains(off.Config, "listen 443;") {
		t.Errorf("https=0 must not render a TLS block:\n%s", off.Config)
	}
}

func TestDomainVHostInvalidParams(t *testing.T) {
	env := newTestEnv(t)
	id := env.createTestDomain(t, "vhost-bad.example.com", "/var/www/vhost-bad", "", false)

	bad := []string{
		"?server=apache",
		"?proxy=not-a-url",
		"?proxy=http%3A%2F%2F127.0.0.1%3A3000%3Binclude%20%2Fetc%2Fpasswd",
		"?aliases=not%20a%20host",
		"?body_size=32%20megabytes",
		"?https=maybe",
	}
	for _, q := range bad {
		rec := env.do(t, http.MethodGet, "/api/v1/domains/"+id+"/vhost"+q, env.admin, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s -> %d, want 400 (body=%s)", q, rec.Code, rec.Body.String())
		}
	}
}

func TestDomainVHostUnknownDomain(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/domains/d_missing/vhost", env.admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestDomainVHostRequiresAuth(t *testing.T) {
	env := newTestEnv(t)
	id := env.createTestDomain(t, "vhost-auth.example.com", "/var/www/vhost-auth", "", false)
	rec := env.do(t, http.MethodGet, "/api/v1/domains/"+id+"/vhost", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestDomainVHostApplyDisabledByDefault(t *testing.T) {
	env := newTestEnv(t)
	id := env.createTestDomain(t, "vhost-apply.example.com", "/var/www/vhost-apply", "", false)
	rec := env.do(t, http.MethodPost, "/api/v1/domains/"+id+"/vhost/apply", env.admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "reload_disabled") {
		t.Errorf("expected reload_disabled code, got %s", rec.Body.String())
	}
}

func TestWebserverStatusEndpoint(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/webserver/status", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		ReloadEnabled bool `json:"reload_enabled"`
		Servers       []struct {
			Name      string `json:"name"`
			Available bool   `json:"available"`
			ConfigDir string `json:"config_dir"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.ReloadEnabled {
		t.Error("reload_enabled should default to false")
	}
	if len(out.Servers) != 2 {
		t.Fatalf("expected 2 servers, got %d", len(out.Servers))
	}
	names := map[string]bool{}
	for _, s := range out.Servers {
		names[s.Name] = true
		if s.ConfigDir == "" {
			t.Errorf("server %s has empty config_dir", s.Name)
		}
	}
	if !names["nginx"] || !names["caddy"] {
		t.Errorf("expected nginx and caddy entries, got %#v", names)
	}
}

func TestWebserverStatusRequiresAuth(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/webserver/status", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// Viewers may render configs but must not be able to trigger an apply.
func TestDomainVHostApplyForbiddenForViewer(t *testing.T) {
	env := newTestEnv(t)
	id := env.createTestDomain(t, "vhost-rbac.example.com", "/var/www/vhost-rbac", "", false)

	rec := env.do(t, http.MethodPost, "/api/v1/users", env.admin, map[string]any{
		"username": "viewer1",
		"email":    "viewer1@example.com",
		"password": "viewer-pass-123",
		"role":     "viewer",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create viewer: %d %s", rec.Code, rec.Body.String())
	}
	viewerToken := env.login(t, "viewer1", "viewer-pass-123")

	// Rendering is allowed for viewers.
	rec = env.do(t, http.MethodGet, "/api/v1/domains/"+id+"/vhost", viewerToken, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer vhost preview: %d %s", rec.Code, rec.Body.String())
	}
	// Applying is not.
	rec = env.do(t, http.MethodPost, "/api/v1/domains/"+id+"/vhost/apply", viewerToken, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer apply: %d, want 403 (body=%s)", rec.Code, rec.Body.String())
	}
}
