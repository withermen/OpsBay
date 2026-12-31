package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/opsbay/opsbay/internal/auth"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
)

func adminUser(t *testing.T, svc *Service) *domain.User {
	t.Helper()
	u, err := svc.Store().Users().GetByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatalf("GetByUsername: %v", err)
	}
	return u
}

func TestTOTPEnrollmentFlow(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	u := adminUser(t, svc)

	status, err := svc.TOTPStatusFor(ctx, u.ID)
	if err != nil {
		t.Fatalf("TOTPStatusFor: %v", err)
	}
	if status.Enabled || status.Pending {
		t.Fatalf("expected 2FA off, got %+v", status)
	}

	// Enabling before setup is a conflict.
	if _, err := svc.TOTPEnable(ctx, u.ID, "123456", "admin", "127.0.0.1"); !errors.Is(err, ErrTOTPNotSetup) {
		t.Fatalf("expected ErrTOTPNotSetup, got %v", err)
	}

	setup, err := svc.TOTPSetup(ctx, u.ID, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("TOTPSetup: %v", err)
	}
	if setup.Secret == "" || setup.OTPAuthURL == "" {
		t.Fatalf("incomplete setup payload: %+v", setup)
	}
	status, _ = svc.TOTPStatusFor(ctx, u.ID)
	if status.Enabled || !status.Pending {
		t.Fatalf("expected pending setup, got %+v", status)
	}

	// A wrong code must not activate 2FA.
	if _, err := svc.TOTPEnable(ctx, u.ID, "000000", "admin", "127.0.0.1"); !errors.Is(err, ErrInvalidTOTP) {
		t.Fatalf("expected ErrInvalidTOTP, got %v", err)
	}
	status, _ = svc.TOTPStatusFor(ctx, u.ID)
	if status.Enabled {
		t.Fatal("2FA must not be enabled after a bad code")
	}

	code, err := auth.TOTPCode(setup.Secret, time.Now())
	if err != nil {
		t.Fatalf("TOTPCode: %v", err)
	}
	enabled, err := svc.TOTPEnable(ctx, u.ID, code, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("TOTPEnable: %v", err)
	}
	if len(enabled.RecoveryCodes) != auth.RecoveryCodeCount {
		t.Fatalf("expected %d recovery codes, got %d", auth.RecoveryCodeCount, len(enabled.RecoveryCodes))
	}
	status, _ = svc.TOTPStatusFor(ctx, u.ID)
	if !status.Enabled || status.Pending {
		t.Fatalf("expected 2FA enabled, got %+v", status)
	}

	// Setup is refused once enabled.
	if _, err := svc.TOTPSetup(ctx, u.ID, "admin", "127.0.0.1"); !errors.Is(err, ErrTOTPAlreadyEnabled) {
		t.Fatalf("expected ErrTOTPAlreadyEnabled, got %v", err)
	}
	if _, err := svc.TOTPEnable(ctx, u.ID, code, "admin", "127.0.0.1"); !errors.Is(err, ErrTOTPAlreadyEnabled) {
		t.Fatalf("expected ErrTOTPAlreadyEnabled, got %v", err)
	}

	// Disable requires the correct password.
	if err := svc.TOTPDisable(ctx, u.ID, "wrong", "admin", "127.0.0.1"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("expected ErrInvalidPassword, got %v", err)
	}
	if err := svc.TOTPDisable(ctx, u.ID, "opsbay", "admin", "127.0.0.1"); err != nil {
		t.Fatalf("TOTPDisable: %v", err)
	}
	status, _ = svc.TOTPStatusFor(ctx, u.ID)
	if status.Enabled || status.Pending {
		t.Fatalf("expected 2FA off after disable, got %+v", status)
	}
}

func TestLoginRequiresTOTPWhenEnabled(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	u := adminUser(t, svc)

	setup, err := svc.TOTPSetup(ctx, u.ID, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("TOTPSetup: %v", err)
	}
	code, err := auth.TOTPCode(setup.Secret, time.Now())
	if err != nil {
		t.Fatalf("TOTPCode: %v", err)
	}
	enabled, err := svc.TOTPEnable(ctx, u.ID, code, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("TOTPEnable: %v", err)
	}

	// No code -> ErrTOTPRequired (the credentials themselves are correct).
	if _, err := svc.Login(ctx, "admin", "opsbay", "127.0.0.1"); !errors.Is(err, ErrTOTPRequired) {
		t.Fatalf("expected ErrTOTPRequired, got %v", err)
	}
	// Wrong code -> ErrInvalidTOTP.
	if _, err := svc.LoginWithTOTP(ctx, "admin", "opsbay", "000000", "127.0.0.1"); !errors.Is(err, ErrInvalidTOTP) {
		t.Fatalf("expected ErrInvalidTOTP, got %v", err)
	}
	// Wrong password still wins over the 2FA prompt.
	if _, err := svc.LoginWithTOTP(ctx, "admin", "nope", code, "127.0.0.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
	// Correct code -> session.
	res, err := svc.LoginWithTOTP(ctx, "admin", "opsbay", code, "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginWithTOTP: %v", err)
	}
	if res.Token == "" {
		t.Fatal("expected a session token")
	}

	// A recovery code works exactly once.
	recovery := enabled.RecoveryCodes[0]
	if _, err := svc.LoginWithTOTP(ctx, "admin", "opsbay", recovery, "127.0.0.1"); err != nil {
		t.Fatalf("recovery code rejected: %v", err)
	}
	if _, err := svc.LoginWithTOTP(ctx, "admin", "opsbay", recovery, "127.0.0.1"); !errors.Is(err, ErrInvalidTOTP) {
		t.Fatalf("expected recovery code to be single-use, got %v", err)
	}
	// A different recovery code still works.
	if _, err := svc.LoginWithTOTP(ctx, "admin", "opsbay", enabled.RecoveryCodes[1], "127.0.0.1"); err != nil {
		t.Fatalf("second recovery code rejected: %v", err)
	}
}

