package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/opsbay/opsbay/internal/auth"
)

type apiKeyListResponse struct {
	Items []struct {
		ID         string  `json:"id"`
		Name       string  `json:"name"`
		Prefix     string  `json:"prefix"`
		Role       string  `json:"role"`
		Username   string  `json:"username"`
		Active     bool    `json:"active"`
		LastUsedAt *string `json:"last_used_at"`
		ExpiresAt  *string `json:"expires_at"`
		RevokedAt  *string `json:"revoked_at"`
	} `json:"items"`
	Total int `json:"total"`
}

// doRaw issues a request with arbitrary headers and an optional JSON body.
func (e *testEnv) doRaw(t *testing.T, method, path string, headers map[string]string, body any) *httptest.ResponseRecorder {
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
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func TestAPIKeyEndpoints(t *testing.T) {
	env := newTestEnv(t)

	// Unauthenticated access is rejected.
	if rec := env.do(t, http.MethodGet, "/api/v1/api-keys", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Create a key.
	rec := env.do(t, http.MethodPost, "/api/v1/api-keys", env.admin, map[string]any{
		"name": "ci-deploy", "expires_in_days": 30,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create key: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		APIKey struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Prefix    string `json:"prefix"`
			Role      string `json:"role"`
			Active    bool   `json:"active"`
			ExpiresAt string `json:"expires_at"`
		} `json:"api_key"`
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Secret == "" || created.APIKey.ID == "" {
		t.Fatalf("incomplete response: %s", rec.Body.String())
	}
	if created.APIKey.ExpiresAt == "" {
		t.Fatal("expected expires_at")
	}
	if created.APIKey.Role != "admin" || !created.APIKey.Active {
		t.Fatalf("unexpected key: %+v", created.APIKey)
	}

	// The secret must never be echoed back by the listing endpoint.
	listRec := env.do(t, http.MethodGet, "/api/v1/api-keys", env.admin, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list keys: %d", listRec.Code)
	}
	if body := listRec.Body.String(); contains(body, created.Secret) {
		t.Fatal("listing leaked the API key secret")
	}
	var listed apiKeyListResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listed.Total != 1 || len(listed.Items) != 1 {
		t.Fatalf("expected 1 key, got %+v", listed)
	}

	// The key authenticates via Authorization: Bearer and via X-API-Key.
	for _, headers := range []map[string]string{
		{"Authorization": "Bearer " + created.Secret},
		{"X-API-Key": created.Secret},
	} {
		me := env.doRaw(t, http.MethodGet, "/api/v1/auth/me", headers, nil)
		if me.Code != http.StatusOK {
			t.Fatalf("api key auth failed for %v: %d %s", headers, me.Code, me.Body.String())
		}
	}
	// And it can perform a mutating call.
	dom := env.doRaw(t, http.MethodPost, "/api/v1/domains", map[string]string{
		"Authorization": "Bearer " + created.Secret,
		"Content-Type":  "application/json",
	}, map[string]any{"name": "via-key.test", "document_root": "/var/www/via-key"})
	if dom.Code != http.StatusCreated {
		t.Fatalf("domain create with api key: %d %s", dom.Code, dom.Body.String())
	}

	// last_used_at is now populated.
	listRec = env.do(t, http.MethodGet, "/api/v1/api-keys", env.admin, nil)
	listed = apiKeyListResponse{}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listed)
	if listed.Items[0].LastUsedAt == nil {
		t.Fatal("expected last_used_at after use")
	}

	// Revoke, then confirm the credential stops working.
	del := env.do(t, http.MethodDelete, "/api/v1/api-keys/"+created.APIKey.ID, env.admin, nil)
	if del.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", del.Code, del.Body.String())
	}
	if me := env.doRaw(t, http.MethodGet, "/api/v1/auth/me", map[string]string{
		"Authorization": "Bearer " + created.Secret,
	}, nil); me.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked key to be rejected, got %d", me.Code)
	}
	if del := env.do(t, http.MethodDelete, "/api/v1/api-keys/ak_missing", env.admin, nil); del.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", del.Code)
	}

	// Invalid payloads.
	if rec := env.do(t, http.MethodPost, "/api/v1/api-keys", env.admin, map[string]any{"name": ""}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty name, got %d", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/api-keys", env.admin, map[string]any{"name": "x", "role": "root"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad role, got %d", rec.Code)
	}
}

