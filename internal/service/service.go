// Package service implements OpsBay business logic on top of repositories.
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/opsbay/opsbay/internal/auth"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
)

// Service aggregates every business operation exposed by the API.
type Service struct {
	store      repository.Store
	tokens     *auth.TokenIssuer
	now        func() time.Time
	challenges *challengeStore
	acme       ACMEConfig
	cron       cronState
}

// New builds a Service.
func New(store repository.Store, tokens *auth.TokenIssuer) *Service {
	s := &Service{store: store, tokens: tokens, now: time.Now}
	s.challenges = newChallengeStore(func() time.Time { return s.now() })
	s.cron = cronState{exec: ShellExecutor{}, running: make(map[string]bool)}
	return s
}

// Store exposes the underlying store (used by health checks).
func (s *Service) Store() repository.Store { return s.store }

func newID(prefix string) string {
	return prefix + "_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
}

// ---- audit ----

// RecordAudit appends an audit event. Failures are non-fatal for callers.
func (s *Service) RecordAudit(ctx context.Context, actor, action, target, ip string) {
	e := &domain.AuditEvent{
		ID:        newID("a"),
		Actor:     actor,
		Action:    action,
		Target:    target,
		IP:        ip,
		CreatedAt: s.now().UTC(),
	}
	_ = s.store.Audit().Create(ctx, e)
}

