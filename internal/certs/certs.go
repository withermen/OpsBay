// Package certs implements the cryptographic core of the OpsBay certificate
// manager: X.509 PEM parsing, SHA-256 fingerprinting, private-key/certificate
// pairing checks and ECDSA P-256 self-signed issuance.
//
// Nothing in this package performs I/O; it is pure crypto over byte slices so
// it can be unit-tested without a filesystem or a network.
package certs

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Errors returned by this package. The service layer maps them to domain
// errors (422 unprocessable_certificate) so handlers stay thin.
var (
	// ErrNoCertificatePEM means the input contained no CERTIFICATE block.
	ErrNoCertificatePEM = errors.New("no PEM CERTIFICATE block found")
	// ErrNoPrivateKeyPEM means the input contained no private key block.
	ErrNoPrivateKeyPEM = errors.New("no PEM private key block found")
	// ErrKeyMismatch means the private key does not belong to the certificate.
	ErrKeyMismatch = errors.New("private key does not match certificate")
	// ErrUnsupportedKey means the private key algorithm is not supported.
	ErrUnsupportedKey = errors.New("unsupported private key algorithm")
)

// Info is the parsed, JSON-friendly view of an X.509 certificate.
type Info struct {
	CommonName  string    `json:"common_name"`
	SANs        []string  `json:"sans"`
	Issuer      string    `json:"issuer"`
	Serial      string    `json:"serial"`
	KeyType     string    `json:"key_type"`
	Fingerprint string    `json:"fingerprint"`
	NotBefore   time.Time `json:"not_before"`
	NotAfter    time.Time `json:"not_after"`
	// IsCA reports whether the certificate is a CA certificate.
	IsCA bool `json:"is_ca"`
}

// ParseCertificate decodes the first CERTIFICATE PEM block and extracts the
// fields OpsBay tracks. The fingerprint is the SHA-256 of the DER bytes.
func ParseCertificate(certPEM []byte) (*Info, error) {
	der, err := firstBlock(certPEM, "CERTIFICATE")
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse x509 certificate: %w", err)
	}
	sum := sha256.Sum256(cert.Raw)
	cn := cert.Subject.CommonName
	sans := make([]string, 0, len(cert.DNSNames)+1)
	seen := make(map[string]struct{}, len(cert.DNSNames)+1)
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		sans = append(sans, v)
	}
	add(cn)
	for _, n := range cert.DNSNames {
		add(n)
	}
	return &Info{
		CommonName:  cn,
		SANs:        sans,
		Issuer:      cert.Issuer.CommonName,
		Serial:      strings.ToLower(cert.SerialNumber.Text(16)),
		KeyType:     keyTypeOf(cert.PublicKey),
		Fingerprint: hex.EncodeToString(sum[:]),
		NotBefore:   cert.NotBefore.UTC(),
		NotAfter:    cert.NotAfter.UTC(),
		IsCA:        cert.IsCA,
	}, nil
}

// keyTypeOf describes a public key in a short human-readable form.
func keyTypeOf(pub any) string {
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256():
			return "ECDSA P-256"
		case elliptic.P384():
			return "ECDSA P-384"
		case elliptic.P521():
			return "ECDSA P-521"
		}
		return "ECDSA"
	case interface{ Size() int }:
		return fmt.Sprintf("RSA %d", k.Size()*8)
	default:
		return "unknown"
	}
}

// firstBlock returns the DER bytes of the first PEM block of the given type.
func firstBlock(pemBytes []byte, want string) ([]byte, error) {
	rest := pemBytes
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			if want == "CERTIFICATE" {
				return nil, ErrNoCertificatePEM
			}
			return nil, ErrNoPrivateKeyPEM
		}
		if block.Type == want {
			return block.Bytes, nil
		}
	}
}

// parsePrivateKey decodes the first private key PEM block (PKCS#8, SEC1 EC or
// PKCS#1 RSA) into a crypto.Signer.
func parsePrivateKey(keyPEM []byte) (any, error) {
	der, err := firstBlock(keyPEM, "PRIVATE KEY")
	if err != nil {
		// Also accept the algorithm-specific block types.
		for _, typ := range []string{"EC PRIVATE KEY", "RSA PRIVATE KEY"} {
			if d, e := firstBlock(keyPEM, typ); e == nil {
				der, err = d, nil
				break
			}
		}
		if err != nil {
			return nil, err
		}
	}
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return k, nil
	}
	return nil, ErrUnsupportedKey
}

// KeyMatchesCertificate reports whether keyPEM is the private key belonging to
// the leaf certificate in certPEM. It compares the public keys, so it works
// for RSA and ECDSA alike.
func KeyMatchesCertificate(certPEM, keyPEM []byte) (bool, error) {
	der, err := firstBlock(certPEM, "CERTIFICATE")
	if err != nil {
		return false, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return false, fmt.Errorf("parse x509 certificate: %w", err)
	}
	key, err := parsePrivateKey(keyPEM)
	if err != nil {
		return false, err
	}
	signer, ok := key.(interface{ Public() crypto.PublicKey })
	if !ok {
		return false, ErrUnsupportedKey
	}
	type equaler interface{ Equal(x crypto.PublicKey) bool }
	pub, ok := cert.PublicKey.(equaler)
	if !ok {
		return false, ErrUnsupportedKey
	}
	return pub.Equal(signer.Public()), nil
}

// IssueOptions controls self-signed certificate generation.
type IssueOptions struct {
	// CommonName is the primary DNS name (required).
	CommonName string
	// SANs are additional DNS names; the common name is always included.
	SANs []string
	// Days is the validity window; defaults to 365 when <= 0.
	Days int
	// Organization is written to the subject when non-empty.
	Organization string
	// Now overrides the clock (tests).
	Now time.Time
}

// Issued is the result of IssueSelfSigned.
type Issued struct {
	CertPEM string
	KeyPEM  string
	Info    *Info
}

// IssueSelfSigned generates a fresh ECDSA P-256 key and a self-signed
// certificate covering CommonName plus SANs. The returned key is PKCS#8 PEM.
func IssueSelfSigned(opts IssueOptions) (*Issued, error) {
	cn := strings.ToLower(strings.TrimSpace(opts.CommonName))
	if cn == "" {
		return nil, errors.New("common name is required")
	}
	if opts.Days <= 0 {
		opts.Days = 365
	}
	if opts.Days > 3650 {
		opts.Days = 3650
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()

	names := make([]string, 0, len(opts.SANs)+1)
	seen := make(map[string]struct{}, len(opts.SANs)+1)
	for _, n := range append([]string{cn}, opts.SANs...) {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		names = append(names, n)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("generate serial: %w", err)
	}
	subject := pkix.Name{CommonName: cn}
	if opts.Organization != "" {
		subject.Organization = []string{opts.Organization}
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               subject,
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(time.Duration(opts.Days) * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              names,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("create certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("marshal key: %w", err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))

	info, err := ParseCertificate([]byte(certPEM))
	if err != nil {
		return nil, err
	}
	return &Issued{CertPEM: certPEM, KeyPEM: keyPEM, Info: info}, nil
}
