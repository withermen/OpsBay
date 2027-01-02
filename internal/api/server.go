// Package api wires the OpsBay HTTP surface: REST endpoints, auth middleware
// and static serving of the built React control panel.
package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/opsbay/opsbay/internal/config"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/files"
	"github.com/opsbay/opsbay/internal/service"
	"github.com/opsbay/opsbay/internal/sysagent"
	"github.com/opsbay/opsbay/internal/webserver"
)

// Server holds HTTP handlers and their dependencies.
type Server struct {
	cfg   config.Config
	svc   *service.Service
	agent *sysagent.Agent
	log   *slog.Logger
	webFS fs.FS
	hub   *metricsHub
	procs *sysagent.ProcessCollector
	web   *webserver.Manager
	files *files.Manager
}

// NewServer constructs the HTTP server, optionally loading the built frontend.
func NewServer(cfg config.Config, svc *service.Service, agent *sysagent.Agent, log *slog.Logger) *Server {
	s := &Server{
		cfg:   cfg,
		svc:   svc,
		agent: agent,
		log:   log,
		hub:   newMetricsHub(),
		procs: sysagent.NewProcessCollector(),
		web: webserver.NewManager(webserver.ManagerOptions{
			ReloadEnabled: cfg.WebServer.ReloadEnabled,
			NginxBin:      cfg.WebServer.NginxBin,
			CaddyBin:      cfg.WebServer.CaddyBin,
			NginxSitesDir: cfg.WebServer.NginxSitesDir,
			CaddySitesDir: cfg.WebServer.CaddySitesDir,
		}),
	}
	// The file manager is jailed to a dedicated root directory. A failure here
	// is not fatal: the panel keeps working, the file endpoints answer 503.
	if fm, err := files.New(files.Options{
		Root:           cfg.FilesRoot,
		MaxUploadBytes: cfg.FilesMaxUploadBytes,
	}); err != nil {
		log.Warn("file manager unavailable", "root", cfg.FilesRoot, "error", err)
	} else {
		s.files = fm
	}
	// Resolve the web root relative to the working directory.
	if cfg.WebDir != "" {
		if abs, err := filepath.Abs(cfg.WebDir); err == nil {
			if st, err := os.Stat(abs); err == nil && st.IsDir() {
				s.webFS = os.DirFS(abs)
			}
		}
	}
	return s
}

