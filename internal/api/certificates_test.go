package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/opsbay/opsbay/internal/certs"
	"github.com/opsbay/opsbay/internal/domain"
)

type certListResponse struct {
	Items []domain.Certificate `json:"items"`
	Total int                  `json:"total"`
}

type certEnvelope struct {
	Certificate domain.Certificate `json:"certificate"`
	CertPEM     string             `json:"cert_pem"`
}

// issueTestCert issues a self-signed certificate through the API.
func (e *testEnv) issueTestCert(t *testing.T, cn string, days int) domain.Certificate {
	t.Helper()
	rec := e.do(t, http.MethodPost, "/api/v1/certificates/self-signed", e.admin, map[string]any{
		"common_name": cn,
		"days":        days,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("issue self-signed: %d %s", rec.Code, rec.Body.String())
	}
	var out certEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Certificate.ID == "" {
		t.Fatal("empty certificate id")
	}
	return out.Certificate
}

func TestIssueSelfSignedEndpoint(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/certificates/self-signed", env.admin, map[string]any{
		"common_name": "api.example.com",
		"sans":        []string{"www.api.example.com"},
		"days":        90,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out certEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	c := out.Certificate
	if c.CommonName != "api.example.com" || c.Source != domain.CertSourceSelfSigned {
		t.Errorf("unexpected certificate: %+v", c)
	}
	if c.Status != domain.CertStatusValid {
		t.Errorf("status = %q, want valid", c.Status)
	}
	if c.DaysLeft < 89 || c.DaysLeft > 90 {
		t.Errorf("days_left = %d, want ~90", c.DaysLeft)
	}
	if len(c.SANs) != 2 {
		t.Errorf("sans = %v, want 2", c.SANs)
	}
	if !strings.Contains(out.CertPEM, "BEGIN CERTIFICATE") {
		t.Error("cert_pem missing from response")
	}
	// The private key must never be serialised.
	if strings.Contains(rec.Body.String(), "PRIVATE KEY") {
		t.Error("response leaked private key material")
	}
	if strings.Contains(rec.Body.String(), `"key_pem"`) {
		t.Error("response exposed a key_pem field")
	}
}

func TestIssueSelfSignedEndpointValidation(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/certificates/self-signed", env.admin, map[string]any{
		"common_name": "not a hostname",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid_input") {
		t.Errorf("body = %s", rec.Body.String())
	}

	rec = env.do(t, http.MethodPost, "/api/v1/certificates/self-signed", env.admin, map[string]any{
		"common_name": "ok.example.com",
		"bogus_field": true,
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: status = %d, want 400", rec.Code)
	}
}

func TestCertificateEndpointsRequireAuthAndRole(t *testing.T) {
	env := newTestEnv(t)

	// Anonymous access is rejected.
	for _, path := range []string{"/api/v1/certificates", "/api/v1/certificates/summary"} {
		rec := env.do(t, http.MethodGet, path, "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s anonymous = %d, want 401", path, rec.Code)
		}
	}

	// A viewer can read but not mutate.
	rec := env.do(t, http.MethodPost, "/api/v1/users", env.admin, map[string]any{
		"username": "viewer1",
		"email":    "viewer1@example.com",
		"password": "viewerpass123",
		"role":     domain.RoleViewer,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create viewer: %d %s", rec.Code, rec.Body.String())
	}
	viewer := env.login(t, "viewer1", "viewerpass123")

	if rec := env.do(t, http.MethodGet, "/api/v1/certificates", viewer, nil); rec.Code != http.StatusOK {
		t.Errorf("viewer list = %d, want 200", rec.Code)
	}
	rec = env.do(t, http.MethodPost, "/api/v1/certificates/self-signed", viewer, map[string]any{
		"common_name": "denied.example.com",
	})
	if rec.Code != http.StatusForbidden {
		t.Errorf("viewer issue = %d, want 403", rec.Code)
	}
}

func TestListCertificatesAndSummary(t *testing.T) {
	env := newTestEnv(t)
	env.issueTestCert(t, "one.example.com", 300)
	env.issueTestCert(t, "two.example.com", 15) // expiring

	rec := env.do(t, http.MethodGet, "/api/v1/certificates", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var list certListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Total != 2 || len(list.Items) != 2 {
		t.Fatalf("total = %d, items = %d", list.Total, len(list.Items))
	}
	// Sorted by not_after ascending: the 15-day certificate is first.
	if list.Items[0].CommonName != "two.example.com" {
		t.Errorf("first = %q, want two.example.com", list.Items[0].CommonName)
	}

	// Status filter.
	rec = env.do(t, http.MethodGet, "/api/v1/certificates?status=expiring", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("filter: %d %s", rec.Code, rec.Body.String())
	}
	var filtered certListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &filtered); err != nil {
		t.Fatal(err)
	}
	if filtered.Total != 1 || filtered.Items[0].CommonName != "two.example.com" {
		t.Errorf("expiring filter = %+v", filtered.Items)
	}

	// Invalid status filter.
	if rec := env.do(t, http.MethodGet, "/api/v1/certificates?status=nope", env.admin, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad status filter = %d, want 400", rec.Code)
	}

	// Summary.
	rec = env.do(t, http.MethodGet, "/api/v1/certificates/summary", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary: %d %s", rec.Code, rec.Body.String())
	}
	var sum domain.CertificateSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Total != 2 || sum.Valid != 1 || sum.Expiring != 1 || sum.Expired != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if sum.NextExpiry == nil {
		t.Error("next_expiry should be set")
	}
}

func TestGetCertificateAndNotFound(t *testing.T) {
	env := newTestEnv(t)
	c := env.issueTestCert(t, "get.example.com", 60)

	rec := env.do(t, http.MethodGet, "/api/v1/certificates/"+c.ID, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	var out certEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Certificate.ID != c.ID || out.Certificate.Fingerprint != c.Fingerprint {
		t.Errorf("mismatch: %+v", out.Certificate)
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/certificates/cert_missing", env.admin, nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing get = %d, want 404", rec.Code)
	}
}

func TestImportCertificateEndpoint(t *testing.T) {
	env := newTestEnv(t)

	// Generate real PEM material out-of-band (never stored by the API).
	seed, err := certs.IssueSelfSigned(certs.IssueOptions{CommonName: "source.example.com", Days: 60})
	if err != nil {
		t.Fatal(err)
	}

	// Import without a key (allowed: key_pem is optional).
	rec := env.do(t, http.MethodPost, "/api/v1/certificates", env.admin, map[string]any{
		"cert_pem": seed.CertPEM,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
	}
	var imported certEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &imported); err != nil {
		t.Fatal(err)
	}
	if imported.Certificate.Source != domain.CertSourceImported {
		t.Errorf("source = %q, want imported", imported.Certificate.Source)
	}
	if imported.Certificate.CommonName != "source.example.com" {
		t.Errorf("common name = %q", imported.Certificate.CommonName)
	}

	// Re-importing the same certificate is a conflict (same fingerprint).
	rec = env.do(t, http.MethodPost, "/api/v1/certificates", env.admin, map[string]any{
		"cert_pem": seed.CertPEM,
	})
	if rec.Code != http.StatusConflict {
		t.Errorf("duplicate import = %d, want 409 (body %s)", rec.Code, rec.Body.String())
	}

	// Garbage PEM is unprocessable.
	rec = env.do(t, http.MethodPost, "/api/v1/certificates", env.admin, map[string]any{
		"cert_pem": "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("garbage import = %d, want 422 (body %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "unprocessable_certificate") {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestImportCertificateWithMismatchedKey(t *testing.T) {
	env := newTestEnv(t)
	a, err := certs.IssueSelfSigned(certs.IssueOptions{CommonName: "key-a.example.com", Days: 30})
	if err != nil {
		t.Fatal(err)
	}
	b, err := certs.IssueSelfSigned(certs.IssueOptions{CommonName: "key-b.example.com", Days: 30})
	if err != nil {
		t.Fatal(err)
	}
	pemA, pemB := a.CertPEM, b.KeyPEM
	// Import cert A claiming cert B's key: the key must be rejected.
	rec := env.do(t, http.MethodPost, "/api/v1/certificates", env.admin, map[string]any{
		"cert_pem": pemA,
		"key_pem":  pemB,
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("mismatched key = %d, want 422 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestRenewEndpoint(t *testing.T) {
	env := newTestEnv(t)
	c := env.issueTestCert(t, "renew.example.com", 30)

	rec := env.do(t, http.MethodPost, "/api/v1/certificates/"+c.ID+"/renew", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("renew: %d %s", rec.Code, rec.Body.String())
	}
	var out certEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Certificate.Fingerprint == c.Fingerprint {
		t.Error("renewal must rotate the fingerprint")
	}
	if !strings.Contains(out.CertPEM, "BEGIN CERTIFICATE") {
		t.Error("renew should return the new cert_pem")
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/certificates/cert_nope/renew", env.admin, nil); rec.Code != http.StatusNotFound {
		t.Errorf("renew missing = %d, want 404", rec.Code)
	}
}

func TestRenewImportedIsConflict(t *testing.T) {
	env := newTestEnv(t)
	seed, err := certs.IssueSelfSigned(certs.IssueOptions{CommonName: "imp.example.com", Days: 30})
	if err != nil {
		t.Fatal(err)
	}
	rec := env.do(t, http.MethodPost, "/api/v1/certificates", env.admin, map[string]any{
		"cert_pem": seed.CertPEM,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
	}
	var imported certEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &imported); err != nil {
		t.Fatal(err)
	}
	rec = env.do(t, http.MethodPost, "/api/v1/certificates/"+imported.Certificate.ID+"/renew", env.admin, nil)
	if rec.Code != http.StatusConflict {
		t.Errorf("renew imported = %d, want 409 (body %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "renew_unsupported") {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestChallengeEndpointAndPublicResponder(t *testing.T) {
	env := newTestEnv(t)
	c := env.issueTestCert(t, "acme.example.com", 30)

	rec := env.do(t, http.MethodPost, "/api/v1/certificates/"+c.ID+"/challenge", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("challenge: %d %s", rec.Code, rec.Body.String())
	}
	var ch struct {
		CertificateID    string `json:"certificate_id"`
		Token            string `json:"token"`
		KeyAuthorization string `json:"key_authorization"`
		Path             string `json:"path"`
		ExpiresAt        string `json:"expires_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ch); err != nil {
		t.Fatal(err)
	}
	if ch.Token == "" || ch.KeyAuthorization == "" {
		t.Fatal("token/key_authorization must be populated")
	}
	if ch.Path != "/.well-known/acme-challenge/"+ch.Token {
		t.Errorf("path = %q", ch.Path)
	}
	if ch.ExpiresAt == "" {
		t.Error("expires_at missing")
	}

	// The public responder serves the key authorization without auth.
	pub := env.do(t, http.MethodGet, ch.Path, "", nil)
	if pub.Code != http.StatusOK {
		t.Fatalf("public challenge = %d, want 200", pub.Code)
	}
	if got := strings.TrimSpace(pub.Body.String()); got != ch.KeyAuthorization {
		t.Errorf("body = %q, want %q", got, ch.KeyAuthorization)
	}
	if ct := pub.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("content-type = %q, want text/plain", ct)
	}

	// Unknown tokens are 404.
	if rec := env.do(t, http.MethodGet, "/.well-known/acme-challenge/does-not-exist", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown token = %d, want 404", rec.Code)
	}

	// Summary reports the live challenge.
	rec = env.do(t, http.MethodGet, "/api/v1/certificates/summary", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary: %d %s", rec.Code, rec.Body.String())
	}
	var sum domain.CertificateSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Challenges != 1 {
		t.Errorf("challenges = %d, want 1", sum.Challenges)
	}
}

func TestDeleteCertificateEndpoint(t *testing.T) {
	env := newTestEnv(t)
	c := env.issueTestCert(t, "del.example.com", 30)

	rec := env.do(t, http.MethodDelete, "/api/v1/certificates/"+c.ID, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/certificates/"+c.ID, env.admin, nil); rec.Code != http.StatusNotFound {
		t.Errorf("get after delete = %d, want 404", rec.Code)
	}
	if rec := env.do(t, http.MethodDelete, "/api/v1/certificates/"+c.ID, env.admin, nil); rec.Code != http.StatusNotFound {
		t.Errorf("second delete = %d, want 404", rec.Code)
	}
}

func TestOverviewIncludesCertificateCounts(t *testing.T) {
	env := newTestEnv(t)
	env.issueTestCert(t, "overview.example.com", 300)

	rec := env.do(t, http.MethodGet, "/api/v1/overview", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("overview: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Counts       map[string]int            `json:"counts"`
		Certificates domain.CertificateSummary `json:"certificates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Counts["certificates"] != 1 {
		t.Errorf("counts.certificates = %d, want 1", out.Counts["certificates"])
	}
	if out.Certificates.Total != 1 || out.Certificates.Valid != 1 {
		t.Errorf("certificates summary = %+v", out.Certificates)
	}
}

func TestCertificateAuditTrail(t *testing.T) {
	env := newTestEnv(t)
	c := env.issueTestCert(t, "audit.example.com", 30)
	if rec := env.do(t, http.MethodPost, "/api/v1/certificates/"+c.ID+"/renew", env.admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("renew: %d", rec.Code)
	}
	if rec := env.do(t, http.MethodDelete, "/api/v1/certificates/"+c.ID, env.admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d", rec.Code)
	}

	rec := env.do(t, http.MethodGet, "/api/v1/audit?limit=50", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Items []domain.AuditEvent `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range out.Items {
		seen[e.Action] = true
	}
	for _, want := range []string{"certificate.self_signed", "certificate.renew", "certificate.delete"} {
		if !seen[want] {
			t.Errorf("missing audit action %q", want)
		}
	}
}
