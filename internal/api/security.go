package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
	"github.com/opsbay/opsbay/internal/service"
)

// ---- handlers: API keys ----

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	items, err := s.svc.ListAPIKeys(r.Context(), userFrom(r.Context()))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	var in service.CreateAPIKeyInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	created, err := s.svc.CreateAPIKey(r.Context(), u, in, clientIP(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	if err := s.svc.RevokeAPIKey(r.Context(), u, r.PathValue("id"), clientIP(r)); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- handlers: two-factor authentication ----

func (s *Server) handleTOTPStatus(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	status, err := s.svc.TOTPStatusFor(r.Context(), u.ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	setup, err := s.svc.TOTPSetup(r.Context(), u.ID, u.Username, clientIP(r))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, setup)
}

type totpEnableRequest struct {
	Code string `json:"code"`
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	var req totpEnableRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	res, err := s.svc.TOTPEnable(r.Context(), u.ID, req.Code, u.Username, clientIP(r))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"recovery_codes": res.RecoveryCodes,
	})
}

type totpDisableRequest struct {
	Password string `json:"password"`
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	var req totpDisableRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	if err := s.svc.TOTPDisable(r.Context(), u.ID, req.Password, u.Username, clientIP(r)); err != nil {
		writeSecurityError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// writeSecurityError maps two-factor authentication errors onto HTTP codes.
func writeSecurityError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrTOTPRequired):
		writeError(w, http.StatusUnauthorized, "totp_required", "two-factor authentication code required")
	case errors.Is(err, service.ErrInvalidTOTP):
		writeError(w, http.StatusBadRequest, "invalid_code", "invalid or expired authentication code")
	case errors.Is(err, service.ErrTOTPNotSetup):
		writeError(w, http.StatusConflict, "totp_not_setup", "start two-factor setup before enabling it")
	case errors.Is(err, service.ErrTOTPAlreadyEnabled):
		writeError(w, http.StatusConflict, "totp_already_enabled", "two-factor authentication is already enabled")
	case errors.Is(err, service.ErrInvalidPassword):
		writeError(w, http.StatusBadRequest, "invalid_password", "password is incorrect")
	default:
		writeDomainError(w, err)
	}
}

// ---- handlers: audit (filtered + paginated) ----

func (s *Server) handleQueryAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := repository.AuditFilter{
		Actor:  q.Get("actor"),
		Action: q.Get("action"),
		Q:      q.Get("q"),
		Limit:  queryInt(r, "limit", 50, 1, 500),
		Offset: queryInt(r, "offset", 0, 0, 1_000_000),
	}
	items, total, err := s.svc.QueryAudit(r.Context(), filter)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  filter.Limit,
		"offset": filter.Offset,
	})
}

// ---- login with optional second factor ----

// totpFromBody extracts the optional second factor from a login payload.
func totpFromBody(raw string) string {
	return strings.TrimSpace(raw)
}

var _ = strconv.Itoa
var _ = domain.RoleAdmin
