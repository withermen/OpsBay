package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/opsbay/opsbay/internal/auth"
	"github.com/opsbay/opsbay/internal/config"
	"github.com/opsbay/opsbay/internal/repository"
	"github.com/opsbay/opsbay/internal/service"
	"github.com/opsbay/opsbay/internal/sysagent"
)

type testEnv struct {
	handler http.Handler
	svc     *service.Service
	admin   string // bearer token
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	cfg := config.Config{
		Addr:          "127.0.0.1:0",
		Version:       config.Version,
		JWTSecret:     "test-secret",
		TokenTTL:      time.Hour,
		AdminUsername: "admin",
		AdminPassword: "opsbay",
		WebDir:        "testdata/noweb",
		FilesRoot:     t.TempDir(),
	}
	store := repository.NewMemoryStore()
	tokens := auth.NewTokenIssuer(cfg.JWTSecret, cfg.TokenTTL)
	svc := service.New(store, tokens)
	if err := svc.EnsureAdmin(context.Background(), cfg.AdminUsername, cfg.AdminPassword); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := NewServer(cfg, svc, sysagent.New(), log)

	env := &testEnv{handler: srv.Handler(), svc: svc}
	env.admin = env.login(t, "admin", "opsbay")
	return env
}

func (e *testEnv) do(t *testing.T, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) login(t *testing.T, username, password string) string {
	t.Helper()
	rec := e.do(t, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"username": username, "password": password})
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	if out.Token == "" {
		t.Fatal("empty token")
	}
	return out.Token
}

func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return m
}

func TestHealthEndpoint(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/health", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	m := decodeMap(t, rec)
	if m["status"] != "ok" || m["service"] != "opsbay" {
		t.Fatalf("unexpected health payload: %v", m)
	}
}

func TestProtectedRoutesRequireAuth(t *testing.T) {
	env := newTestEnv(t)
	paths := []string{"/api/v1/auth/me", "/api/v1/overview", "/api/v1/domains", "/api/v1/audit", "/api/v1/users", "/api/v1/metrics/current"}
	for _, p := range paths {
		rec := env.do(t, http.MethodGet, p, "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without token = %d, want 401", p, rec.Code)
		}
	}
	rec := env.do(t, http.MethodGet, "/api/v1/domains", "garbage.token.value", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("GET domains with bad token = %d, want 401", rec.Code)
	}
}

func TestLoginBadCredentials(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"username": "admin", "password": "nope"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	m := decodeMap(t, rec)
	errObj, ok := m["error"].(map[string]any)
	if !ok || errObj["code"] != "invalid_credentials" {
		t.Fatalf("unexpected error payload: %v", m)
	}
}

func TestMeAndOverview(t *testing.T) {
	env := newTestEnv(t)

	rec := env.do(t, http.MethodGet, "/api/v1/auth/me", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("me status = %d", rec.Code)
	}
	me := decodeMap(t, rec)
	user, _ := me["user"].(map[string]any)
	if user["username"] != "admin" {
		t.Fatalf("unexpected user: %v", user)
	}

	rec = env.do(t, http.MethodGet, "/api/v1/overview", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("overview status = %d: %s", rec.Code, rec.Body.String())
	}
	ov := decodeMap(t, rec)
	for _, key := range []string{"host", "metrics", "counts", "recent_audit"} {
		if _, ok := ov[key]; !ok {
			t.Errorf("overview missing %q", key)
		}
	}
	host, _ := ov["host"].(map[string]any)
	if host["hostname"] == "" {
		t.Error("expected non-empty hostname")
	}
}

