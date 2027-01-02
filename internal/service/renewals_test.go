package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/opsbay/opsbay/internal/certs"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
)

// importTestCert stores a certificate with source=imported (never renewable).
func importTestCert(t *testing.T, svc *Service, cn string) *domain.Certificate {
	t.Helper()
	issued, err := certs.IssueSelfSigned(certs.IssueOptions{
		CommonName: cn,
		Days:       10,
		Now:        time.Now(),
	})
	if err != nil {
		t.Fatalf("issue for import: %v", err)
	}
	c, err := svc.ImportCertificate(context.Background(), ImportCertificateInput{
		CommonName: cn,
		CertPEM:    issued.CertPEM,
		KeyPEM:     issued.KeyPEM,
	}, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("ImportCertificate(%s): %v", cn, err)
	}
	return c
}

// issueShortLived issues a self-signed cert whose validity ends in days days.
func issueShortLived(t *testing.T, svc *Service, cn string, days int) *domain.Certificate {
	t.Helper()
	c, err := svc.IssueSelfSigned(context.Background(), SelfSignedInput{
		CommonName: cn,
		Days:       days,
	}, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("IssueSelfSigned(%s): %v", cn, err)
	}
	return c
}

func TestSetAutoRenewToggle(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()
	c := issueShortLived(t, svc, "toggle.example.com", 60)

	if !c.AutoRenew {
		t.Fatal("self-signed certificates should default to auto_renew=true")
	}
	off, err := svc.SetAutoRenew(ctx, c.ID, false, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("SetAutoRenew(false): %v", err)
	}
	if off.AutoRenew {
		t.Error("auto_renew should now be false")
	}
	on, err := svc.SetAutoRenew(ctx, c.ID, true, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("SetAutoRenew(true): %v", err)
	}
	if !on.AutoRenew {
		t.Error("auto_renew should be true again")
	}
	// The toggle is audited.
	events, _, err := svc.QueryAudit(ctx, repository.AuditFilter{Action: "certificate.auto_renew"})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Errorf("audit events = %d, want 2", len(events))
	}
}

