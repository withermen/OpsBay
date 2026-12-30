package domain

import (
	"fmt"
	"strings"
	"time"
)

// Certificate statuses. These are derived from the validity window on every
// read (see Certificate.Refresh) and persisted so operators can filter on them.
const (
	CertStatusValid    = "valid"
	CertStatusExpiring = "expiring"
	CertStatusExpired  = "expired"
	CertStatusPending  = "pending"
)

// Certificate sources.
const (
	CertSourceImported   = "imported"
	CertSourceSelfSigned = "self-signed"
	CertSourceACME       = "acme"
)

// CertExpiringWindow is the number of days before not_after at which a
// certificate is reported as "expiring".
const CertExpiringWindow = 30

// Certificate is a TLS certificate tracked by OpsBay.
//
// CertPEM and KeyPEM hold the material as it was imported/issued. KeyPEM is
// never serialised to JSON — it is only used server-side for renewal and
// fingerprint verification.
//
// DaysLeft is a derived, read-time field (not persisted): whole days until
// NotAfter, possibly negative once the certificate has expired.
type Certificate struct {
	ID          string    `json:"id"`
	DomainID    string    `json:"domain_id"`
	CommonName  string    `json:"common_name"`
	SANs        []string  `json:"sans"`
	Issuer      string    `json:"issuer"`
	Serial      string    `json:"serial"`
	KeyType     string    `json:"key_type"`
	Fingerprint string    `json:"fingerprint"`
	CertPEM     string    `json:"-"`
	KeyPEM      string    `json:"-"`
	NotBefore   time.Time `json:"not_before"`
	NotAfter    time.Time `json:"not_after"`
	Status      string    `json:"status"`
	Source      string    `json:"source"`
	AutoRenew   bool      `json:"auto_renew"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	DaysLeft    int       `json:"days_left"`
}

// Refresh recomputes Status and DaysLeft from NotAfter relative to now.
// It is called on every read so the reported status never goes stale.
func (c *Certificate) Refresh(now time.Time) {
	if c.Status == CertStatusPending {
		c.DaysLeft = 0
		return
	}
	remaining := c.NotAfter.Sub(now)
	c.DaysLeft = int(remaining.Hours() / 24)
	switch {
	case !c.NotAfter.After(now):
		c.Status = CertStatusExpired
	case remaining < time.Duration(CertExpiringWindow)*24*time.Hour:
		c.Status = CertStatusExpiring
	default:
		c.Status = CertStatusValid
	}
}

// CertificateSummary aggregates certificate health for dashboards.
type CertificateSummary struct {
	Total      int        `json:"total"`
	Valid      int        `json:"valid"`
	Expiring   int        `json:"expiring"`
	Expired    int        `json:"expired"`
	Pending    int        `json:"pending"`
	Challenges int        `json:"challenges"`
	NextExpiry *time.Time `json:"next_expiry"`
}

// ValidateCertificateStatus checks a certificate status filter value.
func ValidateCertificateStatus(s string) error {
	switch s {
	case CertStatusValid, CertStatusExpiring, CertStatusExpired, CertStatusPending:
		return nil
	default:
		return fmt.Errorf("%w: unknown certificate status %q", ErrInvalid, s)
	}
}

// ValidateCertificateSource checks a certificate source value.
func ValidateCertificateSource(s string) error {
	switch s {
	case CertSourceImported, CertSourceSelfSigned, CertSourceACME:
		return nil
	default:
		return fmt.Errorf("%w: unknown certificate source %q", ErrInvalid, s)
	}
}

// NormalizeSANs lowercases, trims, deduplicates and orders a SAN list while
// ensuring the common name is always present.
func NormalizeSANs(commonName string, sans []string) []string {
	seen := make(map[string]struct{}, len(sans)+1)
	out := make([]string, 0, len(sans)+1)
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	cn := strings.ToLower(strings.TrimSpace(commonName))
	add(cn)
	for _, s := range sans {
		add(s)
	}
	return out
}

// ValidateSAN checks that a single SAN entry is either a valid hostname or a
// wildcard of the form "*.example.com".
func ValidateSAN(s string) error {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return fmt.Errorf("%w: empty SAN entry", ErrInvalid)
	}
	if strings.HasPrefix(s, "*.") {
		return ValidateHostname(strings.TrimPrefix(s, "*."))
	}
	if strings.ContainsAny(s, "/\\ \t\r\n") {
		return fmt.Errorf("%w: SAN %q contains invalid characters", ErrInvalid, s)
	}
	return ValidateHostname(s)
}
