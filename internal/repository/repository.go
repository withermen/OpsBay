// Package repository defines persistence contracts for OpsBay plus
// in-memory and PostgreSQL-backed implementations.
package repository

import (
	"context"
	"time"

	"github.com/opsbay/opsbay/internal/domain"
)

// UserRepository persists operator accounts.
type UserRepository interface {
	Create(ctx context.Context, u *domain.User) error
	GetByID(ctx context.Context, id string) (*domain.User, error)
	GetByUsername(ctx context.Context, username string) (*domain.User, error)
	List(ctx context.Context) ([]domain.User, error)
	Count(ctx context.Context) (int, error)
}

// DomainRepository persists hosted domains.
type DomainRepository interface {
	Create(ctx context.Context, d *domain.Domain) error
	GetByID(ctx context.Context, id string) (*domain.Domain, error)
	GetByName(ctx context.Context, name string) (*domain.Domain, error)
	List(ctx context.Context) ([]domain.Domain, error)
	Update(ctx context.Context, d *domain.Domain) error
	Delete(ctx context.Context, id string) error
	Count(ctx context.Context) (int, error)
}

// AuditRepository persists audit log entries.
type AuditRepository interface {
	Create(ctx context.Context, e *domain.AuditEvent) error
	List(ctx context.Context, limit int) ([]domain.AuditEvent, error)
	Count(ctx context.Context) (int, error)
}

// SessionRepository tracks issued session tokens.
type SessionRepository interface {
	Create(ctx context.Context, s *domain.Session) error
	GetByTokenHash(ctx context.Context, hash string) (*domain.Session, error)
	Revoke(ctx context.Context, id string, at time.Time) error
}

// MetricsRepository stores host telemetry samples.
type MetricsRepository interface {
	Create(ctx context.Context, m *domain.Metrics) error
	List(ctx context.Context, limit int) ([]domain.Metrics, error)
}

// CertificateFilter narrows a certificate listing.
type CertificateFilter struct {
	// Status restricts results to one derived status ("" = all).
	Status string
	// DomainID restricts results to a single domain ("" = all).
	DomainID string
}

// CertificateRepository persists TLS certificates.
type CertificateRepository interface {
	Create(ctx context.Context, c *domain.Certificate) error
	GetByID(ctx context.Context, id string) (*domain.Certificate, error)
	GetByFingerprint(ctx context.Context, fingerprint string) (*domain.Certificate, error)
	List(ctx context.Context, filter CertificateFilter) ([]domain.Certificate, error)
	Update(ctx context.Context, c *domain.Certificate) error
	Delete(ctx context.Context, id string) error
	Count(ctx context.Context) (int, error)
}

// Store aggregates every repository used by the service layer.
type Store interface {
	Users() UserRepository
	Domains() DomainRepository
	Audit() AuditRepository
	Sessions() SessionRepository
	Metrics() MetricsRepository
	Certificates() CertificateRepository
	// Ping verifies backend connectivity (used by readiness probes).
	Ping(ctx context.Context) error
	// Close releases backend resources.
	Close() error
	// Kind returns "memory" or "postgres".
	Kind() string
}
