package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/opsbay/opsbay/internal/acme"
	"github.com/opsbay/opsbay/internal/certs"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
)

// Renewal-specific sentinel errors.
var (
	// ErrCertificateNotRenewable means the certificate source cannot be
	// re-issued by OpsBay (imported certificates carry operator-managed keys).
	ErrCertificateNotRenewable = errors.New("certificate is not renewable")
	// ErrACMEUnavailable means ACME is not configured, so an ACME certificate
	// cannot be renewed.
	ErrACMEUnavailable = errors.New("acme is not configured")
)

// ACMEDirectory is the ACME directory URL configured for this process. Empty
// disables ACME issuance/renewal entirely.
type ACMEConfig struct {
	DirectoryURL string
	ContactEmail string
}

// RenewalHooks lets the API layer observe renewal progress (for example to
// publish the HTTP-01 challenge token on the public responder endpoint).
type RenewalHooks struct {
	// Provision is called with the challenge token and key authorization before
	// the CA is asked to validate. It must make the key authorization reachable
	// at http://<domain>/.well-known/acme-challenge/<token>.
	Provision func(token, keyAuth string) error
	// Release is called after the order completes (success or failure).
	Release func(token string)
}

// SetACME configures the ACME directory used for certificate issuance and
// renewal. Calling it with an empty URL disables ACME.
func (s *Service) SetACME(cfg ACMEConfig) {
	s.acme = cfg
}

// ACMEConfigured reports whether an ACME directory is configured.
func (s *Service) ACMEConfigured() bool { return strings.TrimSpace(s.acme.DirectoryURL) != "" }

// newACMEClient builds a client for the configured directory.
func (s *Service) newACMEClient() (*acme.Client, error) {
	if !s.ACMEConfigured() {
		return nil, ErrACMEUnavailable
	}
	c, err := acme.New(s.acme.DirectoryURL, s.acme.ContactEmail)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrACMEUnavailable, err)
	}
	c.Now = s.now
	return c, nil
}

// ---- renewal history ----

