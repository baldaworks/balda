package scheduledjobs

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/auth"
	baldatelegram "github.com/baldaworks/balda/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/internal/apps/balda/envelopetarget"
	baldaexecution "github.com/baldaworks/balda/internal/apps/balda/execution"
	baldastate "github.com/baldaworks/balda/internal/apps/balda/state"
	"github.com/baldaworks/balda/internal/apps/balda/statetest"
	"github.com/rs/zerolog"
)

func TestScheduledJobSchedulerDispatchJob_PublishesCommandAndReschedules(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newSchedulerJobStore(t)
	locator := baldatelegram.NewLocator(9001, 77)
	now := time.Date(2026, time.May, 14, 12, 0, 0, 0, time.UTC)
	dueAt := now.Add(-time.Second)

	record := baldastate.ScheduledJobRecord{
		JobID:        "task-1",
		SessionID:    locator.SessionID,
		ChannelType:  locator.ChannelType,
		AddressKey:   locator.AddressKey,
		AddressJSON:  locator.AddressJSON,
		Content:      "summarize repo health",
		ScheduleSpec: "@every 2s",
		Status:       baldastate.ScheduledJobStatusActive,
		MaxRetries:   3,
		NextRunAt:    dueAt,
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	bus := &recordingHandlerCommandBus{}
	scheduler := newSchedulerForTest(t, store, bus, now)

	if err := scheduler.dispatchJob(ctx, record, now); err != nil {
		t.Fatalf("dispatchJob() error = %v", err)
	}
	if got := len(bus.commands); got != 1 {
		t.Fatalf("published commands = %d, want 1", got)
	}
	command := bus.commands[0]
	if got, want := command.Namespace, baldaexecution.NamespaceScheduleInbound; got != want {
		t.Fatalf("namespace = %q, want %q", got, want)
	}
	if got, want := command.Kind, baldaexecution.KindScheduledJob; got != want {
		t.Fatalf("kind = %q, want %q", got, want)
	}
	if command.ID == "" {
		t.Fatal("command id is empty")
	}
	if got, want := baldaexecution.EnvelopeSessionID(command), locator.SessionID; got != want {
		t.Fatalf("session_id = %q, want %q", got, want)
	}
	wantKey := record.JobID + "@" + dueAt.UTC().Format(time.RFC3339Nano)
	if got, want := command.DedupeKey, wantKey; got != want {
		t.Fatalf("dedupe_key = %q, want %q", got, want)
	}

	updated, ok, err := store.GetByID(ctx, record.JobID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID() = not found, want found")
	}
	if got, want := updated.NextRunAt, now.Add(2*time.Second); !got.Equal(want) {
		t.Fatalf("NextRunAt = %s, want %s", got, want)
	}
	if got := updated.LastDispatchKey; got != wantKey {
		t.Fatalf("LastDispatchKey = %q, want %q", got, wantKey)
	}
	if got := updated.RetryCount; got != 0 {
		t.Fatalf("RetryCount = %d, want 0", got)
	}
}

func TestScheduledJobSchedulerDispatchJob_OneShotPausesAfterDispatch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newSchedulerJobStore(t)
	locator := baldatelegram.NewLocator(9001, 55)
	now := time.Date(2026, time.May, 14, 12, 10, 0, 0, time.UTC)
	dueAt := now.Add(-time.Second)

	record := baldastate.ScheduledJobRecord{
		JobID:        "task-once",
		SessionID:    locator.SessionID,
		ChannelType:  locator.ChannelType,
		AddressKey:   locator.AddressKey,
		AddressJSON:  locator.AddressJSON,
		Content:      "wake once",
		ScheduleSpec: oneShotScheduleSpec,
		Status:       baldastate.ScheduledJobStatusActive,
		NextRunAt:    dueAt,
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	bus := &recordingHandlerCommandBus{}
	scheduler := newSchedulerForTest(t, store, bus, now)

	if err := scheduler.dispatchJob(ctx, record, now); err != nil {
		t.Fatalf("dispatchJob() error = %v", err)
	}
	if got := len(bus.commands); got != 1 {
		t.Fatalf("published commands = %d, want 1", got)
	}

	updated, ok, err := store.GetByID(ctx, record.JobID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID() = not found, want found")
	}
	if got, want := updated.Status, baldastate.ScheduledJobStatusPaused; got != want {
		t.Fatalf("Status = %q, want %q", got, want)
	}
	if got, want := updated.NextRunAt, dueAt; !got.Equal(want) {
		t.Fatalf("NextRunAt = %s, want %s", got, want)
	}
	wantKey := record.JobID + "@" + dueAt.UTC().Format(time.RFC3339Nano)
	if got := updated.LastDispatchKey; got != wantKey {
		t.Fatalf("LastDispatchKey = %q, want %q", got, wantKey)
	}
	if updated.LastRunAt.IsZero() {
		t.Fatal("LastRunAt is zero, want set")
	}
}

func TestScheduledJobSchedulerMarkSuccess_OneShotStaysPaused(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newSchedulerJobStore(t)
	locator := baldatelegram.NewLocator(9001, 56)
	now := time.Date(2026, time.May, 14, 12, 11, 0, 0, time.UTC)

	record := baldastate.ScheduledJobRecord{
		JobID:        "task-once-success",
		SessionID:    locator.SessionID,
		ChannelType:  locator.ChannelType,
		AddressKey:   locator.AddressKey,
		AddressJSON:  locator.AddressJSON,
		Content:      "wake once",
		ScheduleSpec: oneShotScheduleSpec,
		Status:       baldastate.ScheduledJobStatusPaused,
		NextRunAt:    now.Add(-time.Second),
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	scheduler := newSchedulerForTest(t, store, &recordingHandlerCommandBus{}, now)
	if err := scheduler.MarkSuccess(ctx, record.JobID); err != nil {
		t.Fatalf("MarkSuccess() error = %v", err)
	}

	updated, ok, err := store.GetByID(ctx, record.JobID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID() = not found, want found")
	}
	if got, want := updated.Status, baldastate.ScheduledJobStatusPaused; got != want {
		t.Fatalf("Status = %q, want %q", got, want)
	}
}

func TestScheduledJobSchedulerDispatchJob_PublishesWithoutRestoringSession(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newSchedulerJobStore(t)
	locator := baldatelegram.NewLocator(9001, 88)
	now := time.Date(2026, time.May, 14, 12, 30, 0, 0, time.UTC)

	record := baldastate.ScheduledJobRecord{
		JobID:        "task-restore",
		SessionID:    locator.SessionID,
		ChannelType:  locator.ChannelType,
		AddressKey:   locator.AddressKey,
		AddressJSON:  locator.AddressJSON,
		Content:      "restore and run",
		ScheduleSpec: "@every 10s",
		Status:       baldastate.ScheduledJobStatusActive,
		NextRunAt:    now.Add(-2 * time.Second),
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	bus := &recordingHandlerCommandBus{}
	scheduler := newSchedulerForTest(t, store, bus, now)

	if err := scheduler.dispatchJob(ctx, record, now); err != nil {
		t.Fatalf("dispatchJob() error = %v", err)
	}
	if got := len(bus.commands); got != 1 {
		t.Fatalf("published commands = %d, want 1", got)
	}
}

func TestScheduledJobSchedulerReconcileConfiguredTasks_LocatorTarget(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newSchedulerJobStore(t)
	now := time.Date(2026, time.May, 14, 15, 0, 0, 0, time.UTC)

	scheduler := &ScheduledJobScheduler{
		jobStore: store,
		owner:    newOwnerStoreForTest(t, 101, 9001),
		logger:   zerolog.Nop(),
		now:      func() time.Time { return now },
		config: ScheduledJobSchedulerConfig{
			Jobs: []ConfiguredScheduledJob{
				{
					ID:          "managed-task",
					Cron:        "@every 2s",
					Target:      "locator",
					Key:         "telegram:-1002667079342:8939",
					Content:     "review queue",
					KeepSession: true,
				},
			},
		},
	}

	if err := scheduler.reconcileConfiguredJobs(ctx); err != nil {
		t.Fatalf("reconcileConfiguredJobs() error = %v", err)
	}

	managed, ok, err := store.GetByID(ctx, "managed-task")
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID() = not found, want found")
	}
	if got, want := managed.SessionID, testLocatorTopicSessionID; got != want {
		t.Fatalf("SessionID = %q, want %q", got, want)
	}
	if got, want := managed.AddressKey, "-1002667079342:8939"; got != want {
		t.Fatalf("AddressKey = %q, want %q", got, want)
	}
	if !managed.ReportToEnabled {
		t.Fatal("ReportToEnabled = false, want true")
	}
	if !managed.KeepSession {
		t.Fatal("KeepSession = false, want true")
	}
	if got, want := managed.ReportToAddressKey, "-1002667079342:8939"; got != want {
		t.Fatalf("ReportToAddressKey = %q, want %q", got, want)
	}
}

func TestConfiguredScheduleWithoutLocatorDispatchesWithoutDestination(t *testing.T) {
	store := newSchedulerJobStore(t)
	now := time.Date(2026, time.May, 14, 15, 0, 0, 0, time.UTC)
	bus := &recordingHandlerCommandBus{}
	scheduler := &ScheduledJobScheduler{jobStore: store, dispatcher: bus,
		logger: zerolog.Nop(), now: func() time.Time { return now },
		config: ScheduledJobSchedulerConfig{Jobs: []ConfiguredScheduledJob{{
			ID: "local-daily", Cron: "0 9 * * *", Content: "review",
		}}},
	}
	if err := scheduler.reconcileConfiguredJobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	job, found, err := store.GetByID(t.Context(), "local-daily")
	if err != nil || !found || job.ReportToEnabled || job.ChannelType != "" {
		t.Fatalf("reconciled no-report definition = %+v, found=%v, err=%v", job, found, err)
	}
	job.NextRunAt = now.Add(-time.Minute)
	if err := store.Upsert(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.dispatchJob(t.Context(), job, now); err != nil {
		t.Fatal(err)
	}
	if len(bus.commands) != 1 || bus.commands[0].Meta == nil {
		t.Fatalf("dispatched commands = %+v", bus.commands)
	}
}

func TestScheduledJobSchedulerRejectsInvalidRecurringLocatorWithoutOwnerFallback(t *testing.T) {
	s := &ScheduledJobScheduler{owner: newOwnerStoreForTest(t, 101, 9001)}
	_, err := s.resolveScheduledJobTarget(t.Context(), baldastate.ScheduledJobRecord{
		JobID: "daily", Source: baldastate.ScheduledJobSourceManaged,
		ChannelType: "telegram", AddressKey: "", AddressJSON: `{}`, SessionID: "tg-9001-0",
	})
	if err == nil || !strings.Contains(err.Error(), "invalid locator") {
		t.Fatalf("invalid recurring locator resolved via owner: %v", err)
	}
}

func TestScheduledJobSchedulerDispatchJob_IdempotentForSameDueSlot(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newSchedulerJobStore(t)
	locator := baldatelegram.NewLocator(9001, 99)
	now := time.Date(2026, time.May, 14, 13, 0, 0, 0, time.UTC)
	dueAt := now.Add(-time.Second)

	record := baldastate.ScheduledJobRecord{
		JobID:        "task-idempotent",
		SessionID:    locator.SessionID,
		ChannelType:  locator.ChannelType,
		AddressKey:   locator.AddressKey,
		AddressJSON:  locator.AddressJSON,
		Content:      "same slot should dispatch once",
		ScheduleSpec: "@every 5s",
		Status:       baldastate.ScheduledJobStatusActive,
		NextRunAt:    dueAt,
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	bus := &recordingHandlerCommandBus{}
	scheduler := newSchedulerForTest(t, store, bus, now)

	if err := scheduler.dispatchJob(ctx, record, now); err != nil {
		t.Fatalf("dispatchJob() first call error = %v", err)
	}
	if err := scheduler.dispatchJob(ctx, record, now); err != nil {
		t.Fatalf("dispatchJob() second call error = %v", err)
	}
	if got := len(bus.commands); got != 1 {
		t.Fatalf("published commands after duplicate dispatch = %d, want 1", got)
	}

	updated, ok, err := store.GetByID(ctx, record.JobID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID() = not found, want found")
	}
	wantKey := record.JobID + "@" + dueAt.UTC().Format(time.RFC3339Nano)
	if got, want := updated.LastDispatchKey, wantKey; got != want {
		t.Fatalf("LastDispatchKey = %q, want %q", got, want)
	}
}

func TestScheduledJobSchedulerDispatchJob_DoesNotUndoConcurrentDisable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSchedulerJobStore(t)
	locator := baldatelegram.NewLocator(9001, 99)
	now := time.Date(2026, time.May, 14, 13, 0, 0, 0, time.UTC)
	record := baldastate.ScheduledJobRecord{
		JobID: "task-disable", Source: baldastate.ScheduledJobSourceManaged,
		Enabled: true, DefinitionVersion: 1, SessionID: locator.SessionID,
		ChannelType: locator.ChannelType, AddressKey: locator.AddressKey,
		AddressJSON: locator.AddressJSON, Content: "old", ScheduleSpec: "@every 5s",
		Status: baldastate.ScheduledJobStatusActive, NextRunAt: now.Add(-time.Second),
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatal(err)
	}
	bus := &recordingHandlerCommandBus{onDispatch: func() {
		updated, found, err := store.GetByID(ctx, record.JobID)
		if err != nil || !found {
			t.Fatalf("GetByID() = %v, %v", found, err)
		}
		updated.Enabled = false
		updated.Content = "edited"
		updated.DefinitionVersion++
		if err := store.Upsert(ctx, updated); err != nil {
			t.Fatal(err)
		}
	}}
	scheduler := newSchedulerForTest(t, store, bus, now)
	if err := scheduler.dispatchJob(ctx, record, now); err != nil {
		t.Fatal(err)
	}
	got, found, err := store.GetByID(ctx, record.JobID)
	if err != nil || !found || got.Enabled || got.Content != "edited" || got.DefinitionVersion != 2 || got.LastDispatchKey != "" {
		t.Fatalf("concurrent edit overwritten: %+v, %v, %v", got, found, err)
	}
}

func TestScheduledJobSchedulerMarkFailure_RetryThenPause(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newSchedulerJobStore(t)
	locator := baldatelegram.NewLocator(9001, 101)
	start := time.Date(2026, time.May, 14, 14, 0, 0, 0, time.UTC)

	record := baldastate.ScheduledJobRecord{
		JobID:        "task-fail",
		SessionID:    locator.SessionID,
		ChannelType:  locator.ChannelType,
		AddressKey:   locator.AddressKey,
		AddressJSON:  locator.AddressJSON,
		Content:      "will fail",
		ScheduleSpec: "@every 1m",
		Status:       baldastate.ScheduledJobStatusActive,
		MaxRetries:   1,
		NextRunAt:    start,
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	clock := &schedulerClock{now: start}
	scheduler := &ScheduledJobScheduler{
		jobStore: store,
		logger:   zerolog.Nop(),
		now:      clock.Now,
	}

	firstCause := errors.New("boom one")
	if err := scheduler.markFailure(ctx, record.JobID, firstCause); !errors.Is(err, firstCause) {
		t.Fatalf("markFailure() error = %v, want %v", err, firstCause)
	}
	afterFirst, ok, err := store.GetByID(ctx, record.JobID)
	if err != nil {
		t.Fatalf("GetByID() after first failure error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID() after first failure = not found")
	}
	if got := afterFirst.RetryCount; got != 1 {
		t.Fatalf("RetryCount after first failure = %d, want 1", got)
	}
	if got := afterFirst.Status; got != baldastate.ScheduledJobStatusActive {
		t.Fatalf("Status after first failure = %q, want active", got)
	}
	if got, want := afterFirst.NextRunAt, start.Add(time.Second); !got.Equal(want) {
		t.Fatalf("NextRunAt after first failure = %s, want %s", got, want)
	}
	if !strings.Contains(afterFirst.LastError, "boom one") {
		t.Fatalf("LastError after first failure = %q, want boom one", afterFirst.LastError)
	}

	clock.now = start.Add(10 * time.Second)
	secondCause := errors.New("boom two")
	if err := scheduler.markFailure(ctx, record.JobID, secondCause); !errors.Is(err, secondCause) {
		t.Fatalf("markFailure() second error = %v, want %v", err, secondCause)
	}
	afterSecond, ok, err := store.GetByID(ctx, record.JobID)
	if err != nil {
		t.Fatalf("GetByID() after second failure error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID() after second failure = not found")
	}
	if got := afterSecond.RetryCount; got != 2 {
		t.Fatalf("RetryCount after second failure = %d, want 2", got)
	}
	if got := afterSecond.Status; got != baldastate.ScheduledJobStatusPaused {
		t.Fatalf("Status after second failure = %q, want paused", got)
	}
}

func TestScheduledJobSchedulerRecordExecutionFailureDoesNotScheduleRetry(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newSchedulerJobStore(t)
	locator := baldatelegram.NewLocator(9001, 102)
	start := time.Date(2026, time.May, 14, 14, 30, 0, 0, time.UTC)
	nextRun := start.Add(30 * time.Minute)

	record := baldastate.ScheduledJobRecord{
		JobID:        "task-exec-fail",
		SessionID:    locator.SessionID,
		ChannelType:  locator.ChannelType,
		AddressKey:   locator.AddressKey,
		AddressJSON:  locator.AddressJSON,
		Content:      "will fail in actor",
		ScheduleSpec: "@every 1h",
		Status:       baldastate.ScheduledJobStatusActive,
		MaxRetries:   1,
		RetryCount:   1,
		NextRunAt:    nextRun,
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	clock := &schedulerClock{now: start}
	scheduler := &ScheduledJobScheduler{
		jobStore: store,
		logger:   zerolog.Nop(),
		now:      clock.Now,
	}

	cause := errors.New("actor execution failed")
	if err := scheduler.RecordExecutionFailure(ctx, record.JobID, cause); !errors.Is(err, cause) {
		t.Fatalf("RecordExecutionFailure() error = %v, want %v", err, cause)
	}
	got, ok, err := store.GetByID(ctx, record.JobID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID() = not found, want found")
	}
	if got.RetryCount != record.RetryCount {
		t.Fatalf("RetryCount = %d, want unchanged %d", got.RetryCount, record.RetryCount)
	}
	if !got.NextRunAt.Equal(nextRun) {
		t.Fatalf("NextRunAt = %s, want unchanged %s", got.NextRunAt, nextRun)
	}
	if got.Status != baldastate.ScheduledJobStatusActive || !strings.Contains(got.LastError, "actor execution failed") {
		t.Fatalf("task after execution failure = %+v, want active with last error", got)
	}
}

func TestScheduledJobSchedulerReconcileConfiguredTasks_UpsertsAndDeletes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newSchedulerJobStore(t)
	now := time.Date(2026, time.May, 14, 16, 0, 0, 0, time.UTC)
	locator := baldatelegram.NewLocator(9001, 222)

	orphaned := baldastate.ScheduledJobRecord{
		JobID:        "orphaned-task",
		SessionID:    locator.SessionID,
		ChannelType:  locator.ChannelType,
		AddressKey:   locator.AddressKey,
		AddressJSON:  locator.AddressJSON,
		Content:      "remove me",
		ScheduleSpec: "@every 10s",
		Status:       baldastate.ScheduledJobStatusActive,
		MaxRetries:   3,
		NextRunAt:    now.Add(10 * time.Second),
	}
	if err := store.Upsert(ctx, orphaned); err != nil {
		t.Fatalf("Upsert(orphaned) error = %v", err)
	}

	scheduler := &ScheduledJobScheduler{
		jobStore: store,
		owner:    newOwnerStoreForTest(t, 101, 9001),
		logger:   zerolog.Nop(),
		now:      func() time.Time { return now },
		config: ScheduledJobSchedulerConfig{
			Jobs: []ConfiguredScheduledJob{
				{
					ID:      "managed-task",
					Cron:    "@every 2s",
					Target:  envelopetarget.TargetLocator,
					Key:     "telegram:9001:0",
					Content: "review queue",
				},
			},
		},
	}

	if err := scheduler.reconcileConfiguredJobs(ctx); err != nil {
		t.Fatalf("reconcileConfiguredJobs() error = %v", err)
	}

	managed, ok, err := store.GetByID(ctx, "managed-task")
	if err != nil {
		t.Fatalf("GetByID(managed) error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID(managed) = not found, want found")
	}
	if got, want := managed.ScheduleSpec, "@every 2s"; got != want {
		t.Fatalf("ScheduleSpec = %q, want %q", got, want)
	}
	if got, want := managed.Content, "review queue"; got != want {
		t.Fatalf("Content = %q, want %q", got, want)
	}
	if !managed.ReportToEnabled {
		t.Fatal("ReportToEnabled = false, want true")
	}
	if got, want := managed.ReportToAddressKey, "9001:0"; got != want {
		t.Fatalf("ReportToAddressKey = %q, want %q", got, want)
	}
	if got, want := managed.Status, baldastate.ScheduledJobStatusActive; got != want {
		t.Fatalf("Status = %q, want %q", got, want)
	}
	if got, want := managed.MaxRetries, defaultSchedulerMaxRetries; got != want {
		t.Fatalf("MaxRetries = %d, want %d", got, want)
	}
	if got, want := managed.NextRunAt, now.Add(2*time.Second); !got.Equal(want) {
		t.Fatalf("NextRunAt = %s, want %s", got, want)
	}

	_, orphanedExists, err := store.GetByID(ctx, orphaned.JobID)
	if err != nil {
		t.Fatalf("GetByID(orphaned) error = %v", err)
	}
	if orphanedExists {
		t.Fatal("orphaned task still exists after reconcile")
	}
}

func TestScheduledJobSchedulerReconcilePreservesManagedAndArchivesRemovedConfig(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSchedulerJobStore(t)
	now := time.Date(2026, time.May, 14, 16, 0, 0, 0, time.UTC)
	locator := baldatelegram.NewLocator(9001, 222)
	for _, item := range []struct{ id, source string }{
		{"ui-task", baldastate.ScheduledJobSourceManaged},
		{"old-config", baldastate.ScheduledJobSourceConfig},
	} {
		if err := store.Upsert(ctx, baldastate.ScheduledJobRecord{
			JobID: item.id, Source: item.source, Enabled: true, DefinitionVersion: 1,
			SessionID: locator.SessionID, ChannelType: locator.ChannelType,
			AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON,
			Content: "review", ScheduleSpec: "0 9 * * *", Status: baldastate.ScheduledJobStatusActive,
			NextRunAt: now.Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	scheduler := &ScheduledJobScheduler{jobStore: store, logger: zerolog.Nop(), now: func() time.Time { return now }}
	if err := scheduler.reconcileConfiguredJobs(ctx); err != nil {
		t.Fatal(err)
	}
	managed, found, err := store.GetByID(ctx, "ui-task")
	if err != nil || !found || managed.Deleted || managed.Source != baldastate.ScheduledJobSourceManaged {
		t.Fatalf("managed = %+v, %v, %v", managed, found, err)
	}
	removed, found, err := store.GetByID(ctx, "old-config")
	if err != nil || !found || !removed.Deleted || removed.Source != baldastate.ScheduledJobSourceConfig {
		t.Fatalf("removed config = %+v, %v, %v", removed, found, err)
	}
}

func TestScheduledJobSchedulerReconcileRejectsManagedIDCollision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSchedulerJobStore(t)
	now := time.Date(2026, time.May, 14, 16, 0, 0, 0, time.UTC)
	locator := baldatelegram.NewLocator(9001, 222)
	if err := store.Upsert(ctx, baldastate.ScheduledJobRecord{
		JobID: "same", Source: baldastate.ScheduledJobSourceManaged, Enabled: true,
		SessionID: locator.SessionID, ChannelType: locator.ChannelType,
		AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON,
		Content: "ui content", ScheduleSpec: "0 9 * * *", NextRunAt: now.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	scheduler := &ScheduledJobScheduler{jobStore: store, owner: newOwnerStoreForTest(t, 101, 9001), logger: zerolog.Nop(), now: func() time.Time { return now }, config: ScheduledJobSchedulerConfig{Jobs: []ConfiguredScheduledJob{{ID: "same", Cron: "0 9 * * *", Target: envelopetarget.TargetAlias, Key: envelopetarget.AliasOwner, Content: "config content"}}}}
	if err := scheduler.reconcileConfiguredJobs(ctx); err == nil || !strings.Contains(err.Error(), "collision") {
		t.Fatalf("reconcile = %v, want collision", err)
	}
	got, _, err := store.GetByID(ctx, "same")
	if err != nil || got.Content != "ui content" {
		t.Fatalf("managed row changed: %+v, %v", got, err)
	}
}

func TestScheduledJobSchedulerReconcilePreservesMigratedRuntimeForSameTarget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSchedulerJobStore(t)
	now := time.Date(2026, time.May, 14, 16, 0, 0, 0, time.UTC)
	owner := newOwnerStoreForTest(t, 101, 9001)
	locator := baldatelegram.NewLocator(9001, 0)
	previous := baldastate.ScheduledJobRecord{
		JobID: "configured", Source: baldastate.ScheduledJobSourceConfig,
		Enabled: true, DefinitionVersion: 1, TargetKind: "locator", TargetKey: "telegram:9001:0",
		IntegrationID: "a", SessionID: "session-a", ChannelType: locator.ChannelType,
		AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON,
		ReportToEnabled: true, ReportToTargetKind: "locator", ReportToTargetKey: "telegram:9001:0",
		ReportToIntegrationID: "b", ReportToSessionID: "session-b", ReportToChannelType: locator.ChannelType,
		ReportToAddressKey: locator.AddressKey, ReportToAddressJSON: locator.AddressJSON,
		Content: "review", ScheduleSpec: "0 9 * * *", Status: baldastate.ScheduledJobStatusPaused,
		RetryCount: 2, LastDispatchKey: "configured@old", NextRunAt: now.Add(time.Hour),
	}
	if err := store.Upsert(ctx, previous); err != nil {
		t.Fatal(err)
	}
	scheduler := &ScheduledJobScheduler{jobStore: store, owner: owner, logger: zerolog.Nop(),
		now: func() time.Time { return now }, config: ScheduledJobSchedulerConfig{Jobs: []ConfiguredScheduledJob{{
			ID: "configured", Cron: "0 9 * * *", Target: envelopetarget.TargetLocator, Key: "telegram:9001:0", Content: "review",
		}}}}
	if err := scheduler.reconcileConfiguredJobs(ctx); err != nil {
		t.Fatal(err)
	}
	got, found, err := store.GetByID(ctx, "configured")
	if err != nil || !found || got.DefinitionVersion != 1 || got.Status != baldastate.ScheduledJobStatusPaused ||
		got.IntegrationID != "a" || got.SessionID != "session-a" || got.ReportToIntegrationID != "b" || got.ReportToSessionID != "session-b" ||
		got.RetryCount != 2 || got.LastDispatchKey != "configured@old" || !got.NextRunAt.Equal(previous.NextRunAt) ||
		got.TargetKind != envelopetarget.TargetLocator || got.TargetKey != "telegram:9001:0" {
		t.Fatalf("migrated config reset = %+v, %v, %v", got, found, err)
	}
}

func TestNextRunAtFromSpec_ParsesCronExpression(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.May, 14, 16, 3, 10, 0, time.UTC)
	nextRunAt, err := nextRunAtFromSpec("*/5 * * * *", now)
	if err != nil {
		t.Fatalf("nextRunAtFromSpec() error = %v", err)
	}
	want := time.Date(2026, time.May, 14, 16, 5, 0, 0, time.UTC)
	if !nextRunAt.Equal(want) {
		t.Fatalf("nextRunAt = %s, want %s", nextRunAt, want)
	}
}

func TestNormalizeScheduledJobSchedulerConfig_AllowsNoReportLocator(t *testing.T) {
	t.Parallel()

	got, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{
		Jobs: []ConfiguredScheduledJob{
			{
				ID:      "task-1",
				Cron:    "@every 1m",
				Content: "check",
			},
		},
	})
	if err != nil || len(got.Jobs) != 1 || got.Jobs[0].Target != "" || got.Jobs[0].Key != "" {
		t.Fatalf("normalizeScheduledJobSchedulerConfig() = %+v, %v", got, err)
	}
}

func TestNormalizeScheduledJobSchedulerConfig_TrimsEnvelope(t *testing.T) {
	t.Parallel()

	got, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{
		Jobs: []ConfiguredScheduledJob{
			{
				ID:          " task-1 ",
				Cron:        " @every 1m ",
				Target:      " locator ",
				Key:         " telegram:9001:0 ",
				Content:     " check ",
				KeepSession: true,
			},
		},
	})
	if err != nil {
		t.Fatalf("normalizeScheduledJobSchedulerConfig() error = %v", err)
	}
	if len(got.Jobs) != 1 {
		t.Fatalf("tasks = %d, want 1", len(got.Jobs))
	}
	task := got.Jobs[0]
	if task.ID != "task-1" || task.Target != envelopetarget.TargetLocator || task.Key != "telegram:9001:0" || task.Content != "check" || !task.KeepSession {
		t.Fatalf("task = %+v, want trimmed envelope", task)
	}
}

func TestNormalizeConfiguredScheduleAllowsManagedReportAliasBeforeItExists(t *testing.T) {
	got, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{
		Jobs: []ConfiguredScheduledJob{{
			ID: "daily", Cron: "0 9 * * *", Content: "review",
			ReportTo: &ConfiguredScheduledJobTarget{Target: envelopetarget.TargetManagedAlias, Key: testManagedScheduleAlias},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].ReportTo == nil ||
		got.Jobs[0].ReportTo.Target != envelopetarget.TargetManagedAlias ||
		got.Jobs[0].ReportTo.Key != testManagedScheduleAlias {
		t.Fatalf("normalized report alias = %+v", got.Jobs)
	}
}

func TestNormalizeConfiguredScheduleRejectsMalformedAliasName(t *testing.T) {
	_, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{
		Jobs: []ConfiguredScheduledJob{{ID: "daily", Cron: "0 9 * * *", Content: "review",
			ReportTo: &ConfiguredScheduledJobTarget{Target: envelopetarget.TargetManagedAlias, Key: "Owner@Telegram"}}},
	})
	if err == nil || !strings.Contains(err.Error(), "report_to.key") {
		t.Fatalf("malformed alias = %v, want key error", err)
	}
}

func TestReconcileConfiguredScheduleStoresUnresolvedReportAlias(t *testing.T) {
	store := newSchedulerJobStore(t)
	scheduler := newSchedulerForTest(t, store, nil, time.Date(2026, time.May, 14, 12, 0, 0, 0, time.UTC))
	scheduler.config = ScheduledJobSchedulerConfig{Jobs: []ConfiguredScheduledJob{{
		ID: "daily", Cron: "0 9 * * *", Content: "review",
		ReportTo: &ConfiguredScheduledJobTarget{Target: envelopetarget.TargetManagedAlias, Key: testManagedScheduleAlias},
	}}}
	if err := scheduler.reconcileConfiguredJobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	record, found, err := store.GetByID(t.Context(), "daily")
	if err != nil || !found {
		t.Fatalf("stored schedule: found=%t err=%v", found, err)
	}
	if !record.ReportToEnabled || record.ReportToTargetKind != envelopetarget.TargetManagedAlias ||
		record.ReportToTargetKey != testManagedScheduleAlias || record.ReportToSessionID != "" {
		t.Fatalf("unresolved report reference = %+v", record)
	}
}

func TestReconcileConfiguredScheduleRetainsCleanupIntentAfterFailure(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		jobs        []ConfiguredScheduledJob
		wantDeleted bool
	}{
		{
			name: "clear keep session",
			jobs: []ConfiguredScheduledJob{{
				ID: "daily", Cron: "0 9 * * *", Content: "review",
			}},
		},
		{name: "remove schedule", wantDeleted: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = provider.Close() })
			now := time.Date(2026, time.May, 14, 12, 0, 0, 0, time.UTC)
			record := baldastate.ScheduledJobRecord{
				JobID: "daily", Source: baldastate.ScheduledJobSourceConfig, Enabled: true,
				KeepSession: true, DefinitionVersion: 1, Content: "review",
				ScheduleSpec: "0 9 * * *", Status: baldastate.ScheduledJobStatusActive,
				NextRunAt: now.Add(time.Hour),
			}
			if err := provider.ScheduledJobs().Upsert(t.Context(), record); err != nil {
				t.Fatal(err)
			}
			closer := &flakyRunCloser{failOnce: true}
			scheduler := newSchedulerForTest(t, provider.ScheduledJobs(), nil, now)
			scheduler.config = ScheduledJobSchedulerConfig{Jobs: testCase.jobs}
			scheduler.finalizer = &RunFinalizer{jobs: provider.Jobs(), sessions: closer}
			if err := scheduler.reconcileConfiguredJobs(t.Context()); err == nil {
				t.Fatal("reconcile succeeded despite retained-session cleanup failure")
			}
			stored, found, err := provider.ScheduledJobs().GetByID(t.Context(), "daily")
			if err != nil || !found {
				t.Fatalf("load retained definition: found=%t err=%v", found, err)
			}
			if !stored.KeepSession || stored.Deleted || stored.DefinitionVersion != 1 {
				t.Fatalf("definition changed after failed cleanup: %+v", stored)
			}
			if err := scheduler.reconcileConfiguredJobs(t.Context()); err != nil {
				t.Fatalf("retry reconcile: %v", err)
			}
			stored, found, err = provider.ScheduledJobs().GetByID(t.Context(), "daily")
			if err != nil || !found {
				t.Fatalf("load reconciled definition: found=%t err=%v", found, err)
			}
			if stored.KeepSession || stored.Deleted != testCase.wantDeleted {
				t.Fatalf("reconciled definition = %+v, want deleted=%t", stored, testCase.wantDeleted)
			}
		})
	}
}

func TestNormalizeScheduledJobSchedulerConfigRejectsAmbiguousAddress(t *testing.T) {
	base := ConfiguredScheduledJob{ID: "daily", Cron: "0 9 * * *", Target: "locator",
		Key: "telegram:9001:0", Content: "review"}
	for _, tc := range []struct {
		name string
		job  ConfiguredScheduledJob
		want string
	}{
		{name: "alias", job: func() ConfiguredScheduledJob { j := base; j.Target = "alias"; return j }(), want: "envelope.target must be locator"},
		{name: "session", job: func() ConfiguredScheduledJob { j := base; j.Target = "session"; return j }(), want: "envelope.target must be locator"},
		{name: "invalid locator", job: func() ConfiguredScheduledJob { j := base; j.Key = "telegram:bad"; return j }(), want: "envelope.key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{Jobs: []ConfiguredScheduledJob{tc.job}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("normalize = %v, want %q", err, tc.want)
			}
		})
	}
}

