package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
	"github.com/opsbay/opsbay/internal/service"
)

// handleListCronJobs serves GET /api/v1/cron/jobs.
func (s *Server) handleListCronJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.svc.ListCronJobs(r.Context())
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": jobs, "total": len(jobs)})
}

// handleCreateCronJob serves POST /api/v1/cron/jobs.
func (s *Server) handleCreateCronJob(w http.ResponseWriter, r *http.Request) {
	var req service.CronJobInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	job, err := s.svc.CreateCronJob(r.Context(), req, u.Username, clientIP(r))
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"job": job})
}

// handleGetCronJob serves GET /api/v1/cron/jobs/{id}.
func (s *Server) handleGetCronJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.svc.GetCronJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// handleUpdateCronJob serves PATCH /api/v1/cron/jobs/{id}.
func (s *Server) handleUpdateCronJob(w http.ResponseWriter, r *http.Request) {
	var req service.CronJobInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	u := userFrom(r.Context())
	job, err := s.svc.UpdateCronJob(r.Context(), r.PathValue("id"), req, u.Username, clientIP(r))
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// handleDeleteCronJob serves DELETE /api/v1/cron/jobs/{id}.
func (s *Server) handleDeleteCronJob(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	if err := s.svc.DeleteCronJob(r.Context(), r.PathValue("id"), u.Username, clientIP(r)); err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleRunCronJob serves POST /api/v1/cron/jobs/{id}/run.
func (s *Server) handleRunCronJob(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	run, err := s.svc.RunCronJob(r.Context(), r.PathValue("id"), u.Username, clientIP(r))
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}

// handleListCronRuns serves GET /api/v1/cron/runs.
func (s *Server) handleListCronRuns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := repository.CronRunFilter{
		JobID:  strings.TrimSpace(q.Get("job_id")),
		Status: strings.TrimSpace(q.Get("status")),
		Limit:  queryInt(r, "limit", 50, 1, 500),
		Offset: queryInt(r, "offset", 0, 0, 1_000_000),
	}
	items, total, err := s.svc.ListCronRuns(r.Context(), filter)
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  filter.Limit,
		"offset": filter.Offset,
	})
}

// handleGetCronRun serves GET /api/v1/cron/runs/{id}.
func (s *Server) handleGetCronRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.svc.GetCronRun(r.Context(), r.PathValue("id"))
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}

type validateCronRequest struct {
	Schedule string `json:"schedule"`
}

// handleValidateCron serves POST /api/v1/cron/validate.
func (s *Server) handleValidateCron(w http.ResponseWriter, r *http.Request) {
	var req validateCronRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	writeJSON(w, http.StatusOK, s.svc.ValidateCronSchedule(req.Schedule))
}

// handleCronSummary serves GET /api/v1/cron/summary.
func (s *Server) handleCronSummary(w http.ResponseWriter, r *http.Request) {
	sum, err := s.svc.CronSummary(r.Context())
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

// writeCronError maps cron-specific errors onto HTTP responses.
func writeCronError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrCronInvalidSchedule):
		writeError(w, http.StatusBadRequest, "invalid_schedule", err.Error())
	case errors.Is(err, service.ErrCronExecDisabled):
		writeError(w, http.StatusConflict, "cron_exec_disabled",
			"cron execution is disabled; set OPSBAY_CRON_EXEC_ENABLED=true to run jobs")
	case errors.Is(err, service.ErrCronJobRunning):
		writeError(w, http.StatusConflict, "job_running", "this job is already running")
	case errors.Is(err, domain.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	default:
		writeDomainError(w, err)
	}
}
