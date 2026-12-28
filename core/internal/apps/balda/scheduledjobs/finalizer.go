package scheduledjobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
)

// RunSessionCloser is the scheduler's narrow port for deleting private runtime state.
type RunSessionCloser interface {
	CloseRunSession(ctx context.Context, sessionID, userID string) error
}

// RunFinalizer closes a private session after execution and any report settle.
type RunFinalizer struct {
	runs        state.ScheduleRunStore
	definitions state.ScheduledJobStore
	jobs        state.JobLifecycleStore
	deliveries  state.DeliveryStore
	sessions    RunSessionCloser
	now         func() time.Time
	mu          sync.Mutex
	lastAt      time.Time
	lastID      string
	lastRetired state.RetiredScheduleSession
}

func NewRunFinalizer(runs state.ScheduleRunStore, definitions state.ScheduledJobStore, jobs state.JobLifecycleStore,
	deliveries state.DeliveryStore, sessions RunSessionCloser) *RunFinalizer {
	return &RunFinalizer{runs: runs, definitions: definitions, jobs: jobs, deliveries: deliveries,
		sessions: sessions, now: time.Now}
}

// Settle retries deletion after restarts without resending a reported result.
func (f *RunFinalizer) Settle(ctx context.Context, limit int) error {
	if f == nil || f.runs == nil || f.definitions == nil || f.jobs == nil || f.deliveries == nil || f.sessions == nil {
		return fmt.Errorf("schedule run finalizer is unavailable")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	runs, err := f.runs.ListUnclosedDispatched(ctx, f.lastAt, f.lastID, limit)
	if err != nil {
		return err
	}
	if len(runs) == 0 && !f.lastAt.IsZero() {
		f.lastAt, f.lastID = time.Time{}, ""
		runs, err = f.runs.ListUnclosedDispatched(ctx, f.lastAt, f.lastID, limit)
		if err != nil {
			return err
		}
	}
	if len(runs) > 0 {
		last := runs[len(runs)-1]
		f.lastAt, f.lastID = last.RequestedAt, last.RunID
	}
	var failures error
	for _, run := range runs {
		if err := f.settleRun(ctx, run); err != nil {
			failures = errors.Join(failures, fmt.Errorf("settle schedule run %q: %w", run.RunID, err))
		}
	}
	return errors.Join(failures, f.cleanupRetired(ctx, limit))
}

func (f *RunFinalizer) cleanupRetired(ctx context.Context, limit int) error {
	retired, err := f.runs.ListRetiredSessions(ctx, f.lastRetired, limit)
	if err != nil {
		return err
	}
	if len(retired) == 0 {
		f.lastRetired = state.RetiredScheduleSession{}
		return nil
	}
	var failures error
	for _, entry := range retired {
		f.lastRetired = entry
		cleaned, err := cleanupRetainedSession(ctx, entry.ScheduleID, entry.SessionGeneration, f.jobs, f.sessions)
		if err == nil && cleaned {
			err = f.runs.MarkSessionCleaned(ctx, entry)
		}
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("clean retained schedule session %q: %w", entry.ScheduleID, err))
		}
	}
	return failures
}

func silentScheduleResult(job state.JobRecord) bool {
	return job.Status == state.JobStatusCompleted &&
		strings.TrimSpace(job.Result) == "" && strings.TrimSpace(job.Error) == ""
}

func (f *RunFinalizer) settleRun(ctx context.Context, run state.ScheduleRunRecord) error {
	if run.ExecutionJobID == "" {
		return nil
	}
	job, found, err := f.jobs.GetJob(ctx, run.ExecutionJobID)
	if err != nil || !found {
		return err
	}
	switch job.Status {
	case state.JobStatusCompleted, state.JobStatusFailed, state.JobStatusCanceled, state.JobStatusDeadLettered:
	default:
		return nil
	}
	var snapshot state.ScheduledJobRecord
	if err := json.Unmarshal([]byte(run.PayloadJSON), &snapshot); err != nil {
		return fmt.Errorf("decode run snapshot: %w", err)
	}
	expectedSessionID := turncmd.ScheduledRunSessionID(run.ExecutionJobID, snapshot.JobID, snapshot.KeepSession, snapshot.SessionGeneration)
	if job.SessionID != expectedSessionID {
		// Older, pre-isolation runs belong to ordinary chat sessions.
		return f.runs.MarkClosed(ctx, run.RunID, f.now().UTC())
	}
	if snapshot.ReportToEnabled && !silentScheduleResult(job) {
		delivery, found, err := f.deliveries.FinalDelivery(ctx, run.ExecutionJobID)
		if err != nil {
			return err
		}
		if !found && job.Status != state.JobStatusCanceled && job.Status != state.JobStatusDeadLettered {
			return nil
		}
		if found && delivery.Status != state.DeliveryStatusSent &&
			(delivery.Status != state.DeliveryStatusFailed || delivery.Error != "permanent") {
			return nil
		}
	}
	if snapshot.KeepSession {
		current, found, err := f.definitions.GetByID(ctx, snapshot.JobID)
		if err != nil {
			return err
		}
		// Retired generations have their own cleanup intent. Complete the run first
		// so only the last settled run permits deletion of the shared context.
		if found && (current.SessionGeneration != snapshot.SessionGeneration || current.KeepSession && !current.Deleted) {
			return f.runs.MarkClosed(ctx, run.RunID, f.now().UTC())
		}
		cleaned, err := cleanupRetainedSession(ctx, snapshot.JobID, snapshot.SessionGeneration, f.jobs, f.sessions)
		if err != nil || !cleaned {
			return err
		}
		return f.runs.MarkClosed(ctx, run.RunID, f.now().UTC())
	}
	if err := f.sessions.CloseRunSession(ctx, job.SessionID, strings.TrimSpace(job.CreatedBy)); err != nil {
		return err
	}
	return f.runs.MarkClosed(ctx, run.RunID, f.now().UTC())
}

func cleanupRetainedSession(ctx context.Context, scheduleID string, generation int64, jobs state.JobLifecycleStore,
	sessions RunSessionCloser) (bool, error) {
	if jobs == nil || sessions == nil {
		return true, nil
	}
	sessionID := turncmd.RetainedScheduledExecutionSessionID(scheduleID, generation)
	active, err := jobs.ListActiveJobsBySession(ctx, sessionID)
	if err != nil {
		return false, err
	}
	if len(active) > 0 {
		return false, nil
	}
	if err := sessions.CloseRunSession(ctx, sessionID, turncmd.ScheduledExecutionUserID(sessionID)); err != nil {
		return false, err
	}
	return true, nil
}
