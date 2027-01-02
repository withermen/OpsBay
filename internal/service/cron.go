package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/opsbay/opsbay/internal/cron"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
)

// Cron errors surfaced to the API layer.
var (
	// ErrCronInvalidSchedule is returned when a cron expression cannot be parsed.
	ErrCronInvalidSchedule = errors.New("invalid cron schedule")
	// ErrCronExecDisabled is returned when job execution is turned off.
	ErrCronExecDisabled = errors.New("cron execution is disabled")
	// ErrCronJobRunning is returned when a job is already executing.
	ErrCronJobRunning = errors.New("cron job is already running")
)

// CronExecution is the result of executing one job.
type CronExecution struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	TimedOut  bool
	Truncated bool
}

// CronExecutor runs a job's command. The default implementation shells out;
// tests inject a fake.
type CronExecutor interface {
	Run(ctx context.Context, job *domain.CronJob, timeout time.Duration) (CronExecution, error)
}

// ShellExecutor runs commands through /bin/sh -c inside the job's working
// directory, killing the whole process group when the timeout expires.
type ShellExecutor struct {
	// OutputLimit caps each captured stream in bytes. Zero uses the default
	// (domain.CronMaxOutputBytes).
	OutputLimit int
}

// Run executes job.Command with a hard timeout.
func (e ShellExecutor) Run(ctx context.Context, job *domain.CronJob, timeout time.Duration) (CronExecution, error) {
	if timeout <= 0 {
		timeout = domain.CronDefaultTimeoutSeconds * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// The command string is operator-authored and intentionally interpreted by
	// the shell (that is what a cron manager does); it is never built by
	// interpolating request data into a shell string.
	cmd := exec.CommandContext(runCtx, "/bin/sh", "-c", job.Command)
	if job.WorkingDir != "" {
		cmd.Dir = job.WorkingDir
	}
	// Put the child in its own process group so a timeout kills grandchildren
	// too, and cancel the wait promptly.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second

	limit := e.OutputLimit
	if limit <= 0 {
		limit = domain.CronMaxOutputBytes
	}
	stdout := &cappedBuffer{limit: limit}
	stderr := &cappedBuffer{limit: limit}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	res := CronExecution{
		Stdout:    stdout.String(),
		Stderr:    stderr.String(),
		Truncated: stdout.truncated || stderr.truncated,
	}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			res.TimedOut = true
			res.ExitCode = -1
			return res, nil
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return res, nil
		}
		return res, err
	}
	return res, nil
}

