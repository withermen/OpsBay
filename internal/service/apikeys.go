package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/opsbay/opsbay/internal/auth"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
)

// MaxAPIKeyTTLDays caps the lifetime of an API key (10 years).
const MaxAPIKeyTTLDays = 3650

// CreateAPIKeyInput carries the validated fields for issuing a key.
type CreateAPIKeyInput struct {
	Name          string `json:"name"`
	Role          string `json:"role"`
	ExpiresInDays int    `json:"expires_in_days"`
}

// CreatedAPIKey is the one-time response returned when a key is issued.
type CreatedAPIKey struct {
	APIKey domain.APIKey `json:"api_key"`
	Secret string        `json:"secret"`
}

// roleRank orders RBAC roles so a key can never out-privilege its owner.
func roleRank(role string) int {
	switch role {
	case domain.RoleAdmin:
		return 3
	case domain.RoleOperator:
		return 2
	case domain.RoleViewer:
		return 1
	default:
		return 0
	}
}

// ListAPIKeys returns the keys visible to the caller: admins see every key,
// other roles only their own.
func (s *Service) ListAPIKeys(ctx context.Context, caller *domain.User) ([]domain.APIKey, error) {
	var (
		items []domain.APIKey
		err   error
	)
	if caller != nil && caller.Role == domain.RoleAdmin {
		items, err = s.store.APIKeys().List(ctx)
	} else if caller != nil {
		items, err = s.store.APIKeys().ListByUser(ctx, caller.ID)
	} else {
		return nil, domain.ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	for i := range items {
		items[i].Refresh(now)
	}
	return items, nil
}

// CreateAPIKey issues a new API key for the caller. The secret is returned
// exactly once; only its SHA-256 hash is stored.
func (s *Service) CreateAPIKey(ctx context.Context, caller *domain.User, in CreateAPIKeyInput, ip string) (*CreatedAPIKey, error) {
	if caller == nil {
		return nil, domain.ErrForbidden
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Role = strings.TrimSpace(in.Role)
	if err := domain.ValidateAPIKeyName(in.Name); err != nil {
		return nil, err
	}
	role := in.Role
	if role == "" {
		role = caller.Role
	}
	if err := domain.ValidateRole(role); err != nil {
		return nil, err
	}
	// A key may never grant more privilege than its owner holds.
	if roleRank(role) > roleRank(caller.Role) {
		return nil, fmt.Errorf("%w: key role %q exceeds your own role %q", domain.ErrForbidden, role, caller.Role)
	}
	if in.ExpiresInDays < 0 || in.ExpiresInDays > MaxAPIKeyTTLDays {
		return nil, fmt.Errorf("%w: expires_in_days must be between 0 and %d", domain.ErrInvalid, MaxAPIKeyTTLDays)
	}
	secret, prefix, err := auth.GenerateAPIKey()
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	key := &domain.APIKey{
		ID:        newID("ak"),
		Name:      in.Name,
		Prefix:    prefix,
		KeyHash:   auth.HashAPIKey(secret),
		UserID:    caller.ID,
		Username:  caller.Username,
		Role:      role,
		CreatedAt: now,
	}
	if in.ExpiresInDays > 0 {
		exp := now.Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour)
		key.ExpiresAt = &exp
	}
	key.Refresh(now)
	if err := s.store.APIKeys().Create(ctx, key); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, caller.Username, "apikey.create", key.Name+" ("+key.Prefix+")", ip)
	return &CreatedAPIKey{APIKey: *key, Secret: secret}, nil
}

// RevokeAPIKey revokes a key. Admins may revoke any key; other roles only
// their own.
func (s *Service) RevokeAPIKey(ctx context.Context, caller *domain.User, id, ip string) error {
	if caller == nil {
		return domain.ErrForbidden
	}
	key, err := s.store.APIKeys().GetByID(ctx, id)
	if err != nil {
		return err
	}
	if caller.Role != domain.RoleAdmin && key.UserID != caller.ID {
		return domain.ErrForbidden
	}
	if err := s.store.APIKeys().Revoke(ctx, id, s.now().UTC()); err != nil {
		return err
	}
	s.RecordAudit(ctx, caller.Username, "apikey.revoke", key.Name+" ("+key.Prefix+")", ip)
	return nil
}

// authenticateAPIKey validates a programmatic credential and returns the
// owning user with an effective role taken from the key (never wider than the
// owner's current role).
func (s *Service) authenticateAPIKey(ctx context.Context, raw string) (*domain.User, *auth.Claims, error) {
	key, err := s.store.APIKeys().GetByHash(ctx, auth.HashAPIKey(raw))
	if err != nil {
		return nil, nil, auth.ErrInvalidToken
	}
	now := s.now().UTC()
	key.Refresh(now)
	if !key.Active {
		return nil, nil, auth.ErrInvalidToken
	}
	owner, err := s.store.Users().GetByID(ctx, key.UserID)
	if err != nil {
		return nil, nil, auth.ErrInvalidToken
	}
	// Effective role = the narrower of the key role and the owner's role.
	effective := key.Role
	if roleRank(owner.Role) < roleRank(effective) {
		effective = owner.Role
	}
	// Best-effort usage tracking; never fail a request over it.
	_ = s.store.APIKeys().Touch(ctx, key.ID, now)

	scoped := *owner
	scoped.Role = effective
	claims := &auth.Claims{
		UserID:   owner.ID,
		Username: owner.Username,
		Role:     effective,
		Session:  key.ID,
	}
	return &scoped, claims, nil
}

// CountAPIKeys returns the total number of issued keys (used by overview).
func (s *Service) CountAPIKeys(ctx context.Context) (int, error) {
	return s.store.APIKeys().Count(ctx)
}

var _ = errors.Is
var _ = repository.AuditFilter{}
