package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/opsbay/opsbay/internal/auth"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
)

// fakeCronExecutor records invocations and returns canned results.
type fakeCronExecutor struct {
	calls   []string
	result  CronExecution
	err     error
	blockOn chan struct{}
}

func (f *fakeCronExecutor) Run(ctx context.Context, job *domain.CronJob, timeout time.Duration) (CronExecution, error) {
	f.calls = append(f.calls, job.Name)
	if f.blockOn != nil {
		<-f.blockOn
	}
	return f.result, f.err
}

func newCronService(t *testing.T) (*Service, *fakeCronExecutor) {
	t.Helper()
	store := repository.NewMemoryStore()
	svc := New(store, auth.NewTokenIssuer("test-secret", time.Hour))
	ex := &fakeCronExecutor{result: CronExecution{Stdout: "hello\n", ExitCode: 0}}
	svc.SetCronExecutor(ex)
	svc.SetCronExecEnabled(true)
	return svc, ex
}

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
func boolPtr(b bool) *bool    { return &b }

func TestCreateCronJobNormalizesSchedule(t *testing.T) {
	svc, _ := newCronService(t)
	job, err := svc.CreateCronJob(context.Background(), CronJobInput{
		Name:     strPtr("  Nightly backup  "),
		Schedule: strPtr("*/5 * * * *"),
		Command:  strPtr("echo hi"),
	}, "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	if job.Name != "Nightly backup" {
		t.Errorf("name = %q, want trimmed", job.Name)
	}
	if job.Schedule != "0,5,10,15,20,25,30,35,40,45,50,55 * * * *" {
		t.Errorf("schedule not normalized: %q", job.Schedule)
	}
	if job.TimeoutSeconds != domain.CronDefaultTimeoutSeconds {
		t.Errorf("timeout = %d, want default %d", job.TimeoutSeconds, domain.CronDefaultTimeoutSeconds)
	}
	if !job.Enabled {
		t.Error("new jobs should default to enabled")
	}
	if job.NextRunAt == nil {
		t.Error("expected a NextRunAt for an enabled job")
	}
	if job.ID == "" || job.CreatedBy != "admin" {
		t.Errorf("unexpected identity fields: %+v", job)
	}
}

func TestCreateCronJobValidation(t *testing.T) {
	svc, _ := newCronService(t)
	cases := []struct {
		name string
		in   CronJobInput
	}{
		{"missing name", CronJobInput{Schedule: strPtr("* * * * *"), Command: strPtr("true")}},
		{"missing command", CronJobInput{Name: strPtr("j"), Schedule: strPtr("* * * * *")}},
		{"missing schedule", CronJobInput{Name: strPtr("j"), Command: strPtr("true")}},
		{"bad schedule", CronJobInput{Name: strPtr("j"), Schedule: strPtr("99 * * * *"), Command: strPtr("true")}},
		{"impossible schedule", CronJobInput{Name: strPtr("j"), Schedule: strPtr("0 0 31 2 *"), Command: strPtr("true")}},
		{"timeout too big", CronJobInput{Name: strPtr("j"), Schedule: strPtr("* * * * *"), Command: strPtr("true"), TimeoutSeconds: intPtr(99999)}},
	}
	for _, tc := range cases {
		if _, err := svc.CreateCronJob(context.Background(), tc.in, "admin", ""); err == nil {
			t.Errorf("%s: expected an error", tc.name)
		}
	}
}

func TestCreateCronJobDuplicateName(t *testing.T) {
	svc, _ := newCronService(t)
	in := CronJobInput{Name: strPtr("dup"), Schedule: strPtr("* * * * *"), Command: strPtr("true")}
	if _, err := svc.CreateCronJob(context.Background(), in, "admin", ""); err != nil {
		t.Fatalf("first create: %v", err)
	}
	_, err := svc.CreateCronJob(context.Background(), in, "admin", "")
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
}