// Handler builds the fully-wired HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public endpoints
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)

	// Authenticated endpoints
	mux.HandleFunc("GET /api/v1/auth/me", s.requireAuth(s.handleMe))
	mux.HandleFunc("GET /api/v1/overview", s.requireAuth(s.handleOverview))
	mux.HandleFunc("GET /api/v1/metrics/current", s.requireAuth(s.handleMetricsCurrent))
	mux.HandleFunc("GET /api/v1/metrics/history", s.requireAuth(s.handleMetricsHistory))

	mux.HandleFunc("GET /api/v1/domains", s.requireAuth(s.handleListDomains))
	mux.HandleFunc("POST /api/v1/domains", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleCreateDomain))
	mux.HandleFunc("GET /api/v1/domains/{id}", s.requireAuth(s.handleGetDomain))
	mux.HandleFunc("PATCH /api/v1/domains/{id}", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleUpdateDomain))
	mux.HandleFunc("DELETE /api/v1/domains/{id}", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleDeleteDomain))

	mux.HandleFunc("GET /api/v1/audit", s.requireAuth(s.handleQueryAudit))

	// API keys (programmatic credentials)
	mux.HandleFunc("GET /api/v1/api-keys", s.requireAuth(s.handleListAPIKeys))
	mux.HandleFunc("POST /api/v1/api-keys", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleCreateAPIKey))
	mux.HandleFunc("DELETE /api/v1/api-keys/{id}", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleRevokeAPIKey))

	// Two-factor authentication (TOTP)
	mux.HandleFunc("GET /api/v1/auth/2fa", s.requireAuth(s.handleTOTPStatus))
	mux.HandleFunc("POST /api/v1/auth/2fa/setup", s.requireAuth(s.handleTOTPSetup))
	mux.HandleFunc("POST /api/v1/auth/2fa/enable", s.requireAuth(s.handleTOTPEnable))
	mux.HandleFunc("POST /api/v1/auth/2fa/disable", s.requireAuth(s.handleTOTPDisable))

	// Web server config generator (nginx / caddy vhost rendering + validation)
	mux.HandleFunc("GET /api/v1/domains/{id}/vhost", s.requireAuth(s.handleDomainVHost))
	mux.HandleFunc("POST /api/v1/domains/{id}/vhost/apply", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleApplyDomainVHost))
	mux.HandleFunc("GET /api/v1/webserver/status", s.requireAuth(s.handleWebserverStatus))

	// SSL/TLS certificate manager
	mux.HandleFunc("GET /api/v1/certificates", s.requireAuth(s.handleListCertificates))
	mux.HandleFunc("GET /api/v1/certificates/summary", s.requireAuth(s.handleCertificateSummary))
	mux.HandleFunc("POST /api/v1/certificates", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleImportCertificate))
	mux.HandleFunc("POST /api/v1/certificates/self-signed", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleIssueSelfSigned))
	// Certificate auto-renewal (scheduler history + manual sweep + toggle)
	mux.HandleFunc("GET /api/v1/certificates/renewals", s.requireAuth(s.handleListRenewals))
	mux.HandleFunc("POST /api/v1/certificates/renewals/run", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleRunRenewals))
	mux.HandleFunc("GET /api/v1/certificates/{id}", s.requireAuth(s.handleGetCertificate))
	mux.HandleFunc("POST /api/v1/certificates/{id}/renew", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleRenewCertificate))
	mux.HandleFunc("POST /api/v1/certificates/{id}/auto-renew", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleSetAutoRenew))
	mux.HandleFunc("POST /api/v1/certificates/{id}/challenge", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleCreateChallenge))
	mux.HandleFunc("DELETE /api/v1/certificates/{id}", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleDeleteCertificate))

	// Cron & scheduled tasks (job store, run history, manual run-now)
	mux.HandleFunc("GET /api/v1/cron/jobs", s.requireAuth(s.handleListCronJobs))
	mux.HandleFunc("POST /api/v1/cron/jobs", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleCreateCronJob))
	mux.HandleFunc("GET /api/v1/cron/jobs/{id}", s.requireAuth(s.handleGetCronJob))
	mux.HandleFunc("PATCH /api/v1/cron/jobs/{id}", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleUpdateCronJob))
	mux.HandleFunc("DELETE /api/v1/cron/jobs/{id}", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleDeleteCronJob))
	mux.HandleFunc("POST /api/v1/cron/jobs/{id}/run", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.handleRunCronJob))
	mux.HandleFunc("GET /api/v1/cron/runs", s.requireAuth(s.handleListCronRuns))
	mux.HandleFunc("GET /api/v1/cron/runs/{id}", s.requireAuth(s.handleGetCronRun))
	mux.HandleFunc("POST /api/v1/cron/validate", s.requireAuth(s.handleValidateCron))
	mux.HandleFunc("GET /api/v1/cron/summary", s.requireAuth(s.handleCronSummary))

	// File manager (root-jailed browser, editor, upload/download, archives)
	mux.HandleFunc("GET /api/v1/files", s.requireAuth(s.requireFiles(s.handleListFiles)))
	mux.HandleFunc("GET /api/v1/files/stat", s.requireAuth(s.requireFiles(s.handleFileStat)))
	mux.HandleFunc("GET /api/v1/files/content", s.requireAuth(s.requireFiles(s.handleFileContent)))
	mux.HandleFunc("GET /api/v1/files/download", s.requireAuth(s.requireFiles(s.handleFileDownload)))
	mux.HandleFunc("GET /api/v1/files/usage", s.requireAuth(s.requireFiles(s.handleFileUsage)))
	mux.HandleFunc("PUT /api/v1/files/content", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.requireFiles(s.handleWriteFile)))
	mux.HandleFunc("POST /api/v1/files/mkdir", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.requireFiles(s.handleFileMkdir)))
	mux.HandleFunc("POST /api/v1/files/rename", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.requireFiles(s.handleFileRename)))
	mux.HandleFunc("POST /api/v1/files/chmod", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.requireFiles(s.handleFileChmod)))
	mux.HandleFunc("POST /api/v1/files/upload", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.requireFiles(s.handleFileUpload)))
	mux.HandleFunc("POST /api/v1/files/compress", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.requireFiles(s.handleFileCompress)))
	mux.HandleFunc("POST /api/v1/files/extract", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.requireFiles(s.handleFileExtract)))
	mux.HandleFunc("DELETE /api/v1/files", s.requireRole(domain.RoleAdmin, domain.RoleOperator)(s.requireFiles(s.handleDeleteFile)))

	// Public ACME HTTP-01 challenge responder (must be reachable by the CA).
	mux.HandleFunc("GET /.well-known/acme-challenge/{token}", s.handleACMEChallenge)

	// Live telemetry WebSocket (authenticates via ?token=, header or cookie).
	mux.HandleFunc("GET /api/v1/ws/metrics", s.handleMetricsWS)

	// Process explorer
	mux.HandleFunc("GET /api/v1/processes", s.requireAuth(s.handleListProcesses))

	mux.HandleFunc("GET /api/v1/users", s.requireRole(domain.RoleAdmin)(s.handleListUsers))
	mux.HandleFunc("POST /api/v1/users", s.requireRole(domain.RoleAdmin)(s.handleCreateUser))

	// Unknown API routes -> JSON 404
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "unknown API endpoint")
	})

	// Frontend (SPA) + fallback
	mux.HandleFunc("/", s.handleFrontend)

	var h http.Handler = mux
	h = withCORS(h)
	h = withSecurityHeaders(h)
	h = withRequestLog(s.log, h)
	return h
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

