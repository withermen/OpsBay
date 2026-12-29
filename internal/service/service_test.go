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

func newTestService(t *testing.T) *Service {
	t.Helper()
	store := repository.NewMemoryStore()
	tokens := auth.NewTokenIssuer("test-secret", time.Hour)
	svc := New(store, tokens)
	if err := svc.EnsureAdmin(context.Background(), "admin", "opsbay"); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	return svc
}

func TestEnsureAdminIsIdempotent(t *testing.T) {
	svc := newTestService(t)
	if err := svc.EnsureAdmin(context.Background(), "admin", "another"); err != nil {
		t.Fatalf("second EnsureAdmin: %v", err)
	}
	users, err := svc.ListUsers(context.Background())
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("expected 1 user, got %d", len(users))
	}
	if users[0].Role != domain.RoleAdmin {
		t.Fatalf("expected admin role, got %q", users[0].Role)
	}
}

func TestLoginAndAuthenticate(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	res, err := svc.Login(ctx, "admin", "opsbay", "127.0.0.1")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if res.Token == "" {
		t.Fatal("expected non-empty token")
	}
	if res.User.Username != "admin" {
		t.Fatalf("unexpected user: %+v", res.User)
	}

	u, claims, err := svc.Authenticate(ctx, res.Token)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if u.ID != res.User.ID || claims.Username != "admin" {
		t.Fatalf("unexpected auth result: %+v %+v", u, claims)
	}

	if _, err := svc.Login(ctx, "admin", "wrong", "127.0.0.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
	if _, err := svc.Login(ctx, "ghost", "opsbay", "127.0.0.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for unknown user, got %v", err)
	}
}

func TestLogoutRevokesSession(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	res, err := svc.Login(ctx, "admin", "opsbay", "127.0.0.1")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := svc.Logout(ctx, res.Token, "admin", "127.0.0.1"); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, _, err := svc.Authenticate(ctx, res.Token); err == nil {
		t.Fatal("expected revoked token to be rejected")
	}
}

func TestDomainCRUD(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	created, err := svc.CreateDomain(ctx, CreateDomainInput{
		Name:         "Example.COM",
		DocumentRoot: "/var/www/example.com",
	}, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}
	if created.Name != "example.com" {
		t.Fatalf("expected lowercased name, got %q", created.Name)
	}
	if created.PHPVersion != "8.3" || created.Status != domain.StatusActive {
		t.Fatalf("expected defaults, got %+v", created)
	}

	// duplicate name -> conflict
	if _, err := svc.CreateDomain(ctx, CreateDomainInput{Name: "example.com", DocumentRoot: "/var/www/x"}, "admin", "1.1.1.1"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	// invalid inputs
	if _, err := svc.CreateDomain(ctx, CreateDomainInput{Name: "not a domain", DocumentRoot: "/var/www/x"}, "admin", "1.1.1.1"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("expected invalid, got %v", err)
	}
	if _, err := svc.CreateDomain(ctx, CreateDomainInput{Name: "ok.com", DocumentRoot: "relative/path"}, "admin", "1.1.1.1"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("expected invalid for relative root, got %v", err)
	}

	ssl := true
	status := domain.StatusSuspended
	updated, err := svc.UpdateDomain(ctx, created.ID, UpdateDomainInput{SSLEnabled: &ssl, Status: &status}, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("UpdateDomain: %v", err)
	}
	if !updated.SSLEnabled || updated.Status != domain.StatusSuspended {
		t.Fatalf("update not applied: %+v", updated)
	}

	if err := svc.DeleteDomain(ctx, created.ID, "admin", "127.0.0.1"); err != nil {
		t.Fatalf("DeleteDomain: %v", err)
	}
	if _, err := svc.GetDomain(ctx, created.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found after delete, got %v", err)
	}
	if err := svc.DeleteDomain(ctx, "d_missing", "admin", "127.0.0.1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestAuditTrailRecorded(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	if _, err := svc.CreateDomain(ctx, CreateDomainInput{Name: "audit.test", DocumentRoot: "/var/www/audit"}, "admin", "10.0.0.1"); err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}
	items, total, err := svc.ListAudit(ctx, 10)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	if total < 2 {
		t.Fatalf("expected at least 2 audit events (bootstrap + create), got %d", total)
	}
	found := false
	for _, e := range items {
		if e.Action == "domain.create" && e.Target == "audit.test" && e.IP == "10.0.0.1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("domain.create audit event missing: %+v", items)
	}
}

func TestCreateUserValidation(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	u, err := svc.CreateUser(ctx, CreateUserInput{Username: "operator1", Email: "op@opsbay.local", Password: "supersecret", Role: domain.RoleOperator}, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if u.Role != domain.RoleOperator {
		t.Fatalf("unexpected role %q", u.Role)
	}
	if _, err := svc.CreateUser(ctx, CreateUserInput{Username: "operator1", Email: "other@opsbay.local", Password: "supersecret", Role: domain.RoleViewer}, "admin", "127.0.0.1"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if _, err := svc.CreateUser(ctx, CreateUserInput{Username: "x", Email: "bad", Password: "1", Role: "root"}, "admin", "127.0.0.1"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("expected invalid, got %v", err)
	}
}
