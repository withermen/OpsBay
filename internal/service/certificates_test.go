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

// certTestService builds a Service with a controllable clock.
func certTestService(t *testing.T) (*Service, *time.Time) {
	t.Helper()
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	svc := New(repository.NewMemoryStore(), nil)
	clock := now
	svc.now = func() time.Time { return clock }
	return svc, &clock
}

func TestIssueSelfSignedStoresAndAudits(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()

	c, err := svc.IssueSelfSigned(ctx, SelfSignedInput{
		CommonName: "Shop.Example.com",
		SANs:       []string{"www.shop.example.com", "shop.example.com"},
		Days:       30,
	}, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("IssueSelfSigned: %v", err)
	}
	if c.Source != domain.CertSourceSelfSigned {
		t.Errorf("source = %q", c.Source)
	}
	if c.CommonName != "shop.example.com" {
		t.Errorf("common name = %q, want lowercase", c.CommonName)
	}
	if len(c.SANs) != 2 {
		t.Errorf("SANs = %v, want 2 entries (CN + www)", c.SANs)
	}
	if c.Status != domain.CertStatusValid {
		t.Errorf("status = %q, want valid", c.Status)
	}
	if c.KeyPEM == "" || c.CertPEM == "" {
		t.Error("expected PEM material to be stored")
	}
	if c.DaysLeft < 29 || c.DaysLeft > 30 {
		t.Errorf("days_left = %d, want ~30", c.DaysLeft)
	}

	events, total, err := svc.ListAudit(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total == 0 || events[0].Action != "certificate.self_signed" {
		t.Errorf("expected certificate.self_signed audit event, got %+v", events)
	}
}

func TestIssueSelfSignedRejectsBadInput(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()

	if _, err := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "not a host"}, "admin", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad CN: err = %v, want ErrInvalid", err)
	}
	if _, err := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "ok.test", SANs: []string{"../etc/passwd"}}, "admin", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad SAN: err = %v, want ErrInvalid", err)
	}
	if _, err := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "ok.test", DomainID: "d_missing"}, "admin", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown domain: err = %v, want ErrNotFound", err)
	}
}

func TestIssueSelfSignedWithWildcardSAN(t *testing.T) {
	svc, _ := certTestService(t)
	c, err := svc.IssueSelfSigned(context.Background(), SelfSignedInput{
		CommonName: "example.com",
		SANs:       []string{"*.example.com"},
	}, "admin", "")
	if err != nil {
		t.Fatalf("wildcard SAN rejected: %v", err)
	}
	found := false
	for _, s := range c.SANs {
		if s == "*.example.com" {
			found = true
		}
	}
	if !found {
		t.Errorf("wildcard SAN missing from %v", c.SANs)
	}
}

func TestImportCertificateFromPEM(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()

	issued, err := certs.IssueSelfSigned(certs.IssueOptions{
		CommonName: "imported.example.com",
		SANs:       []string{"www.imported.example.com"},
		Days:       120,
	})
	if err != nil {
		t.Fatal(err)
	}

	c, err := svc.ImportCertificate(ctx, ImportCertificateInput{
		CertPEM: issued.CertPEM,
		KeyPEM:  issued.KeyPEM,
	}, "operator", "10.0.0.5")
	if err != nil {
		t.Fatalf("ImportCertificate: %v", err)
	}
	if c.Source != domain.CertSourceImported {
		t.Errorf("source = %q, want imported", c.Source)
	}
	// Common name falls back to the certificate subject when omitted.
	if c.CommonName != "imported.example.com" {
		t.Errorf("common name = %q", c.CommonName)
	}
	if c.Fingerprint != issued.Info.Fingerprint {
		t.Errorf("fingerprint mismatch")
	}
	if c.AutoRenew {
		t.Error("auto_renew should default to false for imports")
	}

	// Importing the same certificate twice is a conflict.
	if _, err := svc.ImportCertificate(ctx, ImportCertificateInput{CertPEM: issued.CertPEM}, "operator", ""); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("duplicate import: err = %v, want ErrConflict", err)
	}
}