type schedulerClock struct {
	now time.Time
}

func (c *schedulerClock) Now() time.Time {
	return c.now
}

func newSchedulerForTest(
	t *testing.T,
	store baldastate.ScheduledJobStore,
	bus *recordingHandlerCommandBus,
	now time.Time,
) *ScheduledJobScheduler {
	t.Helper()
	if bus == nil {
		bus = &recordingHandlerCommandBus{}
	}
	return &ScheduledJobScheduler{
		jobStore:     store,
		dispatcher:   bus,
		owner:        newOwnerStoreForTest(t, 101, 9001),
		logger:       zerolog.Nop(),
		pollInterval: defaultSchedulerPollInterval,
		dueBatchSize: defaultSchedulerDueBatchSize,
		now:          func() time.Time { return now },
	}
}

func newOwnerStoreForTest(t *testing.T, userID int64, chatID int64) *auth.OwnerStore {
	t.Helper()

	store, err := auth.NewOwnerStore(&fakeOwnerKVStore{})
	if err != nil {
		t.Fatalf("NewOwnerStore() error = %v", err)
	}
	if _, err := store.RegisterOwner(userID, chatID); err != nil {
		t.Fatalf("RegisterOwner() error = %v", err)
	}
	return store
}

func newSchedulerJobStore(t *testing.T) baldastate.ScheduledJobStore {
	t.Helper()

	dbPath := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "state.db"))
	provider, err := baldastate.NewSQLiteProvider(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() {
		_ = provider.Close()
	})
	return provider.ScheduledJobs()
}