// ListAudit returns audit events newest-first.
func (s *Service) ListAudit(ctx context.Context, limit int) ([]domain.AuditEvent, int, error) {
	items, total, err := s.QueryAudit(ctx, repository.AuditFilter{Limit: limit})
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// QueryAudit lists audit events matching a filter. The returned total is the
// number of events matching the filter predicates (ignoring limit/offset).
func (s *Service) QueryAudit(ctx context.Context, filter repository.AuditFilter) ([]domain.AuditEvent, int, error) {
	filter.Actor = strings.TrimSpace(filter.Actor)
	filter.Action = strings.TrimSpace(filter.Action)
	filter.Q = strings.TrimSpace(filter.Q)
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 500 {
		filter.Limit = 500
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	items, err := s.store.Audit().List(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.store.Audit().Count(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// ---- auth ----

// LoginResult is returned after a successful authentication.
type LoginResult struct {
	Token     string      `json:"token"`
	ExpiresAt time.Time   `json:"expires_at"`
	User      domain.User `json:"user"`
}

// ErrInvalidCredentials is returned for bad username/password pairs.
var ErrInvalidCredentials = errors.New("invalid credentials")

// EnsureAdmin creates the seeded administrator when no users exist yet.
func (s *Service) EnsureAdmin(ctx context.Context, username, password string) error {
	n, err := s.store.Users().Count(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if err := domain.ValidateUsername(username); err != nil {
		return err
	}
	if len(password) < 4 {
		return fmt.Errorf("%w: admin password too short", domain.ErrInvalid)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	u := &domain.User{
		ID:           newID("u"),
		Username:     username,
		Email:        username + "@opsbay.local",
		PasswordHash: hash,
		Role:         domain.RoleAdmin,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.store.Users().Create(ctx, u); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return nil
		}
		return err
	}
	s.RecordAudit(ctx, "system", "user.bootstrap", username, "127.0.0.1")
	return nil
}

// Login verifies credentials and issues a signed session token.
//
// When the account has two-factor authentication enabled, totp must carry a
// valid 6-digit authenticator code (or a single-use recovery code). A missing
// code yields ErrTOTPRequired so the UI can prompt for it.
func (s *Service) Login(ctx context.Context, username, password, ip string) (*LoginResult, error) {
	return s.LoginWithTOTP(ctx, username, password, "", ip)
}

// LoginWithTOTP verifies credentials plus an optional second factor.
func (s *Service) LoginWithTOTP(ctx context.Context, username, password, totp, ip string) (*LoginResult, error) {
	u, err := s.store.Users().GetByUsername(ctx, strings.TrimSpace(username))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, ErrInvalidCredentials
		}
		return nil, err
	}
	ok, err := auth.VerifyPassword(password, u.PasswordHash)
	if err != nil || !ok {
		s.RecordAudit(ctx, u.Username, "auth.login_failed", u.Username, ip)
		return nil, ErrInvalidCredentials
	}
	if u.TOTPEnabled {
		if strings.TrimSpace(totp) == "" {
			s.RecordAudit(ctx, u.Username, "auth.2fa.required", u.Username, ip)
			return nil, ErrTOTPRequired
		}
		passed, verr := s.verifySecondFactor(ctx, u, totp)
		if verr != nil {
			return nil, verr
		}
		if !passed {
			s.RecordAudit(ctx, u.Username, "auth.2fa.failed", u.Username, ip)
			return nil, ErrInvalidTOTP
		}
	}
	sessionID := newID("s")
	now := s.now().UTC()
	token, expires, err := s.tokens.Issue(u.ID, u.Username, u.Role, sessionID, now)
	if err != nil {
		return nil, err
	}
	sess := &domain.Session{
		ID:        sessionID,
		UserID:    u.ID,
		TokenHash: auth.HashToken(token),
		ExpiresAt: expires,
		CreatedAt: now,
	}
	if err := s.store.Sessions().Create(ctx, sess); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, u.Username, "auth.login", u.Username, ip)
	return &LoginResult{Token: token, ExpiresAt: expires, User: *u}, nil
}

// Authenticate validates a bearer token and returns the active user.
//
// Both session JWTs and programmatic API keys (opsbay_ak_...) are accepted.
func (s *Service) Authenticate(ctx context.Context, raw string) (*domain.User, *auth.Claims, error) {
	if auth.IsAPIKey(raw) {
		return s.authenticateAPIKey(ctx, raw)
	}
	claims, err := s.tokens.Parse(raw)
	if err != nil {
		return nil, nil, auth.ErrInvalidToken
	}
	sess, err := s.store.Sessions().GetByTokenHash(ctx, auth.HashToken(raw))
	if err != nil {
		return nil, nil, auth.ErrInvalidToken
	}
	if sess.RevokedAt != nil || sess.ExpiresAt.Before(s.now()) {
		return nil, nil, auth.ErrInvalidToken
	}
	u, err := s.store.Users().GetByID(ctx, claims.UserID)
	if err != nil {
		return nil, nil, auth.ErrInvalidToken
	}
	return u, claims, nil
}

// Logout revokes the session behind the token.
func (s *Service) Logout(ctx context.Context, raw string, actor, ip string) error {
	sess, err := s.store.Sessions().GetByTokenHash(ctx, auth.HashToken(raw))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	if err := s.store.Sessions().Revoke(ctx, sess.ID, s.now().UTC()); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	s.RecordAudit(ctx, actor, "auth.logout", actor, ip)
	return nil
}

// ---- users ----

// ListUsers returns all accounts.
func (s *Service) ListUsers(ctx context.Context) ([]domain.User, error) {
	return s.store.Users().List(ctx)
}

// CreateUserInput carries validated fields for account creation.
type CreateUserInput struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

// CreateUser validates and persists a new account.
func (s *Service) CreateUser(ctx context.Context, in CreateUserInput, actor, ip string) (*domain.User, error) {
	in.Username = strings.TrimSpace(in.Username)
	in.Email = strings.TrimSpace(in.Email)
	in.Role = strings.TrimSpace(in.Role)
	if in.Role == "" {
		in.Role = domain.RoleViewer
	}
	if err := domain.ValidateUsername(in.Username); err != nil {
		return nil, err
	}
	if err := domain.ValidateEmail(in.Email); err != nil {
		return nil, err
	}
	if err := domain.ValidatePassword(in.Password); err != nil {
		return nil, err
	}
	if err := domain.ValidateRole(in.Role); err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	u := &domain.User{
		ID:           newID("u"),
		Username:     in.Username,
		Email:        in.Email,
		PasswordHash: hash,
		Role:         in.Role,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.store.Users().Create(ctx, u); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, actor, "user.create", u.Username, ip)
	return u, nil
}

// ---- domains ----

// ListDomains returns all domains sorted by name.
func (s *Service) ListDomains(ctx context.Context) ([]domain.Domain, error) {
	return s.store.Domains().List(ctx)
}

// GetDomain loads a single domain.
func (s *Service) GetDomain(ctx context.Context, id string) (*domain.Domain, error) {
	return s.store.Domains().GetByID(ctx, id)
}

// CreateDomainInput carries fields for creating a domain.
type CreateDomainInput struct {
	Name         string `json:"name"`
	DocumentRoot string `json:"document_root"`
	PHPVersion   string `json:"php_version"`
	SSLEnabled   bool   `json:"ssl_enabled"`
	Status       string `json:"status"`
}

// CreateDomain validates and persists a new virtual host entry.
func (s *Service) CreateDomain(ctx context.Context, in CreateDomainInput, actor, ip string) (*domain.Domain, error) {
	in.Name = strings.ToLower(strings.TrimSpace(in.Name))
	in.DocumentRoot = strings.TrimSpace(in.DocumentRoot)
	in.PHPVersion = strings.TrimSpace(in.PHPVersion)
	in.Status = strings.TrimSpace(in.Status)

	if err := domain.ValidateHostname(in.Name); err != nil {
		return nil, err
	}
	if err := domain.ValidateDocumentRoot(in.DocumentRoot); err != nil {
		return nil, err
	}
	if in.PHPVersion == "" {
		in.PHPVersion = "8.3"
	}
	if err := domain.ValidatePHPVersion(in.PHPVersion); err != nil {
		return nil, err
	}
	if in.Status == "" {
		in.Status = domain.StatusActive
	}
	if err := domain.ValidateDomainStatus(in.Status); err != nil {
		return nil, err
	}

	now := s.now().UTC()
	d := &domain.Domain{
		ID:           newID("d"),
		Name:         in.Name,
		DocumentRoot: in.DocumentRoot,
		PHPVersion:   in.PHPVersion,
		SSLEnabled:   in.SSLEnabled,
		Status:       in.Status,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.store.Domains().Create(ctx, d); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, actor, "domain.create", d.Name, ip)
	return d, nil
}

// UpdateDomainInput carries optional fields for a partial update.
type UpdateDomainInput struct {
	Name         *string `json:"name"`
	DocumentRoot *string `json:"document_root"`
	PHPVersion   *string `json:"php_version"`
	SSLEnabled   *bool   `json:"ssl_enabled"`
	Status       *string `json:"status"`
}

// UpdateDomain applies a partial update to an existing domain.
func (s *Service) UpdateDomain(ctx context.Context, id string, in UpdateDomainInput, actor, ip string) (*domain.Domain, error) {
	d, err := s.store.Domains().GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name := strings.ToLower(strings.TrimSpace(*in.Name))
		if err := domain.ValidateHostname(name); err != nil {
			return nil, err
		}
		d.Name = name
	}
	if in.DocumentRoot != nil {
		root := strings.TrimSpace(*in.DocumentRoot)
		if err := domain.ValidateDocumentRoot(root); err != nil {
			return nil, err
		}
		d.DocumentRoot = root
	}
	if in.PHPVersion != nil {
		v := strings.TrimSpace(*in.PHPVersion)
		if err := domain.ValidatePHPVersion(v); err != nil {
			return nil, err
		}
		if v == "" {
			v = d.PHPVersion
		}
		d.PHPVersion = v
	}
	if in.SSLEnabled != nil {
		d.SSLEnabled = *in.SSLEnabled
	}
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if err := domain.ValidateDomainStatus(st); err != nil {
			return nil, err
		}
		d.Status = st
	}
	d.UpdatedAt = s.now().UTC()
	if err := s.store.Domains().Update(ctx, d); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, actor, "domain.update", d.Name, ip)
	return d, nil
}

// DeleteDomain removes a domain by id.
func (s *Service) DeleteDomain(ctx context.Context, id, actor, ip string) error {
	d, err := s.store.Domains().GetByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.Domains().Delete(ctx, id); err != nil {
		return err
	}
	s.RecordAudit(ctx, actor, "domain.delete", d.Name, ip)
	return nil
}
