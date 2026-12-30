package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/webserver"
)

// vhostResponse is the payload of GET /api/v1/domains/{id}/vhost.
type vhostResponse struct {
	DomainID    string               `json:"domain_id"`
	Domain      string               `json:"domain"`
	Server      webserver.Server     `json:"server"`
	Filename    string               `json:"filename"`
	Config      string               `json:"config"`
	Warnings    []string             `json:"warnings"`
	Validation  webserver.Validation `json:"validation"`
	GeneratedAt time.Time            `json:"generated_at"`
}

// vhostOptionsFromQuery builds render options from the domain record plus the
// optional query overrides. It never trusts the query for anything that is not
// re-validated inside the webserver package.
func vhostOptionsFromQuery(r *http.Request, d *domain.Domain) (webserver.Server, webserver.Options, error) {
	server, err := webserver.ParseServer(r.URL.Query().Get("server"))
	if err != nil {
		return "", webserver.Options{}, err
	}

	opts := webserver.Options{
		Domain:       d.Name,
		DocumentRoot: d.DocumentRoot,
		PHPVersion:   d.PHPVersion,
		SSL:          d.SSLEnabled,
		BodySize:     webserver.DefaultBodySize,
	}

	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("https")); raw != "" {
		switch strings.ToLower(raw) {
		case "1", "true", "yes", "on":
			opts.SSL = true
		case "0", "false", "no", "off":
			opts.SSL = false
		default:
			return "", webserver.Options{}, errors.New("invalid https parameter")
		}
	}
	if raw := strings.TrimSpace(q.Get("proxy")); raw != "" {
		opts.Proxy = raw
		// A proxied site has no PHP-FPM block; drop the PHP version so the
		// template picks the proxy branch cleanly.
		opts.PHPVersion = ""
	}
	if raw := strings.TrimSpace(q.Get("aliases")); raw != "" {
		aliases, err := webserver.ParseAliases(raw)
		if err != nil {
			return "", webserver.Options{}, err
		}
		opts.Aliases = aliases
	}
	if raw := strings.TrimSpace(q.Get("body_size")); raw != "" {
		opts.BodySize = raw
	}
	// Render() receives Options by value, so stamp the timestamp here.
	opts.GeneratedAt = time.Now().UTC()
	return server, opts, nil
}

func (s *Server) handleDomainVHost(w http.ResponseWriter, r *http.Request) {
	d, err := s.svc.GetDomain(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	server, opts, err := vhostOptionsFromQuery(r, d)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	rendered, err := webserver.Render(server, opts)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, vhostResponse{
		DomainID:    d.ID,
		Domain:      d.Name,
		Server:      rendered.Server,
		Filename:    rendered.Filename,
		Config:      rendered.Config,
		Warnings:    rendered.Warnings,
		Validation:  rendered.Validation,
		GeneratedAt: opts.GeneratedAt,
	})
}

// handleApplyDomainVHost installs and reloads a generated vhost. It is a no-op
// (409) unless OPSBAY_WEBSERVER_RELOAD_ENABLED=true.
func (s *Server) handleApplyDomainVHost(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	d, err := s.svc.GetDomain(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	server, opts, err := vhostOptionsFromQuery(r, d)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	rendered, err := webserver.Render(server, opts)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	res, err := s.web.Apply(r.Context(), rendered)
	switch {
	case errors.Is(err, webserver.ErrReloadDisabled):
		writeError(w, http.StatusConflict, "reload_disabled",
			"web server reload is disabled; set OPSBAY_WEBSERVER_RELOAD_ENABLED=true to enable it")
		return
	case errors.Is(err, webserver.ErrServerUnavailable):
		writeError(w, http.StatusPreconditionFailed, "server_unavailable", err.Error())
		return
	case errors.Is(err, webserver.ErrInvalidConfig):
		writeError(w, http.StatusUnprocessableEntity, "invalid_config", err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "apply_failed", err.Error())
		return
	}
	s.svc.RecordAudit(r.Context(), u.Username, "vhost.apply", d.Name+"/"+string(rendered.Server), clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"result": res, "filename": rendered.Filename})
}

func (s *Server) handleWebserverStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.web.Status())
}
