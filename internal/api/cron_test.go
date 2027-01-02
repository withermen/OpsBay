package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/service"
)

// apiFakeExecutor is a canned CronExecutor for API-level tests.
type apiFakeExecutor struct {
	stdout   string
	stderr   string
	exitCode int
	timeout  bool
	calls    int
}

func (f *apiFakeExecutor) Run(_ context.Context, _ *domain.CronJob, _ time.Duration) (service.CronExecution, error) {
	f.calls++
	return service.CronExecution{
		Stdout:   f.stdout,
		Stderr:   f.stderr,
		ExitCode: f.exitCode,
		TimedOut: f.timeout,
	}, nil
}

type cronJobEnvelope struct {
	Job domain.CronJob `json:"job"`
}

type cronRunEnvelope struct {
	Run domain.CronRun `json:"run"`
}

type cronJobList struct {
	Items []domain.CronJob `json:"items"`
	Total int              `json:"total"`
}

type cronRunList struct {
	Items  []domain.CronRun `json:"items"`
	Total  int              `json:"total"`
	Limit  int              `json:"limit"`
	Offset int              `json:"offset"`
}

// newCronEnv builds a test env with cron execution enabled and a fake runner.
func newCronEnv(t *testing.T) (*testEnv, *apiFakeExecutor) {
	t.Helper()
	env := newTestEnv(t)
	ex := &apiFakeExecutor{stdout: "done\n"}
	env.svc.SetCronExecutor(ex)
	env.svc.SetCronExecEnabled(true)
	return env, ex
}

func TestCronEndpointsRequireAuth(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/cron/jobs"},
		{http.MethodPost, "/api/v1/cron/jobs"},
		{http.MethodGet, "/api/v1/cron/jobs/cj_x"},
		{http.MethodPatch, "/api/v1/cron/jobs/cj_x"},
		{http.MethodDelete, "/api/v1/cron/jobs/cj_x"},
		{http.MethodPost, "/api/v1/cron/jobs/cj_x/run"},
		{http.MethodGet, "/api/v1/cron/runs"},
		{http.MethodGet, "/api/v1/cron/runs/cr_x"},
		{http.MethodPost, "/api/v1/cron/validate"},
		{http.MethodGet, "/api/v1/cron/summary"},
	}
	for _, tc := range cases {
		rec := env.do(t, tc.method, tc.path, "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s status = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
}

func TestCronJobsEmptyList(t *testing.T) {
	env, _ := newCronEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/cron/jobs", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out cronJobList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 0 || len(out.Items) != 0 {
		t.Errorf("expected an empty job list, got %+v", out)
	}
}

