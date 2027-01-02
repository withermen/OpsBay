package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/opsbay/opsbay/internal/domain"
)

// createUserAndLogin creates a user with the given role and returns its token.
func (e *testEnv) createUserAndLogin(t *testing.T, username, role string) string {
	t.Helper()
	rec := e.do(t, http.MethodPost, "/api/v1/users", e.admin, map[string]any{
		"username": username,
		"password": "s3cret-pass",
		"email":    username + "@example.com",
		"role":     role,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create user %s: %d %s", username, rec.Code, rec.Body.String())
	}
	return e.login(t, username, "s3cret-pass")
}

type renewalListResponse struct {
	Items  []domain.RenewalRecord `json:"items"`
	Total  int                    `json:"total"`
	Limit  int                    `json:"limit"`
	Offset int                    `json:"offset"`
}

func TestRenewalsEndpointRequiresAuth(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/certificates/renewals", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
	rec = env.do(t, http.MethodPost, "/api/v1/certificates/renewals/run", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("run sweep status = %d, want 401", rec.Code)
	}
}

func TestRenewalsEndpointEmpty(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/certificates/renewals", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out renewalListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 0 || len(out.Items) != 0 {
		t.Errorf("expected an empty history, got %+v", out)
	}
	if out.Limit != 50 {
		t.Errorf("limit = %d, want the default 50", out.Limit)
	}
}

func TestAutoRenewToggleEndpoint(t *testing.T) {
	env := newTestEnv(t)
	c := env.issueTestCert(t, "toggle-api.example.com", 60)

	rec := env.do(t, http.MethodPost, "/api/v1/certificates/"+c.ID+"/auto-renew", env.admin,
		map[string]any{"enabled": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out certEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Certificate.AutoRenew {
		t.Error("auto_renew should be false after disabling")
	}

	rec = env.do(t, http.MethodPost, "/api/v1/certificates/"+c.ID+"/auto-renew", env.admin,
		map[string]any{"enabled": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("enable status = %d body=%s", rec.Code, rec.Body.String())
	}
	out = certEnvelope{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if !out.Certificate.AutoRenew {
		t.Error("auto_renew should be true after enabling")
	}

	// Unknown certificate -> 404.
	rec = env.do(t, http.MethodPost, "/api/v1/certificates/cert_missing/auto-renew", env.admin,
		map[string]any{"enabled": true})
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing cert status = %d, want 404", rec.Code)
	}

	// Malformed body -> 400.
	rec = env.doRaw(t, http.MethodPost, "/api/v1/certificates/"+c.ID+"/auto-renew",
		map[string]string{"Authorization": "Bearer " + env.admin, "Content-Type": "application/json"},
		"{not json")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad body status = %d, want 400", rec.Code)
	}
}

func TestRunRenewalsEndpointRenewsDueCertificate(t *testing.T) {
	env := newTestEnv(t)
	// A 10-day certificate is inside the 30-day renewal window.
	due := env.issueTestCert(t, "due-api.example.com", 10)
	fresh := env.issueTestCert(t, "fresh-api.example.com", 300)

	rec := env.do(t, http.MethodPost, "/api/v1/certificates/renewals/run", env.admin,
		map[string]any{"window_days": 30})
	if rec.Code != http.StatusOK {
		t.Fatalf("run sweep status = %d body=%s", rec.Code, rec.Body.String())
	}
	var sum domain.RenewalSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Scanned != 2 {
		t.Errorf("scanned = %d, want 2", sum.Scanned)
	}
	if sum.Renewed != 1 {
		t.Errorf("renewed = %d, want 1", sum.Renewed)
	}
	if sum.WindowDays != 30 {
		t.Errorf("window_days = %d, want 30", sum.WindowDays)
	}
	if len(sum.Items) != 1 || sum.Items[0].CertificateID != due.ID {
		t.Fatalf("items = %+v, want the due certificate", sum.Items)
	}
	if sum.Items[0].Outcome != domain.RenewalOutcomeSuccess {
		t.Errorf("outcome = %q, want success", sum.Items[0].Outcome)
	}
	if sum.Items[0].Trigger != domain.RenewalTriggerManual {
		t.Errorf("trigger = %q, want manual", sum.Items[0].Trigger)
	}
	if sum.Items[0].Actor != "admin" {
		t.Errorf("actor = %q, want admin", sum.Items[0].Actor)
	}
	if sum.RanAt.IsZero() {
		t.Error("ran_at is zero")
	}

	// The history endpoint now reports the record.
	rec = env.do(t, http.MethodGet, "/api/v1/certificates/renewals?certificate_id="+due.ID, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("history status = %d", rec.Code)
	}
	var hist renewalListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &hist); err != nil {
		t.Fatal(err)
	}
	if hist.Total != 1 || len(hist.Items) != 1 {
		t.Fatalf("history total=%d len=%d, want 1/1", hist.Total, len(hist.Items))
	}

	// The renewed certificate has a fresh validity window.
	rec = env.do(t, http.MethodGet, "/api/v1/certificates/"+due.ID, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get cert status = %d", rec.Code)
	}
	var got certEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Certificate.DaysLeft < 89 {
		t.Errorf("days_left after renewal = %d, want >= 89", got.Certificate.DaysLeft)
	}

	// The fresh certificate was untouched.
	rec = env.do(t, http.MethodGet, "/api/v1/certificates/"+fresh.ID, env.admin, nil)
	got = certEnvelope{}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Certificate.DaysLeft < 290 {
		t.Errorf("fresh cert days_left = %d, want ~300", got.Certificate.DaysLeft)
	}
}

func TestRunRenewalsEndpointAcceptsEmptyBody(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/certificates/renewals/run", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var sum domain.RenewalSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.WindowDays != domain.RenewalWindowDays {
		t.Errorf("window_days = %d, want the default %d", sum.WindowDays, domain.RenewalWindowDays)
	}
}

