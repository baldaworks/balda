//go:build integration

package scheduledjobs

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/go-actorlayer"
)

func TestScheduledProviderSwitchRetiresOnlySettledContexts(t *testing.T) {
	ctx := t.Context()
	path := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "schedule.db"))
	now := time.Now().UTC().Truncate(time.Second)
	authority := schedulecmd.Authority{ServiceAccountDigest: strings.Repeat("4", 64), At: now}
	var db state.Provider
	var manager *Management
	var scheduler *ScheduledJobScheduler
	var finalizer *RunFinalizer
	bus := &recordingHandlerCommandBus{}
	closer := &flakyRunCloser{}
	open := func() {
		t.Helper()
		p, err := state.NewSQLiteProvider(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		db = p
		manager = NewManagement(db.ScheduledJobs(), db.ScheduleManagement(),
			db.ScheduleRuns(), db.Jobs(), db.Jobs())
		manager.now = func() time.Time { return now }
		scheduler = newSchedulerForTest(t, db.ScheduledJobs(), bus, now)
		scheduler.runStore = db.ScheduleRuns()
		finalizer = NewRunFinalizer(db.ScheduleRuns(), db.ScheduledJobs(), db.Jobs(), db.Jobs(), closer)
	}
	open()
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Users().CreateServiceAccount(ctx, "scheduler", usercmd.RoleAdministrator, authority.ServiceAccountDigest); err != nil {
		t.Fatal(err)
	}
	item, err := manager.Create(ctx, schedulecmd.Create{Authority: authority, Definition: schedulecmd.Definition{
		ID: "daily", Cron: "0 9 * * *", Content: "review", KeepSession: true, ProviderID: "alpha",
	}})
	if err != nil {
		t.Fatal(err)
	}
	edit := func(id, cron string) {
		t.Helper()
		d := item.Definition
		d.ProviderID, d.Cron = id, cron
		updated, err := manager.Update(ctx, schedulecmd.Update{ID: d.ID, Authority: authority,
			Definition: d, ExpectedVersion: item.Version, ConfirmSessionReset: id != item.Definition.ProviderID,
			ProviderSpecified: true})
		if err != nil {
			t.Fatal(err)
		}
		item = updated
	}
	runNow := func(key string) string {
		t.Helper()
		run, err := manager.RunNow(ctx, schedulecmd.RunNow{ID: "daily", RequestKey: key, Authority: authority})
		if err != nil {
			t.Fatal(err)
		}
		return run.ID
	}
	checkCommand := func(index int, id string, generation int64) string {
		t.Helper()
		if len(bus.commands) != index+1 {
			t.Fatalf("published %d commands, want %d", len(bus.commands), index+1)
		}
		env := bus.commands[index]
		var payload struct {
			Job turncmd.ScheduledJobPayload `json:"scheduled_job"`
		}
		if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		want := turncmd.RetainedScheduledExecutionSessionID("daily", generation)
		if payload.Job.ProviderID != id || payload.Job.SessionGeneration != generation || !payload.Job.KeepSession ||
			actorcmd.EnvelopeSessionID(env) != want {
			t.Fatalf("command %d = %+v, session=%q, want %s generation %d", index, payload.Job, actorcmd.EnvelopeSessionID(env), id, generation)
		}
		return actorcmd.EnvelopeJobID(env)
	}
	first := runNow("first-manual")
	edit("beta", item.Definition.Cron)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	open()
	if err := finalizer.Settle(ctx, 10); err != nil || len(closer.calls) != 0 {
		t.Fatalf("pending manual context closed = %v, err=%v", closer.calls, err)
	}
	if err := scheduler.processPendingRuns(ctx, now); err != nil {
		t.Fatal(err)
	}
	alpha := checkCommand(0, "alpha", 0)
	session := turncmd.PersistentScheduledExecutionSessionID("daily")
	if created, err := db.Jobs().CreateJob(ctx, state.JobRecord{ID: alpha, SessionID: session,
		Status: state.JobStatusRunning, Objective: "review"}); err != nil || !created {
		t.Fatalf("running job created=%t, err=%v", created, err)
	}
	if err := finalizer.Settle(ctx, 10); err != nil || len(closer.calls) != 0 {
		t.Fatalf("running manual context closed = %v, err=%v", closer.calls, err)
	}
	if err := db.Jobs().RecordScheduledOutput(ctx, alpha, "saved result"); err != nil {
		t.Fatal(err)
	}
	if err := db.Jobs().UpdateJobStatus(ctx, alpha, state.JobStatusCompleted, ""); err != nil {
		t.Fatal(err)
	}
	closer.failOnce = true
	if err := finalizer.Settle(ctx, 10); err == nil {
		t.Fatal("expected interrupted old context cleanup")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	open()
	if err := finalizer.Settle(ctx, 10); err != nil || len(closer.calls) != 1 ||
		closer.calls[0] != session+":"+turncmd.ScheduledExecutionUserID(session) {
		t.Fatalf("cleanup after restart = %v, err=%v", closer.calls, err)
	}
	history, err := manager.RunDetail(ctx, "daily", first, authority)
	if err != nil || history.Run.State != runStateSucceeded || history.Output != "saved result" {
		t.Fatalf("old run history = %+v, err=%v", history, err)
	}
	if err := scheduler.dispatchDue(ctx, item.NextRunAt); err != nil {
		t.Fatal(err)
	}
	checkCommand(1, "beta", 1)
	edit("beta", "0 11 * * *")
	runNow("beta-second")
	if err := scheduler.processPendingRuns(ctx, now); err != nil {
		t.Fatal(err)
	}
	checkCommand(2, "beta", 1)
	edit("alpha", item.Definition.Cron)
	runNow("alpha-again")
	if err := scheduler.processPendingRuns(ctx, now); err != nil {
		t.Fatal(err)
	}
	checkCommand(3, "alpha", 2)
	if err := finalizer.Settle(ctx, 10); err != nil || len(closer.calls) != 1 {
		t.Fatalf("closed a newer context = %v, err=%v", closer.calls, err)
	}
}

func TestRetireContextOnlyAfterCommittedEditAndSettledAdmissions(t *testing.T) {
	ctx := t.Context()
	db, err := state.NewSQLiteProvider(ctx, statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "retire.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	auth := schedulecmd.Authority{ServiceAccountDigest: strings.Repeat("5", 64), At: time.Now().UTC()}
	if err := db.Users().CreateServiceAccount(ctx, "scheduler", usercmd.RoleAdministrator, auth.ServiceAccountDigest); err != nil {
		t.Fatal(err)
	}
	m := NewManagement(db.ScheduledJobs(), db.ScheduleManagement(), db.ScheduleRuns(), db.Jobs(), db.Jobs())
	closer := &flakyRunCloser{}
	settle := func() error {
		return NewRunFinalizer(db.ScheduleRuns(), db.ScheduledJobs(), db.Jobs(), db.Jobs(), closer).Settle(ctx, 10)
	}
	for _, id := range []string{"clear", "delete"} {
		item, err := m.Create(ctx, schedulecmd.Create{Authority: auth, Definition: schedulecmd.Definition{
			ID: id, Cron: "0 9 * * *", Content: "review", KeepSession: true, ProviderID: "alpha",
		}})
		if err != nil {
			t.Fatal(err)
		}
		if id == "delete" {
			if _, err := m.RunNow(ctx, schedulecmd.RunNow{ID: id, RequestKey: "pending-delete", Authority: auth}); err != nil {
				t.Fatal(err)
			}
			_, err = m.Delete(ctx, schedulecmd.Delete{ID: id, ExpectedVersion: item.Version, Authority: auth})
		} else {
			d := item.Definition
			d.KeepSession = false
			_, err = m.Update(ctx, schedulecmd.Update{ID: id, Definition: d, ExpectedVersion: item.Version, Authority: auth})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	closer.failOnce = true
	if err := settle(); err == nil {
		t.Fatal("expected a retryable cleanup failure")
	}
	if err := settle(); err != nil {
		t.Fatal(err)
	}
	want := turncmd.PersistentScheduledExecutionSessionID("clear")
	if len(closer.calls) != 1 || closer.calls[0] != want+":"+turncmd.ScheduledExecutionUserID(want) {
		t.Fatalf("only the idle generation should have been removed, got %v", closer.calls)
	}
}