func TestAPIKeyLifecycleAndAuthentication(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	admin := adminUser(t, svc)

	created, err := svc.CreateAPIKey(ctx, admin, CreateAPIKeyInput{Name: "ci-deploy"}, "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if created.Secret == "" || created.APIKey.Prefix == "" {
		t.Fatalf("incomplete key payload: %+v", created)
	}
	if created.APIKey.Role != domain.RoleAdmin {
		t.Fatalf("expected inherited admin role, got %q", created.APIKey.Role)
	}
	if !created.APIKey.Active {
		t.Fatal("expected a fresh key to be active")
	}
	// The stored key must not expose the secret.
	if created.APIKey.KeyHash == created.Secret || created.APIKey.KeyHash == "" {
		t.Fatal("key hash must be a digest of the secret")
	}

	// The secret authenticates like a session token.
	u, claims, err := svc.Authenticate(ctx, created.Secret)
	if err != nil {
		t.Fatalf("Authenticate(api key): %v", err)
	}
	if u.ID != admin.ID || claims.Role != domain.RoleAdmin {
		t.Fatalf("unexpected identity: %+v %+v", u, claims)
	}
	// last_used_at is tracked.
	keys, err := svc.ListAPIKeys(ctx, admin)
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(keys) != 1 || keys[0].LastUsedAt == nil {
		t.Fatalf("expected last_used_at to be set: %+v", keys)
	}

	// Unknown secret is rejected.
	if _, _, err := svc.Authenticate(ctx, auth.APIKeyPrefix+"deadbeef"); err == nil {
		t.Fatal("expected unknown key to be rejected")
	}

	// Revocation kills the credential.
	if err := svc.RevokeAPIKey(ctx, admin, created.APIKey.ID, "127.0.0.1"); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}
	if _, _, err := svc.Authenticate(ctx, created.Secret); err == nil {
		t.Fatal("expected revoked key to be rejected")
	}
	keys, _ = svc.ListAPIKeys(ctx, admin)
	if len(keys) != 1 || keys[0].Active {
		t.Fatalf("expected inactive key after revoke: %+v", keys)
	}
	if err := svc.RevokeAPIKey(ctx, admin, "ak_missing", "127.0.0.1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestAPIKeyCannotExceedOwnerRole(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	admin := adminUser(t, svc)

	op, err := svc.CreateUser(ctx, CreateUserInput{
		Username: "operator1", Email: "op@opsbay.local", Password: "supersecret", Role: domain.RoleOperator,
	}, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	// Operator cannot mint an admin key.
	if _, err := svc.CreateAPIKey(ctx, op, CreateAPIKeyInput{Name: "escalate", Role: domain.RoleAdmin}, "1.1.1.1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	// Operator may narrow to viewer.
	narrow, err := svc.CreateAPIKey(ctx, op, CreateAPIKeyInput{Name: "readonly", Role: domain.RoleViewer}, "1.1.1.1")
	if err != nil {
		t.Fatalf("CreateAPIKey(viewer): %v", err)
	}
	u, claims, err := svc.Authenticate(ctx, narrow.Secret)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if u.Role != domain.RoleViewer || claims.Role != domain.RoleViewer {
		t.Fatalf("expected viewer scope, got %q / %q", u.Role, claims.Role)
	}

	// Operators only see their own keys; admins see everything.
	opKeys, err := svc.ListAPIKeys(ctx, op)
	if err != nil {
		t.Fatalf("ListAPIKeys(op): %v", err)
	}
	if len(opKeys) != 1 {
		t.Fatalf("expected 1 key for operator, got %d", len(opKeys))
	}
	adminKey, err := svc.CreateAPIKey(ctx, admin, CreateAPIKeyInput{Name: "admin-key"}, "1.1.1.1")
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	opKeys, _ = svc.ListAPIKeys(ctx, op)
	if len(opKeys) != 1 {
		t.Fatalf("operator must not see other users' keys, got %d", len(opKeys))
	}
	// Operator cannot revoke someone else's key.
	if err := svc.RevokeAPIKey(ctx, op, adminKey.APIKey.ID, "1.1.1.1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	all, _ := svc.ListAPIKeys(ctx, admin)
	if len(all) != 2 {
		t.Fatalf("expected 2 keys for admin, got %d", len(all))
	}

	// Validation.
	if _, err := svc.CreateAPIKey(ctx, admin, CreateAPIKeyInput{Name: ""}, "1.1.1.1"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("expected invalid name, got %v", err)
	}
	if _, err := svc.CreateAPIKey(ctx, admin, CreateAPIKeyInput{Name: "x", ExpiresInDays: MaxAPIKeyTTLDays + 1}, "1.1.1.1"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("expected invalid ttl, got %v", err)
	}
}

func TestAPIKeyExpiry(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	admin := adminUser(t, svc)

	// Deterministic clock so we can move past the expiry.
	base := time.Now().UTC()
	svc.now = func() time.Time { return base }

	created, err := svc.CreateAPIKey(ctx, admin, CreateAPIKeyInput{Name: "short", ExpiresInDays: 1}, "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if created.APIKey.ExpiresAt == nil {
		t.Fatal("expected expires_at to be set")
	}
	if _, _, err := svc.Authenticate(ctx, created.Secret); err != nil {
		t.Fatalf("fresh key rejected: %v", err)
	}
	svc.now = func() time.Time { return base.Add(48 * time.Hour) }
	if _, _, err := svc.Authenticate(ctx, created.Secret); err == nil {
		t.Fatal("expected expired key to be rejected")
	}
	keys, _ := svc.ListAPIKeys(ctx, admin)
	if len(keys) != 1 || keys[0].Active {
		t.Fatalf("expected key to report inactive after expiry: %+v", keys)
	}
}

func TestQueryAuditFiltersAndPaginates(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if _, err := svc.CreateDomain(ctx, CreateDomainInput{
			Name:         "audit" + string(rune('a'+i)) + ".test",
			DocumentRoot: "/var/www/audit",
		}, "admin", "10.0.0.1"); err != nil {
			t.Fatalf("CreateDomain: %v", err)
		}
	}
	if _, err := svc.CreateUser(ctx, CreateUserInput{
		Username: "viewer1", Email: "v@opsbay.local", Password: "supersecret", Role: domain.RoleViewer,
	}, "root", "192.168.1.9"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	// Unfiltered: bootstrap + 3 domain.create + 1 user.create = 5.
	items, total, err := svc.QueryAudit(ctx, repository.AuditFilter{Limit: 100})
	if err != nil {
		t.Fatalf("QueryAudit: %v", err)
	}
	if total != 5 || len(items) != 5 {
		t.Fatalf("expected 5 events, got total=%d len=%d", total, len(items))
	}

	// Action prefix.
	items, total, _ = svc.QueryAudit(ctx, repository.AuditFilter{Action: "domain."})
	if total != 3 || len(items) != 3 {
		t.Fatalf("expected 3 domain events, got total=%d len=%d", total, len(items))
	}
	// Actor.
	_, total, _ = svc.QueryAudit(ctx, repository.AuditFilter{Actor: "root"})
	if total != 1 {
		t.Fatalf("expected 1 event from root, got %d", total)
	}
	// Free-text across target and ip.
	_, total, _ = svc.QueryAudit(ctx, repository.AuditFilter{Q: "192.168.1.9"})
	if total != 1 {
		t.Fatalf("expected 1 event matching the IP, got %d", total)
	}
	_, total, _ = svc.QueryAudit(ctx, repository.AuditFilter{Q: "auditb.test"})
	if total != 1 {
		t.Fatalf("expected 1 event matching the target, got %d", total)
	}

	// Pagination: total stays the filtered count, items shrink.
	page1, total, _ := svc.QueryAudit(ctx, repository.AuditFilter{Action: "domain.", Limit: 2, Offset: 0})
	if total != 3 || len(page1) != 2 {
		t.Fatalf("page1: total=%d len=%d", total, len(page1))
	}
	page2, total, _ := svc.QueryAudit(ctx, repository.AuditFilter{Action: "domain.", Limit: 2, Offset: 2})
	if total != 3 || len(page2) != 1 {
		t.Fatalf("page2: total=%d len=%d", total, len(page2))
	}
	if page1[0].ID == page2[0].ID {
		t.Fatal("pages overlap")
	}
	// Offset past the end yields an empty page, not an error.
	empty, total, _ := svc.QueryAudit(ctx, repository.AuditFilter{Limit: 10, Offset: 500})
	if total != 5 || len(empty) != 0 {
		t.Fatalf("expected empty page, got total=%d len=%d", total, len(empty))
	}
	// Newest first.
	all, _, _ := svc.QueryAudit(ctx, repository.AuditFilter{Limit: 100})
	for i := 1; i < len(all); i++ {
		if all[i-1].CreatedAt.Before(all[i].CreatedAt) {
			t.Fatalf("events are not newest-first at index %d", i)
		}
	}
}