func TestUpdateCronJobPartialAndAudit(t *testing.T) {
	svc, _ := newCronService(t)
	ctx := context.Background()
	job, err := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("job"), Schedule: strPtr("0 3 * * *"), Command: strPtr("echo one"),
	}, "admin", "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	updated, err := svc.UpdateCronJob(ctx, job.ID, CronJobInput{Command: strPtr("echo two")}, "admin", "")
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Command != "echo two" {
		t.Errorf("command = %q", updated.Command)
	}
	if updated.Schedule != "0 3 * * *" || updated.Name != "job" {
		t.Errorf("untouched fields changed: %+v", updated)
	}
	disabled, err := svc.UpdateCronJob(ctx, job.ID, CronJobInput{Enabled: boolPtr(false)}, "admin", "")
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if disabled.Enabled || disabled.NextRunAt != nil {
		t.Errorf("disabled job should have no next run: %+v", disabled)
	}
	events, _, err := svc.QueryAudit(ctx, repository.AuditFilter{Action: "cron."})
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	actions := map[string]bool{}
	for _, e := range events {
		actions[e.Action] = true
	}
	for _, want := range []string{"cron.job.create", "cron.job.update", "cron.job.disable"} {
		if !actions[want] {
			t.Errorf("missing audit action %q (have %v)", want, actions)
		}
	}
}

func TestUpdateCronJobNotFound(t *testing.T) {
	svc, _ := newCronService(t)
	_, err := svc.UpdateCronJob(context.Background(), "cj_missing", CronJobInput{Name: strPtr("x")}, "admin", "")
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestDeleteCronJobCascadesRuns(t *testing.T) {
	svc, _ := newCronService(t)
	ctx := context.Background()
	job, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("job"), Schedule: strPtr("* * * * *"), Command: strPtr("true"),
	}, "admin", "")
	if _, err := svc.RunCronJob(ctx, job.ID, "admin", ""); err != nil {
		t.Fatalf("run: %v", err)
	}
	if err := svc.DeleteCronJob(ctx, job.ID, "admin", ""); err != nil {
		t.Fatalf("delete: %v", err)
	}
	_, total, err := svc.ListCronRuns(ctx, repository.CronRunFilter{JobID: job.ID})
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if total != 0 {
		t.Errorf("expected run history to be deleted, got %d rows", total)
	}
	if err := svc.DeleteCronJob(ctx, job.ID, "admin", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("second delete should 404, got %v", err)
	}
}

func TestRunCronJobSuccessRecordsRunAndCounters(t *testing.T) {
	svc, ex := newCronService(t)
	ctx := context.Background()
	job, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("job"), Schedule: strPtr("* * * * *"), Command: strPtr("echo hi"),
	}, "admin", "")
	run, err := svc.RunCronJob(ctx, job.ID, "admin", "10.0.0.1")
	if err != nil {
		t.Fatalf("RunCronJob: %v", err)
	}
	if run.Status != domain.CronStatusSuccess || run.ExitCode != 0 {
		t.Errorf("unexpected run status: %+v", run)
	}
	if run.Stdout != "hello\n" {
		t.Errorf("stdout = %q", run.Stdout)
	}
	if run.Trigger != domain.CronTriggerManual || run.Actor != "admin" {
		t.Errorf("trigger/actor = %q/%q", run.Trigger, run.Actor)
	}
	if len(ex.calls) != 1 {
		t.Errorf("executor called %d times, want 1", len(ex.calls))
	}
	refreshed, _ := svc.GetCronJob(ctx, job.ID)
	if refreshed.RunCount != 1 || refreshed.FailCount != 0 {
		t.Errorf("counters = %d/%d", refreshed.RunCount, refreshed.FailCount)
	}
	if refreshed.LastStatus != domain.CronStatusSuccess || refreshed.LastRunAt == nil {
		t.Errorf("last run state not recorded: %+v", refreshed)
	}
}

