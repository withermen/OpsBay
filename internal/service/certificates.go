package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/opsbay/opsbay/internal/certs"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
)

// Certificate-specific sentinel errors.
var (
	// ErrUnprocessableCertificate means the supplied PEM material could not be
	// parsed or the key does not match the certificate (HTTP 422).
	ErrUnprocessableCertificate = errors.New("unprocessable certificate")
	// ErrRenewUnsupported means the certificate source cannot be renewed.
	ErrRenewUnsupported = errors.New("renew unsupported")
	// ErrACMENotConfigured means an ACME account/directory is not configured.
	ErrACMENotConfigured = errors.New("acme not configured")
)

// ChallengeTTL is how long an ACME HTTP-01 challenge token stays valid.
const ChallengeTTL = 30 * time.Minute

// Challenge is an outstanding ACME HTTP-01 challenge.
type Challenge struct {
	Token            string    `json:"token"`
	KeyAuthorization string    `json:"key_authorization"`
	CertificateID    string    `json:"certificate_id"`
	Domain           string    `json:"domain"`
	ExpiresAt        time.Time `json:"expires_at"`
}

// challengeStore keeps ACME HTTP-01 tokens in memory. Tokens are short-lived
// by design; a restart simply invalidates outstanding orders.
type challengeStore struct {
	mu    sync.Mutex
	items map[string]Challenge
	now   func() time.Time
}

func newChallengeStore(now func() time.Time) *challengeStore {
	return &challengeStore{items: make(map[string]Challenge), now: now}
}

func (c *challengeStore) put(ch Challenge) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Opportunistic cleanup of expired tokens.
	now := c.now()
	for k, v := range c.items {
		if now.After(v.ExpiresAt) {
			delete(c.items, k)
		}
	}
	c.items[ch.Token] = ch
}

func (c *challengeStore) get(token string) (Challenge, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.items[token]
	if !ok {
		return Challenge{}, false
	}
	if c.now().After(ch.ExpiresAt) {
		delete(c.items, token)
		return Challenge{}, false
	}
	return ch, true
}

func (c *challengeStore) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	n := 0
	for _, v := range c.items {
		if now.Before(v.ExpiresAt) {
			n++
		}
	}
	return n
}

// deleteByCertificate removes every outstanding challenge for a certificate.
func (c *challengeStore) deleteByCertificate(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.items {
		if v.CertificateID == id {
			delete(c.items, k)
		}
	}
}

// ---- certificate service operations ----

// ListCertificates returns certificates with derived status refreshed.
func (s *Service) ListCertificates(ctx context.Context, filter repository.CertificateFilter) ([]domain.Certificate, error) {
	if filter.Status != "" {
		if err := domain.ValidateCertificateStatus(filter.Status); err != nil {
			return nil, err
		}
	}
	// Status is derived from the validity window, so it can go stale in
	// storage. Only the domain filter is pushed down to the repository; the
	// status filter is applied after every row has been refreshed.
	items, err := s.store.Certificates().List(ctx, repository.CertificateFilter{DomainID: filter.DomainID})
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	out := items[:0]
	for i := range items {
		items[i].Refresh(now)
		if filter.Status != "" && items[i].Status != filter.Status {
			continue
		}
		out = append(out, items[i])
	}
	return out, nil
}

// GetCertificate loads one certificate with a refreshed status.
func (s *Service) GetCertificate(ctx context.Context, id string) (*domain.Certificate, error) {
	c, err := s.store.Certificates().GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	c.Refresh(s.now().UTC())
	return c, nil
}

// CertificateSummary aggregates certificate health.
func (s *Service) CertificateSummary(ctx context.Context) (*domain.CertificateSummary, error) {
	items, err := s.ListCertificates(ctx, repository.CertificateFilter{})
	if err != nil {
		return nil, err
	}
	sum := &domain.CertificateSummary{Total: len(items), Challenges: s.challenges.count()}
	for i := range items {
		switch items[i].Status {
		case domain.CertStatusValid:
			sum.Valid++
		case domain.CertStatusExpiring:
			sum.Expiring++
		case domain.CertStatusExpired:
			sum.Expired++
		case domain.CertStatusPending:
			sum.Pending++
		}
		if items[i].Status == domain.CertStatusValid || items[i].Status == domain.CertStatusExpiring {
			if sum.NextExpiry == nil || items[i].NotAfter.Before(*sum.NextExpiry) {
				t := items[i].NotAfter
				sum.NextExpiry = &t
			}
		}
	}
	return sum, nil
}