func TestCronJobCreateUpdateDeleteLifecycle(t *testing.T) {
	env, _ := newCronEnv(t)

	rec := env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, map[string]any{
		"name":            "nightly backup",
		"schedule":        "0 3 * * *",
		"command":         "echo backup",
		"description":     "dumps the database",
		"timeout_seconds": 120,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created cronJobEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	job := created.Job
	if job.ID == "" || job.Name != "nightly backup" || job.TimeoutSeconds != 120 {
		t.Fatalf("unexpected job: %+v", job)
	}
	if job.NextRunAt == nil {
		t.Error("expected next_run_at on an enabled job")
	}

	// GET one
	rec = env.do(t, http.MethodGet, "/api/v1/cron/jobs/"+job.ID, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d", rec.Code)
	}

	// PATCH: disable
	rec = env.do(t, http.MethodPatch, "/api/v1/cron/jobs/"+job.ID, env.admin, map[string]any{"enabled": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d body=%s", rec.Code, rec.Body.String())
	}
	var patched cronJobEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatal(err)
	}
	if patched.Job.Enabled || patched.Job.NextRunAt != nil {
		t.Errorf("disabled job should have no next run: %+v", patched.Job)
	}
	if patched.Job.Command != "echo backup" {
		t.Errorf("command should be untouched, got %q", patched.Job.Command)
	}

	// DELETE
	rec = env.do(t, http.MethodDelete, "/api/v1/cron/jobs/"+job.ID, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.do(t, http.MethodGet, "/api/v1/cron/jobs/"+job.ID, env.admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("get after delete = %d, want 404", rec.Code)
	}
}

func TestCronJobCreateRejectsBadInput(t *testing.T) {
	env, _ := newCronEnv(t)
	cases := []struct {
		name string
		body map[string]any
		code int
	}{
		{"bad schedule", map[string]any{"name": "a", "schedule": "99 * * * *", "command": "true"}, http.StatusBadRequest},
		{"missing command", map[string]any{"name": "b", "schedule": "* * * * *"}, http.StatusBadRequest},
		{"missing name", map[string]any{"schedule": "* * * * *", "command": "true"}, http.StatusBadRequest},
		{"unknown field", map[string]any{"name": "c", "schedule": "* * * * *", "command": "true", "bogus": 1}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		rec := env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, tc.body)
		if rec.Code != tc.code {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, rec.Code, tc.code, rec.Body.String())
		}
	}
}

func TestCronJobDuplicateNameConflict(t *testing.T) {
	env, _ := newCronEnv(t)
	body := map[string]any{"name": "same", "schedule": "* * * * *", "command": "true"}
	if rec := env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, body); rec.Code != http.StatusCreated {
		t.Fatalf("first create = %d", rec.Code)
	}
	rec := env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, body)
	if rec.Code != http.StatusConflict {
		t.Errorf("duplicate status = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
}

func TestCronRunNowAndHistory(t *testing.T) {
	env, ex := newCronEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, map[string]any{
		"name": "runner", "schedule": "* * * * *", "command": "echo hi",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var created cronJobEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	rec = env.do(t, http.MethodPost, "/api/v1/cron/jobs/"+created.Job.ID+"/run", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("run status = %d body=%s", rec.Code, rec.Body.String())
	}
	var runEnv cronRunEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &runEnv); err != nil {
		t.Fatal(err)
	}
	if runEnv.Run.Status != domain.CronStatusSuccess || runEnv.Run.Stdout != "done\n" {
		t.Errorf("unexpected run: %+v", runEnv.Run)
	}
	if runEnv.Run.Trigger != domain.CronTriggerManual || runEnv.Run.Actor != "admin" {
		t.Errorf("trigger/actor = %q/%q", runEnv.Run.Trigger, runEnv.Run.Actor)
	}
	if ex.calls != 1 {
		t.Errorf("executor called %d times, want 1", ex.calls)
	}

	// History lists the run.
	rec = env.do(t, http.MethodGet, "/api/v1/cron/runs?limit=10", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("runs status = %d", rec.Code)
	}
	var list cronRunList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != runEnv.Run.ID {
		t.Errorf("history = %+v", list)
	}
	if list.Limit != 10 {
		t.Errorf("limit = %d, want 10", list.Limit)
	}

	// GET one run.
	rec = env.do(t, http.MethodGet, "/api/v1/cron/runs/"+runEnv.Run.ID, env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get run status = %d", rec.Code)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/cron/runs/cr_missing", env.admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing run status = %d, want 404", rec.Code)
	}

	// The job's counters were updated.
	rec = env.do(t, http.MethodGet, "/api/v1/cron/jobs/"+created.Job.ID, env.admin, nil)
	var after cronJobEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &after)
	if after.Job.RunCount != 1 || after.Job.LastStatus != domain.CronStatusSuccess {
		t.Errorf("counters not updated: %+v", after.Job)
	}
}

func TestCronRunFailureStatus(t *testing.T) {
	env, ex := newCronEnv(t)
	ex.exitCode = 7
	ex.stderr = "kaboom\n"
	rec := env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, map[string]any{
		"name": "failing", "schedule": "* * * * *", "command": "false",
	})
	var created cronJobEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	rec = env.do(t, http.MethodPost, "/api/v1/cron/jobs/"+created.Job.ID+"/run", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("run status = %d", rec.Code)
	}
	var runEnv cronRunEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &runEnv)
	if runEnv.Run.Status != domain.CronStatusFailed || runEnv.Run.ExitCode != 7 {
		t.Errorf("unexpected run: %+v", runEnv.Run)
	}
	if !strings.Contains(runEnv.Run.Stderr, "kaboom") {
		t.Errorf("stderr = %q", runEnv.Run.Stderr)
	}
}

func TestCronRunWhenExecutionDisabled(t *testing.T) {
	env, _ := newCronEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, map[string]any{
		"name": "blocked", "schedule": "* * * * *", "command": "true",
	})
	var created cronJobEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	env.svc.SetCronExecEnabled(false)
	rec = env.do(t, http.MethodPost, "/api/v1/cron/jobs/"+created.Job.ID+"/run", env.admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "cron_exec_disabled") {
		t.Errorf("expected cron_exec_disabled error code, got %s", rec.Body.String())
	}
}