// cappedBuffer keeps at most limit bytes and records whether it overflowed.
type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	remaining := c.limit - c.buf.Len()
	if remaining <= 0 {
		c.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		c.buf.Write(p[:remaining])
		c.truncated = true
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

func (c *cappedBuffer) String() string { return c.buf.String() }

// ---- service state ----

// cronState holds per-process runtime guards (in-flight jobs) and the executor.
type cronState struct {
	exec CronExecutor
	// enabled gates execution (scheduled and manual). Reads always work.
	enabled bool
	mu      sync.Mutex
	running map[string]bool
}

// SetCronExecutor replaces the command executor (tests use a fake).
func (s *Service) SetCronExecutor(e CronExecutor) {
	if e == nil {
		e = ShellExecutor{}
	}
	s.cron.exec = e
}

// SetCronExecEnabled toggles whether jobs may actually be executed.
func (s *Service) SetCronExecEnabled(enabled bool) { s.cron.enabled = enabled }

// CronExecEnabled reports whether execution is enabled.
func (s *Service) CronExecEnabled() bool { return s.cron.enabled }

// ---- jobs ----

// CronJobInput carries the fields accepted when creating or updating a job.
// Nil fields on update leave the existing value untouched.
type CronJobInput struct {
	Name           *string `json:"name"`
	Description    *string `json:"description"`
	Schedule       *string `json:"schedule"`
	Command        *string `json:"command"`
	WorkingDir     *string `json:"working_dir"`
	TimeoutSeconds *int    `json:"timeout_seconds"`
	Enabled        *bool   `json:"enabled"`
}

// ListCronJobs returns every job with derived next-run times.
func (s *Service) ListCronJobs(ctx context.Context) ([]domain.CronJob, error) {
	jobs, err := s.store.Cron().ListJobs(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	for i := range jobs {
		stampNextRun(&jobs[i], now)
	}
	return jobs, nil
}

// GetCronJob returns one job.
func (s *Service) GetCronJob(ctx context.Context, id string) (*domain.CronJob, error) {
	j, err := s.store.Cron().GetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	stampNextRun(j, s.now().UTC())
	return j, nil
}

// stampNextRun fills NextRunAt from the schedule (nil when disabled).
func stampNextRun(j *domain.CronJob, now time.Time) {
	if !j.Enabled {
		j.NextRunAt = nil
		return
	}
	sched, err := cron.Parse(j.Schedule)
	if err != nil {
		j.NextRunAt = nil
		return
	}
	next, err := sched.Next(now)
	if err != nil {
		j.NextRunAt = nil
		return
	}
	t := next
	j.NextRunAt = &t
}

// CreateCronJob validates and stores a new job.
func (s *Service) CreateCronJob(ctx context.Context, in CronJobInput, actor, ip string) (*domain.CronJob, error) {
	now := s.now().UTC()
	j := &domain.CronJob{
		ID:             newID("cj"),
		TimeoutSeconds: domain.CronDefaultTimeoutSeconds,
		Enabled:        true,
		CreatedBy:      actor,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	applyCronInput(j, in)
	if err := s.validateCronJob(j); err != nil {
		return nil, err
	}
	if err := s.store.Cron().CreateJob(ctx, j); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return nil, fmt.Errorf("%w: a job named %q already exists", domain.ErrConflict, j.Name)
		}
		return nil, err
	}
	s.RecordAudit(ctx, actor, "cron.job.create", j.Name, ip)
	stampNextRun(j, now)
	return j, nil
}

// UpdateCronJob applies a partial update to an existing job.
func (s *Service) UpdateCronJob(ctx context.Context, id string, in CronJobInput, actor, ip string) (*domain.CronJob, error) {
	j, err := s.store.Cron().GetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	wasEnabled := j.Enabled
	applyCronInput(j, in)
	if err := s.validateCronJob(j); err != nil {
		return nil, err
	}
	j.UpdatedAt = s.now().UTC()
	if err := s.store.Cron().UpdateJob(ctx, j); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return nil, fmt.Errorf("%w: a job named %q already exists", domain.ErrConflict, j.Name)
		}
		return nil, err
	}
	s.RecordAudit(ctx, actor, "cron.job.update", j.Name, ip)
	if wasEnabled != j.Enabled {
		if j.Enabled {
			s.RecordAudit(ctx, actor, "cron.job.enable", j.Name, ip)
		} else {
			s.RecordAudit(ctx, actor, "cron.job.disable", j.Name, ip)
		}
	}
	stampNextRun(j, s.now().UTC())
	return j, nil
}

// DeleteCronJob removes a job and its run history.
func (s *Service) DeleteCronJob(ctx context.Context, id, actor, ip string) error {
	j, err := s.store.Cron().GetJob(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.Cron().DeleteJob(ctx, id); err != nil {
		return err
	}
	s.RecordAudit(ctx, actor, "cron.job.delete", j.Name, ip)
	return nil
}

// applyCronInput copies the non-nil input fields onto the job.
func applyCronInput(j *domain.CronJob, in CronJobInput) {
	if in.Name != nil {
		j.Name = *in.Name
	}
	if in.Description != nil {
		j.Description = *in.Description
	}
	if in.Schedule != nil {
		j.Schedule = *in.Schedule
	}
	if in.Command != nil {
		j.Command = *in.Command
	}
	if in.WorkingDir != nil {
		j.WorkingDir = *in.WorkingDir
	}
	if in.TimeoutSeconds != nil {
		j.TimeoutSeconds = *in.TimeoutSeconds
	}
	if in.Enabled != nil {
		j.Enabled = *in.Enabled
	}
}

// validateCronJob enforces domain rules plus cron-expression validity, and
// stores the normalized expression back on the job.
func (s *Service) validateCronJob(j *domain.CronJob) error {
	if err := domain.ValidateCronJob(j); err != nil {
		return err
	}
	sched, err := cron.Parse(j.Schedule)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCronInvalidSchedule, err)
	}
	if _, err := sched.Next(s.now().UTC()); err != nil {
		return fmt.Errorf("%w: %v", ErrCronInvalidSchedule, err)
	}
	j.Schedule = sched.String()
	return nil
}

