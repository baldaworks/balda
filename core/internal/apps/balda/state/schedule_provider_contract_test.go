//go:build integration && (sqlite || postgres)

package state

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

func checkScheduleProvider(t *testing.T, open contractOpener) {
	path := filepath.Join(t.TempDir(), "job-provider.db")
	ctx := t.Context()
	p, err := open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeContractProvider(t, p) }()
	base := contractMCPMutation(t, p).Authority
	a := schedulecmd.Authority{UserID: base.UserID, UserVersion: base.UserVersion,
		CredentialVersion: base.CredentialVersion, MFAVersion: base.MFAVersion,
		SessionID: base.SessionID, SessionVersion: base.SessionVersion, At: base.At}
	m := ScheduleMutation{
		Kind: ScheduleCreate, Authority: a,
		Record: ScheduledJobRecord{JobID: "daily", Source: ScheduledJobSourceManaged,
			Enabled: true, DefinitionVersion: 1, Content: "review", ScheduleSpec: "0 9 * * *",
			ProviderID: "alpha", KeepSession: true, NextRunAt: a.At.Add(time.Hour)},
		Audit: usercmd.AuditEvent{ID: "create", Action: usercmd.AuditActionScheduleDefinitionChanged,
			Outcome: usercmd.AuditOutcomeSucceeded, ActorUserID: a.UserID, ActorSessionID: a.SessionID,
			TargetType: usercmd.AuditTargetSchedule, TargetID: "daily", Source: "provider-contract", OccurredAt: a.At},
	}
	if err := p.ScheduleManagement().Save(ctx, m); err != nil {
		t.Fatal(err)
	}
	check := func(provider string, version uint64, generation int64) ScheduledJobRecord {
		t.Helper()
		r, found, err := p.ScheduledJobs().GetByID(ctx, "daily")
		if err != nil || !found || r.ProviderID != provider || r.DefinitionVersion != version || r.SessionGeneration != generation {
			t.Fatalf("got %q/v%d/g%d, found=%t, err=%v, want %q/v%d/g%d",
				r.ProviderID, r.DefinitionVersion, r.SessionGeneration, found, err, provider, version, generation)
		}
		return r
	}
	check("alpha", 1, 0)
	m.Kind = ScheduleEdit
	edit := func(provider, audit string, generation int64) ScheduledJobRecord {
		t.Helper()
		m.Record.ProviderID, m.Audit.ID = provider, audit
		m.ExpectedVersion = m.Record.DefinitionVersion
		m.Record.DefinitionVersion++
		if err := p.ScheduleManagement().Save(ctx, m); err != nil {
			t.Fatalf("%s: %v", audit, err)
		}
		return check(provider, m.Record.DefinitionVersion, generation)
	}
	m.Record.ScheduleSpec = "0 10 * * *"
	edit("alpha", "cron", 0)
	stale := m
	stale.Record.ProviderID = "beta"
	if err := p.ScheduleManagement().Save(ctx, stale); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("stale provider edit = %v", err)
	}
	// Duplicate audit ID fails after the definition and cleanup intent are written.
	stale.ExpectedVersion, stale.Record.DefinitionVersion = 2, 3
	if err := p.ScheduleManagement().Save(ctx, stale); err == nil {
		t.Fatal("expected audit failure")
	}
	check("alpha", 2, 0)
	if sessions, err := p.ScheduleRuns().ListRetiredSessions(ctx, RetiredScheduleSession{}, 10); err != nil || len(sessions) != 0 {
		t.Fatalf("cleanup survived rejected edit = %+v, err=%v", sessions, err)
	}
	beta := edit("beta", "to-beta", 1)
	m.Record.Content = "changed"
	edit("beta", "content", 1)
	payload, err := json.Marshal(beta)
	if err != nil {
		t.Fatal(err)
	}
	run := ScheduleRunRecord{RunID: "beta-run", ScheduleID: "daily", Trigger: ScheduleRunTriggerManual,
		TriggerKey: "manual:one", DefinitionVersion: beta.DefinitionVersion, RequestedAt: a.At,
		DispatchState: ScheduleRunPending, PayloadJSON: string(payload)}
	if created, err := p.ScheduleRuns().Create(ctx, run); err != nil || !created {
		t.Fatalf("create beta run = %t, err=%v", created, err)
	}
	edit("alpha", "to-alpha", 2)
	closeContractProvider(t, p)
	p, err = open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	check("alpha", 5, 2)
	runs := p.ScheduleRuns()
	run, found, err := runs.GetByID(ctx, run.RunID)
	if err != nil || !found || run.PayloadJSON != string(payload) {
		t.Fatalf("reopened beta run = %+v, found=%t, err=%v", run, found, err)
	}
	sessions, err := runs.ListRetiredSessions(ctx, RetiredScheduleSession{}, 10)
	if err != nil || len(sessions) != 1 || sessions[0] != (RetiredScheduleSession{ScheduleID: "daily", SessionGeneration: 0}) {
		t.Fatalf("cleanup while beta pending = %+v, err=%v", sessions, err)
	}
	if err := runs.MarkSessionCleaned(ctx, sessions[0]); err != nil {
		t.Fatal(err)
	}
	run.DispatchState, run.ExecutionJobID = ScheduleRunDispatched, "beta-job"
	if ok, err := runs.Update(ctx, run, run.Version); err != nil || !ok {
		t.Fatalf("dispatch = %t, err=%v", ok, err)
	}
	if sessions, err := runs.ListRetiredSessions(ctx, RetiredScheduleSession{}, 10); err != nil || len(sessions) != 0 {
		t.Fatalf("cleanup before beta settled = %+v, err=%v", sessions, err)
	}
	if err := runs.MarkClosed(ctx, run.RunID, a.At); err != nil {
		t.Fatal(err)
	}
	sessions, err = runs.ListRetiredSessions(ctx, RetiredScheduleSession{}, 10)
	if err != nil || len(sessions) != 1 || sessions[0].SessionGeneration != 1 {
		t.Fatalf("cleanup after beta settled = %+v, err=%v", sessions, err)
	}
	edit("", "automatic", 3)
	later, err := runs.ListRetiredSessions(ctx, sessions[0], 1)
	if err != nil || len(later) != 1 || later[0].SessionGeneration != 2 {
		t.Fatalf("cleanup past prior generation = %+v, err=%v", later, err)
	}
	m.Record.KeepSession = false
	edit("", "discard", 4)
	m.Record.KeepSession = true
	edit("", "retain", 4)
	m.Kind = ScheduleDelete
	m.Record.Deleted, m.Record.Enabled = true, false
	edit("", "delete", 5)
	m.Kind = ScheduleRecreate
	m.Record.Deleted, m.Record.Enabled = false, true
	edit("", "recreate", 5)
}