func TestImportCertificateRejectsMismatchedKey(t *testing.T) {
	svc, _ := certTestService(t)
	a, err := certs.IssueSelfSigned(certs.IssueOptions{CommonName: "a.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := certs.IssueSelfSigned(certs.IssueOptions{CommonName: "b.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.ImportCertificate(context.Background(), ImportCertificateInput{
		CertPEM: a.CertPEM,
		KeyPEM:  b.KeyPEM,
	}, "operator", "")
	if !errors.Is(err, ErrUnprocessableCertificate) {
		t.Errorf("err = %v, want ErrUnprocessableCertificate", err)
	}
}

func TestImportCertificateRejectsGarbage(t *testing.T) {
	svc, _ := certTestService(t)
	_, err := svc.ImportCertificate(context.Background(), ImportCertificateInput{CertPEM: "nope"}, "op", "")
	if !errors.Is(err, ErrUnprocessableCertificate) {
		t.Errorf("err = %v, want ErrUnprocessableCertificate", err)
	}
	_, err = svc.ImportCertificate(context.Background(), ImportCertificateInput{}, "op", "")
	if !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("empty input: err = %v, want ErrInvalid", err)
	}
}

func TestCertificateStatusTransitions(t *testing.T) {
	svc, clock := certTestService(t)
	ctx := context.Background()

	c, err := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "drift.example.com", Days: 60}, "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != domain.CertStatusValid {
		t.Fatalf("initial status = %q, want valid", c.Status)
	}

	// 45 days later: 15 days remain -> expiring.
	*clock = clock.Add(45 * 24 * time.Hour)
	got, err := svc.GetCertificate(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.CertStatusExpiring {
		t.Errorf("status at 15 days left = %q, want expiring", got.Status)
	}
	if got.DaysLeft > 16 || got.DaysLeft < 14 {
		t.Errorf("days_left = %d, want ~15", got.DaysLeft)
	}

	// 70 days later: past not_after -> expired.
	*clock = clock.Add(25 * 24 * time.Hour)
	got, err = svc.GetCertificate(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.CertStatusExpired {
		t.Errorf("status after expiry = %q, want expired", got.Status)
	}
	if got.DaysLeft >= 0 {
		t.Errorf("days_left = %d, want negative", got.DaysLeft)
	}

	// The persisted record is refreshed on list as well.
	items, err := svc.ListCertificates(ctx, repository.CertificateFilter{Status: domain.CertStatusExpired})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != c.ID {
		t.Errorf("expired filter returned %d items", len(items))
	}
}

func TestCertificateSummary(t *testing.T) {
	svc, clock := certTestService(t)
	ctx := context.Background()

	valid, _ := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "valid.example.com", Days: 200}, "admin", "")
	soon, _ := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "soon.example.com", Days: 40}, "admin", "")
	_, _ = svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "gone.example.com", Days: 10}, "admin", "")

	// Advance 25 days: valid stays valid, soon becomes expiring (15 left), gone expires.
	*clock = clock.Add(25 * 24 * time.Hour)

	sum, err := svc.CertificateSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Total != 3 {
		t.Errorf("total = %d, want 3", sum.Total)
	}
	if sum.Valid != 1 || sum.Expiring != 1 || sum.Expired != 1 {
		t.Errorf("summary = %+v, want 1 valid / 1 expiring / 1 expired", sum)
	}
	if sum.NextExpiry == nil {
		t.Fatal("next_expiry is nil")
	}
	wantNext := soon.NotAfter
	if !sum.NextExpiry.Equal(wantNext) {
		t.Errorf("next_expiry = %v, want %v", *sum.NextExpiry, wantNext)
	}
	if sum.Challenges != 0 {
		t.Errorf("challenges = %d, want 0", sum.Challenges)
	}
	_ = valid
}

func TestRenewSelfSignedRotatesMaterial(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()

	c, err := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "renew.example.com", Days: 30}, "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	firstFP := c.Fingerprint
	firstSerial := c.Serial

	renewed, err := svc.RenewCertificate(ctx, c.ID, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("RenewCertificate: %v", err)
	}
	if renewed.Fingerprint == firstFP {
		t.Error("renewal must produce a new certificate (fingerprint unchanged)")
	}
	if renewed.Serial == firstSerial {
		t.Error("renewal must produce a new serial")
	}
	if renewed.CommonName != c.CommonName {
		t.Errorf("common name changed: %q", renewed.CommonName)
	}
	if len(renewed.SANs) != len(c.SANs) {
		t.Errorf("SANs changed: %v", renewed.SANs)
	}
	if renewed.Status != domain.CertStatusValid {
		t.Errorf("status after renewal = %q", renewed.Status)
	}
	// The renewal is persisted.
	stored, err := svc.GetCertificate(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Fingerprint != renewed.Fingerprint {
		t.Error("renewed fingerprint not persisted")
	}
}

