package scheduledjobs

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	baldatelegram "github.com/baldaworks/balda/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/internal/apps/balda/state"
	"github.com/baldaworks/balda/internal/apps/balda/turncmd"
)

const (
	testTelegramReportLocator = "telegram:9001:0"
	testTelegramAddressKey    = "9001:0"
	testManagedScheduleAlias  = "main_chat"
)

type recordingScheduleManagementStore struct {
	jobs      state.ScheduledJobStore
	runs      state.ScheduleRunStore
	mutations []state.ScheduleMutation
	saveErr   error
}

func (*recordingScheduleManagementStore) CheckAuthority(context.Context, schedulecmd.Authority) error {
	return nil
}
func (s *recordingScheduleManagementStore) Save(ctx context.Context, m state.ScheduleMutation) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.mutations = append(s.mutations, m)
	return s.jobs.Upsert(ctx, m.Record)
}
func (s *recordingScheduleManagementStore) AdmitManualRun(ctx context.Context, admission state.ScheduleManualAdmission) (bool, error) {
	return s.runs.Create(ctx, admission.Run)
}

func TestManagementManualRunIsIdempotentAndHistoryIsSafe(t *testing.T) {
	provider, err := state.NewSQLiteProvider(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()
	now := time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC)
	job := state.ScheduledJobRecord{JobID: "daily", Source: state.ScheduledJobSourceConfig,
		Enabled: false, DefinitionVersion: 1, SessionID: "tg-9001-0",
		ChannelType: state.ChannelTypeTelegram, AddressKey: testTelegramAddressKey, AddressJSON: `{}`,
		Content: "private content", ScheduleSpec: "0 9 * * *", Status: state.ScheduledJobStatusActive,
		NextRunAt: now.Add(time.Hour)}
	if err := provider.ScheduledJobs().Upsert(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	store := &recordingScheduleManagementStore{jobs: provider.ScheduledJobs(), runs: provider.ScheduleRuns()}
	m := NewManagement(provider.ScheduledJobs(), store, provider.ScheduleRuns(), provider.Jobs(), provider.Jobs())
	m.now = func() time.Time { return now }
	authority := schedulecmd.Authority{UserID: "admin", SessionID: "session", At: now}
	request := schedulecmd.RunNow{ID: job.JobID, RequestKey: "nonce-123", Authority: authority}
	if _, err := m.RunNow(t.Context(), request); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("unconfirmed disabled run = %v", err)
	}
	request.ConfirmDisabled = true
	first, err := m.RunNow(t.Context(), request)
	if err != nil || first.ID == "" || first.State != "queued" {
		t.Fatalf("first run = %+v, %v", first, err)
	}
	second, err := m.RunNow(t.Context(), request)
	if err != nil || second.ID != first.ID {
		t.Fatalf("duplicate run = %+v, %v", second, err)
	}
	current, _, err := provider.ScheduledJobs().GetByID(t.Context(), job.JobID)
	if err != nil || current.Enabled || !current.NextRunAt.Equal(job.NextRunAt) {
		t.Fatalf("manual run moved cron = %+v, %v", current, err)
	}
	runs, err := m.History(t.Context(), job.JobID, time.Time{}, "", 10, authority)
	if err != nil || len(runs) != 1 || runs[0].ID != first.ID || runs[0].SafeFailureCode != "" {
		t.Fatalf("history = %+v, %v", runs, err)
	}
	stored, found, err := provider.ScheduleRuns().GetByID(t.Context(), first.ID)
	if err != nil || !found {
		t.Fatalf("load run = %+v, %v", stored, err)
	}
	stored.DispatchState = state.ScheduleRunDispatched
	stored.ExecutionJobID = "execution-1"
	stored.DispatchedAt = now
	if updated, err := provider.ScheduleRuns().Update(t.Context(), stored, stored.Version); err != nil || !updated {
		t.Fatalf("update run = %v, %v", updated, err)
	}
	if created, err := provider.Jobs().CreateJob(t.Context(), state.JobRecord{ID: "execution-1",
		SessionID: job.SessionID, Objective: "private content", Status: state.JobStatusFailed,
		Error: "private provider failure", CompletedAt: now.Add(time.Minute)}); err != nil || !created {
		t.Fatalf("create execution = %v, %v", created, err)
	}
	runs, err = m.History(t.Context(), job.JobID, time.Time{}, "", 10, authority)
	if err != nil || len(runs) != 1 || runs[0].State != runStateFailed ||
		runs[0].SafeFailureCode != runFailureExecution {
		t.Fatalf("safe failed history = %+v, %v", runs, err)
	}
	job.Deleted = true
	job.Enabled = false
	if err := provider.ScheduledJobs().Upsert(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	runs, err = m.History(t.Context(), job.JobID, time.Time{}, "", 10, authority)
	if err != nil || len(runs) != 1 {
		t.Fatalf("archived history = %+v, %v", runs, err)
	}
}

func TestManagedScheduleManualRunFreezesAliasAndDuplicateSelection(t *testing.T) {
	provider, err := state.NewSQLiteProvider(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	store := &recordingScheduleManagementStore{jobs: provider.ScheduledJobs(), runs: provider.ScheduleRuns()}
	manager := NewManagement(provider.ScheduledJobs(), store, provider.ScheduleRuns(), provider.Jobs(), provider.Jobs())
	resolver := &mutableScheduleAliasResolver{locator: baldatelegram.NewLocator(9001, 0)}
	manager.resolver = resolver
	manager.now = func() time.Time { return time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC) }
	definition := schedulecmd.Definition{ID: "daily", Cron: "0 9 * * *", Content: "review", Alias: testManagedScheduleAlias}
	created, err := manager.Create(t.Context(), schedulecmd.Create{Definition: definition})
	if err != nil || created.Definition.Alias != testManagedScheduleAlias {
		t.Fatalf("created alias schedule = %+v, err=%v", created, err)
	}
	first, err := manager.RunNow(t.Context(), schedulecmd.RunNow{ID: "daily", RequestKey: "request-111"})
	if err != nil {
		t.Fatal(err)
	}
	run, found, err := provider.ScheduleRuns().GetByID(t.Context(), first.ID)
	if err != nil || !found || run.ReportLocatorRef != testTelegramReportLocator {
		t.Fatalf("first run = %+v, found=%t err=%v", run, found, err)
	}
	resolver.locator = baldatelegram.NewLocator(9002, 0)
	duplicate, err := manager.RunNow(t.Context(), schedulecmd.RunNow{ID: "daily", RequestKey: "request-111"})
	if err != nil || duplicate.ID != first.ID || resolver.calls != 1 {
		t.Fatalf("duplicate = %+v, calls=%d err=%v", duplicate, resolver.calls, err)
	}
	second, err := manager.RunNow(t.Context(), schedulecmd.RunNow{ID: "daily", RequestKey: "request-222"})
	if err != nil || second.ID == first.ID {
		t.Fatalf("second = %+v, err=%v", second, err)
	}
	run, found, err = provider.ScheduleRuns().GetByID(t.Context(), second.ID)
	if err != nil || !found || run.ReportLocatorRef != "telegram:9002:0" {
		t.Fatalf("second run = %+v, found=%t err=%v", run, found, err)
	}
}

func TestManualRunWithMissingAliasRecordsFailureWithoutChangingCron(t *testing.T) {
	provider, err := state.NewSQLiteProvider(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	store := &recordingScheduleManagementStore{jobs: provider.ScheduledJobs(), runs: provider.ScheduleRuns()}
	manager := NewManagement(provider.ScheduledJobs(), store, provider.ScheduleRuns(), provider.Jobs(), provider.Jobs())
	manager.resolver = &mutableScheduleAliasResolver{}
	now := time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC)
	manager.now = func() time.Time { return now }
	if _, err := manager.Create(t.Context(), schedulecmd.Create{Definition: schedulecmd.Definition{
		ID: "daily", Cron: "0 9 * * *", Content: "review", Alias: testManagedScheduleAlias,
	}}); err != nil {
		t.Fatal(err)
	}
	before, _, err := provider.ScheduledJobs().GetByID(t.Context(), "daily")
	if err != nil {
		t.Fatal(err)
	}
	result, err := manager.RunNow(t.Context(), schedulecmd.RunNow{ID: "daily", RequestKey: "request-111"})
	if err != nil || result.State != state.ScheduleRunFailed || result.SafeFailureCode != runFailureReportAliasUnavailable {
		t.Fatalf("missing alias run = %+v, err=%v", result, err)
	}
	after, _, err := provider.ScheduledJobs().GetByID(t.Context(), "daily")
	if err != nil || !after.NextRunAt.Equal(before.NextRunAt) || after.LastDispatchKey != before.LastDispatchKey {
		t.Fatalf("manual failure moved cron cursor: before=%+v after=%+v err=%v", before, after, err)
	}
}

func TestManagementProjectsPrepublicationCompletionTime(t *testing.T) {
	completed := time.Date(2026, 10, 8, 9, 5, 0, 0, time.UTC)
	m := &Management{}
	for _, stateName := range []string{state.ScheduleRunFailed, state.ScheduleRunCanceled} {
		t.Run(stateName, func(t *testing.T) {
			item, err := m.projectRun(t.Context(), state.ScheduleRunRecord{
				RunID: "run", Trigger: state.ScheduleRunTriggerCron,
				DispatchState: stateName, UpdatedAt: completed,
			})
			if err != nil || item.State != stateName || !item.CompletedAt.Equal(completed) {
				t.Fatalf("terminal run = %+v, %v", item, err)
			}
		})
	}
}

func TestManagementRunProjectionShowsFrozenReportLocator(t *testing.T) {
	manager := &Management{}
	item, err := manager.projectRun(t.Context(), state.ScheduleRunRecord{
		RunID: "run-1", Trigger: state.ScheduleRunTriggerManual,
		DispatchState: state.ScheduleRunPending, ReportLocatorRef: testTelegramReportLocator,
	})
	if err != nil || item.ReportLocatorRef != testTelegramReportLocator {
		t.Fatalf("projected run = %+v, err=%v", item, err)
	}
}

func TestManagementLifecyclePreservesDisabledSelectionAndArchive(t *testing.T) {
	ctx := t.Context()
	jobs := newSchedulerJobStore(t)
	now := time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC)
	store := &recordingScheduleManagementStore{jobs: jobs}
	m := NewManagement(jobs, store, nil, nil, nil)
	m.now = func() time.Time { return now }
	authority := schedulecmd.Authority{UserID: "admin", SessionID: "session", At: now}
	definition := schedulecmd.Definition{ID: "daily-review", Cron: "0 9 * * *", Content: "review",
		Locator: testTelegramReportLocator}
	created, err := m.Create(ctx, schedulecmd.Create{Definition: definition, Authority: authority})
	if err != nil || !created.Enabled || created.Version != 1 || created.Source != state.ScheduledJobSourceManaged ||
		!created.NextRunAt.Equal(time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("created = %+v, %v", created, err)
	}
	inventory, err := m.Inventory(ctx, authority)
	if err != nil || len(inventory) != 1 || inventory[0].Definition.Content != "" {
		t.Fatalf("inventory leaked content = %+v, %v", inventory, err)
	}
	disabled, err := m.SetEnabled(ctx, schedulecmd.ChangeSelection{ID: definition.ID, ExpectedVersion: 1, Enabled: false, Authority: authority})
	if err != nil || disabled.Enabled || disabled.Version != 2 {
		t.Fatalf("disabled = %+v, %v", disabled, err)
	}
	definition.Content = "updated review"
	updated, err := m.Update(ctx, schedulecmd.Update{ID: definition.ID, ExpectedVersion: 2, Definition: definition, Authority: authority})
	if err != nil || updated.Enabled || updated.Version != 3 || updated.Definition.Content != definition.Content {
		t.Fatalf("updated = %+v, %v", updated, err)
	}
	if _, err := m.Update(ctx, schedulecmd.Update{ID: definition.ID, ExpectedVersion: 2, Definition: definition, Authority: authority}); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("stale update = %v", err)
	}
	archived, err := m.Delete(ctx, schedulecmd.Delete{ID: definition.ID, ExpectedVersion: 3, Authority: authority})
	if err != nil || !archived.Deleted || archived.Enabled || archived.Version != 4 {
		t.Fatalf("archived = %+v, %v", archived, err)
	}
	configured := state.ScheduledJobRecord{JobID: "configured", Source: state.ScheduledJobSourceConfig,
		Enabled: true, DefinitionVersion: 1, Content: "configured", ScheduleSpec: "0 10 * * *",
		Status: state.ScheduledJobStatusActive, NextRunAt: now.Add(2 * time.Hour)}
	if err := jobs.Upsert(ctx, configured); err != nil {
		t.Fatal(err)
	}
	configuredTombstone := configured
	configuredTombstone.JobID = "removed-configured"
	configuredTombstone.Enabled = false
	configuredTombstone.Deleted = true
	if err := jobs.Upsert(ctx, configuredTombstone); err != nil {
		t.Fatal(err)
	}

	assertInventoryIDs(t, m, authority, schedulecmd.InventoryActive, "configured")
	assertInventoryIDs(t, m, authority, schedulecmd.InventoryDeleted, definition.ID)
	assertInventoryIDs(t, m, authority, schedulecmd.InventoryAll, "configured", definition.ID)
	inventory, err = m.Inventory(ctx, authority)
	if err != nil || len(inventory) != 1 || inventory[0].Definition.ID != "configured" {
		t.Fatalf("default inventory after archive = %+v, %v", inventory, err)
	}
	if _, err := m.InventoryByFilter(ctx, authority, schedulecmd.InventoryFilter("invalid")); !errors.Is(err, schedulecmd.ErrInvalid) {
		t.Fatalf("invalid inventory filter = %v", err)
	}
	deleted, err := m.Get(ctx, definition.ID, authority)
	if err != nil || !deleted.Deleted || deleted.Definition.Content != definition.Content {
		t.Fatalf("passive deleted detail = %+v, %v", deleted, err)
	}

	recreatedDefinition := schedulecmd.Definition{ID: definition.ID, Cron: "30 10 * * *",
		Content: "fresh generation", Locator: "telegram:9002:0"}
	recreated, err := m.Create(ctx, schedulecmd.Create{Definition: recreatedDefinition, Authority: authority})
	if err != nil || recreated.Deleted || !recreated.Enabled || recreated.Version != archived.Version+1 ||
		recreated.Definition != recreatedDefinition {
		t.Fatalf("recreated = %+v, %v", recreated, err)
	}
	lastMutation := store.mutations[len(store.mutations)-1]
	if lastMutation.Kind != state.ScheduleRecreate || lastMutation.ExpectedVersion != archived.Version {
		t.Fatalf("recreate mutation = %+v", lastMutation)
	}
	if _, err := m.Create(ctx, schedulecmd.Create{Definition: recreatedDefinition, Authority: authority}); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("active collision = %v", err)
	}
	configuredDefinition := recreatedDefinition
	configuredDefinition.ID = configured.JobID
	if _, err := m.Create(ctx, schedulecmd.Create{Definition: configuredDefinition, Authority: authority}); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("configured collision = %v", err)
	}
	configuredDefinition.ID = configuredTombstone.JobID
	if _, err := m.Create(ctx, schedulecmd.Create{Definition: configuredDefinition, Authority: authority}); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("configured tombstone collision = %v", err)
	}
}

