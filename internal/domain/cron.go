package domain

import (
	"errors"
	"strings"
	"time"
)

// Cron run statuses.
const (
	CronStatusSuccess = "success"
	CronStatusFailed  = "failed"
	CronStatusTimeout = "timeout"
)

// Cron run triggers.
const (
	CronTriggerSchedule = "schedule"
	CronTriggerManual   = "manual"
)

// Cron limits.
const (
	// CronDefaultTimeoutSeconds bounds a job's runtime when none is given.
	CronDefaultTimeoutSeconds = 60
	// CronMaxTimeoutSeconds is the largest timeout a job may be configured with.
	CronMaxTimeoutSeconds = 3600
	// CronMaxOutputBytes caps captured stdout/stderr per stream.
	CronMaxOutputBytes = 64 << 10
	// CronMaxCommandLength caps the command string length.
	CronMaxCommandLength = 4096
	// CronMaxNameLength caps a job name.
	CronMaxNameLength = 120
)

// CronJob is a scheduled task definition.
type CronJob struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Schedule is the 5-field cron expression, stored normalized.
	Schedule string `json:"schedule"`
	// Command runs through /bin/sh -c inside WorkingDir (when set).
	Command        string    `json:"command"`
	WorkingDir     string    `json:"working_dir"`
	TimeoutSeconds int       `json:"timeout_seconds"`
	Enabled        bool      `json:"enabled"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`

	// Derived execution state, maintained by the service layer.
	LastRunAt      *time.Time `json:"last_run_at"`
	LastStatus     string     `json:"last_status"`
	LastDurationMs int64      `json:"last_duration_ms"`
	RunCount       int        `json:"run_count"`
	FailCount      int        `json:"fail_count"`
	// NextRunAt is computed on read from the schedule; nil when disabled.
	NextRunAt *time.Time `json:"next_run_at"`
}

// CronRun is one execution of a job, including captured output.
type CronRun struct {
	ID         string    `json:"id"`
	JobID      string    `json:"job_id"`
	JobName    string    `json:"job_name"`
	Trigger    string    `json:"trigger"`
	Status     string    `json:"status"`
	ExitCode   int       `json:"exit_code"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	DurationMs int64     `json:"duration_ms"`
	Stdout     string    `json:"stdout"`
	Stderr     string    `json:"stderr"`
	Truncated  bool      `json:"truncated"`
	Actor      string    `json:"actor"`
}

// CronSummary aggregates job and run counters for the panel header.
type CronSummary struct {
	TotalJobs   int        `json:"total_jobs"`
	EnabledJobs int        `json:"enabled_jobs"`
	TotalRuns   int        `json:"total_runs"`
	FailedRuns  int        `json:"failed_runs"`
	NextRunAt   *time.Time `json:"next_run_at"`
}

// ValidateCronStatus reports whether s is a known run status ("" is allowed
// for a job that has never run).
func ValidateCronStatus(s string) error {
	switch s {
	case "", CronStatusSuccess, CronStatusFailed, CronStatusTimeout:
		return nil
	}
	return errors.New("unknown cron run status")
}

// ValidateCronTrigger reports whether t is a known run trigger.
func ValidateCronTrigger(t string) error {
	switch t {
	case CronTriggerSchedule, CronTriggerManual:
		return nil
	}
	return errors.New("unknown cron run trigger")
}

// ValidateCronJob normalizes and validates a job definition. It returns
// domain.ErrInvalid wrapped errors for every rule violation.
func ValidateCronJob(j *CronJob) error {
	j.Name = strings.TrimSpace(j.Name)
	j.Description = strings.TrimSpace(j.Description)
	j.Schedule = strings.Join(strings.Fields(j.Schedule), " ")
	j.Command = strings.TrimSpace(j.Command)
	j.WorkingDir = strings.TrimSpace(j.WorkingDir)

	if j.Name == "" {
		return wrapInvalid("job name is required")
	}
	if len(j.Name) > CronMaxNameLength {
		return wrapInvalid("job name is too long")
	}
	if j.Schedule == "" {
		return wrapInvalid("cron schedule is required")
	}
	if j.Command == "" {
		return wrapInvalid("command is required")
	}
	if len(j.Command) > CronMaxCommandLength {
		return wrapInvalid("command is too long")
	}
	if j.TimeoutSeconds == 0 {
		j.TimeoutSeconds = CronDefaultTimeoutSeconds
	}
	if j.TimeoutSeconds < 0 || j.TimeoutSeconds > CronMaxTimeoutSeconds {
		return wrapInvalid("timeout_seconds must be between 1 and 3600")
	}
	if strings.ContainsRune(j.Name, '\x00') || strings.ContainsRune(j.Command, '\x00') {
		return wrapInvalid("control characters are not allowed")
	}
	return nil
}

func wrapInvalid(msg string) error {
	return &invalidError{msg: msg}
}

type invalidError struct{ msg string }

func (e *invalidError) Error() string { return e.msg }
func (e *invalidError) Unwrap() error { return ErrInvalid }