type apiError struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiError{Error: errorBody{Code: code, Message: message}})
}

// writeDomainError maps domain/service errors onto HTTP responses.
func writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "resource not found")
	case errors.Is(err, domain.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "resource already exists")
	case errors.Is(err, domain.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, domain.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "operation not permitted")
	case errors.Is(err, service.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "unexpected server error")
	}
}

// decodeJSON reads a JSON body with a size cap. Unknown fields are rejected.
func decodeJSON(r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20) // 1 MiB
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

// ---- handlers: health ----

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"service":    "opsbay",
		"version":    s.cfg.Version,
		"storage":    s.svc.Store().Kind(),
		"ws_clients": s.hub.subscriberCount(),
		"time":       time.Now().UTC(),
	})
}

// ---- handlers: auth ----

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// TOTP is the optional 6-digit authenticator code (or a recovery code).
	TOTP string `json:"totp"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	res, err := s.svc.LoginWithTOTP(r.Context(), req.Username, req.Password, totpFromBody(req.TOTP), clientIP(r))
	if err != nil {
		if errors.Is(err, service.ErrTOTPRequired) {
			writeError(w, http.StatusUnauthorized, "totp_required", "two-factor authentication code required")
			return
		}
		if errors.Is(err, service.ErrInvalidTOTP) {
			writeError(w, http.StatusUnauthorized, "invalid_totp", "invalid or expired authentication code")
			return
		}
		writeDomainError(w, err)
		return
	}
	// Also set an HttpOnly cookie for browser convenience.
	http.SetCookie(w, &http.Cookie{
		Name:     "opsbay_session",
		Value:    res.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  res.ExpiresAt,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	raw := bearerToken(r)
	actor := "anonymous"
	if raw != "" {
		if u, _, err := s.svc.Authenticate(r.Context(), raw); err == nil {
			actor = u.Username
		}
		if err := s.svc.Logout(r.Context(), raw, actor, clientIP(r)); err != nil {
			writeDomainError(w, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "opsbay_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

// ---- handlers: telemetry ----

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	domains, err := s.svc.ListDomains(ctx)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	users, err := s.svc.ListUsers(ctx)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	audit, auditTotal, err := s.svc.ListAudit(ctx, 10)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	certSummary, err := s.svc.CertificateSummary(ctx)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	apiKeyCount, err := s.svc.CountAPIKeys(ctx)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host":    s.agent.HostInfo(),
		"metrics": s.agent.Sample(),
		"counts": map[string]int{
			"domains":      len(domains),
			"users":        len(users),
			"audit_events": auditTotal,
			"certificates": certSummary.Total,
			"api_keys":     apiKeyCount,
		},
		"certificates": certSummary,
		"recent_audit": audit,
	})
}

func (s *Server) handleMetricsCurrent(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.agent.Sample())
}

func (s *Server) handleMetricsHistory(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "points", 60, 1, 500)
	items, err := s.svc.Store().Metrics().List(r.Context(), limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// ---- handlers: domains ----

func (s *Server) handleListDomains(w http.ResponseWriter, r *http.Request) {
	items, err := s.svc.ListDomains(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

func (s *Server) handleGetDomain(w http.ResponseWriter, r *http.Request) {
	d, err := s.svc.GetDomain(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"domain": d})
}

func (s *Server) handleCreateDomain(w http.ResponseWriter, r *http.Request) {
	var in service.CreateDomainInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	d, err := s.svc.CreateDomain(r.Context(), in, u.Username, clientIP(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"domain": d})
}

func (s *Server) handleUpdateDomain(w http.ResponseWriter, r *http.Request) {
	var in service.UpdateDomainInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	d, err := s.svc.UpdateDomain(r.Context(), r.PathValue("id"), in, u.Username, clientIP(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"domain": d})
}

func (s *Server) handleDeleteDomain(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	if err := s.svc.DeleteDomain(r.Context(), r.PathValue("id"), u.Username, clientIP(r)); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- handlers: process explorer ----

func (s *Server) handleListProcesses(w http.ResponseWriter, r *http.Request) {
	q := sysagent.ProcessQuery{
		Limit: queryInt(r, "limit", 100, 1, 500),
		Sort:  r.URL.Query().Get("sort"),
		Q:     r.URL.Query().Get("q"),
		State: r.URL.Query().Get("state"),
	}
	items, total := s.procs.List(q)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": total,
		"host":  s.agent.HostInfo(),
	})
}

// ---- handlers: audit ----

// ---- handlers: users ----

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	items, err := s.svc.ListUsers(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var in service.CreateUserInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	created, err := s.svc.CreateUser(r.Context(), in, u.Username, clientIP(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": created})
}

// ---- frontend ----

// handleFrontend serves the built SPA, falling back to index.html for
// client-side routes. When no build is present it serves a minimal page.
func (s *Server) handleFrontend(w http.ResponseWriter, r *http.Request) {
	if s.webFS == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(fallbackHTML))
		return
	}
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+r.URL.Path)), "/")
	if clean == "" || clean == "." {
		clean = "index.html"
	}
	// Never serve hidden or traversal paths.
	if strings.Contains(clean, "..") {
		http.NotFound(w, r)
		return
	}
	f, err := s.webFS.Open(clean)
	if err == nil {
		st, statErr := f.Stat()
		_ = f.Close()
		if statErr == nil && !st.IsDir() {
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			http.ServeFile(w, r, filepath.Join(s.webRoot(), clean))
			return
		}
	}
	// SPA fallback
	index := filepath.Join(s.webRoot(), "index.html")
	if _, err := os.Stat(index); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, index)
}

func (s *Server) webRoot() string {
	abs, err := filepath.Abs(s.cfg.WebDir)
	if err != nil {
		return s.cfg.WebDir
	}
	return abs
}

const fallbackHTML = `<!doctype html><html lang="en"><head><meta charset="utf-8">
<title>OpsBay — Server Control Panel</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
<style>body{font-family:system-ui,sans-serif;background:#0b1220;color:#e5e7eb;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}
main{max-width:520px;padding:32px;border:1px solid #1f2937;border-radius:12px;background:#0f172a}
code{background:#1f2937;padding:2px 6px;border-radius:4px}</style></head>
<body><main><h1>OpsBay</h1><p>The control panel frontend has not been built yet.</p>
<p>Run <code>npm --prefix web install &amp;&amp; npm --prefix web run build</code> and restart the server.</p>
<p>API is live at <code>/api/v1</code> — try <code>GET /health</code>.</p></main></body></html>`

// queryInt parses an integer query parameter with clamping.
func queryInt(r *http.Request, key string, def, min, max int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return def
	}
	n := 0
	neg := false
	for i, c := range raw {
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
		if n > 1_000_000 {
			return def
		}
	}
	if neg {
		n = -n
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}