// ImportCertificateInput carries PEM material supplied by an operator.
type ImportCertificateInput struct {
	DomainID   string   `json:"domain_id"`
	CommonName string   `json:"common_name"`
	SANs       []string `json:"sans"`
	CertPEM    string   `json:"cert_pem"`
	KeyPEM     string   `json:"key_pem"`
	AutoRenew  bool     `json:"auto_renew"`
}

// ImportCertificate parses an existing certificate (and optional key) and
// stores it. The common name is taken from the certificate itself when the
// request leaves it blank.
func (s *Service) ImportCertificate(ctx context.Context, in ImportCertificateInput, actor, ip string) (*domain.Certificate, error) {
	if strings.TrimSpace(in.CertPEM) == "" {
		return nil, fmt.Errorf("%w: cert_pem is required", domain.ErrInvalid)
	}
	info, err := certs.ParseCertificate([]byte(in.CertPEM))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnprocessableCertificate, err)
	}
	if strings.TrimSpace(in.KeyPEM) != "" {
		ok, err := certs.KeyMatchesCertificate([]byte(in.CertPEM), []byte(in.KeyPEM))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnprocessableCertificate, err)
		}
		if !ok {
			return nil, fmt.Errorf("%w: %v", ErrUnprocessableCertificate, certs.ErrKeyMismatch)
		}
	}

	cn := strings.ToLower(strings.TrimSpace(in.CommonName))
	if cn == "" {
		cn = info.CommonName
	}
	if err := domain.ValidateHostname(cn); err != nil {
		return nil, err
	}
	sans := domain.NormalizeSANs(cn, append(append([]string(nil), in.SANs...), info.SANs...))
	for _, n := range sans {
		if err := domain.ValidateSAN(n); err != nil {
			return nil, err
		}
	}

	// A domain_id, when supplied, must exist.
	domainID := strings.TrimSpace(in.DomainID)
	if domainID != "" {
		if _, err := s.store.Domains().GetByID(ctx, domainID); err != nil {
			return nil, err
		}
	}

	now := s.now().UTC()
	c := &domain.Certificate{
		ID:          newID("cert"),
		DomainID:    domainID,
		CommonName:  cn,
		SANs:        sans,
		Issuer:      info.Issuer,
		Serial:      info.Serial,
		KeyType:     info.KeyType,
		Fingerprint: info.Fingerprint,
		CertPEM:     in.CertPEM,
		KeyPEM:      in.KeyPEM,
		NotBefore:   info.NotBefore,
		NotAfter:    info.NotAfter,
		Status:      domain.CertStatusValid,
		Source:      domain.CertSourceImported,
		AutoRenew:   in.AutoRenew,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	c.Refresh(now)
	if err := s.store.Certificates().Create(ctx, c); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, actor, "certificate.import", c.CommonName, ip)
	return c, nil
}

// SelfSignedInput carries self-signed issuance parameters.
type SelfSignedInput struct {
	DomainID   string   `json:"domain_id"`
	CommonName string   `json:"common_name"`
	SANs       []string `json:"sans"`
	Days       int      `json:"days"`
}

// IssueSelfSigned generates and stores a self-signed certificate. The returned
// certificate's KeyPEM is populated in-memory for the caller (it is never
// serialised); the leaf PEM is returned separately by the handler.
func (s *Service) IssueSelfSigned(ctx context.Context, in SelfSignedInput, actor, ip string) (*domain.Certificate, error) {
	cn := strings.ToLower(strings.TrimSpace(in.CommonName))
	if err := domain.ValidateHostname(cn); err != nil {
		return nil, err
	}
	sans := domain.NormalizeSANs(cn, in.SANs)
	for _, n := range sans {
		if err := domain.ValidateSAN(n); err != nil {
			return nil, err
		}
	}
	domainID := strings.TrimSpace(in.DomainID)
	if domainID != "" {
		if _, err := s.store.Domains().GetByID(ctx, domainID); err != nil {
			return nil, err
		}
	}

	issued, err := certs.IssueSelfSigned(certs.IssueOptions{
		CommonName:   cn,
		SANs:         sans,
		Days:         in.Days,
		Organization: "OpsBay Self-Signed",
		Now:          s.now(),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnprocessableCertificate, err)
	}

	now := s.now().UTC()
	c := &domain.Certificate{
		ID:          newID("cert"),
		DomainID:    domainID,
		CommonName:  cn,
		SANs:        sans,
		Issuer:      issued.Info.Issuer,
		Serial:      issued.Info.Serial,
		KeyType:     issued.Info.KeyType,
		Fingerprint: issued.Info.Fingerprint,
		CertPEM:     issued.CertPEM,
		KeyPEM:      issued.KeyPEM,
		NotBefore:   issued.Info.NotBefore,
		NotAfter:    issued.Info.NotAfter,
		Status:      domain.CertStatusValid,
		Source:      domain.CertSourceSelfSigned,
		AutoRenew:   true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	c.Refresh(now)
	if err := s.store.Certificates().Create(ctx, c); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, actor, "certificate.self_signed", c.CommonName, ip)
	return c, nil
}