func TestAPIKeyRoleNarrowingAndViewerForbidden(t *testing.T) {
	env := newTestEnv(t)

	// A viewer account may not create keys at all.
	rec := env.do(t, http.MethodPost, "/api/v1/users", env.admin, map[string]any{
		"username": "viewer1", "email": "viewer1@opsbay.local", "password": "supersecret", "role": "viewer",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create viewer: %d %s", rec.Code, rec.Body.String())
	}
	viewerToken := env.login(t, "viewer1", "supersecret")
	if rec := env.do(t, http.MethodPost, "/api/v1/api-keys", viewerToken, map[string]any{"name": "nope"}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer, got %d", rec.Code)
	}
	// ...but can list (empty) keys.
	if rec := env.do(t, http.MethodGet, "/api/v1/api-keys", viewerToken, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for viewer listing, got %d", rec.Code)
	}

	// An operator key narrowed to viewer cannot mutate domains.
	rec = env.do(t, http.MethodPost, "/api/v1/users", env.admin, map[string]any{
		"username": "operator1", "email": "operator1@opsbay.local", "password": "supersecret", "role": "operator",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create operator: %d %s", rec.Code, rec.Body.String())
	}
	opToken := env.login(t, "operator1", "supersecret")
	if rec := env.do(t, http.MethodPost, "/api/v1/api-keys", opToken, map[string]any{"name": "escalate", "role": "admin"}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for privilege escalation, got %d", rec.Code)
	}
	rec = env.do(t, http.MethodPost, "/api/v1/api-keys", opToken, map[string]any{"name": "readonly", "role": "viewer"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create narrowed key: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Secret string `json:"secret"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	dom := env.doRaw(t, http.MethodPost, "/api/v1/domains", map[string]string{
		"Authorization": "Bearer " + created.Secret,
		"Content-Type":  "application/json",
	}, map[string]any{"name": "narrow.test", "document_root": "/var/www/narrow"})
	if dom.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for narrowed key, got %d %s", dom.Code, dom.Body.String())
	}
}

func TestTOTPEnrollmentEndpointsAndLogin(t *testing.T) {
	env := newTestEnv(t)

	// Status starts disabled.
	rec := env.do(t, http.MethodGet, "/api/v1/auth/2fa", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	var status struct {
		Enabled bool `json:"enabled"`
		Pending bool `json:"pending"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &status)
	if status.Enabled || status.Pending {
		t.Fatalf("expected 2FA off: %+v", status)
	}

	// Enabling before setup -> 409 totp_not_setup.
	if rec := env.do(t, http.MethodPost, "/api/v1/auth/2fa/enable", env.admin, map[string]any{"code": "123456"}); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d %s", rec.Code, rec.Body.String())
	}

	// Setup.
	rec = env.do(t, http.MethodPost, "/api/v1/auth/2fa/setup", env.admin, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	var setup struct {
		Secret     string `json:"secret"`
		OTPAuthURL string `json:"otpauth_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &setup)
	if setup.Secret == "" || setup.OTPAuthURL == "" {
		t.Fatalf("incomplete setup: %s", rec.Body.String())
	}

	// Wrong code -> 400 invalid_code and 2FA stays off.
	if rec := env.do(t, http.MethodPost, "/api/v1/auth/2fa/enable", env.admin, map[string]any{"code": "000000"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for wrong code, got %d", rec.Code)
	}

	code, err := auth.TOTPCode(setup.Secret, time.Now())
	if err != nil {
		t.Fatalf("TOTPCode: %v", err)
	}
	rec = env.do(t, http.MethodPost, "/api/v1/auth/2fa/enable", env.admin, map[string]any{"code": code})
	if rec.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	var enabled struct {
		OK            bool     `json:"ok"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &enabled)
	if !enabled.OK || len(enabled.RecoveryCodes) != auth.RecoveryCodeCount {
		t.Fatalf("unexpected enable response: %s", rec.Body.String())
	}

	// Login without a code -> 401 totp_required.
	rec = env.do(t, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "admin", "password": "opsbay",
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d %s", rec.Code, rec.Body.String())
	}
	if code := errorCode(t, rec.Body.Bytes()); code != "totp_required" {
		t.Fatalf("expected totp_required, got %q", code)
	}
	// Wrong code -> 401 invalid_totp.
	rec = env.do(t, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "admin", "password": "opsbay", "totp": "000000",
	})
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec.Body.Bytes()) != "invalid_totp" {
		t.Fatalf("expected invalid_totp, got %d %s", rec.Code, rec.Body.String())
	}
	// Correct code -> 200 with a token.
	fresh, err := auth.TOTPCode(setup.Secret, time.Now())
	if err != nil {
		t.Fatalf("TOTPCode: %v", err)
	}
	rec = env.do(t, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "admin", "password": "opsbay", "totp": fresh,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("login with totp: %d %s", rec.Code, rec.Body.String())
	}
	var login struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &login)
	if login.Token == "" {
		t.Fatal("expected a token")
	}
	// Recovery code also works.
	rec = env.do(t, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "admin", "password": "opsbay", "totp": enabled.RecoveryCodes[0],
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("login with recovery code: %d %s", rec.Code, rec.Body.String())
	}

	// Disable requires the password.
	if rec := env.do(t, http.MethodPost, "/api/v1/auth/2fa/disable", login.Token, map[string]any{"password": "nope"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for wrong password, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/auth/2fa/disable", login.Token, map[string]any{"password": "opsbay"}); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	// Login works again without a code.
	env.login(t, "admin", "opsbay")
}

func TestTOTPEndpointsRequireAuth(t *testing.T) {
	env := newTestEnv(t)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth/2fa"},
		{http.MethodPost, "/api/v1/auth/2fa/setup"},
		{http.MethodPost, "/api/v1/auth/2fa/enable"},
		{http.MethodPost, "/api/v1/auth/2fa/disable"},
	} {
		if rec := env.do(t, tc.method, tc.path, "", map[string]any{}); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: expected 401, got %d", tc.method, tc.path, rec.Code)
		}
	}
}

