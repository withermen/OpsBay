package auth

import (
	"strings"
	"testing"
	"time"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("hash missing argon2id prefix: %q", hash)
	}
	ok, err := VerifyPassword("correct horse battery staple", hash)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword(valid) = %v, %v; want true, nil", ok, err)
	}
	ok, err = VerifyPassword("wrong password", hash)
	if err != nil {
		t.Fatalf("VerifyPassword(wrong) error: %v", err)
	}
	if ok {
		t.Fatal("VerifyPassword(wrong) = true, want false")
	}
}

func TestHashPasswordUniqueSalt(t *testing.T) {
	a, _ := HashPassword("same-password")
	b, _ := HashPassword("same-password")
	if a == b {
		t.Fatal("expected distinct hashes for identical passwords")
	}
}

func TestVerifyPasswordMalformed(t *testing.T) {
	for _, bad := range []string{"", "plaintext", "$argon2id$v=19$m=1$salt", "$bcrypt$v=19$m=1,t=1,p=1$a$b"} {
		if _, err := VerifyPassword("x", bad); err == nil {
			t.Errorf("VerifyPassword(%q) = nil error, want ErrInvalidHash", bad)
		}
	}
}

func TestHashTokenDeterministic(t *testing.T) {
	if HashToken("abc") != HashToken("abc") {
		t.Fatal("HashToken not deterministic")
	}
	if HashToken("abc") == HashToken("abd") {
		t.Fatal("HashToken collision")
	}
	if len(HashToken("abc")) != 64 {
		t.Fatalf("expected 64 hex chars, got %d", len(HashToken("abc")))
	}
}

func TestIssueAndParseToken(t *testing.T) {
	issuer := NewTokenIssuer("test-secret", time.Hour)
	now := time.Now()
	tok, exp, err := issuer.Issue("u_1", "admin", "admin", "s_1", now)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if !exp.After(now) {
		t.Fatal("expiry should be in the future")
	}
	claims, err := issuer.Parse(tok)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if claims.UserID != "u_1" || claims.Username != "admin" || claims.Role != "admin" || claims.Session != "s_1" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestParseRejectsBadTokens(t *testing.T) {
	issuer := NewTokenIssuer("test-secret", time.Hour)
	tok, _, _ := issuer.Issue("u_1", "admin", "admin", "s_1", time.Now())

	other := NewTokenIssuer("different-secret", time.Hour)
	if _, err := other.Parse(tok); err == nil {
		t.Error("expected error for wrong signing secret")
	}
	if _, err := issuer.Parse("not-a-jwt"); err == nil {
		t.Error("expected error for malformed token")
	}
	if _, err := issuer.Parse(tok + "tampered"); err == nil {
		t.Error("expected error for tampered token")
	}

	old, _, err := issuer.Issue("u_1", "admin", "admin", "s_1", time.Now().Add(-2*time.Hour))
	if err != nil {
		t.Fatalf("Issue expired: %v", err)
	}
	if _, err := issuer.Parse(old); err == nil {
		t.Error("expected error for expired token")
	}
}