func TestSetAutoRenewRejectsImportedCertificates(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()
	// Import a certificate (source = imported) so auto-renew must be refused.
	c := importTestCert(t, svc, "imported.example.com")
	if _, err := svc.SetAutoRenew(ctx, c.ID, true, "admin", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
	if _, err := svc.SetAutoRenew(ctx, "cert_missing", true, "admin", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing cert: err = %v, want ErrNotFound", err)
	}
}

func TestRunRenewalsRenewsOnlyDueCertificates(t *testing.T) {
	svc, clock := certTestService(t)
	ctx := context.Background()

	due := issueShortLived(t, svc, "due.example.com", 10)      // inside the 30-day window
	fresh := issueShortLived(t, svc, "fresh.example.com", 200) // far from expiry
	manual := issueShortLived(t, svc, "manual.example.com", 5) // due, but auto_renew off
	if _, err := svc.SetAutoRenew(ctx, manual.ID, false, "admin", ""); err != nil {
		t.Fatal(err)
	}

	sum, err := svc.RunRenewals(ctx, 30, domain.RenewalTriggerScheduler, "scheduler", "", RenewalHooks{})
	if err != nil {
		t.Fatalf("RunRenewals: %v", err)
	}
	if sum.Scanned != 3 {
		t.Errorf("scanned = %d, want 3", sum.Scanned)
	}
	if sum.Renewed != 1 {
		t.Errorf("renewed = %d, want 1 (only due.example.com)", sum.Renewed)
	}
	if sum.Failed != 0 || sum.Skipped != 0 {
		t.Errorf("failed=%d skipped=%d, want 0/0", sum.Failed, sum.Skipped)
	}
	if len(sum.Items) != 1 || sum.Items[0].CertificateID != due.ID {
		t.Fatalf("items = %+v, want the due certificate only", sum.Items)
	}
	if sum.Items[0].Outcome != domain.RenewalOutcomeSuccess {
		t.Errorf("outcome = %q", sum.Items[0].Outcome)
	}
	if sum.Items[0].Trigger != domain.RenewalTriggerScheduler {
		t.Errorf("trigger = %q", sum.Items[0].Trigger)
	}
	if sum.Items[0].DaysAdded < 1 {
		t.Errorf("days_added = %d, want > 0", sum.Items[0].DaysAdded)
	}

	// The renewed certificate now has a fresh validity window.
	renewed, err := svc.GetCertificate(ctx, due.ID)
	if err != nil {
		t.Fatal(err)
	}
	if renewed.DaysLeft < RenewalMinSelfSignedDays-1 {
		t.Errorf("days_left after renewal = %d, want >= %d", renewed.DaysLeft, RenewalMinSelfSignedDays)
	}
	if renewed.Status != domain.CertStatusValid {
		t.Errorf("status = %q, want valid", renewed.Status)
	}

	// A second sweep finds nothing to do.
	sum2, err := svc.RunRenewals(ctx, 30, domain.RenewalTriggerScheduler, "scheduler", "", RenewalHooks{})
	if err != nil {
		t.Fatal(err)
	}
	if sum2.Renewed != 0 {
		t.Errorf("second sweep renewed %d, want 0", sum2.Renewed)
	}

	// The untouched certificates kept their original validity.
	_ = clock
	f, err := svc.GetCertificate(ctx, fresh.ID)
	if err != nil {
		t.Fatal(err)
	}
	if f.DaysLeft < 190 {
		t.Errorf("fresh cert days_left = %d, want ~200 (untouched)", f.DaysLeft)
	}
}

func TestRunRenewalsSkipsImportedCertificates(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()
	c := importTestCert(t, svc, "imported-skip.example.com")
	// Force auto_renew on directly in storage: the service refuses, but the
	// scheduler must still never re-issue an imported certificate.
	stored, err := svc.store.Certificates().GetByID(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.AutoRenew = true
	if err := svc.store.Certificates().Update(ctx, stored); err != nil {
		t.Fatal(err)
	}

	sum, err := svc.RunRenewals(ctx, 3650, domain.RenewalTriggerScheduler, "scheduler", "", RenewalHooks{})
	if err != nil {
		t.Fatalf("RunRenewals: %v", err)
	}
	if sum.Renewed != 0 {
		t.Errorf("renewed = %d, want 0", sum.Renewed)
	}
	if sum.Skipped != 1 {
		t.Errorf("skipped = %d, want 1", sum.Skipped)
	}
	if len(sum.Items) != 1 || sum.Items[0].Outcome != domain.RenewalOutcomeSkipped {
		t.Fatalf("items = %+v, want one skipped record", sum.Items)
	}
	if !strings.Contains(sum.Items[0].Message, "imported") {
		t.Errorf("message = %q, want it to mention the source", sum.Items[0].Message)
	}
}

func TestRunRenewalsRecordsACMEFailureWhenNotConfigured(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()
	// Store an ACME-sourced certificate that is due for renewal.
	c := issueShortLived(t, svc, "acme.example.com", 5)
	stored, err := svc.store.Certificates().GetByID(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Source = domain.CertSourceACME
	if err := svc.store.Certificates().Update(ctx, stored); err != nil {
		t.Fatal(err)
	}

	sum, err := svc.RunRenewals(ctx, 30, domain.RenewalTriggerScheduler, "scheduler", "", RenewalHooks{})
	if err != nil {
		t.Fatalf("RunRenewals: %v", err)
	}
	if sum.Failed != 1 || sum.Renewed != 0 {
		t.Errorf("failed=%d renewed=%d, want 1/0", sum.Failed, sum.Renewed)
	}
	if sum.Items[0].Outcome != domain.RenewalOutcomeFailed {
		t.Errorf("outcome = %q", sum.Items[0].Outcome)
	}
	if !strings.Contains(sum.Items[0].Message, "ACME") {
		t.Errorf("message = %q, want it to mention ACME", sum.Items[0].Message)
	}
}

func TestRenewCertificateRejectsImportedAndUnknown(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()
	c := importTestCert(t, svc, "no-renew.example.com")
	if _, err := svc.RenewCertificate(ctx, c.ID, "admin", ""); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("imported renew: err = %v, want ErrConflict", err)
	}
	if _, err := svc.RenewCertificate(ctx, "cert_nope", "admin", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown renew: err = %v, want ErrNotFound", err)
	}
}

func TestRenewCertificateRecordsHistory(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()
	c := issueShortLived(t, svc, "manual-renew.example.com", 30)

	renewed, err := svc.RenewCertificate(ctx, c.ID, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("RenewCertificate: %v", err)
	}
	if renewed.Fingerprint == c.Fingerprint {
		t.Error("renewal did not re-issue the certificate (fingerprint unchanged)")
	}
	items, total, err := svc.ListRenewals(ctx, repository.RenewalFilter{CertificateID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("renewal history total=%d len=%d, want 1/1", total, len(items))
	}
	if items[0].Trigger != domain.RenewalTriggerManual {
		t.Errorf("trigger = %q, want manual", items[0].Trigger)
	}
	if items[0].Actor != "admin" {
		t.Errorf("actor = %q", items[0].Actor)
	}
}

func TestListRenewalsPaginationAndFilters(t *testing.T) {
	svc, clock := certTestService(t)
	ctx := context.Background()
	c := issueShortLived(t, svc, "page.example.com", 20)
	for i := 0; i < 5; i++ {
		*clock = clock.Add(time.Minute)
		if _, err := svc.RenewCertificate(ctx, c.ID, "admin", ""); err != nil {
			t.Fatalf("renew %d: %v", i, err)
		}
	}
	// Newest first.
	items, total, err := svc.ListRenewals(ctx, repository.RenewalFilter{CertificateID: c.ID, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 {
		t.Errorf("total = %d, want 5", total)
	}
	if len(items) != 2 {
		t.Fatalf("page size = %d, want 2", len(items))
	}
	if !items[0].CreatedAt.After(items[1].CreatedAt) {
		t.Error("renewal history is not newest-first")
	}
	page2, _, err := svc.ListRenewals(ctx, repository.RenewalFilter{CertificateID: c.ID, Limit: 2, Offset: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page2) != 2 || page2[0].ID == items[0].ID {
		t.Error("offset did not advance the page")
	}
	// Outcome filter.
	ok, totalOK, err := svc.ListRenewals(ctx, repository.RenewalFilter{Outcome: domain.RenewalOutcomeSuccess})
	if err != nil {
		t.Fatal(err)
	}
	if totalOK != 5 || len(ok) != 5 {
		t.Errorf("success filter total=%d len=%d, want 5/5", totalOK, len(ok))
	}
	failed, totalFailed, err := svc.ListRenewals(ctx, repository.RenewalFilter{Outcome: domain.RenewalOutcomeFailed})
	if err != nil {
		t.Fatal(err)
	}
	if totalFailed != 0 || len(failed) != 0 {
		t.Errorf("failed filter returned %d rows, want 0", totalFailed)
	}
	// Bad outcome filter is rejected.
	if _, _, err := svc.ListRenewals(ctx, repository.RenewalFilter{Outcome: "bogus"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bogus outcome: err = %v, want ErrInvalid", err)
	}
	// Paging past the end is an empty page, not an error.
	empty, totalEmpty, err := svc.ListRenewals(ctx, repository.RenewalFilter{CertificateID: c.ID, Offset: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 || totalEmpty != 5 {
		t.Errorf("past-end page len=%d total=%d, want 0/5", len(empty), totalEmpty)
	}
}

func TestRunRenewalsValidatesTriggerAndWindow(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()
	if _, err := svc.RunRenewals(ctx, 30, "bogus", "x", "", RenewalHooks{}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bogus trigger: err = %v, want ErrInvalid", err)
	}
	sum, err := svc.RunRenewals(ctx, 0, domain.RenewalTriggerAPI, "x", "", RenewalHooks{})
	if err != nil {
		t.Fatalf("zero window: %v", err)
	}
	if sum.WindowDays != domain.RenewalWindowDays {
		t.Errorf("window_days = %d, want the default %d", sum.WindowDays, domain.RenewalWindowDays)
	}
	sum, err = svc.RunRenewals(ctx, 99999, domain.RenewalTriggerAPI, "x", "", RenewalHooks{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.WindowDays != 365 {
		t.Errorf("window_days = %d, want it clamped to 365", sum.WindowDays)
	}
}

func TestRenewalSweepIsAudited(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()
	issueShortLived(t, svc, "audit-sweep.example.com", 5)
	if _, err := svc.RunRenewals(ctx, 30, domain.RenewalTriggerScheduler, "scheduler", "", RenewalHooks{}); err != nil {
		t.Fatal(err)
	}
	events, total, err := svc.QueryAudit(ctx, repository.AuditFilter{Action: "certificate.renewal_run"})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("audit events = %d, want 1", total)
	}
	if !strings.Contains(events[0].Target, "renewed=1") {
		t.Errorf("audit target = %q, want a summary", events[0].Target)
	}
}

func TestDueForRenewalRules(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		source   string
		auto     bool
		daysLeft int
		window   int
		want     bool
	}{
		{"self-signed due", domain.CertSourceSelfSigned, true, 5, 30, true},
		{"self-signed boundary", domain.CertSourceSelfSigned, true, 31, 30, true},
		{"self-signed fresh", domain.CertSourceSelfSigned, true, 45, 30, false},
		{"auto-renew off", domain.CertSourceSelfSigned, false, 1, 30, false},
		{"imported never", domain.CertSourceImported, true, 1, 30, false},
		{"acme due", domain.CertSourceACME, true, 10, 30, true},
		{"zero window uses default", domain.CertSourceSelfSigned, true, 29, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &domain.Certificate{
				Source:    tc.source,
				AutoRenew: tc.auto,
				NotAfter:  now.Add(time.Duration(tc.daysLeft)*24*time.Hour - time.Hour),
			}
			c.Refresh(now)
			if got := c.DueForRenewal(tc.window); got != tc.want {
				t.Errorf("DueForRenewal(%d) = %v, want %v (days_left=%d)", tc.window, got, tc.want, c.DaysLeft)
			}
		})
	}
}
