package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 default TOTP hash is HMAC-SHA1.
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP parameters. These match the de-facto standard used by every
// authenticator app (Google Authenticator, Authy, 1Password, ...).
const (
	TOTPPeriod      = 30
	TOTPDigits      = 6
	TOTPSecretBytes = 20
	// TOTPSkew is how many 30-second steps of clock drift are tolerated on
	// either side of "now".
	TOTPSkew = 1
	// RecoveryCodeCount is how many single-use recovery codes are issued.
	RecoveryCodeCount = 10
)

// totpEncoding is unpadded base32 (RFC 4648) — what authenticator apps expect.
var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret returns a fresh random base32 TOTP secret.
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, TOTPSecretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate totp secret: %w", err)
	}
	return totpEncoding.EncodeToString(buf), nil
}

// decodeTOTPSecret accepts a base32 secret with or without padding and
// regardless of case or embedded spaces.
func decodeTOTPSecret(secret string) ([]byte, error) {
	clean := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "\t", "", "\n", "").Replace(secret))
	clean = strings.TrimRight(clean, "=")
	if clean == "" {
		return nil, fmt.Errorf("empty totp secret")
	}
	key, err := totpEncoding.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("decode totp secret: %w", err)
	}
	return key, nil
}

// totpCodeAt computes the HOTP/TOTP code for a given 30-second counter.
func totpCodeAt(secret string, counter uint64) (string, error) {
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	truncated := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", TOTPDigits, truncated%1_000_000), nil
}

// TOTPCode returns the code valid for the given instant.
func TOTPCode(secret string, at time.Time) (string, error) {
	return totpCodeAt(secret, uint64(at.Unix()/TOTPPeriod))
}

// ValidateTOTP checks a user-supplied code against the secret, tolerating
// TOTPSkew steps of clock drift. Comparison is constant time.
func ValidateTOTP(secret, code string, at time.Time) bool {
	code = normalizeCode(code)
	if len(code) != TOTPDigits {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	if _, err := decodeTOTPSecret(secret); err != nil {
		return false
	}
	base := at.Unix() / TOTPPeriod
	for step := -TOTPSkew; step <= TOTPSkew; step++ {
		counter := base + int64(step)
		if counter < 0 {
			continue
		}
		want, err := totpCodeAt(secret, uint64(counter))
		if err != nil {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return true
		}
	}
	return false
}

// normalizeCode strips whitespace and dashes from a submitted code.
func normalizeCode(code string) string {
	return strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(strings.TrimSpace(code))
}

// OTPAuthURL builds the otpauth:// provisioning URI consumed by
// authenticator apps.
func OTPAuthURL(issuer, account, secret string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprintf("%d", TOTPDigits))
	q.Set("period", fmt.Sprintf("%d", TOTPPeriod))
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// recoveryAlphabet avoids visually ambiguous characters (0/O, 1/I/L).
const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// GenerateRecoveryCodes returns n single-use recovery codes shaped "xxxx-xxxx".
func GenerateRecoveryCodes(n int) ([]string, error) {
	if n <= 0 {
		n = RecoveryCodeCount
	}
	out := make([]string, 0, n)
	buf := make([]byte, 8)
	for i := 0; i < n; i++ {
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate recovery code: %w", err)
		}
		var sb strings.Builder
		for j, b := range buf {
			if j == 4 {
				sb.WriteByte('-')
			}
			sb.WriteByte(recoveryAlphabet[int(b)%len(recoveryAlphabet)])
		}
		out = append(out, sb.String())
	}
	return out, nil
}

// NormalizeRecoveryCode canonicalises a recovery code for hashing.
func NormalizeRecoveryCode(code string) string {
	clean := strings.ToLower(normalizeCode(code))
	return clean
}

// HashRecoveryCode returns the hex SHA-256 digest stored for a recovery code.
func HashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(NormalizeRecoveryCode(code)))
	return hex.EncodeToString(sum[:])
}

// EncodeRecoveryHashes serialises hashes for storage (newline separated).
func EncodeRecoveryHashes(hashes []string) string {
	return strings.Join(hashes, "\n")
}

// DecodeRecoveryHashes parses the stored newline-separated hash list.
func DecodeRecoveryHashes(encoded string) []string {
	if strings.TrimSpace(encoded) == "" {
		return nil
	}
	parts := strings.Split(encoded, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