func assertInventoryIDs(t *testing.T, m *Management, authority schedulecmd.Authority,
	filter schedulecmd.InventoryFilter, want ...string) {
	t.Helper()
	items, err := m.InventoryByFilter(t.Context(), authority, filter)
	if err != nil {
		t.Fatalf("InventoryByFilter(%q) error = %v", filter, err)
	}
	if len(items) != len(want) {
		t.Fatalf("InventoryByFilter(%q) = %+v, want IDs %v", filter, items, want)
	}
	for i := range want {
		if items[i].Definition.ID != want[i] || items[i].Definition.Content != "" {
			t.Fatalf("InventoryByFilter(%q)[%d] = %+v, want content-free ID %q", filter, i, items[i], want[i])
		}
	}
}

func TestManagementCreatesScheduleWithoutReportLocator(t *testing.T) {
	jobs := newSchedulerJobStore(t)
	m := NewManagement(jobs, &recordingScheduleManagementStore{jobs: jobs}, nil, nil, nil)
	authority := schedulecmd.Authority{At: time.Now().UTC()}
	item, err := m.Create(t.Context(), schedulecmd.Create{Definition: schedulecmd.Definition{
		ID: "local-only", Cron: "0 9 * * *", Content: "review local state", KeepSession: true,
	}, Authority: authority})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if item.Definition.Locator != "" {
		t.Fatalf("locator = %q, want omitted", item.Definition.Locator)
	}
	stored, found, err := jobs.GetByID(t.Context(), "local-only")
	if err != nil || !found || stored.ReportToEnabled || !stored.KeepSession {
		t.Fatalf("stored schedule = %+v, found=%v, err=%v", stored, found, err)
	}
}

