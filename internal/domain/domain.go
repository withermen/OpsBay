// Package domain contains the core OpsBay business entities and validation rules.
package domain

import (
	"errors"
	"fmt"
	"net/mail"
	"path"
	"regexp"
	"strings"
	"time"
)

// Roles supported by OpsBay RBAC.
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// Domain statuses.
const (
	StatusActive    = "active"
	StatusSuspended = "suspended"
	StatusPending   = "pending"
)

// Validation errors. Handlers map these to HTTP status codes.
var (
	ErrNotFound  = errors.New("not found")
	ErrConflict  = errors.New("conflict")
	ErrInvalid   = errors.New("invalid input")
	ErrForbidden = errors.New("forbidden")
)

// User is a control-panel operator account.
type User struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	// TOTPEnabled reports whether two-factor authentication is active.
	TOTPEnabled bool `json:"totp_enabled"`
	// TOTPSecret is the confirmed base32 TOTP secret (never serialised).
	TOTPSecret string `json:"-"`
	// TOTPPendingSecret holds a secret generated during setup and not yet
	// confirmed with a valid code (never serialised).
	TOTPPendingSecret string `json:"-"`
	// RecoveryCodeHashes is the newline-separated list of SHA-256 hashes of
	// single-use recovery codes (never serialised).
	RecoveryCodeHashes string `json:"-"`
}

// APIKey is a long-lived programmatic credential bound to a user account.
type APIKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	KeyHash    string     `json:"-"`
	UserID     string     `json:"user_id"`
	Username   string     `json:"username"`
	Role       string     `json:"role"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	// Active is derived: not revoked and not expired.
	Active bool `json:"active"`
}

// Refresh recomputes the derived Active flag for a key.
func (k *APIKey) Refresh(now time.Time) {
	k.Active = k.RevokedAt == nil && (k.ExpiresAt == nil || k.ExpiresAt.After(now))
}

// ValidateAPIKeyName enforces a conservative key-name policy.
func ValidateAPIKeyName(name string) error {
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 64 {
		return fmt.Errorf("%w: api key name must be 1-64 characters", ErrInvalid)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: api key name contains control characters", ErrInvalid)
		}
	}
	return nil
}

// Domain is a hosted website / virtual host entry.
type Domain struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	DocumentRoot string    `json:"document_root"`
	PHPVersion   string    `json:"php_version"`
	SSLEnabled   bool      `json:"ssl_enabled"`
	Status       string    `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// AuditEvent records a security-relevant action.
type AuditEvent struct {
	ID        string    `json:"id"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	IP        string    `json:"ip"`
	CreatedAt time.Time `json:"created_at"`
}

// Session is a server-side tracked token (for revocation).
type Session struct {
	ID        string
	UserID    string
	TokenHash string
	ExpiresAt time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
}

// Metrics is a single host telemetry sample.
type Metrics struct {
	CPUPercent     float64   `json:"cpu_percent"`
	MemUsedBytes   uint64    `json:"mem_used_bytes"`
	MemTotalBytes  uint64    `json:"mem_total_bytes"`
	DiskUsedBytes  uint64    `json:"disk_used_bytes"`
	DiskTotalBytes uint64    `json:"disk_total_bytes"`
	NetRxBytes     uint64    `json:"net_rx_bytes"`
	NetTxBytes     uint64    `json:"net_tx_bytes"`
	Timestamp      time.Time `json:"timestamp"`
}

// Process is a single entry from the host process table (read from /proc).
type Process struct {
	PID        int       `json:"pid"`
	PPID       int       `json:"ppid"`
	Name       string    `json:"name"`
	User       string    `json:"user"`
	State      string    `json:"state"`
	Threads    int       `json:"threads"`
	CPUPercent float64   `json:"cpu_percent"`
	MemPercent float64   `json:"mem_percent"`
	RSSBytes   uint64    `json:"rss_bytes"`
	VSZBytes   uint64    `json:"vsz_bytes"`
	StartedAt  time.Time `json:"started_at"`
	Cmdline    string    `json:"cmdline"`
}

// HostInfo describes the machine running OpsBay.
type HostInfo struct {
	Hostname      string     `json:"hostname"`
	OS            string     `json:"os"`
	Kernel        string     `json:"kernel"`
	UptimeSeconds uint64     `json:"uptime_seconds"`
	LoadAvg       [3]float64 `json:"load_avg"`
}

var (
	hostnameRe = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	phpVerRe   = regexp.MustCompile(`^[0-9]{1,2}\.[0-9]{1,2}$`)
)

// ValidateHostname checks that name is a syntactically valid DNS hostname.
func ValidateHostname(name string) error {
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 253 {
		return fmt.Errorf("%w: domain name must be 1-253 characters", ErrInvalid)
	}
	if !hostnameRe.MatchString(name) {
		return fmt.Errorf("%w: %q is not a valid domain name", ErrInvalid, name)
	}
	return nil
}

// ValidateDocumentRoot ensures an absolute, traversal-free directory path.
func ValidateDocumentRoot(p string) error {
	p = strings.TrimSpace(p)
	if p == "" {
		return fmt.Errorf("%w: document_root is required", ErrInvalid)
	}
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("%w: document_root must be an absolute path", ErrInvalid)
	}
	if strings.Contains(p, "..") || strings.ContainsRune(p, 0) {
		return fmt.Errorf("%w: document_root must not contain '..'", ErrInvalid)
	}
	if path.Clean(p) != p {
		return fmt.Errorf("%w: document_root must be a clean path", ErrInvalid)
	}
	return nil
}

// ValidatePHPVersion accepts values like "8.3" or "7.4".
func ValidatePHPVersion(v string) error {
	if v == "" {
		return nil
	}
	if !phpVerRe.MatchString(v) {
		return fmt.Errorf("%w: php_version must look like 8.3", ErrInvalid)
	}
	return nil
}

// ValidateRole ensures the role is one of the supported RBAC roles.
func ValidateRole(role string) error {
	switch role {
	case RoleAdmin, RoleOperator, RoleViewer:
		return nil
	default:
		return fmt.Errorf("%w: unknown role %q", ErrInvalid, role)
	}
}

// ValidateUsername enforces a conservative username policy.
func ValidateUsername(u string) error {
	if len(u) < 3 || len(u) > 32 {
		return fmt.Errorf("%w: username must be 3-32 characters", ErrInvalid)
	}
	for _, r := range u {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
			return fmt.Errorf("%w: username contains invalid characters", ErrInvalid)
		}
	}
	return nil
}

// ValidateEmail checks email syntax.
func ValidateEmail(e string) error {
	if _, err := mail.ParseAddress(e); err != nil {
		return fmt.Errorf("%w: invalid email address", ErrInvalid)
	}
	return nil
}

// ValidatePassword enforces a minimum password length.
func ValidatePassword(p string) error {
	if len(p) < 8 {
		return fmt.Errorf("%w: password must be at least 8 characters", ErrInvalid)
	}
	if len(p) > 256 {
		return fmt.Errorf("%w: password is too long", ErrInvalid)
	}
	return nil
}

// ValidateDomainStatus checks a domain status value.
func ValidateDomainStatus(s string) error {
	switch s {
	case StatusActive, StatusSuspended, StatusPending:
		return nil
	default:
		return fmt.Errorf("%w: unknown status %q", ErrInvalid, s)
	}
}
