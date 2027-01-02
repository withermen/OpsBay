// Package acme implements a small, dependency-free RFC 8555 (ACME) client
// covering the HTTP-01 challenge flow used by OpsBay to obtain and renew
// publicly trusted TLS certificates (Let's Encrypt, Buypass, ZeroSSL, ...).
//
// The client speaks JWS (ES256) over JSON, tracks the CA-provided replay
// nonce, and delegates the actual challenge provisioning to a caller-supplied
// solver callback so it stays free of filesystem/HTTP-server concerns.
//
// Nothing here performs any I/O beyond HTTPS requests to the configured
// directory, which makes the whole flow testable against an httptest server.
package acme

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Error is a structured ACME problem document (RFC 7807 / RFC 8555 §6.7).
type Error struct {
	Status   int    `json:"status"`
	Type     string `json:"type"`
	Detail   string `json:"detail"`
	Op       string `json:"-"`
	Subprobs []struct {
		Type   string `json:"type"`
		Detail string `json:"detail"`
	} `json:"subproblems,omitempty"`
}

func (e *Error) Error() string {
	op := e.Op
	if op == "" {
		op = "acme"
	}
	detail := e.Detail
	if detail == "" {
		detail = e.Type
	}
	return fmt.Sprintf("%s: %s (status %d)", op, detail, e.Status)
}

// ErrNotConfigured is returned when the client has no directory URL.
var ErrNotConfigured = errors.New("acme: directory URL not configured")

// ErrTimeout is returned when an authorization or order does not settle.
var ErrTimeout = errors.New("acme: timed out waiting for the certificate authority")

// Directory is the subset of the ACME directory OpsBay uses.
type Directory struct {
	NewNonce   string `json:"newNonce"`
	NewAccount string `json:"newAccount"`
	NewOrder   string `json:"newOrder"`
}

// Client is an ACME account bound to one directory URL.
type Client struct {
	DirectoryURL string
	ContactEmail string
	// HTTP is the underlying client. A 30s-timeout client is used when nil.
	HTTP *http.Client
	// Now is the clock (injectable for tests).
	Now func() time.Time
	// PollInterval is the delay between authorization/order polls (default 2s).
	PollInterval time.Duration
	// PollTimeout bounds how long we wait for the CA to validate (default 90s).
	PollTimeout time.Duration

	mu     sync.Mutex
	key    *ecdsa.PrivateKey
	kid    string
	nonce  string
	dir    *Directory
	dirSet bool
}

// New builds a client with a fresh in-memory ECDSA P-256 account key.
func New(directoryURL, contactEmail string) (*Client, error) {
	if strings.TrimSpace(directoryURL) == "" {
		return nil, ErrNotConfigured
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("acme: generate account key: %w", err)
	}
	return &Client{
		DirectoryURL: strings.TrimSpace(directoryURL),
		ContactEmail: strings.TrimSpace(contactEmail),
		HTTP:         &http.Client{Timeout: 30 * time.Second},
		Now:          time.Now,
		PollInterval: 2 * time.Second,
		PollTimeout:  90 * time.Second,
		key:          key,
	}, nil
}

// AccountThumbprint returns the RFC 7638 JWK thumbprint of the account key,
// which is the second half of an HTTP-01 key authorization.
func (c *Client) AccountThumbprint() string {
	return jwkThumbprint(&c.key.PublicKey)
}

// ---- wire helpers ----

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func jwkMap(pub *ecdsa.PublicKey) map[string]string {
	size := (pub.Curve.Params().BitSize + 7) / 8
	x := make([]byte, size)
	y := make([]byte, size)
	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)
	return map[string]string{"crv": "P-256", "kty": "EC", "x": b64(x), "y": b64(y)}
}

// jwkThumbprint computes the RFC 7638 thumbprint: SHA-256 over the canonical
// JSON with the required members in lexicographic order.
func jwkThumbprint(pub *ecdsa.PublicKey) string {
	m := jwkMap(pub)
	canonical := fmt.Sprintf(`{"crv":"%s","kty":"%s","x":"%s","y":"%s"}`,
		m["crv"], m["kty"], m["x"], m["y"])
	sum := sha256.Sum256([]byte(canonical))
	return b64(sum[:])
}

