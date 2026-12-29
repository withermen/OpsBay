package domain

import (
	"errors"
	"testing"
)

func TestValidateHostname(t *testing.T) {
	valid := []string{"example.com", "sub.example.co.uk", "a-b.example.io", "x.y"}
	for _, name := range valid {
		if err := ValidateHostname(name); err != nil {
			t.Errorf("ValidateHostname(%q) = %v, want nil", name, err)
		}
	}
	invalid := []string{"", "localhost", "-bad.com", "bad-.com", "exa mple.com", "example", "a..b.com", "example.com.", "toolong" + string(make([]byte, 300))}
	for _, name := range invalid {
		if err := ValidateHostname(name); err == nil {
			t.Errorf("ValidateHostname(%q) = nil, want error", name)
		} else if !errors.Is(err, ErrInvalid) {
			t.Errorf("ValidateHostname(%q) error = %v, want ErrInvalid", name, err)
		}
	}
}

func TestValidateDocumentRoot(t *testing.T) {
	if err := ValidateDocumentRoot("/var/www/example.com"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	bad := []string{"", "var/www", "/var/www/../etc", "/var/www/./x", "/var/www\x00"}
	for _, p := range bad {
		if err := ValidateDocumentRoot(p); err == nil {
			t.Errorf("ValidateDocumentRoot(%q) = nil, want error", p)
		}
	}
}

func TestValidatePHPVersion(t *testing.T) {
	if err := ValidatePHPVersion("8.3"); err != nil {
		t.Errorf("unexpected: %v", err)
	}
	if err := ValidatePHPVersion(""); err != nil {
		t.Errorf("empty should be allowed: %v", err)
	}
	for _, v := range []string{"8", "8.3.1", "php8", "8.x"} {
		if err := ValidatePHPVersion(v); err == nil {
			t.Errorf("ValidatePHPVersion(%q) = nil, want error", v)
		}
	}
}

func TestValidateRoleAndCredentials(t *testing.T) {
	for _, r := range []string{RoleAdmin, RoleOperator, RoleViewer} {
		if err := ValidateRole(r); err != nil {
			t.Errorf("ValidateRole(%q) = %v", r, err)
		}
	}
	if err := ValidateRole("root"); err == nil {
		t.Error("expected error for unknown role")
	}
	if err := ValidateUsername("admin"); err != nil {
		t.Errorf("unexpected: %v", err)
	}
	if err := ValidateUsername("a"); err == nil {
		t.Error("expected error for short username")
	}
	if err := ValidateUsername("bad user!"); err == nil {
		t.Error("expected error for invalid characters")
	}
	if err := ValidateEmail("admin@opsbay.local"); err != nil {
		t.Errorf("unexpected: %v", err)
	}
	if err := ValidateEmail("not-an-email"); err == nil {
		t.Error("expected error for invalid email")
	}
	if err := ValidatePassword("supersecret"); err != nil {
		t.Errorf("unexpected: %v", err)
	}
	if err := ValidatePassword("short"); err == nil {
		t.Error("expected error for short password")
	}
}

func TestValidateDomainStatus(t *testing.T) {
	for _, s := range []string{StatusActive, StatusSuspended, StatusPending} {
		if err := ValidateDomainStatus(s); err != nil {
			t.Errorf("ValidateDomainStatus(%q) = %v", s, err)
		}
	}
	if err := ValidateDomainStatus("deleted"); err == nil {
		t.Error("expected error for unknown status")
	}
}
