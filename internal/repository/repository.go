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
	// Update persists mutable account fields (role, email, password hash and
	// the two-factor authentication state).
	Update(ctx context.Context, u *domain.User) error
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

// AuditFilter narrows an audit-log query. Zero values mean "no restriction".
type AuditFilter struct {
	// Actor matches the actor exactly (case-insensitive).
	Actor string
	// Action matches an action prefix (e.g. "domain." matches "domain.create").
	Action string
	// Q is a case-insensitive substring match across actor/action/target/ip.
	Q string
	// Limit caps the number of returned rows (default 50, max 500).
	Limit int
	// Offset skips the first N matching rows (for pagination).
	Offset int
}

// AuditRepository persists audit log entries.
type AuditRepository interface {
	Create(ctx context.Context, e *domain.AuditEvent) error
	List(ctx context.Context, filter AuditFilter) ([]domain.AuditEvent, error)
	// Count returns the number of events matching the filter's predicates
	// (Limit/Offset are ignored).
	Count(ctx context.Context, filter AuditFilter) (int, error)
}

// APIKeyRepository persists programmatic API keys.
type APIKeyRepository interface {
	Create(ctx context.Context, k *domain.APIKey) error
	GetByID(ctx context.Context, id string) (*domain.APIKey, error)
	GetByHash(ctx context.Context, hash string) (*domain.APIKey, error)
	List(ctx context.Context) ([]domain.APIKey, error)
	// ListByUser restricts the listing to keys owned by one account.
	ListByUser(ctx context.Context, userID string) ([]domain.APIKey, error)
	// Touch records the last time a key authenticated a request.
	Touch(ctx context.Context, id string, at time.Time) error
	// Revoke marks a key as revoked.
	Revoke(ctx context.Context, id string, at time.Time) error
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

// RenewalFilter narrows a certificate renewal-history query.
type RenewalFilter struct {
	// CertificateID restricts results to one certificate ("" = all).
	CertificateID string
	// Outcome restricts results to one outcome ("" = all).
	Outcome string
	// Limit caps the number of returned rows (default 50, max 500).
	Limit int
	// Offset skips the first N matching rows (newest first).
	Offset int
}

// RenewalRepository persists certificate renewal history (append-only).
type RenewalRepository interface {
	Create(ctx context.Context, r *domain.RenewalRecord) error
	// List returns records newest-first.
	List(ctx context.Context, filter RenewalFilter) ([]domain.RenewalRecord, error)
	// Count returns the number of records matching the filter predicates.
	Count(ctx context.Context, filter RenewalFilter) (int, error)
}

// CronRunFilter narrows a cron run-history query.
type CronRunFilter struct {
	// JobID restricts results to one job ("" = all).
	JobID string
	// Status restricts results to one run status ("" = all).
	Status string
	// Limit caps the number of returned rows (default 50, max 500).
	Limit int
	// Offset skips the first N matching rows (newest first).
	Offset int
}

// CronRepository persists scheduled jobs and their execution history.
type CronRepository interface {
	CreateJob(ctx context.Context, j *domain.CronJob) error
	GetJob(ctx context.Context, id string) (*domain.CronJob, error)
	GetJobByName(ctx context.Context, name string) (*domain.CronJob, error)
	// ListJobs returns jobs ordered by name (case-insensitive).
	ListJobs(ctx context.Context) ([]domain.CronJob, error)
	UpdateJob(ctx context.Context, j *domain.CronJob) error
	DeleteJob(ctx context.Context, id string) error

	CreateRun(ctx context.Context, r *domain.CronRun) error
	GetRun(ctx context.Context, id string) (*domain.CronRun, error)
	// ListRuns returns runs newest-first.
	ListRuns(ctx context.Context, filter CronRunFilter) ([]domain.CronRun, error)
	// CountRuns returns the number of runs matching the filter predicates.
	CountRuns(ctx context.Context, filter CronRunFilter) (int, error)
}

// Store aggregates every repository used by the service layer.
type Store interface {
	Users() UserRepository
	Domains() DomainRepository
	Audit() AuditRepository
	Sessions() SessionRepository
	Metrics() MetricsRepository
	Certificates() CertificateRepository
	APIKeys() APIKeyRepository
	Renewals() RenewalRepository
	Cron() CronRepository
	// Ping verifies backend connectivity (used by readiness probes).
	Ping(ctx context.Context) error
	// Close releases backend resources.
	Close() error
	// Kind returns "memory" or "postgres".
	Kind() string
}