func signES256(key *ecdsa.PrivateKey, signingInput []byte) (string, error) {
	digest := sha256.Sum256(signingInput)
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return b64(sig), nil
}

// post sends a JWS-signed POST to url. payload == nil means POST-as-GET.
func (c *Client) post(ctx context.Context, url string, payload []byte, useJWK bool, op string) ([]byte, *http.Response, error) {
	nonce, err := c.takeNonce(ctx)
	if err != nil {
		return nil, nil, err
	}
	protected := map[string]any{"alg": "ES256", "nonce": nonce, "url": url}
	if useJWK || c.kid == "" {
		protected["jwk"] = jwkMap(&c.key.PublicKey)
	} else {
		protected["kid"] = c.kid
	}
	protJSON, err := json.Marshal(protected)
	if err != nil {
		return nil, nil, err
	}
	body := ""
	if payload != nil {
		body = b64(payload)
	}
	signingInput := b64(protJSON) + "." + body
	sig, err := signES256(c.key, []byte(signingInput))
	if err != nil {
		return nil, nil, fmt.Errorf("acme: sign request: %w", err)
	}
	reqBody, err := json.Marshal(map[string]string{
		"protected": b64(protJSON),
		"payload":   body,
		"signature": sig,
	})
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/jose+json")
	req.Header.Set("Accept", "application/json, application/pem-certificate-chain")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("acme: %s: %w", op, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, nil, fmt.Errorf("acme: %s: read body: %w", op, err)
	}
	c.storeNonce(resp.Header.Get("Replay-Nonce"))
	if resp.StatusCode >= 400 {
		return raw, resp, problemError(raw, resp.StatusCode, op)
	}
	return raw, resp, nil
}

func problemError(raw []byte, status int, op string) error {
	pe := &Error{Status: status, Op: op}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, pe)
	}
	if pe.Status == 0 {
		pe.Status = status
	}
	if pe.Type == "" && pe.Detail == "" {
		pe.Detail = strings.TrimSpace(string(raw))
		if pe.Detail == "" {
			pe.Detail = http.StatusText(status)
		}
	}
	return pe
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Client) storeNonce(n string) {
	if n == "" {
		return
	}
	c.mu.Lock()
	c.nonce = n
	c.mu.Unlock()
}

func (c *Client) takeNonce(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.nonce != "" {
		n := c.nonce
		c.nonce = ""
		c.mu.Unlock()
		return n, nil
	}
	c.mu.Unlock()
	dir, err := c.Directory(ctx)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, dir.NewNonce, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("acme: newNonce: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	n := resp.Header.Get("Replay-Nonce")
	if n == "" {
		return "", fmt.Errorf("acme: newNonce: no Replay-Nonce header (status %d)", resp.StatusCode)
	}
	return n, nil
}

// Directory fetches (and caches) the ACME directory document.
func (c *Client) Directory(ctx context.Context) (*Directory, error) {
	c.mu.Lock()
	if c.dirSet && c.dir != nil {
		d := *c.dir
		c.mu.Unlock()
		return &d, nil
	}
	c.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.DirectoryURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("acme: directory: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, problemError(raw, resp.StatusCode, "directory")
	}
	var d Directory
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("acme: directory: decode: %w", err)
	}
	if d.NewNonce == "" || d.NewAccount == "" || d.NewOrder == "" {
		return nil, errors.New("acme: directory document is missing required endpoints")
	}
	c.mu.Lock()
	c.dir = &d
	c.dirSet = true
	c.mu.Unlock()
	return &d, nil
}

