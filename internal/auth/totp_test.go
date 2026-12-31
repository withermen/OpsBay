package auth

import (
	"strings"
	"testing"
	"time"
)

// RFC 6238 Appendix B test vector (SHA-1, 8 digits, secret "12345678901234567890").
// OpsBay uses 6 digits, so we compare the last 6 of the reference value.
func TestTOTPMatchesRFC6238Vector(t *testing.T) {
	// base32("12345678901234567890")
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	cases := []struct {
		at   time.Time
		want string
	}{
		{time.Unix(59, 0), "287082"},
		{time.Unix(1111111109, 0), "081804"},
		{time.Unix(1111111111, 0), "050471"},
		{time.Unix(1234567890, 0), "005924"},
		{time.Unix(2000000000, 0), "279037"},
	}
	for _, tc := range cases {
		got, err := TOTPCode(secret, tc.at)
		if err != nil {
			t.Fatalf("TOTPCode(%d): %v", tc.at.Unix(), err)
		}
		if got != tc.want {
			t.Errorf("TOTPCode(%d) = %s, want %s", tc.at.Unix(), got, tc.want)
		}
	}
}

func TestGenerateTOTPSecretIsDecodable(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if len(secret) < 32 {
		t.Fatalf("secret too short: %q", secret)
	}
	if _, err := decodeTOTPSecret(secret); err != nil {
		t.Fatalf("generated secret is not decodable: %v", err)
	}
	other, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if secret == other {
		t.Fatal("expected distinct secrets")
	}
}

func TestValidateTOTPAcceptsSkewAndRejectsWrongCode(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	now := time.Unix(1_700_000_000, 0)

	code, err := TOTPCode(secret, now)
	if err != nil {
		t.Fatalf("TOTPCode: %v", err)
	}
	if !ValidateTOTP(secret, code, now) {
		t.Fatal("expected current code to validate")
	}
	// One step of drift in either direction is tolerated.
	if !ValidateTOTP(secret, code, now.Add(TOTPPeriod*time.Second)) {
		t.Fatal("expected +1 step drift to validate")
	}
	if !ValidateTOTP(secret, code, now.Add(-TOTPPeriod*time.Second)) {
		t.Fatal("expected -1 step drift to validate")
	}
	// Two steps away is rejected.
	if ValidateTOTP(secret, code, now.Add(3*TOTPPeriod*time.Second)) {
		t.Fatal("expected +3 step drift to be rejected")
	}
	// Wrong code, malformed code, empty secret.
	if ValidateTOTP(secret, "000000", now) && code != "000000" {
		t.Fatal("expected wrong code to be rejected")
	}
	if ValidateTOTP(secret, "abcdef", now) {
		t.Fatal("expected non-numeric code to be rejected")
	}
	if ValidateTOTP(secret, "12345", now) {
		t.Fatal("expected short code to be rejected")
	}
	if ValidateTOTP("", code, now) {
		t.Fatal("expected empty secret to be rejected")
	}
	// Spacing/dashes in the submitted code are ignored.
	spaced := code[:3] + " " + code[3:]
	if !ValidateTOTP(secret, spaced, now) {
		t.Fatal("expected spaced code to validate")
	}
}

func TestOTPAuthURL(t *testing.T) {
	url := OTPAuthURL("OpsBay", "admin", "ABCDEF")
	for _, want := range []string{
		"otpauth://totp/OpsBay:admin?",
		"secret=ABCDEF",
		"issuer=OpsBay",
		"digits=6",
		"period=30",
		"algorithm=SHA1",
	} {
		if !strings.Contains(url, want) {
			t.Errorf("otpauth url %q missing %q", url, want)
		}
	}
}

func TestRecoveryCodesAreUniqueAndHashable(t *testing.T) {
	codes, err := GenerateRecoveryCodes(RecoveryCodeCount)
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes: %v", err)
	}
	if len(codes) != RecoveryCodeCount {
		t.Fatalf("expected %d codes, got %d", RecoveryCodeCount, len(codes))
	}
	seen := map[string]bool{}
	hashes := make([]string, 0, len(codes))
	for _, c := range codes {
		if len(c) != 9 || c[4] != '-' {
			t.Fatalf("unexpected recovery code shape %q", c)
		}
		if seen[c] {
			t.Fatalf("duplicate recovery code %q", c)
		}
		seen[c] = true
		hashes = append(hashes, HashRecoveryCode(c))
	}
	// Hashing is case/whitespace insensitive.
	if HashRecoveryCode(" "+strings.ToUpper(codes[0])+" ") != hashes[0] {
		t.Fatal("expected hashing to be case-insensitive")
	}
	encoded := EncodeRecoveryHashes(hashes)
	if got := DecodeRecoveryHashes(encoded); len(got) != len(hashes) {
		t.Fatalf("round trip lost hashes: %d vs %d", len(got), len(hashes))
	}
	if DecodeRecoveryHashes("  ") != nil {
		t.Fatal("expected empty input to decode to nil")
	}
}

func TestGenerateAPIKeyShape(t *testing.T) {
	secret, prefix, err := GenerateAPIKey()
	if err != nil {
		t.Fatalf("GenerateAPIKey: %v", err)
	}
	if !strings.HasPrefix(secret, APIKeyPrefix) {
		t.Fatalf("secret missing prefix: %q", secret)
	}
	if len(secret) != len(APIKeyPrefix)+40 {
		t.Fatalf("unexpected secret length %d", len(secret))
	}
	if !strings.HasPrefix(secret, prefix) || len(prefix) != apiKeyDisplayChars {
		t.Fatalf("unexpected prefix %q for secret %q", prefix, secret)
	}
	if !IsAPIKey(secret) || IsAPIKey("eyJhbGciOiJIUzI1NiJ9.x.y") {
		t.Fatal("IsAPIKey misclassified a credential")
	}
	if HashAPIKey(secret) == secret {
		t.Fatal("expected hashing to change the value")
	}
	other, _, err := GenerateAPIKey()
	if err != nil {
		t.Fatalf("GenerateAPIKey: %v", err)
	}
	if other == secret {
		t.Fatal("expected distinct secrets")
	}
}
