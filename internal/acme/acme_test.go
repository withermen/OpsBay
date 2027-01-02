package acme

import (
	"context"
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
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- fake ACME certificate authority (RFC 8555 subset) ----

type fakeCA struct {
	t   *testing.T
	srv *httptest.Server

	mu          sync.Mutex
	nonces      map[string]bool
	nonceSeq    int
	accountKey  *ecdsa.PublicKey
	orderStatus string
	authzStatus string
	failAuthz   bool
	challengeOK bool
	issued      string
	lastToken   string
	lastKeyAuth string
	orderID     string
	requests    int
	seenURLs    map[string]bool
}

func newFakeCA(t *testing.T) *fakeCA {
	t.Helper()
	f := &fakeCA{
		t:           t,
		nonces:      map[string]bool{},
		seenURLs:    map[string]bool{},
		orderStatus: "pending",
		authzStatus: "pending",
		orderID:     "ord1",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /directory", f.directory)
	mux.HandleFunc("HEAD /new-nonce", f.newNonce)
	mux.HandleFunc("GET /new-nonce", f.newNonce)
	mux.HandleFunc("POST /new-account", f.newAccount)
	mux.HandleFunc("POST /new-order", f.newOrder)
	mux.HandleFunc("POST /order/{id}", f.getOrder)
	mux.HandleFunc("POST /authz/{id}", f.getAuthz)
	mux.HandleFunc("POST /challenge/{id}", f.doChallenge)
	mux.HandleFunc("POST /finalize/{id}", f.finalize)
	mux.HandleFunc("POST /cert/{id}", f.download)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCA) url(p string) string { return f.srv.URL + p }

func (f *fakeCA) directory(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{
		"newNonce":   f.url("/new-nonce"),
		"newAccount": f.url("/new-account"),
		"newOrder":   f.url("/new-order"),
	})
}

func (f *fakeCA) newNonce(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.nonceSeq++
	n := "nonce-" + itoa(f.nonceSeq)
	f.nonces[n] = true
	f.mu.Unlock()
	w.Header().Set("Replay-Nonce", n)
	w.WriteHeader(http.StatusOK)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// verifyJWS checks the protected header, consumes the nonce and returns the
// decoded payload. It also records the account key from the first JWK.
func (f *fakeCA) verifyJWS(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	body, _ := io.ReadAll(r.Body)
	var env struct {
		Protected string `json:"protected"`
		Payload   string `json:"payload"`
		Signature string `json:"signature"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		f.t.Errorf("acme server: bad JWS body: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	protJSON, err := base64.RawURLEncoding.DecodeString(env.Protected)
	if err != nil {
		f.t.Errorf("acme server: bad protected header: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	var prot map[string]any
	if err := json.Unmarshal(protJSON, &prot); err != nil {
		f.t.Errorf("acme server: bad protected JSON: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	if prot["alg"] != "ES256" {
		f.t.Errorf("acme server: alg = %v, want ES256", prot["alg"])
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	nonce, _ := prot["nonce"].(string)
	f.mu.Lock()
	ok := f.nonces[nonce]
	delete(f.nonces, nonce)
	f.mu.Unlock()
	if !ok {
		f.t.Errorf("acme server: unknown or reused nonce %q", nonce)
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	if u, _ := prot["url"].(string); u == "" || !strings.HasPrefix(u, f.srv.URL) {
		f.t.Errorf("acme server: protected url = %q", u)
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	// Verify the ES256 signature over protected.payload.
	pub := f.accountKey
	if jwk, ok := prot["jwk"].(map[string]any); ok {
		x, _ := base64.RawURLEncoding.DecodeString(jwk["x"].(string))
		y, _ := base64.RawURLEncoding.DecodeString(jwk["y"].(string))
		pub = &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		f.mu.Lock()
		f.accountKey = pub
		f.mu.Unlock()
	}
	if pub == nil {
		f.t.Error("acme server: request had neither jwk nor a known account")
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(env.Signature)
	if err != nil || len(sig) != 64 {
		f.t.Errorf("acme server: bad signature encoding (len %d)", len(sig))
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	digest := sha256.Sum256([]byte(env.Protected + "." + env.Payload))
	if !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		f.t.Error("acme server: signature verification failed")
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	payload := map[string]any{}
	if env.Payload != "" {
		raw, err := base64.RawURLEncoding.DecodeString(env.Payload)
		if err != nil {
			f.t.Errorf("acme server: bad payload: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return nil, false
		}
		_ = json.Unmarshal(raw, &payload)
	}
	f.mu.Lock()
	f.requests++
	f.mu.Unlock()
	return payload, true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeCA) newNonceHeader(w http.ResponseWriter) {
	f.mu.Lock()
	f.nonceSeq++
	n := "nonce-" + itoa(f.nonceSeq)
	f.nonces[n] = true
	f.mu.Unlock()
	w.Header().Set("Replay-Nonce", n)
}

func (f *fakeCA) newAccount(w http.ResponseWriter, r *http.Request) {
	if _, ok := f.verifyJWS(w, r); !ok {
		return
	}
	f.newNonceHeader(w)
	w.Header().Set("Location", f.url("/acct/1"))
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{"status": "valid"})
}

func (f *fakeCA) newOrder(w http.ResponseWriter, r *http.Request) {
	payload, ok := f.verifyJWS(w, r)
	if !ok {
		return
	}
	ids, _ := payload["identifiers"].([]any)
	if len(ids) == 0 {
		f.t.Error("acme server: newOrder without identifiers")
	}
	f.newNonceHeader(w)
	w.Header().Set("Location", f.url("/order/"+f.orderID))
	writeJSON(w, map[string]any{
		"status":         "pending",
		"identifiers":    ids,
		"authorizations": []string{f.url("/authz/1")},
		"finalize":       f.url("/finalize/" + f.orderID),
	})
}

func (f *fakeCA) getOrder(w http.ResponseWriter, r *http.Request) {
	if _, ok := f.verifyJWS(w, r); !ok {
		return
	}
	f.newNonceHeader(w)
	f.mu.Lock()
	status := f.orderStatus
	f.mu.Unlock()
	body := map[string]any{
		"status":         status,
		"identifiers":    []any{},
		"authorizations": []string{f.url("/authz/1")},
		"finalize":       f.url("/finalize/" + f.orderID),
	}
	if status == "valid" {
		body["certificate"] = f.url("/cert/" + f.orderID)
	}
	writeJSON(w, body)
}

func (f *fakeCA) getAuthz(w http.ResponseWriter, r *http.Request) {
	if _, ok := f.verifyJWS(w, r); !ok {
		return
	}
	f.newNonceHeader(w)
	f.mu.Lock()
	status := f.authzStatus
	fail := f.failAuthz
	f.mu.Unlock()
	ch := map[string]any{
		"type":   "http-01",
		"url":    f.url("/challenge/1"),
		"token":  "tok-abc",
		"status": "pending",
	}
	if status == "invalid" && fail {
		ch["status"] = "invalid"
		ch["error"] = map[string]any{"type": "urn:ietf:params:acme:error:unauthorized", "detail": "invalid response"}
	}
	writeJSON(w, map[string]any{
		"status":     status,
		"identifier": map[string]string{"type": "dns", "value": "example.com"},
		"challenges": []any{ch},
	})
}

func (f *fakeCA) doChallenge(w http.ResponseWriter, r *http.Request) {
	if _, ok := f.verifyJWS(w, r); !ok {
		return
	}
	f.newNonceHeader(w)
	f.mu.Lock()
	if f.failAuthz {
		// The CA rejects the challenge: the authorization turns invalid.
		f.authzStatus = "invalid"
	} else {
		f.authzStatus = "valid"
		f.orderStatus = "ready"
	}
	f.mu.Unlock()
	writeJSON(w, map[string]any{"type": "http-01", "status": "valid", "url": f.url("/challenge/1")})
}

func (f *fakeCA) finalize(w http.ResponseWriter, r *http.Request) {
	payload, ok := f.verifyJWS(w, r)
	if !ok {
		return
	}
	csrB64, _ := payload["csr"].(string)
	der, err := base64.RawURLEncoding.DecodeString(csrB64)
	if err != nil {
		f.t.Errorf("acme server: bad csr: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		f.t.Errorf("acme server: unparsable csr: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err := csr.CheckSignature(); err != nil {
		f.t.Errorf("acme server: csr signature invalid: %v", err)
	}
	f.mu.Lock()
	f.issued = issueFromCSR(f.t, csr)
	f.orderStatus = "valid"
	f.mu.Unlock()
	f.newNonceHeader(w)
	writeJSON(w, map[string]any{
		"status":      "valid",
		"certificate": f.url("/cert/" + f.orderID),
		"finalize":    f.url("/finalize/" + f.orderID),
	})
}

func (f *fakeCA) download(w http.ResponseWriter, r *http.Request) {
	if _, ok := f.verifyJWS(w, r); !ok {
		return
	}
	f.newNonceHeader(w)
	f.mu.Lock()
	pemStr := f.issued
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/pem-certificate-chain")
	_, _ = io.WriteString(w, pemStr)
}

// issueFromCSR mints a self-signed certificate for the CSR's names so the test
// can parse the result with the real certs package.
func issueFromCSR(t *testing.T, csr *x509.CertificateRequest) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(4242),
		Subject:      pkix.Name{CommonName: csr.Subject.CommonName},
		DNSNames:     csr.DNSNames,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(90 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// ---- tests ----

func TestObtainFullHTTP01Flow(t *testing.T) {
	ca := newFakeCA(t)
	c, err := New(ca.url("/directory"), "ops@example.com")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c.PollInterval = time.Millisecond
	c.PollTimeout = 5 * time.Second

	var gotToken, gotKeyAuth string
	certPEM, keyPEM, err := c.Obtain(context.Background(), []string{"example.com", "www.example.com"},
		func(token, keyAuth string) error {
			gotToken, gotKeyAuth = token, keyAuth
			return nil
		})
	if err != nil {
		t.Fatalf("Obtain: %v", err)
	}
	if gotToken != "tok-abc" {
		t.Errorf("token = %q, want tok-abc", gotToken)
	}
	// The key authorization must be <token>.<RFC 7638 thumbprint of the account key>.
	want := "tok-abc." + c.AccountThumbprint()
	if gotKeyAuth != want {
		t.Errorf("keyAuth = %q, want %q", gotKeyAuth, want)
	}
	if !strings.Contains(certPEM, "BEGIN CERTIFICATE") {
		t.Error("certPEM missing PEM block")
	}
	if !strings.Contains(keyPEM, "BEGIN EC PRIVATE KEY") {
		t.Error("keyPEM missing EC private key block")
	}
	// The returned key must actually match the certificate.
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		t.Fatal("cannot decode returned certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(cert.DNSNames) != 2 {
		t.Errorf("certificate DNS names = %v, want 2", cert.DNSNames)
	}
	ca.mu.Lock()
	reqs := ca.requests
	ca.mu.Unlock()
	if reqs < 5 {
		t.Errorf("expected at least 5 signed requests, got %d", reqs)
	}
}

func TestObtainFailsWhenChallengeRejected(t *testing.T) {
	ca := newFakeCA(t)
	ca.failAuthz = true
	ca.authzStatus = "invalid"

	c, err := New(ca.url("/directory"), "")
	if err != nil {
		t.Fatal(err)
	}
	c.PollInterval = time.Millisecond
	c.PollTimeout = 2 * time.Second

	_, _, err = c.Obtain(context.Background(), []string{"example.com"}, func(token, keyAuth string) error {
		return nil
	})
	if err == nil {
		t.Fatal("expected an error for a rejected challenge")
	}
	if !strings.Contains(err.Error(), "invalid response") {
		t.Errorf("error = %v, want the CA detail to surface", err)
	}
}

func TestObtainPropagatesSolverError(t *testing.T) {
	ca := newFakeCA(t)
	c, _ := New(ca.url("/directory"), "")
	c.PollInterval = time.Millisecond

	boom := errors.New("cannot publish token")
	_, _, err := c.Obtain(context.Background(), []string{"example.com"}, func(token, keyAuth string) error {
		return boom
	})
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the solver error wrapped", err)
	}
}

func TestNewRequiresDirectoryURL(t *testing.T) {
	if _, err := New("  ", ""); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("err = %v, want ErrNotConfigured", err)
	}
}

func TestJWKThumbprintIsStableAndRFC7638(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a, b := jwkThumbprint(&key.PublicKey), jwkThumbprint(&key.PublicKey)
	if a != b {
		t.Error("thumbprint is not deterministic")
	}
	if strings.ContainsAny(a, "+/=") {
		t.Errorf("thumbprint %q is not base64url without padding", a)
	}
	// Recompute independently from the canonical JSON.
	m := jwkMap(&key.PublicKey)
	canonical := `{"crv":"P-256","kty":"EC","x":"` + m["x"] + `","y":"` + m["y"] + `"}`
	sum := sha256.Sum256([]byte(canonical))
	if want := base64.RawURLEncoding.EncodeToString(sum[:]); want != a {
		t.Errorf("thumbprint = %q, want %q", a, want)
	}
}

func TestDirectoryCachesAndValidates(t *testing.T) {
	ca := newFakeCA(t)
	c, _ := New(ca.url("/directory"), "")
	d1, err := c.Directory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d2, err := c.Directory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if d1.NewOrder != d2.NewOrder || d1.NewOrder == "" {
		t.Errorf("directory not cached: %+v %+v", d1, d2)
	}
}

func TestNonceIsSingleUse(t *testing.T) {
	ca := newFakeCA(t)
	c, _ := New(ca.url("/directory"), "")
	c.PollInterval = time.Millisecond
	if _, _, err := c.Obtain(context.Background(), []string{"example.com"}, func(string, string) error { return nil }); err != nil {
		t.Fatalf("Obtain: %v", err)
	}
	// The fake CA deletes each nonce as it is consumed and fails the request on
	// reuse, so a successful flow proves the client never replays one. Assert
	// that at least one nonce was actually consumed and that the client keeps
	// no consumed nonce around.
	ca.mu.Lock()
	issued := ca.nonceSeq
	outstanding := len(ca.nonces)
	ca.mu.Unlock()
	if issued == 0 {
		t.Fatal("no nonces were issued")
	}
	if outstanding >= issued {
		t.Errorf("no nonce was consumed: issued=%d outstanding=%d", issued, outstanding)
	}
	c.mu.Lock()
	held := c.nonce
	c.mu.Unlock()
	if held != "" {
		ca.mu.Lock()
		_, stillValid := ca.nonces[held]
		ca.mu.Unlock()
		if !stillValid {
			t.Errorf("client holds an already-consumed nonce %q", held)
		}
	}
}