// ensureAccount registers (or looks up) the account and captures its kid.
func (c *Client) ensureAccount(ctx context.Context) error {
	if c.kid != "" {
		return nil
	}
	dir, err := c.Directory(ctx)
	if err != nil {
		return err
	}
	payload := map[string]any{"termsOfServiceAgreed": true}
	if c.ContactEmail != "" {
		payload["contact"] = []string{"mailto:" + c.ContactEmail}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, resp, err := c.post(ctx, dir.NewAccount, body, true, "newAccount")
	if err != nil {
		return err
	}
	kid := resp.Header.Get("Location")
	if kid == "" {
		return errors.New("acme: newAccount: missing Location header")
	}
	c.mu.Lock()
	c.kid = kid
	c.mu.Unlock()
	return nil
}

// ---- order flow ----

type identifier struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type order struct {
	Status         string       `json:"status"`
	Expires        string       `json:"expires"`
	Identifiers    []identifier `json:"identifiers"`
	Authorizations []string     `json:"authorizations"`
	Finalize       string       `json:"finalize"`
	Certificate    string       `json:"certificate"`
	Error          *Error       `json:"error"`
}

type challenge struct {
	Type   string `json:"type"`
	URL    string `json:"url"`
	Token  string `json:"token"`
	Status string `json:"status"`
	Error  *Error `json:"error"`
}

type authorization struct {
	Status     string      `json:"status"`
	Identifier identifier  `json:"identifier"`
	Challenges []challenge `json:"challenges"`
	Wildcard   bool        `json:"wildcard"`
}

// Obtain runs the full HTTP-01 flow for the given DNS names and returns the
// PEM-encoded certificate chain and its freshly generated private key.
//
// solve is invoked once per DNS identifier with the challenge token and the
// key authorization that must be served at
// http://<domain>/.well-known/acme-challenge/<token>.
func (c *Client) Obtain(ctx context.Context, domains []string, solve func(token, keyAuth string) error) (certPEM, keyPEM string, err error) {
	if len(domains) == 0 {
		return "", "", errors.New("acme: no domains to certify")
	}
	if solve == nil {
		return "", "", errors.New("acme: nil challenge solver")
	}
	if err := c.ensureAccount(ctx); err != nil {
		return "", "", err
	}
	dir, err := c.Directory(ctx)
	if err != nil {
		return "", "", err
	}

	ids := make([]identifier, 0, len(domains))
	for _, d := range domains {
		ids = append(ids, identifier{Type: "dns", Value: strings.ToLower(strings.TrimSpace(d))})
	}
	orderBody, _ := json.Marshal(map[string]any{"identifiers": ids})
	raw, resp, err := c.post(ctx, dir.NewOrder, orderBody, false, "newOrder")
	if err != nil {
		return "", "", err
	}
	var ord order
	if err := json.Unmarshal(raw, &ord); err != nil {
		return "", "", fmt.Errorf("acme: newOrder: decode: %w", err)
	}
	orderURL := resp.Header.Get("Location")

	// Authorize every DNS name.
	for _, authzURL := range ord.Authorizations {
		if err := c.authorize(ctx, authzURL, solve); err != nil {
			return "", "", err
		}
	}

	// Finalize with a CSR for a fresh key.
	certKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("acme: generate certificate key: %w", err)
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:  pkix.Name{CommonName: strings.ToLower(strings.TrimSpace(domains[0]))},
		DNSNames: domains,
	}, certKey)
	if err != nil {
		return "", "", fmt.Errorf("acme: create CSR: %w", err)
	}
	finBody, _ := json.Marshal(map[string]any{"csr": b64(csrDER)})
	raw, _, err = c.post(ctx, ord.Finalize, finBody, false, "finalize")
	if err != nil {
		return "", "", err
	}
	if err := json.Unmarshal(raw, &ord); err != nil {
		return "", "", fmt.Errorf("acme: finalize: decode: %w", err)
	}

	// Poll the order until the certificate is issued.
	deadline := c.Now().Add(c.pollTimeout())
	for {
		switch ord.Status {
		case "valid":
			if ord.Certificate == "" {
				return "", "", errors.New("acme: order is valid but has no certificate URL")
			}
			goto download
		case "invalid":
			if ord.Error != nil {
				return "", "", fmt.Errorf("acme: order failed: %s", ord.Error.Detail)
			}
			return "", "", errors.New("acme: order failed")
		}
		if c.Now().After(deadline) {
			return "", "", ErrTimeout
		}
		if err := sleepCtx(ctx, c.pollInterval()); err != nil {
			return "", "", err
		}
		if orderURL == "" {
			return "", "", errors.New("acme: cannot poll order without a Location URL")
		}
		raw, _, err = c.post(ctx, orderURL, nil, false, "order")
		if err != nil {
			return "", "", err
		}
		if err := json.Unmarshal(raw, &ord); err != nil {
			return "", "", fmt.Errorf("acme: order: decode: %w", err)
		}
	}