// RenewCertificate re-issues a self-signed certificate with a fresh key and
// the same subject/SANs. Imported and ACME certificates cannot be renewed here.
func (s *Service) RenewCertificate(ctx context.Context, id, actor, ip string) (*domain.Certificate, error) {
	c, err := s.store.Certificates().GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	switch c.Source {
	case domain.CertSourceSelfSigned:
		// ok
	case domain.CertSourceACME:
		return nil, fmt.Errorf("%w: %w", domain.ErrConflict, ErrACMENotConfigured)
	default:
		return nil, fmt.Errorf("%w: %w", domain.ErrConflict, ErrRenewUnsupported)
	}

	days := int(c.NotAfter.Sub(c.NotBefore).Hours() / 24)
	if days <= 0 {
		days = 365
	}
	issued, err := certs.IssueSelfSigned(certs.IssueOptions{
		CommonName:   c.CommonName,
		SANs:         c.SANs,
		Days:         days,
		Organization: "OpsBay Self-Signed",
		Now:          s.now(),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnprocessableCertificate, err)
	}

	now := s.now().UTC()
	c.CertPEM = issued.CertPEM
	c.KeyPEM = issued.KeyPEM
	c.Serial = issued.Info.Serial
	c.KeyType = issued.Info.KeyType
	c.Fingerprint = issued.Info.Fingerprint
	c.Issuer = issued.Info.Issuer
	c.NotBefore = issued.Info.NotBefore
	c.NotAfter = issued.Info.NotAfter
	c.Status = domain.CertStatusValid
	c.UpdatedAt = now
	c.Refresh(now)
	if err := s.store.Certificates().Update(ctx, c); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, actor, "certificate.renew", c.CommonName, ip)
	return c, nil
}

// DeleteCertificate removes a certificate and any outstanding challenges.
func (s *Service) DeleteCertificate(ctx context.Context, id, actor, ip string) error {
	c, err := s.store.Certificates().GetByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.Certificates().Delete(ctx, id); err != nil {
		return err
	}
	s.challenges.deleteByCertificate(id)
	s.RecordAudit(ctx, actor, "certificate.delete", c.CommonName, ip)
	return nil
}

// CreateChallenge registers an ACME HTTP-01 challenge token for a certificate
// and returns the key authorization that must be served at
// /.well-known/acme-challenge/{token}.
func (s *Service) CreateChallenge(ctx context.Context, id, actor, ip string) (*Challenge, error) {
	c, err := s.store.Certificates().GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	token, err := randomToken(32)
	if err != nil {
		return nil, err
	}
	// The "thumbprint" is a per-certificate random binding; a real ACME client
	// would substitute the account key thumbprint here.
	thumb, err := randomToken(32)
	if err != nil {
		return nil, err
	}
	ch := Challenge{
		Token:            token,
		KeyAuthorization: token + "." + thumb,
		CertificateID:    c.ID,
		Domain:           c.CommonName,
		ExpiresAt:        s.now().UTC().Add(ChallengeTTL),
	}
	s.challenges.put(ch)
	s.RecordAudit(ctx, actor, "certificate.challenge", c.CommonName, ip)
	return &ch, nil
}

// LookupChallenge returns the key authorization for an ACME HTTP-01 token.
func (s *Service) LookupChallenge(token string) (string, bool) {
	ch, ok := s.challenges.get(token)
	if !ok {
		return "", false
	}
	return ch.KeyAuthorization, true
}

// randomToken returns n random bytes encoded as URL-safe base64 without padding.
func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