func TestRunCronJobNonZeroExitIsFailure(t *testing.T) {
	svc, ex := newCronService(t)
	ex.result = CronExecution{Stderr: "boom\n", ExitCode: 2}
	ctx := context.Background()
	job, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("job"), Schedule: strPtr("* * * * *"), Command: strPtr("false"),
	}, "admin", "")
	run, err := svc.RunCronJob(ctx, job.ID, "admin", "")
	if err != nil {
		t.Fatalf("RunCronJob: %v", err)
	}
	if run.Status != domain.CronStatusFailed || run.ExitCode != 2 {
		t.Errorf("unexpected run: %+v", run)
	}
	refreshed, _ := svc.GetCronJob(ctx, job.ID)
	if refreshed.FailCount != 1 {
		t.Errorf("fail_count = %d, want 1", refreshed.FailCount)
	}
}

func TestRunCronJobTimeoutStatus(t *testing.T) {
	svc, ex := newCronService(t)
	ex.result = CronExecution{ExitCode: -1, TimedOut: true}
	ctx := context.Background()
	job, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("job"), Schedule: strPtr("* * * * *"), Command: strPtr("sleep 100"),
	}, "admin", "")
	run, err := svc.RunCronJob(ctx, job.ID, "admin", "")
	if err != nil {
		t.Fatalf("RunCronJob: %v", err)
	}
	if run.Status != domain.CronStatusTimeout {
		t.Errorf("status = %q, want timeout", run.Status)
	}
}

func TestRunCronJobDisabledExecution(t *testing.T) {
	svc, _ := newCronService(t)
	ctx := context.Background()
	job, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("job"), Schedule: strPtr("* * * * *"), Command: strPtr("true"),
	}, "admin", "")
	svc.SetCronExecEnabled(false)
	if _, err := svc.RunCronJob(ctx, job.ID, "admin", ""); !errors.Is(err, ErrCronExecDisabled) {
		t.Fatalf("expected ErrCronExecDisabled, got %v", err)
	}
}

func TestRunCronJobInFlightGuard(t *testing.T) {
	svc, ex := newCronService(t)
	ex.blockOn = make(chan struct{})
	ctx := context.Background()
	job, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("job"), Schedule: strPtr("* * * * *"), Command: strPtr("true"),
	}, "admin", "")
	done := make(chan error, 1)
	go func() {
		_, err := svc.RunCronJob(ctx, job.ID, "admin", "")
		done <- err
	}()
	// Wait until the first run is inside the executor.
	for i := 0; i < 100 && len(ex.calls) == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := svc.RunCronJob(ctx, job.ID, "admin", ""); !errors.Is(err, ErrCronJobRunning) {
		t.Errorf("expected ErrCronJobRunning, got %v", err)
	}
	close(ex.blockOn)
	if err := <-done; err != nil {
		t.Errorf("first run failed: %v", err)
	}
}

func TestRunDueCronJobsOnlyFiresMatchingEnabledJobs(t *testing.T) {
	svc, ex := newCronService(t)
	ctx := context.Background()
	due, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("due"), Schedule: strPtr("0 3 * * *"), Command: strPtr("true"),
	}, "admin", "")
	_, _ = svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("not-due"), Schedule: strPtr("0 4 * * *"), Command: strPtr("true"),
	}, "admin", "")
	_, _ = svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("disabled"), Schedule: strPtr("0 3 * * *"), Command: strPtr("true"),
		Enabled: boolPtr(false),
	}, "admin", "")

	at := time.Date(2027, 3, 4, 3, 0, 20, 0, time.UTC)
	// Pin the service clock to the tick time so the last-run guard is exercised.
	svc.now = func() time.Time { return at }
	runs, err := svc.RunDueCronJobs(ctx, at)
	if err != nil {
		t.Fatalf("RunDueCronJobs: %v", err)
	}
	if len(runs) != 1 || runs[0].JobID != due.ID {
		t.Fatalf("expected only the due job to run, got %+v", runs)
	}
	if runs[0].Trigger != domain.CronTriggerSchedule || runs[0].Actor != "scheduler" {
		t.Errorf("trigger/actor = %q/%q", runs[0].Trigger, runs[0].Actor)
	}
	// A second tick within the same minute must not re-fire.
	svc.now = func() time.Time { return at.Add(30 * time.Second) }
	again, err := svc.RunDueCronJobs(ctx, at.Add(30*time.Second))
	if err != nil {
		t.Fatalf("second tick: %v", err)
	}
	if len(again) != 0 {
		t.Errorf("job fired twice in one minute: %+v", again)
	}
	if len(ex.calls) != 1 {
		t.Errorf("executor called %d times, want 1", len(ex.calls))
	}
}