// ---- validation endpoint ----

// CronValidation is the payload returned by the validate endpoint.
type CronValidation struct {
	Valid      bool        `json:"valid"`
	Normalized string      `json:"normalized"`
	Error      string      `json:"error"`
	NextRuns   []time.Time `json:"next_runs"`
}

// ValidateCronSchedule validates an expression and reports the next 5 runs.
func (s *Service) ValidateCronSchedule(expr string) CronValidation {
	out := CronValidation{NextRuns: []time.Time{}}
	sched, err := cron.Parse(expr)
	if err != nil {
		out.Error = strings.TrimPrefix(err.Error(), cron.ErrInvalidExpression.Error()+": ")
		return out
	}
	next, err := sched.NextN(s.now().UTC(), 5)
	if err != nil {
		out.Error = "this expression never fires"
		return out
	}
	out.Valid = true
	out.Normalized = sched.String()
	out.NextRuns = next
	return out
}

// ---- execution ----

// RunCronJob executes a job immediately (manual trigger) and records the run.
func (s *Service) RunCronJob(ctx context.Context, id, actor, ip string) (*domain.CronRun, error) {
	j, err := s.store.Cron().GetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	if !s.cron.enabled {
		return nil, ErrCronExecDisabled
	}
	run, err := s.executeCronJob(ctx, j, domain.CronTriggerManual, actor)
	if err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, actor, "cron.job.run", j.Name, ip)
	return run, nil
}

// RunDueCronJobs fires every enabled job whose schedule matches the minute of
// `now`. It returns the runs it produced. Jobs are skipped (not an error) when
// execution is disabled or a job is already in flight.
func (s *Service) RunDueCronJobs(ctx context.Context, now time.Time) ([]domain.CronRun, error) {
	if !s.cron.enabled {
		return nil, nil
	}
	jobs, err := s.store.Cron().ListJobs(ctx)
	if err != nil {
		return nil, err
	}
	minute := now.UTC().Truncate(time.Minute)
	runs := make([]domain.CronRun, 0, 4)
	for i := range jobs {
		j := &jobs[i]
		if !j.Enabled {
			continue
		}
		sched, perr := cron.Parse(j.Schedule)
		if perr != nil || !sched.Matches(minute) {
			continue
		}
		// Guard against double-firing the same minute (e.g. two ticks in one
		// minute, or a restart inside the firing minute).
		if j.LastRunAt != nil && !j.LastRunAt.UTC().Truncate(time.Minute).Before(minute) {
			continue
		}
		run, rerr := s.executeCronJob(ctx, j, domain.CronTriggerSchedule, "scheduler")
		if rerr != nil {
			if errors.Is(rerr, ErrCronJobRunning) {
				continue
			}
			return runs, rerr
		}
		runs = append(runs, *run)
	}
	return runs, nil
}

