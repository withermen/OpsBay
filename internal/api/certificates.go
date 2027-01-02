package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/opsbay/opsbay/internal/repository"
	"github.com/opsbay/opsbay/internal/service"
)

// handleListCertificates serves GET /api/v1/certificates.
func (s *Server) handleListCertificates(w http.ResponseWriter, r *http.Request) {
	filter := repository.CertificateFilter{
		Status:   strings.TrimSpace(r.URL.Query().Get("status")),
		DomainID: strings.TrimSpace(r.URL.Query().Get("domain_id")),
	}
	items, err := s.svc.ListCertificates(r.Context(), filter)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

// handleCertificateSummary serves GET /api/v1/certificates/summary.
func (s *Server) handleCertificateSummary(w http.ResponseWriter, r *http.Request) {
	sum, err := s.svc.CertificateSummary(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

// handleGetCertificate serves GET /api/v1/certificates/{id}.
func (s *Server) handleGetCertificate(w http.ResponseWriter, r *http.Request) {
	c, err := s.svc.GetCertificate(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"certificate": c})
}

// handleImportCertificate serves POST /api/v1/certificates.
func (s *Server) handleImportCertificate(w http.ResponseWriter, r *http.Request) {
	var in service.ImportCertificateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	c, err := s.svc.ImportCertificate(r.Context(), in, u.Username, clientIP(r))
	if err != nil {
		writeCertificateError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"certificate": c})
}

// handleIssueSelfSigned serves POST /api/v1/certificates/self-signed.
func (s *Server) handleIssueSelfSigned(w http.ResponseWriter, r *http.Request) {
	var in service.SelfSignedInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	c, err := s.svc.IssueSelfSigned(r.Context(), in, u.Username, clientIP(r))
	if err != nil {
		writeCertificateError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"certificate": c, "cert_pem": c.CertPEM})
}

// handleRenewCertificate serves POST /api/v1/certificates/{id}/renew.
func (s *Server) handleRenewCertificate(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	c, err := s.svc.RenewCertificateWithHooks(r.Context(), r.PathValue("id"), u.Username, clientIP(r), s.renewalHooks())
	if err != nil {
		writeCertificateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"certificate": c, "cert_pem": c.CertPEM})
}

// handleCreateChallenge serves POST /api/v1/certificates/{id}/challenge.
func (s *Server) handleCreateChallenge(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	ch, err := s.svc.CreateChallenge(r.Context(), r.PathValue("id"), u.Username, clientIP(r))
	if err != nil {
		writeCertificateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"certificate_id":    ch.CertificateID,
		"token":             ch.Token,
		"key_authorization": ch.KeyAuthorization,
		"path":              "/.well-known/acme-challenge/" + ch.Token,
		"expires_at":        ch.ExpiresAt,
	})
}

// handleDeleteCertificate serves DELETE /api/v1/certificates/{id}.
func (s *Server) handleDeleteCertificate(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	if err := s.svc.DeleteCertificate(r.Context(), r.PathValue("id"), u.Username, clientIP(r)); err != nil {
		writeCertificateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleACMEChallenge serves the public ACME HTTP-01 challenge endpoint:
// GET /.well-known/acme-challenge/{token} -> text/plain key authorization.
func (s *Server) handleACMEChallenge(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	keyAuth, ok := s.svc.LookupChallenge(token)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(keyAuth))
}

// writeCertificateError maps certificate-specific errors onto HTTP responses.
func writeCertificateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrRenewalFailed):
		writeError(w, http.StatusBadGateway, "renewal_failed", err.Error())
	case errors.Is(err, service.ErrCertificateNotRenewable):
		writeError(w, http.StatusBadRequest, "not_renewable",
			"this certificate source cannot be renewed automatically")
	case errors.Is(err, service.ErrUnprocessableCertificate):
		writeError(w, http.StatusUnprocessableEntity, "unprocessable_certificate", err.Error())
	case errors.Is(err, service.ErrRenewUnsupported):
		writeError(w, http.StatusConflict, "renew_unsupported",
			"only self-signed certificates can be renewed by OpsBay")
	case errors.Is(err, service.ErrACMENotConfigured):
		writeError(w, http.StatusConflict, "acme_not_configured",
			"ACME is not configured; register a challenge and complete validation with an external client")
	default:
		writeDomainError(w, err)
	}
}