func TestRunDueCronJobsDisabledReturnsNothing(t *testing.T) {
	svc, _ := newCronService(t)
	ctx := context.Background()
	_, _ = svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("due"), Schedule: strPtr("0 3 * * *"), Command: strPtr("true"),
	}, "admin", "")
	svc.SetCronExecEnabled(false)
	runs, err := svc.RunDueCronJobs(ctx, time.Date(2027, 3, 4, 3, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("RunDueCronJobs: %v", err)
	}
	if len(runs) != 0 {
		t.Errorf("expected no runs when execution is disabled, got %d", len(runs))
	}
}

func TestListCronRunsFilterPagination(t *testing.T) {
	svc, ex := newCronService(t)
	ctx := context.Background()
	a, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("a"), Schedule: strPtr("* * * * *"), Command: strPtr("true"),
	}, "admin", "")
	b, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("b"), Schedule: strPtr("* * * * *"), Command: strPtr("true"),
	}, "admin", "")
	for i := 0; i < 3; i++ {
		ex.result = CronExecution{ExitCode: 0}
		if _, err := svc.RunCronJob(ctx, a.ID, "admin", ""); err != nil {
			t.Fatalf("run a: %v", err)
		}
	}
	ex.result = CronExecution{ExitCode: 1}
	if _, err := svc.RunCronJob(ctx, b.ID, "admin", ""); err != nil {
		t.Fatalf("run b: %v", err)
	}

	all, total, err := svc.ListCronRuns(ctx, repository.CronRunFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 4 || len(all) != 4 {
		t.Errorf("total=%d len=%d, want 4/4", total, len(all))
	}
	onlyA, totalA, _ := svc.ListCronRuns(ctx, repository.CronRunFilter{JobID: a.ID})
	if totalA != 3 || len(onlyA) != 3 {
		t.Errorf("job filter: total=%d len=%d, want 3/3", totalA, len(onlyA))
	}
	failed, totalF, _ := svc.ListCronRuns(ctx, repository.CronRunFilter{Status: domain.CronStatusFailed})
	if totalF != 1 || len(failed) != 1 || failed[0].JobID != b.ID {
		t.Errorf("status filter: total=%d items=%+v", totalF, failed)
	}
	page, totalP, _ := svc.ListCronRuns(ctx, repository.CronRunFilter{Limit: 2, Offset: 2})
	if totalP != 4 || len(page) != 2 {
		t.Errorf("pagination: total=%d len=%d, want 4/2", totalP, len(page))
	}
	beyond, _, _ := svc.ListCronRuns(ctx, repository.CronRunFilter{Limit: 10, Offset: 99})
	if len(beyond) != 0 {
		t.Errorf("past-end page should be empty, got %d", len(beyond))
	}
	if _, _, err := svc.ListCronRuns(ctx, repository.CronRunFilter{Status: "bogus"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("expected ErrInvalid for an unknown status, got %v", err)
	}
}

func TestCronSummary(t *testing.T) {
	svc, ex := newCronService(t)
	ctx := context.Background()
	a, _ := svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("a"), Schedule: strPtr("0 3 * * *"), Command: strPtr("true"),
	}, "admin", "")
	_, _ = svc.CreateCronJob(ctx, CronJobInput{
		Name: strPtr("b"), Schedule: strPtr("0 4 * * *"), Command: strPtr("true"),
		Enabled: boolPtr(false),
	}, "admin", "")
	ex.result = CronExecution{ExitCode: 1}
	if _, err := svc.RunCronJob(ctx, a.ID, "admin", ""); err != nil {
		t.Fatalf("run: %v", err)
	}
	sum, err := svc.CronSummary(ctx)
	if err != nil {
		t.Fatalf("CronSummary: %v", err)
	}
	if sum.TotalJobs != 2 || sum.EnabledJobs != 1 {
		t.Errorf("job counters = %d/%d, want 2/1", sum.TotalJobs, sum.EnabledJobs)
	}
	if sum.TotalRuns != 1 || sum.FailedRuns != 1 {
		t.Errorf("run counters = %d/%d, want 1/1", sum.TotalRuns, sum.FailedRuns)
	}
	if sum.NextRunAt == nil {
		t.Error("expected a next_run_at from the enabled job")
	}
}