// ListRenewals returns renewal history records newest-first along with the
// total number matching the filter predicates.
func (s *Service) ListRenewals(ctx context.Context, filter repository.RenewalFilter) ([]domain.RenewalRecord, int, error) {
	filter.CertificateID = strings.TrimSpace(filter.CertificateID)
	if filter.Outcome != "" {
		if err := domain.ValidateRenewalOutcome(filter.Outcome); err != nil {
			return nil, 0, err
		}
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 500 {
		filter.Limit = 500
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	items, err := s.store.Renewals().List(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.store.Renewals().Count(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// SetAutoRenew toggles the auto-renew flag of a certificate.
func (s *Service) SetAutoRenew(ctx context.Context, id string, enabled bool, actor, ip string) (*domain.Certificate, error) {
	c, err := s.store.Certificates().GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if enabled && !domain.Renewable(c.Source) {
		return nil, fmt.Errorf("%w: %w", domain.ErrInvalid, ErrCertificateNotRenewable)
	}
	c.AutoRenew = enabled
	c.UpdatedAt = s.now().UTC()
	c.Refresh(c.UpdatedAt)
	if err := s.store.Certificates().Update(ctx, c); err != nil {
		return nil, err
	}
	action := "certificate.auto_renew_off"
	if enabled {
		action = "certificate.auto_renew_on"
	}
	s.RecordAudit(ctx, actor, action, c.CommonName, ip)
	return c, nil
}

// recordRenewal appends one renewal-history row.
func (s *Service) recordRenewal(ctx context.Context, c *domain.Certificate, trigger, outcome, message, actor string, daysAdded int) domain.RenewalRecord {
	rec := domain.RenewalRecord{
		ID:            newID("rn"),
		CertificateID: c.ID,
		CommonName:    c.CommonName,
		Source:        c.Source,
		Trigger:       trigger,
		Outcome:       outcome,
		Message:       message,
		NotBefore:     c.NotBefore,
		NotAfter:      c.NotAfter,
		DaysAdded:     daysAdded,
		Actor:         actor,
		CreatedAt:     s.now().UTC(),
	}
	_ = s.store.Renewals().Create(ctx, &rec)
	return rec
}

// issueSelfSignedFor issues a fresh self-signed certificate for a subject.
func issueSelfSignedFor(commonName string, sans []string, days int, now time.Time) (*certs.Issued, error) {
	issued, err := certs.IssueSelfSigned(certs.IssueOptions{
		CommonName:   commonName,
		SANs:         sans,
		Days:         days,
		Organization: "OpsBay Self-Signed",
		Now:          now,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnprocessableCertificate, err)
	}
	return issued, nil
}

// applyIssued stamps freshly issued material onto a certificate record.
func applyIssued(c *domain.Certificate, issued *certs.Issued, source string, now time.Time) {
	c.CertPEM = issued.CertPEM
	c.KeyPEM = issued.KeyPEM
	c.Serial = issued.Info.Serial
	c.KeyType = issued.Info.KeyType
	c.Fingerprint = issued.Info.Fingerprint
	c.Issuer = issued.Info.Issuer
	c.NotBefore = issued.Info.NotBefore
	c.NotAfter = issued.Info.NotAfter
	c.Status = domain.CertStatusValid
	c.Source = source
	c.UpdatedAt = now
	c.Refresh(now)
}

// parseIssued parses PEM material returned by an ACME certificate download.
func parseIssued(certPEM string) (*certs.Info, error) {
	info, err := certs.ParseCertificate([]byte(certPEM))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnprocessableCertificate, err)
	}
	return info, nil
}

// ---- renewal execution ----

// renewOne re-issues a single certificate. It returns the number of days added
// to the validity window.
func (s *Service) renewOne(ctx context.Context, c *domain.Certificate, hooks RenewalHooks) (int, error) {
	switch c.Source {
	case domain.CertSourceSelfSigned:
		return s.renewSelfSigned(ctx, c)
	case domain.CertSourceACME:
		return s.renewACME(ctx, c, hooks)
	default:
		return 0, ErrCertificateNotRenewable
	}
}

func (s *Service) renewSelfSigned(ctx context.Context, c *domain.Certificate) (int, error) {
	days := int(c.NotAfter.Sub(c.NotBefore).Hours() / 24)
	if days <= 0 {
		days = 365
	}
	// A certificate that is being auto-renewed must gain enough validity to
	// leave the renewal window, otherwise the scheduler would re-issue it on
	// every sweep. Renew to at least RenewalMinSelfSignedDays.
	if days < RenewalMinSelfSignedDays {
		days = RenewalMinSelfSignedDays
	}
	issued, err := issueSelfSignedFor(c.CommonName, c.SANs, days, s.now())
	if err != nil {
		return 0, err
	}
	applyIssued(c, issued, domain.CertSourceSelfSigned, s.now().UTC())
	if err := s.store.Certificates().Update(ctx, c); err != nil {
		return 0, err
	}
	return days, nil
}

func (s *Service) renewACME(ctx context.Context, c *domain.Certificate, hooks RenewalHooks) (int, error) {
	client, err := s.newACMEClient()
	if err != nil {
		return 0, err
	}
	names := c.SANs
	if len(names) == 0 {
		names = []string{c.CommonName}
	}
	provision := hooks.Provision
	if provision == nil {
		return 0, errors.New("no ACME challenge responder configured")
	}
	released := make([]string, 0, len(names))
	solve := func(token, keyAuth string) error {
		released = append(released, token)
		return provision(token, keyAuth)
	}
	defer func() {
		if hooks.Release != nil {
			for _, tok := range released {
				hooks.Release(tok)
			}
		}
	}()
	certPEM, keyPEM, err := client.Obtain(ctx, names, solve)
	if err != nil {
		return 0, err
	}
	info, err := parseIssued(certPEM)
	if err != nil {
		return 0, err
	}
	now := s.now().UTC()
	c.CertPEM = certPEM
	c.KeyPEM = keyPEM
	c.Issuer = info.Issuer
	c.Serial = info.Serial
	c.KeyType = info.KeyType
	c.Fingerprint = info.Fingerprint
	c.NotBefore = info.NotBefore
	c.NotAfter = info.NotAfter
	c.Status = domain.CertStatusValid
	c.Source = domain.CertSourceACME
	c.UpdatedAt = now
	c.Refresh(now)
	if err := s.store.Certificates().Update(ctx, c); err != nil {
		return 0, err
	}
	return int(info.NotAfter.Sub(info.NotBefore).Hours() / 24), nil
}

// RenewCertificate re-issues a certificate. Self-signed certificates are
// re-issued locally; ACME certificates are renewed through the configured ACME
// directory. Imported certificates cannot be renewed.
func (s *Service) RenewCertificate(ctx context.Context, id, actor, ip string) (*domain.Certificate, error) {
	return s.RenewCertificateWithHooks(ctx, id, actor, ip, RenewalHooks{})
}

// RenewCertificateWithHooks is RenewCertificate with an explicit challenge
// responder (used by the API layer to serve HTTP-01 tokens).
func (s *Service) RenewCertificateWithHooks(ctx context.Context, id, actor, ip string, hooks RenewalHooks) (*domain.Certificate, error) {
	c, err := s.store.Certificates().GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !domain.Renewable(c.Source) {
		return nil, fmt.Errorf("%w: %w", domain.ErrConflict, ErrRenewUnsupported)
	}
	days, err := s.renewOne(ctx, c, hooks)
	if err != nil {
		if errors.Is(err, ErrACMEUnavailable) {
			return nil, fmt.Errorf("%w: %w", domain.ErrConflict, ErrACMENotConfigured)
		}
		if errors.Is(err, ErrCertificateNotRenewable) {
			return nil, fmt.Errorf("%w: %w", domain.ErrConflict, ErrRenewUnsupported)
		}
		// A failed ACME order is a server-side problem, not a bad request.
		return nil, fmt.Errorf("%w: %v", ErrRenewalFailed, err)
	}
	s.recordRenewal(ctx, c, domain.RenewalTriggerManual, domain.RenewalOutcomeSuccess,
		fmt.Sprintf("renewed via %s", c.Source), actor, days)
	s.RecordAudit(ctx, actor, "certificate.renew", c.CommonName, ip)
	return c, nil
}

// ErrRenewalFailed wraps a failure from the certificate authority.
var ErrRenewalFailed = errors.New("certificate renewal failed")

// RenewalMinSelfSignedDays is the minimum validity window a renewed
// self-signed certificate is issued with, so a renewal always moves the
// certificate out of the renewal window.
const RenewalMinSelfSignedDays = 90

// RunRenewals scans every certificate and renews those that are due. It is
// used both by the background scheduler and by the manual "run sweep" endpoint.
func (s *Service) RunRenewals(ctx context.Context, windowDays int, trigger, actor, ip string, hooks RenewalHooks) (*domain.RenewalSummary, error) {
	if windowDays <= 0 {
		windowDays = domain.RenewalWindowDays
	}
	if windowDays > 365 {
		windowDays = 365
	}
	if err := domain.ValidateRenewalTrigger(trigger); err != nil {
		return nil, err
	}
	certs, err := s.ListCertificates(ctx, repository.CertificateFilter{})
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	sum := &domain.RenewalSummary{RanAt: now, WindowDays: windowDays, Items: []domain.RenewalRecord{}}
	for i := range certs {
		c := certs[i]
		sum.Scanned++
		if !c.AutoRenew {
			continue
		}
		if !domain.Renewable(c.Source) {
			sum.Skipped++
			sum.Items = append(sum.Items, s.recordRenewal(ctx, &c, trigger, domain.RenewalOutcomeSkipped,
				"source "+c.Source+" cannot be renewed automatically", actor, 0))
			continue
		}
		if !c.DueForRenewal(windowDays) {
			continue
		}
		days, err := s.renewOne(ctx, &c, hooks)
		if err != nil {
			sum.Failed++
			sum.Items = append(sum.Items, s.recordRenewal(ctx, &c, trigger, domain.RenewalOutcomeFailed,
				renewalFailureMessage(err), actor, 0))
			continue
		}
		sum.Renewed++
		sum.Items = append(sum.Items, s.recordRenewal(ctx, &c, trigger, domain.RenewalOutcomeSuccess,
			fmt.Sprintf("renewed via %s", c.Source), actor, days))
	}
	s.RecordAudit(ctx, actor, "certificate.renewal_run",
		fmt.Sprintf("scanned=%d renewed=%d failed=%d skipped=%d", sum.Scanned, sum.Renewed, sum.Failed, sum.Skipped), ip)
	return sum, nil
}

// renewalFailureMessage renders a short, non-sensitive reason for the history.
func renewalFailureMessage(err error) string {
	switch {
	case errors.Is(err, ErrACMEUnavailable):
		return "ACME is not configured"
	case errors.Is(err, acme.ErrTimeout):
		return "timed out waiting for the certificate authority"
	case errors.Is(err, ErrCertificateNotRenewable):
		return "certificate source cannot be renewed"
	default:
		msg := err.Error()
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		return msg
	}
}

// RenewalWindowFromEnv is a convenience helper for callers that read config.
func RenewalWindowOrDefault(days int) int {
	if days <= 0 {
		return domain.RenewalWindowDays
	}
	if days > 365 {
		return 365
	}
	return days
}

var _ = time.Now