// executeCronJob runs one job under a per-job in-flight guard, persists the
// run record and updates the job's derived counters.
func (s *Service) executeCronJob(ctx context.Context, j *domain.CronJob, trigger, actor string) (*domain.CronRun, error) {
	if !s.acquireCronSlot(j.ID) {
		return nil, ErrCronJobRunning
	}
	defer s.releaseCronSlot(j.ID)

	timeout := time.Duration(j.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = domain.CronDefaultTimeoutSeconds * time.Second
	}
	started := s.now().UTC()
	exec, err := s.cron.exec.Run(ctx, j, timeout)
	finished := s.now().UTC()

	status := domain.CronStatusSuccess
	switch {
	case err != nil:
		status = domain.CronStatusFailed
	case exec.TimedOut:
		status = domain.CronStatusTimeout
	case exec.ExitCode != 0:
		status = domain.CronStatusFailed
	}
	stderr := exec.Stderr
	if err != nil {
		if stderr != "" {
			stderr += "\n"
		}
		stderr += err.Error()
	}

	run := &domain.CronRun{
		ID:         newID("cr"),
		JobID:      j.ID,
		JobName:    j.Name,
		Trigger:    trigger,
		Status:     status,
		ExitCode:   exec.ExitCode,
		StartedAt:  started,
		FinishedAt: finished,
		DurationMs: finished.Sub(started).Milliseconds(),
		Stdout:     exec.Stdout,
		Stderr:     stderr,
		Truncated:  exec.Truncated,
		Actor:      actor,
	}
	if cerr := s.store.Cron().CreateRun(ctx, run); cerr != nil {
		return nil, cerr
	}

	// Update the job's derived execution state.
	if fresh, gerr := s.store.Cron().GetJob(ctx, j.ID); gerr == nil {
		fresh.LastRunAt = &started
		fresh.LastStatus = status
		fresh.LastDurationMs = run.DurationMs
		fresh.RunCount++
		if status != domain.CronStatusSuccess {
			fresh.FailCount++
		}
		_ = s.store.Cron().UpdateJob(ctx, fresh)
	}
	return run, nil
}

func (s *Service) acquireCronSlot(id string) bool {
	s.cron.mu.Lock()
	defer s.cron.mu.Unlock()
	if s.cron.running[id] {
		return false
	}
	s.cron.running[id] = true
	return true
}

func (s *Service) releaseCronSlot(id string) {
	s.cron.mu.Lock()
	defer s.cron.mu.Unlock()
	delete(s.cron.running, id)
}

// ---- run history ----

// ListCronRuns returns run history newest-first plus the total match count.
func (s *Service) ListCronRuns(ctx context.Context, filter repository.CronRunFilter) ([]domain.CronRun, int, error) {
	filter.JobID = strings.TrimSpace(filter.JobID)
	filter.Status = strings.TrimSpace(filter.Status)
	if filter.Status != "" {
		if err := domain.ValidateCronStatus(filter.Status); err != nil {
			return nil, 0, fmt.Errorf("%w: %v", domain.ErrInvalid, err)
		}
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 500 {
		filter.Limit = 500
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	items, err := s.store.Cron().ListRuns(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.store.Cron().CountRuns(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// GetCronRun returns one run record.
func (s *Service) GetCronRun(ctx context.Context, id string) (*domain.CronRun, error) {
	return s.store.Cron().GetRun(ctx, id)
}

// CronSummary aggregates job and run counters for the panel header.
func (s *Service) CronSummary(ctx context.Context) (*domain.CronSummary, error) {
	jobs, err := s.store.Cron().ListJobs(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	sum := &domain.CronSummary{TotalJobs: len(jobs)}
	for i := range jobs {
		j := &jobs[i]
		if !j.Enabled {
			continue
		}
		sum.EnabledJobs++
		stampNextRun(j, now)
		if j.NextRunAt != nil && (sum.NextRunAt == nil || j.NextRunAt.Before(*sum.NextRunAt)) {
			t := *j.NextRunAt
			sum.NextRunAt = &t
		}
	}
	total, err := s.store.Cron().CountRuns(ctx, repository.CronRunFilter{})
	if err != nil {
		return nil, err
	}
	failed, err := s.store.Cron().CountRuns(ctx, repository.CronRunFilter{Status: domain.CronStatusFailed})
	if err != nil {
		return nil, err
	}
	timeouts, err := s.store.Cron().CountRuns(ctx, repository.CronRunFilter{Status: domain.CronStatusTimeout})
	if err != nil {
		return nil, err
	}
	sum.TotalRuns = total
	sum.FailedRuns = failed + timeouts
	return sum, nil
}