func TestValidateCronSchedule(t *testing.T) {
	svc, _ := newCronService(t)
	ok := svc.ValidateCronSchedule("*/15 * * * *")
	if !ok.Valid || ok.Normalized == "" || len(ok.NextRuns) != 5 || ok.Error != "" {
		t.Errorf("unexpected valid result: %+v", ok)
	}
	bad := svc.ValidateCronSchedule("not a cron")
	if bad.Valid || bad.Error == "" || len(bad.NextRuns) != 0 {
		t.Errorf("unexpected invalid result: %+v", bad)
	}
	if strings.Contains(bad.Error, "invalid cron expression:") {
		t.Errorf("error should not repeat the sentinel prefix: %q", bad.Error)
	}
}

// The real shell executor must capture stdout/stderr, exit codes and timeouts.
func TestShellExecutorRealCommand(t *testing.T) {
	ex := ShellExecutor{}
	job := &domain.CronJob{Command: "echo out; echo err 1>&2; exit 3"}
	res, err := ex.Run(context.Background(), job, 10*time.Second)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.TrimSpace(res.Stdout) != "out" {
		t.Errorf("stdout = %q", res.Stdout)
	}
	if strings.TrimSpace(res.Stderr) != "err" {
		t.Errorf("stderr = %q", res.Stderr)
	}
	if res.ExitCode != 3 {
		t.Errorf("exit code = %d, want 3", res.ExitCode)
	}
}

func TestShellExecutorTimeout(t *testing.T) {
	ex := ShellExecutor{}
	job := &domain.CronJob{Command: "sleep 30"}
	start := time.Now()
	res, err := ex.Run(context.Background(), job, 300*time.Millisecond)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.TimedOut {
		t.Error("expected TimedOut to be true")
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("timeout took too long: %v", time.Since(start))
	}
}

func TestShellExecutorTruncatesOutput(t *testing.T) {
	ex := ShellExecutor{}
	// Emit roughly 200 KiB, well above the 64 KiB cap.
	job := &domain.CronJob{Command: "yes opsbay | head -c 200000"}
	res, err := ex.Run(context.Background(), job, 20*time.Second)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.Truncated {
		t.Error("expected Truncated to be true")
	}
	if len(res.Stdout) > domain.CronMaxOutputBytes {
		t.Errorf("stdout length %d exceeds the cap %d", len(res.Stdout), domain.CronMaxOutputBytes)
	}
}

func TestShellExecutorWorkingDir(t *testing.T) {
	dir := t.TempDir()
	ex := ShellExecutor{}
	job := &domain.CronJob{Command: "pwd", WorkingDir: dir}
	res, err := ex.Run(context.Background(), job, 10*time.Second)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.TrimSpace(res.Stdout) != dir {
		t.Errorf("pwd = %q, want %q", strings.TrimSpace(res.Stdout), dir)
	}
}