download:
	raw, _, err = c.post(ctx, ord.Certificate, nil, false, "certificate")
	if err != nil {
		return "", "", err
	}
	chain := strings.TrimSpace(string(raw))
	if !strings.Contains(chain, "BEGIN CERTIFICATE") {
		return "", "", errors.New("acme: certificate download did not return PEM")
	}
	keyDER, err := x509.MarshalECPrivateKey(certKey)
	if err != nil {
		return "", "", fmt.Errorf("acme: marshal certificate key: %w", err)
	}
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	return chain + "\n", keyPEM, nil
}

// authorize completes one authorization object via its http-01 challenge.
func (c *Client) authorize(ctx context.Context, authzURL string, solve func(token, keyAuth string) error) error {
	raw, _, err := c.post(ctx, authzURL, nil, false, "authorization")
	if err != nil {
		return err
	}
	var az authorization
	if err := json.Unmarshal(raw, &az); err != nil {
		return fmt.Errorf("acme: authorization: decode: %w", err)
	}
	if az.Status == "valid" {
		return nil
	}
	if az.Status == "invalid" {
		return fmt.Errorf("acme: authorization for %s failed: %s", az.Identifier.Value, authzFailureDetail(&az))
	}
	var chosen *challenge
	for i := range az.Challenges {
		if az.Challenges[i].Type == "http-01" {
			chosen = &az.Challenges[i]
			break
		}
	}
	if chosen == nil {
		return fmt.Errorf("acme: no http-01 challenge offered for %s", az.Identifier.Value)
	}
	keyAuth := chosen.Token + "." + c.AccountThumbprint()
	if err := solve(chosen.Token, keyAuth); err != nil {
		return fmt.Errorf("acme: provision challenge for %s: %w", az.Identifier.Value, err)
	}
	// Tell the CA the challenge is ready.
	if _, _, err := c.post(ctx, chosen.URL, []byte("{}"), false, "challenge"); err != nil {
		return err
	}
	// Poll the authorization until it settles.
	deadline := c.Now().Add(c.pollTimeout())
	for {
		raw, _, err := c.post(ctx, authzURL, nil, false, "authorization")
		if err != nil {
			return err
		}
		az = authorization{}
		if err := json.Unmarshal(raw, &az); err != nil {
			return fmt.Errorf("acme: authorization: decode: %w", err)
		}
		switch az.Status {
		case "valid":
			return nil
		case "invalid":
			return fmt.Errorf("acme: authorization for %s failed: %s", az.Identifier.Value, authzFailureDetail(&az))
		}
		if c.Now().After(deadline) {
			return ErrTimeout
		}
		if err := sleepCtx(ctx, c.pollInterval()); err != nil {
			return err
		}
	}
}

// authzFailureDetail extracts the CA's explanation for a failed authorization.
func authzFailureDetail(az *authorization) string {
	for _, ch := range az.Challenges {
		if ch.Error != nil && ch.Error.Detail != "" {
			return ch.Error.Detail
		}
	}
	return "the certificate authority rejected the challenge"
}

func (c *Client) pollInterval() time.Duration {
	if c.PollInterval <= 0 {
		return 2 * time.Second
	}
	return c.PollInterval
}

func (c *Client) pollTimeout() time.Duration {
	if c.PollTimeout <= 0 {
		return 90 * time.Second
	}
	return c.PollTimeout
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// StatusCode extracts the HTTP status from an ACME problem error.
func StatusCode(err error) int {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Status
	}
	return 0
}

var _ crypto.Signer = (*ecdsa.PrivateKey)(nil)
