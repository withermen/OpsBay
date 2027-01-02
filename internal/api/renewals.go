package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
	"github.com/opsbay/opsbay/internal/service"
)

// handleListRenewals serves GET /api/v1/certificates/renewals.
func (s *Server) handleListRenewals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := repository.RenewalFilter{
		CertificateID: strings.TrimSpace(q.Get("certificate_id")),
		Outcome:       strings.TrimSpace(q.Get("outcome")),
		Limit:         queryInt(r, "limit", 50, 1, 500),
		Offset:        queryInt(r, "offset", 0, 0, 1_000_000),
	}
	items, total, err := s.svc.ListRenewals(r.Context(), filter)
	if err != nil {
		writeCertificateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  filter.Limit,
		"offset": filter.Offset,
	})
}

type runRenewalsRequest struct {
	WindowDays int `json:"window_days"`
}

// handleRunRenewals serves POST /api/v1/certificates/renewals/run.
func (s *Server) handleRunRenewals(w http.ResponseWriter, r *http.Request) {
	var req runRenewalsRequest
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
			return
		}
	}
	u := userFrom(r.Context())
	sum, err := s.svc.RunRenewals(r.Context(), req.WindowDays, domain.RenewalTriggerManual,
		u.Username, clientIP(r), s.renewalHooks())
	if err != nil {
		writeCertificateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

type autoRenewRequest struct {
	Enabled bool `json:"enabled"`
}

// handleSetAutoRenew serves POST /api/v1/certificates/{id}/auto-renew.
func (s *Server) handleSetAutoRenew(w http.ResponseWriter, r *http.Request) {
	var req autoRenewRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	c, err := s.svc.SetAutoRenew(r.Context(), r.PathValue("id"), req.Enabled, u.Username, clientIP(r))
	if err != nil {
		writeCertificateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"certificate": c})
}

// renewalHooks wires the ACME HTTP-01 challenge responder into the renewal
// flow: tokens are published on the public /.well-known/acme-challenge/
// endpoint for the duration of the order and removed afterwards.
func (s *Server) renewalHooks() service.RenewalHooks {
	return service.RenewalHooks{
		Provision: func(token, keyAuth string) error {
			s.svc.RegisterACMEChallenge(token, keyAuth, "")
			return nil
		},
		Release: func(token string) {
			s.svc.ReleaseACMEChallenge(token)
		},
	}
}

// writeRenewalError maps renewal-specific errors onto HTTP responses.
func writeRenewalError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrCertificateNotRenewable):
		writeError(w, http.StatusBadRequest, "not_renewable",
			"this certificate source cannot be renewed automatically")
	case errors.Is(err, service.ErrACMEUnavailable):
		writeError(w, http.StatusConflict, "acme_not_configured",
			"ACME is not configured; set OPSBAY_ACME_DIRECTORY_URL to renew ACME certificates")
	case errors.Is(err, service.ErrRenewalFailed):
		writeError(w, http.StatusBadGateway, "renewal_failed", err.Error())
	default:
		writeCertificateError(w, err)
	}
}