func TestRenewalsHistoryPaginationAndFilterParams(t *testing.T) {
	env := newTestEnv(t)
	c := env.issueTestCert(t, "pager.example.com", 10)
	for i := 0; i < 3; i++ {
		if rec := env.do(t, http.MethodPost, "/api/v1/certificates/"+c.ID+"/renew", env.admin, nil); rec.Code != http.StatusOK {
			t.Fatalf("renew %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := env.do(t, http.MethodGet, "/api/v1/certificates/renewals?limit=2&offset=1", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out renewalListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 3 {
		t.Errorf("total = %d, want 3", out.Total)
	}
	if len(out.Items) != 2 || out.Limit != 2 || out.Offset != 1 {
		t.Errorf("page = %+v, want 2 items at offset 1", out)
	}

	// Outcome filter.
	rec = env.do(t, http.MethodGet, "/api/v1/certificates/renewals?outcome=success", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("outcome filter status = %d", rec.Code)
	}
	out = renewalListResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Total != 3 {
		t.Errorf("success filter total = %d, want 3", out.Total)
	}

	// Bad outcome -> 400.
	rec = env.do(t, http.MethodGet, "/api/v1/certificates/renewals?outcome=bogus", env.admin, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bogus outcome status = %d, want 400", rec.Code)
	}

	// Bad numeric params fall back to defaults rather than erroring.
	rec = env.do(t, http.MethodGet, "/api/v1/certificates/renewals?limit=abc&offset=-5", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("bad numeric params status = %d, want 200", rec.Code)
	}
}

func TestRenewalsViewerCannotMutate(t *testing.T) {
	env := newTestEnv(t)
	c := env.issueTestCert(t, "viewer.example.com", 10)
	viewer := env.createUserAndLogin(t, "viewer1", domain.RoleViewer)

	// Viewers can read the history.
	if rec := env.do(t, http.MethodGet, "/api/v1/certificates/renewals", viewer, nil); rec.Code != http.StatusOK {
		t.Errorf("viewer history status = %d, want 200", rec.Code)
	}
	// ...but cannot run a sweep or toggle auto-renew.
	if rec := env.do(t, http.MethodPost, "/api/v1/certificates/renewals/run", viewer, nil); rec.Code != http.StatusForbidden {
		t.Errorf("viewer sweep status = %d, want 403", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/certificates/"+c.ID+"/auto-renew", viewer,
		map[string]any{"enabled": false}); rec.Code != http.StatusForbidden {
		t.Errorf("viewer toggle status = %d, want 403", rec.Code)
	}
}

func TestRenewalsACMEWithoutDirectoryIsConflict(t *testing.T) {
	env := newTestEnv(t)
	// An ACME-sourced certificate with no ACME directory configured cannot be
	// renewed: the manual renew endpoint must answer 409.
	c := env.issueTestCert(t, "acme-nodir.example.com", 10)
	stored, err := env.svc.GetCertificate(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Source = domain.CertSourceACME
	if err := env.svc.Store().Certificates().Update(context.Background(), stored); err != nil {
		t.Fatal(err)
	}
	rec := env.do(t, http.MethodPost, "/api/v1/certificates/"+c.ID+"/renew", env.admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d body=%s, want 409", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "acme_not_configured") {
		t.Errorf("body = %s, want an acme_not_configured error code", rec.Body.String())
	}
}