func TestRenewRejectsImported(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()
	issued, err := certs.IssueSelfSigned(certs.IssueOptions{CommonName: "imp.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := svc.ImportCertificate(ctx, ImportCertificateInput{CertPEM: issued.CertPEM}, "op", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RenewCertificate(ctx, c.ID, "op", ""); !errors.Is(err, ErrRenewUnsupported) {
		t.Errorf("err = %v, want ErrRenewUnsupported", err)
	}
}

func TestDeleteCertificateRemovesChallenges(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()

	c, err := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "del.example.com"}, "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	ch, err := svc.CreateChallenge(ctx, c.ID, "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.LookupChallenge(ch.Token); !ok {
		t.Fatal("challenge should be live")
	}
	if err := svc.DeleteCertificate(ctx, c.ID, "admin", ""); err != nil {
		t.Fatalf("DeleteCertificate: %v", err)
	}
	if _, ok := svc.LookupChallenge(ch.Token); ok {
		t.Error("challenge should be removed with its certificate")
	}
	if _, err := svc.GetCertificate(ctx, c.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if err := svc.DeleteCertificate(ctx, "cert_missing", "admin", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing delete: err = %v, want ErrNotFound", err)
	}
}

func TestChallengeLifecycle(t *testing.T) {
	svc, clock := certTestService(t)
	ctx := context.Background()

	c, err := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "acme.example.com"}, "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	ch, err := svc.CreateChallenge(ctx, c.ID, "admin", "1.2.3.4")
	if err != nil {
		t.Fatalf("CreateChallenge: %v", err)
	}
	if ch.Token == "" || ch.KeyAuthorization == "" {
		t.Fatal("challenge token/key_authorization must be set")
	}
	if !strings.HasPrefix(ch.KeyAuthorization, ch.Token+".") {
		t.Errorf("key authorization %q must be prefixed by the token", ch.KeyAuthorization)
	}
	if !ch.ExpiresAt.After(*clock) {
		t.Error("expires_at must be in the future")
	}

	got, ok := svc.LookupChallenge(ch.Token)
	if !ok || got != ch.KeyAuthorization {
		t.Errorf("LookupChallenge = %q, %v", got, ok)
	}
	if _, ok := svc.LookupChallenge("unknown-token"); ok {
		t.Error("unknown token must not resolve")
	}

	sum, err := svc.CertificateSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Challenges != 1 {
		t.Errorf("challenges = %d, want 1", sum.Challenges)
	}

	// Tokens expire after ChallengeTTL.
	*clock = clock.Add(ChallengeTTL + time.Minute)
	if _, ok := svc.LookupChallenge(ch.Token); ok {
		t.Error("expired challenge must not resolve")
	}
	if sum, _ := svc.CertificateSummary(ctx); sum.Challenges != 0 {
		t.Errorf("challenges after expiry = %d, want 0", sum.Challenges)
	}
}

func TestCreateChallengeUnknownCertificate(t *testing.T) {
	svc, _ := certTestService(t)
	if _, err := svc.CreateChallenge(context.Background(), "cert_nope", "admin", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestListCertificatesFiltersAndOrder(t *testing.T) {
	svc, _ := certTestService(t)
	ctx := context.Background()

	d, err := svc.CreateDomain(ctx, CreateDomainInput{Name: "one.example.com", DocumentRoot: "/var/www/one"}, "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "one.example.com", DomainID: d.ID, Days: 10}, "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.IssueSelfSigned(ctx, SelfSignedInput{CommonName: "two.example.com", Days: 300}, "admin", ""); err != nil {
		t.Fatal(err)
	}

	all, err := svc.ListCertificates(ctx, repository.CertificateFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("len(all) = %d, want 2", len(all))
	}
	// Ordered by not_after ascending: the 10-day cert comes first.
	if all[0].CommonName != "one.example.com" {
		t.Errorf("order = %q first, want one.example.com", all[0].CommonName)
	}
	byDomain, err := svc.ListCertificates(ctx, repository.CertificateFilter{DomainID: d.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(byDomain) != 1 || byDomain[0].DomainID != d.ID {
		t.Errorf("domain filter returned %d items", len(byDomain))
	}
	if _, err := svc.ListCertificates(ctx, repository.CertificateFilter{Status: "bogus"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad status filter: err = %v, want ErrInvalid", err)
	}
}
