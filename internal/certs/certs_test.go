package certs

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestIssueSelfSignedRoundTrip(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	issued, err := IssueSelfSigned(IssueOptions{
		CommonName:   "Example.COM",
		SANs:         []string{"www.example.com", "example.com", "api.example.com"},
		Days:         90,
		Organization: "OpsBay Test",
		Now:          now,
	})
	if err != nil {
		t.Fatalf("IssueSelfSigned: %v", err)
	}
	if !strings.Contains(issued.CertPEM, "BEGIN CERTIFICATE") {
		t.Fatalf("cert PEM missing header: %q", issued.CertPEM[:40])
	}
	if !strings.Contains(issued.KeyPEM, "BEGIN PRIVATE KEY") {
		t.Fatalf("key PEM missing header")
	}
	info := issued.Info
	if info.CommonName != "example.com" {
		t.Errorf("common name = %q, want lowercase example.com", info.CommonName)
	}
	// SANs must include the CN, be deduplicated and lowercase.
	want := map[string]bool{"example.com": true, "www.example.com": true, "api.example.com": true}
	if len(info.SANs) != len(want) {
		t.Fatalf("SANs = %v, want %d unique entries", info.SANs, len(want))
	}
	for _, s := range info.SANs {
		if !want[s] {
			t.Errorf("unexpected SAN %q", s)
		}
	}
	if info.KeyType != "ECDSA P-256" {
		t.Errorf("key type = %q, want ECDSA P-256", info.KeyType)
	}
	if len(info.Fingerprint) != 64 {
		t.Errorf("fingerprint length = %d, want 64 hex chars", len(info.Fingerprint))
	}
	if info.Issuer != "example.com" {
		t.Errorf("issuer = %q, want self-signed CN", info.Issuer)
	}
	if info.Serial == "" {
		t.Errorf("serial is empty")
	}
	if !info.NotAfter.After(now) {
		t.Errorf("not_after %v is not after now", info.NotAfter)
	}
	// 90 days minus the 5-minute backdate.
	if got := info.NotAfter.Sub(now); got < 89*24*time.Hour || got > 91*24*time.Hour {
		t.Errorf("validity window = %v, want ~90 days", got)
	}
}

func TestIssueSelfSignedDefaults(t *testing.T) {
	issued, err := IssueSelfSigned(IssueOptions{CommonName: "solo.test"})
	if err != nil {
		t.Fatalf("IssueSelfSigned: %v", err)
	}
	if got := issued.Info.SANs; len(got) != 1 || got[0] != "solo.test" {
		t.Errorf("SANs = %v, want [solo.test]", got)
	}
	days := int(issued.Info.NotAfter.Sub(time.Now()).Hours() / 24)
	if days < 360 || days > 366 {
		t.Errorf("default validity = %d days, want ~365", days)
	}
}

func TestIssueSelfSignedRequiresCommonName(t *testing.T) {
	if _, err := IssueSelfSigned(IssueOptions{CommonName: "  "}); err == nil {
		t.Fatal("expected error for empty common name")
	}
}

func TestIssueSelfSignedCapsDays(t *testing.T) {
	issued, err := IssueSelfSigned(IssueOptions{CommonName: "long.test", Days: 99999})
	if err != nil {
		t.Fatalf("IssueSelfSigned: %v", err)
	}
	days := int(issued.Info.NotAfter.Sub(time.Now()).Hours() / 24)
	if days > 3651 {
		t.Errorf("validity = %d days, want capped at 3650", days)
	}
}

func TestParseCertificateRejectsGarbage(t *testing.T) {
	cases := map[string]string{
		"empty":         "",
		"not pem":       "hello world",
		"wrong block":   "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n",
		"bad der":       "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
		"truncated pem": "-----BEGIN CERTIFICATE-----\n",
	}
	for name, in := range cases {
		if _, err := ParseCertificate([]byte(in)); err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}
}

func TestKeyMatchesCertificate(t *testing.T) {
	a, err := IssueSelfSigned(IssueOptions{CommonName: "a.test"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := IssueSelfSigned(IssueOptions{CommonName: "b.test"})
	if err != nil {
		t.Fatal(err)
	}
	ok, err := KeyMatchesCertificate([]byte(a.CertPEM), []byte(a.KeyPEM))
	if err != nil {
		t.Fatalf("matching key returned error: %v", err)
	}
	if !ok {
		t.Error("own key should match its certificate")
	}
	ok, err = KeyMatchesCertificate([]byte(a.CertPEM), []byte(b.KeyPEM))
	if err != nil {
		t.Fatalf("mismatched key returned error: %v", err)
	}
	if ok {
		t.Error("a different key must not match")
	}
	if _, err := KeyMatchesCertificate([]byte(a.CertPEM), []byte("not a key")); err == nil {
		t.Error("expected error for unparseable key")
	}
	if _, err := KeyMatchesCertificate([]byte("not a cert"), []byte(a.KeyPEM)); err == nil {
		t.Error("expected error for unparseable cert")
	}
}

func TestParseCertificateRSA(t *testing.T) {
	// Build a small RSA certificate by hand to exercise the RSA key-type branch.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: "rsa.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{"rsa.test", "www.rsa.test"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	info, err := ParseCertificate(pemBytes)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	if info.KeyType != "RSA 2048" {
		t.Errorf("key type = %q, want RSA 2048", info.KeyType)
	}
	if info.Serial != "2a" {
		t.Errorf("serial = %q, want 2a", info.Serial)
	}
	if len(info.SANs) != 2 {
		t.Errorf("SANs = %v, want 2 entries", info.SANs)
	}
}

func TestParseCertificateFingerprintIsStable(t *testing.T) {
	issued, err := IssueSelfSigned(IssueOptions{CommonName: "stable.test"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := ParseCertificate([]byte(issued.CertPEM))
	if err != nil {
		t.Fatal(err)
	}
	second, err := ParseCertificate([]byte(issued.CertPEM))
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Error("fingerprint must be deterministic for the same PEM")
	}
	if first.Fingerprint != issued.Info.Fingerprint {
		t.Error("fingerprint from IssueSelfSigned must match a re-parse")
	}
}

func TestParseCertificateAcceptsExtraBlocks(t *testing.T) {
	issued, err := IssueSelfSigned(IssueOptions{CommonName: "chain.test"})
	if err != nil {
		t.Fatal(err)
	}
	// A full chain PEM (leaf first, then a bogus extra block) must parse the leaf.
	chain := issued.CertPEM + "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"
	info, err := ParseCertificate([]byte(chain))
	if err != nil {
		t.Fatalf("ParseCertificate(chain): %v", err)
	}
	if info.CommonName != "chain.test" {
		t.Errorf("common name = %q, want chain.test", info.CommonName)
	}
}