func TestDomainLifecycleAPI(t *testing.T) {
	env := newTestEnv(t)

	// create
	rec := env.do(t, http.MethodPost, "/api/v1/domains", env.admin, map[string]any{
		"name":          "shop.example.com",
		"document_root": "/var/www/shop.example.com",
		"php_version":   "8.2",
		"ssl_enabled":   true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	created := decodeMap(t, rec)["domain"].(map[string]any)
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("missing domain id")
	}

	// duplicate -> 409
	rec = env.do(t, http.MethodPost, "/api/v1/domains", env.admin, map[string]any{
		"name": "shop.example.com", "document_root": "/var/www/other",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409", rec.Code)
	}

	// invalid -> 400
	rec = env.do(t, http.MethodPost, "/api/v1/domains", env.admin, map[string]any{
		"name": "not a hostname", "document_root": "/var/www/x",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d, want 400", rec.Code)
	}

	// list
	rec = env.do(t, http.MethodGet, "/api/v1/domains", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	list := decodeMap(t, rec)
	if total, _ := list["total"].(float64); total != 1 {
		t.Fatalf("expected total 1, got %v", list["total"])
	}

	// get
	rec = env.do(t, http.MethodGet, "/api/v1/domains/"+id, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d", rec.Code)
	}

	// patch
	rec = env.do(t, http.MethodPatch, "/api/v1/domains/"+id, env.admin, map[string]any{"ssl_enabled": false, "status": "suspended"})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d: %s", rec.Code, rec.Body.String())
	}
	updated := decodeMap(t, rec)["domain"].(map[string]any)
	if updated["ssl_enabled"] != false || updated["status"] != "suspended" {
		t.Fatalf("patch not applied: %v", updated)
	}

	// delete
	rec = env.do(t, http.MethodDelete, "/api/v1/domains/"+id, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d", rec.Code)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/domains/"+id, env.admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete = %d, want 404", rec.Code)
	}
}

func TestRBACEnforcedForViewer(t *testing.T) {
	env := newTestEnv(t)

	rec := env.do(t, http.MethodPost, "/api/v1/users", env.admin, map[string]any{
		"username": "viewer1", "email": "viewer1@opsbay.local", "password": "supersecret", "role": "viewer",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create user status = %d: %s", rec.Code, rec.Body.String())
	}
	viewerToken := env.login(t, "viewer1", "supersecret")

	// viewer can read
	if rec := env.do(t, http.MethodGet, "/api/v1/domains", viewerToken, nil); rec.Code != http.StatusOK {
		t.Fatalf("viewer list domains = %d, want 200", rec.Code)
	}
	// viewer cannot write domains
	if rec := env.do(t, http.MethodPost, "/api/v1/domains", viewerToken, map[string]any{"name": "v.example.com", "document_root": "/var/www/v"}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer create domain = %d, want 403", rec.Code)
	}
	// viewer cannot list users
	if rec := env.do(t, http.MethodGet, "/api/v1/users", viewerToken, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer list users = %d, want 403", rec.Code)
	}
}

func TestLogoutInvalidatesToken(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/auth/logout", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout status = %d", rec.Code)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/auth/me", env.admin, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d, want 401", rec.Code)
	}
}

func TestAuditEndpointListsEvents(t *testing.T) {
	env := newTestEnv(t)
	env.do(t, http.MethodPost, "/api/v1/domains", env.admin, map[string]any{"name": "audit.example.com", "document_root": "/var/www/audit"})

	rec := env.do(t, http.MethodGet, "/api/v1/audit?limit=10", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit status = %d", rec.Code)
	}
	m := decodeMap(t, rec)
	items, _ := m["items"].([]any)
	if len(items) == 0 {
		t.Fatal("expected audit items")
	}
	first := items[0].(map[string]any)
	if first["action"] != "domain.create" {
		t.Fatalf("expected newest event to be domain.create, got %v", first["action"])
	}
}

func TestMetricsEndpoints(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/metrics/current", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics current = %d", rec.Code)
	}
	m := decodeMap(t, rec)
	if _, ok := m["cpu_percent"]; !ok {
		t.Fatalf("missing cpu_percent: %v", m)
	}
	if _, ok := m["mem_total_bytes"]; !ok {
		t.Fatalf("missing mem_total_bytes: %v", m)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/metrics/history?points=10", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics history = %d", rec.Code)
	}
	if _, ok := decodeMap(t, rec)["items"]; !ok {
		t.Fatal("history missing items")
	}
}

func TestUnknownAPIRouteReturnsJSON404(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/does-not-exist", env.admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct == "" || ct[:16] != "application/json" {
		t.Fatalf("expected JSON content type, got %q", ct)
	}
}

func TestMalformedJSONBodyRejected(t *testing.T) {
	env := newTestEnv(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/domains", bytes.NewReader([]byte("{not json")))
	req.Header.Set("Authorization", "Bearer "+env.admin)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestSecurityHeadersApplied(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/health", "", nil)
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing X-Content-Type-Options")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("missing X-Frame-Options")
	}
}

func TestFrontendFallbackServed(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/domains", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("spa fallback status = %d", rec.Code)
	}
	if body := rec.Body.String(); !bytes.Contains([]byte(body), []byte("OpsBay")) {
		t.Fatalf("expected OpsBay branding in fallback page, got %q", body)
	}
}