func TestManagementClearsIdleRetainedSessionWhenFlagIsRemoved(t *testing.T) {
	provider, err := state.NewSQLiteProvider(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	store := &recordingScheduleManagementStore{jobs: provider.ScheduledJobs()}
	closer := &recordingRunCloser{}
	m := NewManagementWithResolverAndSessions(provider.ScheduledJobs(), store, nil, provider.Jobs(),
		provider.Jobs(), nil, closer)
	created, err := m.Create(t.Context(), schedulecmd.Create{Definition: schedulecmd.Definition{
		ID: "daily", Cron: "0 9 * * *", Content: "review", KeepSession: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	definition := created.Definition
	definition.KeepSession = false
	if _, err := m.Update(t.Context(), schedulecmd.Update{
		ID: "daily", ExpectedVersion: created.Version, Definition: definition,
	}); err != nil {
		t.Fatal(err)
	}
	sessionID := turncmd.PersistentScheduledExecutionSessionID("daily")
	want := sessionID + ":" + turncmd.ScheduledExecutionUserID(sessionID)
	if len(closer.calls) != 1 || closer.calls[0] != want {
		t.Fatalf("retained cleanup calls = %v, want %q", closer.calls, want)
	}
	tombstone := state.ScheduledJobRecord{JobID: "recreated", Source: state.ScheduledJobSourceManaged,
		KeepSession: true, Deleted: true, DefinitionVersion: 1, Content: "old",
		ScheduleSpec: "0 8 * * *", Status: state.ScheduledJobStatusActive, NextRunAt: time.Now().UTC().Add(time.Hour)}
	if err := provider.ScheduledJobs().Upsert(t.Context(), tombstone); err != nil {
		t.Fatal(err)
	}
	retainedID := turncmd.PersistentScheduledExecutionSessionID(tombstone.JobID)
	if _, err := provider.Jobs().CreateJob(t.Context(), state.JobRecord{
		ID: "active-recreated", SessionID: retainedID, Objective: "old run", Status: state.JobStatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	_, err = m.Create(t.Context(), schedulecmd.Create{Definition: schedulecmd.Definition{
		ID: tombstone.JobID, Cron: "0 10 * * *", Content: "new", KeepSession: true,
	}})
	if !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("recreate with active retained run = %v, want conflict", err)
	}
}

func TestManagementRetainsCleanupIntentWhenIdleCleanupFails(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		mutate func(*Management, schedulecmd.Item) error
	}{
		{
			name: "clear keep session",
			mutate: func(m *Management, current schedulecmd.Item) error {
				definition := current.Definition
				definition.KeepSession = false
				_, err := m.Update(t.Context(), schedulecmd.Update{
					ID: current.Definition.ID, ExpectedVersion: current.Version, Definition: definition,
				})
				return err
			},
		},
		{
			name: "delete schedule",
			mutate: func(m *Management, current schedulecmd.Item) error {
				_, err := m.Delete(t.Context(), schedulecmd.Delete{
					ID: current.Definition.ID, ExpectedVersion: current.Version,
				})
				return err
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			provider, err := state.NewSQLiteProvider(t.Context(), filepath.Join(t.TempDir(), "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = provider.Close() })
			closer := &flakyRunCloser{failOnce: true}
			m := NewManagementWithResolverAndSessions(provider.ScheduledJobs(),
				&recordingScheduleManagementStore{jobs: provider.ScheduledJobs()}, nil,
				provider.Jobs(), provider.Jobs(), nil, closer)
			created, err := m.Create(t.Context(), schedulecmd.Create{Definition: schedulecmd.Definition{
				ID: "daily", Cron: "0 9 * * *", Content: "review", KeepSession: true,
			}})
			if err != nil {
				t.Fatal(err)
			}
			if err := testCase.mutate(m, created); !errors.Is(err, schedulecmd.ErrUnavailable) {
				t.Fatalf("first mutation error = %v, want unavailable", err)
			}
			stored, found, err := provider.ScheduledJobs().GetByID(t.Context(), "daily")
			if err != nil || !found {
				t.Fatalf("load retained definition: found=%t err=%v", found, err)
			}
			if !stored.KeepSession || stored.Deleted || stored.DefinitionVersion != created.Version {
				t.Fatalf("definition changed after failed cleanup: %+v", stored)
			}
			if err := testCase.mutate(m, created); err != nil {
				t.Fatalf("retry mutation: %v", err)
			}
		})
	}
}

func TestManagementRejectsInvalidDefinitionAndConfigMutation(t *testing.T) {
	jobs := newSchedulerJobStore(t)
	now := time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC)
	m := NewManagement(jobs, &recordingScheduleManagementStore{jobs: jobs}, nil, nil, nil)
	m.now = func() time.Time { return now }
	authority := schedulecmd.Authority{At: now}
	definition := schedulecmd.Definition{ID: "bad/id", Cron: "@every 1m", Content: "review",
		Locator: testTelegramReportLocator}
	if _, err := m.Create(t.Context(), schedulecmd.Create{Definition: definition, Authority: authority}); !errors.Is(err, schedulecmd.ErrInvalid) {
		t.Fatalf("invalid definition = %v", err)
	}
	config := state.ScheduledJobRecord{JobID: "config-daily", Source: state.ScheduledJobSourceConfig,
		Enabled: true, DefinitionVersion: 1, SessionID: "tg-9001-0", ChannelType: state.ChannelTypeTelegram,
		AddressKey: testTelegramAddressKey, AddressJSON: `{}`, Content: "config", ScheduleSpec: "0 9 * * *",
		NextRunAt: now.Add(time.Hour)}
	if err := jobs.Upsert(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetEnabled(t.Context(), schedulecmd.ChangeSelection{ID: config.JobID, ExpectedVersion: 1, Authority: authority}); !errors.Is(err, schedulecmd.ErrForbidden) {
		t.Fatalf("config mutation = %v", err)
	}
}

func TestManagementValidatesSuppliedPublicReportLocator(t *testing.T) {
	jobs := newSchedulerJobStore(t)
	m := NewManagement(jobs, &recordingScheduleManagementStore{jobs: jobs}, nil, nil, nil)
	base := schedulecmd.Definition{ID: "daily", Cron: "0 9 * * *", Content: "review"}
	for _, locator := range []string{"owner", "telegram:bad", "unknown:key"} {
		definition := base
		definition.Locator = locator
		if _, err := m.Create(t.Context(), schedulecmd.Create{Definition: definition}); !errors.Is(err, schedulecmd.ErrInvalid) {
			t.Fatalf("locator %q: Create() = %v, want invalid", locator, err)
		}
	}
	if records, err := jobs.List(t.Context()); err != nil || len(records) != 0 {
		t.Fatalf("invalid locator wrote definitions: %+v, %v", records, err)
	}
	base.Locator = testTelegramReportLocator
	item, err := m.Create(t.Context(), schedulecmd.Create{Definition: base})
	if err != nil || item.Definition.Locator != base.Locator {
		t.Fatalf("Create() = %+v, %v", item, err)
	}
	stored, found, err := jobs.GetByID(t.Context(), base.ID)
	if err != nil || !found || !stored.ReportToEnabled || stored.AddressKey != testTelegramAddressKey || stored.ReportToAddressKey != testTelegramAddressKey {
		t.Fatalf("stored locator = %+v, %v", stored, err)
	}
}

func TestManualRunRequiresBoundConnectionBeforeAdmission(t *testing.T) {
	ctx := t.Context()
	p, err := state.NewSQLiteProvider(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	store := &recordingScheduleManagementStore{jobs: p.ScheduledJobs(), runs: p.ScheduleRuns()}
	manager := NewManagement(p.ScheduledJobs(), store, p.ScheduleRuns(), p.Jobs(), p.Jobs())
	resolver := &mutableScheduleAliasResolver{}
	manager.resolver = resolver
	def := schedulecmd.Definition{ID: "daily", Cron: "0 9 * * *", Content: "review", Locator: "telegram:9001:0", IntegrationID: "a"}
	item, err := manager.Create(ctx, schedulecmd.Create{Definition: def})
	if err != nil || item.Definition.IntegrationID != "a" {
		t.Fatalf("new schedule = %+v, %v", item, err)
	}
	request := schedulecmd.RunNow{ID: "daily", RequestKey: "request-111"}
	resolver.unavailable = "a"
	if _, err := manager.RunNow(ctx, request); !errors.Is(err, schedulecmd.ErrUnavailable) {
		t.Fatalf("disabled recipient = %v", err)
	}
	resolver.unavailable = ""
	run, err := manager.RunNow(ctx, request)
	if err != nil || run.ID == "" {
		t.Fatalf("readmission = %+v, %v", run, err)
	}
	got, found, err := p.ScheduleRuns().GetByID(ctx, run.ID)
	var snapshot state.ScheduledJobRecord
	if err != nil || !found || got.DispatchState != state.ScheduleRunPending || json.Unmarshal([]byte(got.PayloadJSON), &snapshot) != nil ||
		snapshot.IntegrationID != "a" || snapshot.ReportToIntegrationID != "a" {
		t.Fatalf("admitted snapshot = %+v, %v", snapshot, err)
	}
}

func TestManagementProviderSelectionPreservesDestinationAndGuardsRetainedContext(t *testing.T) {
	ctx := t.Context()
	p, err := state.NewSQLiteProvider(ctx, filepath.Join(t.TempDir(), "schedule.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	store := &recordingScheduleManagementStore{jobs: p.ScheduledJobs()}
	closer := &recordingRunCloser{}
	manager := NewManagementWithResolverAndSessions(store.jobs, store, nil, p.Jobs(), p.Jobs(), nil, closer)
	definition := schedulecmd.Definition{
		ID: "daily", Cron: "0 9 * * *", Content: "review", Alias: testManagedScheduleAlias,
		ProviderID: "alpha", KeepSession: true,
	}
	created, err := manager.Create(ctx, schedulecmd.Create{Definition: definition})
	if err != nil || created.Definition != definition {
		t.Fatalf("created = %+v, err=%v", created, err)
	}
	request := schedulecmd.Update{ID: definition.ID, ExpectedVersion: created.Version, Definition: definition}
	request.Definition.ProviderID = ""
	request.Definition.Content = "updated"
	preserved, err := manager.Update(ctx, request)
	if err != nil || preserved.Definition.ProviderID != "alpha" || preserved.Definition.Alias != definition.Alias {
		t.Fatalf("omitted provider = %+v, err=%v", preserved, err)
	}
	request.ProviderSpecified = true
	request.ExpectedVersion = preserved.Version
	if _, err := manager.Update(ctx, request); !errors.Is(err, schedulecmd.ErrInvalid) {
		t.Fatalf("unconfirmed automatic selection = %v", err)
	}
	request.Definition.ProviderID, request.Definition.KeepSession = "beta", false
	if _, err := manager.Update(ctx, request); !errors.Is(err, schedulecmd.ErrInvalid) {
		t.Fatalf("unconfirmed provider change and disabling retention = %v", err)
	}
	request.ConfirmSessionReset = true
	store.saveErr = schedulecmd.ErrConflict
	if _, err := manager.Update(ctx, request); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("competing edit = %v", err)
	}
	store.saveErr = nil
	current, err := manager.Get(ctx, definition.ID, request.Authority)
	if err != nil || len(closer.calls) != 0 || current.Version != preserved.Version || current.Definition != preserved.Definition {
		t.Fatalf("failed mutation changed definition or context = %+v, closed=%v, err=%v", current, closer.calls, err)
	}
	switched, err := manager.Update(ctx, request)
	if err != nil || switched.Definition != request.Definition || len(closer.calls) != 0 {
		t.Fatalf("switched = %+v, closed=%v, err=%v", switched, closer.calls, err)
	}
	request.ConfirmSessionReset = false
	request.ExpectedVersion = switched.Version
	request.Definition.ProviderID = ""
	automatic, err := manager.Update(ctx, request)
	if err != nil || automatic.Definition != request.Definition {
		t.Fatalf("explicit automatic selection = %+v, err=%v", automatic, err)
	}
}