func TestAuditFilteringAndPaginationEndpoints(t *testing.T) {
	env := newTestEnv(t)

	for _, name := range []string{"one.test", "two.test", "three.test"} {
		if rec := env.do(t, http.MethodPost, "/api/v1/domains", env.admin, map[string]any{
			"name": name, "document_root": "/var/www/" + name,
		}); rec.Code != http.StatusCreated {
			t.Fatalf("create domain: %d", rec.Code)
		}
	}

	type auditResp struct {
		Items  []map[string]any `json:"items"`
		Total  int              `json:"total"`
		Limit  int              `json:"limit"`
		Offset int              `json:"offset"`
	}
	decode := func(body []byte) auditResp {
		var out auditResp
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode audit: %v", err)
		}
		return out
	}

	rec := env.do(t, http.MethodGet, "/api/v1/audit?action=domain.&limit=2&offset=0", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit: %d %s", rec.Code, rec.Body.String())
	}
	page1 := decode(rec.Body.Bytes())
	if page1.Total != 3 || len(page1.Items) != 2 || page1.Limit != 2 || page1.Offset != 0 {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/audit?action=domain.&limit=2&offset=2", env.admin, nil)
	page2 := decode(rec.Body.Bytes())
	if page2.Total != 3 || len(page2.Items) != 1 {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	// Free-text search on the target.
	rec = env.do(t, http.MethodGet, "/api/v1/audit?q=two.test", env.admin, nil)
	got := decode(rec.Body.Bytes())
	if got.Total < 1 {
		t.Fatalf("expected a match for two.test, got %+v", got)
	}
	for _, item := range got.Items {
		if item["target"] != "two.test" {
			t.Fatalf("unexpected match: %+v", item)
		}
	}

	// Actor filter with no matches.
	rec = env.do(t, http.MethodGet, "/api/v1/audit?actor=nobody", env.admin, nil)
	if got := decode(rec.Body.Bytes()); got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("expected empty result, got %+v", got)
	}

	// Bad numeric params fall back to defaults instead of erroring.
	rec = env.do(t, http.MethodGet, "/api/v1/audit?limit=abc&offset=-5", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for bad params, got %d", rec.Code)
	}
	if got := decode(rec.Body.Bytes()); got.Offset != 0 {
		t.Fatalf("expected offset clamp to 0, got %d", got.Offset)
	}
}

// errorCode extracts error.code from an API error envelope.
func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode error envelope: %v (%s)", err, string(body))
	}
	return env.Error.Code
}

func contains(haystack, needle string) bool {
	return needle != "" && strings.Contains(haystack, needle)
}