func TestCronValidateEndpoint(t *testing.T) {
	env, _ := newCronEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/cron/validate", env.admin, map[string]any{"schedule": "*/30 * * * *"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var ok struct {
		Valid      bool     `json:"valid"`
		Normalized string   `json:"normalized"`
		Error      string   `json:"error"`
		NextRuns   []string `json:"next_runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ok); err != nil {
		t.Fatal(err)
	}
	if !ok.Valid || ok.Normalized != "0,30 * * * *" || len(ok.NextRuns) != 5 || ok.Error != "" {
		t.Errorf("unexpected validate response: %+v", ok)
	}

	rec = env.do(t, http.MethodPost, "/api/v1/cron/validate", env.admin, map[string]any{"schedule": "bogus"})
	if rec.Code != http.StatusOK {
		t.Fatalf("invalid schedule status = %d, want 200", rec.Code)
	}
	var bad struct {
		Valid    bool     `json:"valid"`
		Error    string   `json:"error"`
		NextRuns []string `json:"next_runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bad); err != nil {
		t.Fatal(err)
	}
	if bad.Valid || bad.Error == "" {
		t.Errorf("expected an invalid result, got %+v", bad)
	}
	if bad.NextRuns == nil {
		t.Error("next_runs should be an empty array, not null")
	}
}

func TestCronSummaryEndpoint(t *testing.T) {
	env, _ := newCronEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/cron/summary", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var sum domain.CronSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.TotalJobs != 0 || sum.NextRunAt != nil {
		t.Errorf("expected an empty summary, got %+v", sum)
	}

	env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, map[string]any{
		"name": "one", "schedule": "0 3 * * *", "command": "true",
	})
	rec = env.do(t, http.MethodGet, "/api/v1/cron/summary", env.admin, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.TotalJobs != 1 || sum.EnabledJobs != 1 || sum.NextRunAt == nil {
		t.Errorf("unexpected summary: %+v", sum)
	}
}

func TestCronViewerIsReadOnly(t *testing.T) {
	env, _ := newCronEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, map[string]any{
		"name": "seeded", "schedule": "* * * * *", "command": "true",
	})
	var created cronJobEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	viewer := env.createUserAndLogin(t, "cronviewer", domain.RoleViewer)

	// Reads are allowed.
	if rec := env.do(t, http.MethodGet, "/api/v1/cron/jobs", viewer, nil); rec.Code != http.StatusOK {
		t.Errorf("viewer list = %d, want 200", rec.Code)
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/cron/runs", viewer, nil); rec.Code != http.StatusOK {
		t.Errorf("viewer runs = %d, want 200", rec.Code)
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/cron/summary", viewer, nil); rec.Code != http.StatusOK {
		t.Errorf("viewer summary = %d, want 200", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/cron/validate", viewer, map[string]any{"schedule": "* * * * *"}); rec.Code != http.StatusOK {
		t.Errorf("viewer validate = %d, want 200", rec.Code)
	}

	// Mutations are forbidden.
	mutations := []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/v1/cron/jobs", map[string]any{"name": "x", "schedule": "* * * * *", "command": "true"}},
		{http.MethodPatch, "/api/v1/cron/jobs/" + created.Job.ID, map[string]any{"enabled": false}},
		{http.MethodDelete, "/api/v1/cron/jobs/" + created.Job.ID, nil},
		{http.MethodPost, "/api/v1/cron/jobs/" + created.Job.ID + "/run", nil},
	}
	for _, m := range mutations {
		rec := env.do(t, m.method, m.path, viewer, m.body)
		if rec.Code != http.StatusForbidden {
			t.Errorf("viewer %s %s = %d, want 403", m.method, m.path, rec.Code)
		}
	}
}

func TestCronOperatorCanRunJobs(t *testing.T) {
	env, _ := newCronEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/cron/jobs", env.admin, map[string]any{
		"name": "op", "schedule": "* * * * *", "command": "true",
	})
	var created cronJobEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	op := env.createUserAndLogin(t, "cronop", domain.RoleOperator)
	rec = env.do(t, http.MethodPost, "/api/v1/cron/jobs/"+created.Job.ID+"/run", op, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator run = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var runEnv cronRunEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &runEnv)
	if runEnv.Run.Actor != "cronop" {
		t.Errorf("actor = %q, want cronop", runEnv.Run.Actor)
	}
}

func TestCronRunsBadStatusFilter(t *testing.T) {
	env, _ := newCronEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/cron/runs?status=nonsense", env.admin, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
}
