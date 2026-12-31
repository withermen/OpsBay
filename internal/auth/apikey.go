package auth

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
)

// APIKeyPrefix marks every programmatic OpsBay credential. It is deliberately
// recognisable so tokens can be told apart from session JWTs (and so secret
// scanners can flag leaks).
const APIKeyPrefix = "opsbay_ak_"

// apiKeySecretBytes is the entropy of an API key secret (256 bits).
const apiKeySecretBytes = 20

// apiKeyDisplayChars is how many leading characters of the secret are kept as
// the non-sensitive display prefix.
const apiKeyDisplayChars = 16

// GenerateAPIKey returns a fresh secret plus the safe-to-display prefix.
// The secret is shown to the operator exactly once and only its SHA-256 hash
// is persisted.
func GenerateAPIKey() (secret, prefix string, err error) {
	buf := make([]byte, apiKeySecretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("generate api key: %w", err)
	}
	secret = APIKeyPrefix + hex.EncodeToString(buf)
	prefix = secret
	if len(prefix) > apiKeyDisplayChars {
		prefix = prefix[:apiKeyDisplayChars]
	}
	return secret, prefix, nil
}

// IsAPIKey reports whether a bearer credential is an API key rather than a
// session JWT.
func IsAPIKey(token string) bool {
	return strings.HasPrefix(token, APIKeyPrefix)
}

// HashAPIKey returns the digest stored for an API key secret.
func HashAPIKey(secret string) string {
	return HashToken(secret)
}
