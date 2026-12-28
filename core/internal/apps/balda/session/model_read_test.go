//go:build unit || (!integration && !e2e)

package session

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/runtime/v2/agentproduct"
	"github.com/rs/zerolog"
	adksession "google.golang.org/adk/v2/session"
)

type inspectTestController struct {
	mu           sync.Mutex
	snapshot     agentproduct.SessionControlSnapshot
	identities   []RuntimeSessionIdentity
	inspectCall  int
	validateCall int
	changeCall   int
}

func (c *inspectTestController) InspectSessionControl(_ context.Context, identity RuntimeSessionIdentity) agentproduct.SessionControlSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inspectCall++
	c.identities = append(c.identities, identity)
	return c.snapshot
}

func (c *inspectTestController) ValidateModel(context.Context, RuntimeSessionIdentity, string) agentproduct.ModelValidation {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.validateCall++
	return agentproduct.ModelValidation{}
}

func (c *inspectTestController) ChangeModel(context.Context, RuntimeSessionIdentity, string) RuntimeModelChange {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.changeCall++
	return RuntimeModelChange{}
}

func (c *inspectTestController) setSnapshot(snapshot agentproduct.SessionControlSnapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snapshot = snapshot
}

func (c *inspectTestController) counts() (inspect, validate, change int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inspectCall, c.validateCall, c.changeCall
}

func (c *inspectTestController) observedIdentities() []RuntimeSessionIdentity {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]RuntimeSessionIdentity(nil), c.identities...)
}

type inspectOperationStore struct {
	publicationStore
	unresolvedErr error
}

func (s *inspectOperationStore) GetUnresolvedBySession(ctx context.Context, sessionID string) (baldastate.RuntimeOperationRecord, bool, error) {
	if s.unresolvedErr != nil {
		return baldastate.RuntimeOperationRecord{}, false, s.unresolvedErr
	}
	return s.publicationStore.GetUnresolvedBySession(ctx, sessionID)
}

type inspectErrorSessionStore struct {
	*fakeSessionStore
	getErr error
}

func (s *inspectErrorSessionStore) GetBySessionID(ctx context.Context, sessionID string) (baldastate.SessionRecord, bool, error) {
	if s.getErr != nil {
		return baldastate.SessionRecord{}, false, s.getErr
	}
	return s.fakeSessionStore.GetBySessionID(ctx, sessionID)
}

type inspectModelFixture struct {
	manager        *Manager
	control        *inspectTestController
	store          *fakeSessionStore
	operations     *inspectOperationStore
	runtimeManager *fakeScopedRuntimeManager
	hooks          *modelStartHooks
	builder        *fakeAgentBuilder
	archive        *modelChangeArchive
	service        adksession.Service
	record         baldastate.SessionRecord
}

func newInspectModelFixture(t *testing.T, snapshot agentproduct.SessionControlSnapshot) *inspectModelFixture {
	t.Helper()
	locator := testTelegramLocator(10, 42)
	service := adksession.InMemoryService()
	created, err := service.Create(t.Context(), &adksession.CreateRequest{
		AppName: baldaRuntimeAppName, UserID: "user", SessionID: publicationArchiveID,
	})
	if err != nil {
		t.Fatal(err)
	}
	control := &inspectTestController{snapshot: snapshot}
	runtime := &BuiltRuntime{
		ModelController: control, SessionSvc: service, AppName: baldaRuntimeAppName,
		RuntimeSnapshotID: modelColdSnapshotID, ProviderBindingJSON: publicationBinding,
		RecipeModel: publicationOriginalModel,
	}
	runtimeManager := &fakeScopedRuntimeManager{
		fakeBaldaRuntimeManager: fakeBaldaRuntimeManager{providerID: "provider"},
		sessionRuntime:          runtime,
	}
	builder := &fakeAgentBuilder{
		agentMetadata:  AgentMetadata{Model: publicationOriginalModel},
		runtimeSession: created.Session,
	}
	requestedModel := publicationOriginalModel
	record := baldastate.SessionRecord{
		ArchiveID: publicationArchiveID, SessionID: locator.SessionID, UserID: "user",
		ChannelType: locator.ChannelType, AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON,
		AgentName: "auto", RuntimeSnapshotID: modelColdSnapshotID, ProviderBindingJSON: publicationBinding,
		RuntimeGeneration: 1, RequestedModel: &requestedModel, EffectiveModel: publicationOriginalModel,
		RuntimeOutcome: string(baldastate.RuntimeOperationOutcomeContextPreserved), Status: baldastate.SessionStatusActive,
	}
	store := &fakeSessionStore{recordsByID: map[string]baldastate.SessionRecord{record.SessionID: record}}
	operations := &inspectOperationStore{}
	archive := &modelChangeArchive{session: chatarchivecmd.Session{
		ID: record.ArchiveID, StableID: record.SessionID, RuntimeID: record.ArchiveID,
		Status:   chatarchivecmd.StatusActive,
		Location: chatarchivecmd.Location{Channel: record.ChannelType, AddressKey: record.AddressKey},
	}}
	hooks := &modelStartHooks{}
	manager := &Manager{
		archive: archive, agentBuilder: builder, runtimeManager: runtimeManager, workingDir: t.TempDir(),
		sessionStore: store, runtimeOperations: operations, logger: zerolog.Nop(),
		hooks: hooks, sessions: make(map[string]*TopicSession), operations: make(map[string]*sessionOperation),
	}
	return &inspectModelFixture{
		manager: manager, control: control, store: store, operations: operations,
		runtimeManager: runtimeManager, hooks: hooks, builder: builder, archive: archive,
		service: service, record: record,
	}
}

func (f *inspectModelFixture) updateRecord(update func(*baldastate.SessionRecord)) baldastate.SessionRecord {
	record := f.record
	if record.RequestedModel != nil {
		requested := *record.RequestedModel
		record.RequestedModel = &requested
	}
	update(&record)
	f.record = record
	f.store.recordsByID[record.SessionID] = record
	return record
}

func (f *inspectModelFixture) storedRecord() baldastate.SessionRecord {
	return f.store.recordsByID[f.record.SessionID]
}

func TestInspectModelColdOpensExactRuntimeReadOnly(t *testing.T) {
	f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{
		Status: agentproduct.ControlReady, ControlRevision: "revision-1", CurrentModel: "model-1",
		Models: []agentproduct.ModelDescriptor{
			{ID: "model-1", Label: "Model One"},
			{ID: "model-2"},
			{ID: "model-3", Label: "Model Three"},
		},
	})
	f.updateRecord(func(record *baldastate.SessionRecord) {
		requested := "model-2"
		record.RequestedModel = &requested
	})

	got, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
	if err != nil {
		t.Fatalf("InspectModel() error = %v", err)
	}
	if got.RequestedModel == nil || *got.RequestedModel != "model-2" {
		t.Fatalf("RequestedModel = %v, want model-2", got.RequestedModel)
	}
	if got.ActiveModel != "model-1" || got.ActiveModelKind != ModelObservationProviderObserved {
		t.Fatalf("active = %q/%q, want model-1/provider_observed", got.ActiveModel, got.ActiveModelKind)
	}
	wantModels := []ModelOption{{ID: "model-1", Label: "Model One"}, {ID: "model-2"}, {ID: "model-3", Label: "Model Three"}}
	if !reflect.DeepEqual(got.Models, wantModels) {
		t.Fatalf("Models = %+v, want %+v", got.Models, wantModels)
	}
	if f.builder.openRuntimeSessionCalls != 1 {
		t.Fatalf("OpenExistingRuntimeSession() calls = %d, want 1", f.builder.openRuntimeSessionCalls)
	}
	if len(f.runtimeManager.unpublishedRequests) != 1 {
		t.Fatalf("exact runtime open requests = %d, want 1", len(f.runtimeManager.unpublishedRequests))
	}
	request := f.runtimeManager.unpublishedRequests[0]
	if request.RuntimeSnapshotID != modelColdSnapshotID || request.ProviderBindingJSON != publicationBinding ||
		request.ModelOverride == nil || *request.ModelOverride != "model-2" || request.RecoveryFence {
		t.Fatalf("exact runtime open request = %+v", request)
	}
	if len(f.hooks.events) != 1 || f.hooks.events[0].Source != sessionHookResume {
		t.Fatalf("resume hooks = %+v, want one resume", f.hooks.events)
	}
	inspect, validate, change := f.control.counts()
	if inspect != 1 || validate != 0 || change != 0 {
		t.Fatalf("control calls inspect=%d validate=%d change=%d, want 1/0/0", inspect, validate, change)
	}
	identities := f.control.observedIdentities()
	if len(identities) != 1 || identities[0].SessionService != f.service ||
		identities[0].AppName != baldaRuntimeAppName || identities[0].UserID != "user" ||
		identities[0].SessionID != publicationArchiveID {
		t.Fatalf("observed identity = %+v", identities)
	}
	topic := f.manager.activeTopicSession(f.record.SessionID)
	if topic == nil {
		t.Fatal("cold inspect did not publish exact runtime")
	}
	if gotStored := f.storedRecord(); !reflect.DeepEqual(gotStored, f.record) {
		t.Fatalf("durable record changed during inspect: %+v", gotStored)
	}
	if calls := f.operations.callOrder(); len(calls) != 0 {
		t.Fatalf("runtime operation mutations = %v", calls)
	}

	// A repeated cold read is warm and must not reopen or replace the runtime.
	gotWarm, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
	if err != nil || !reflect.DeepEqual(gotWarm, got) {
		t.Fatalf("warm InspectModel() = %+v, %v; want %+v", gotWarm, err, got)
	}
	if len(f.runtimeManager.unpublishedRequests) != 1 || f.builder.openRuntimeSessionCalls != 1 {
		t.Fatalf("warm read reopened runtime: requests=%d opens=%d",
			len(f.runtimeManager.unpublishedRequests), f.builder.openRuntimeSessionCalls)
	}
	if len(f.hooks.events) != 1 || f.manager.activeTopicSession(f.record.SessionID) != topic {
		t.Fatalf("warm read replaced topic or ran hooks: hooks=%+v", f.hooks.events)
	}
	inspect, validate, change = f.control.counts()
	if inspect != 2 || validate != 0 || change != 0 {
		t.Fatalf("warm control calls inspect=%d validate=%d change=%d, want 2/0/0", inspect, validate, change)
	}
	if gotStored := f.storedRecord(); !reflect.DeepEqual(gotStored, f.record) {
		t.Fatalf("durable record changed after repeated inspect: %+v", gotStored)
	}
}

func TestInspectModelWarmReadsCurrentSnapshotWithoutReplacement(t *testing.T) {
	f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{
		Status: agentproduct.ControlReady, ControlRevision: "revision-1", CurrentModel: "model-1",
		Models: []agentproduct.ModelDescriptor{{ID: "model-1", Label: "Model One"}},
	})
	first, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	topic := f.manager.activeTopicSession(f.record.SessionID)
	if topic == nil {
		t.Fatal("missing active topic")
	}
	f.runtimeManager.unpublishedRequests = nil
	f.hooks.events = nil
	f.control.setSnapshot(agentproduct.SessionControlSnapshot{
		Status: agentproduct.ControlReady, CurrentModel: "model-2",
		Models: []agentproduct.ModelDescriptor{{ID: "model-2", Label: "Model Two"}},
	})

	got, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
	if err != nil {
		t.Fatalf("warm InspectModel() error = %v", err)
	}
	if got.ActiveModel != "model-2" || got.ActiveModelKind != ModelObservationLocallyExecuted ||
		len(got.Models) != 1 || got.Models[0].ID != "model-2" || got.Models[0].Label != "Model Two" {
		t.Fatalf("warm inspection = %+v", got)
	}
	if first.ActiveModel != "model-1" || first.ActiveModelKind != ModelObservationProviderObserved {
		t.Fatalf("first inspection = %+v", first)
	}
	if len(f.runtimeManager.unpublishedRequests) != 0 || f.manager.activeTopicSession(f.record.SessionID) != topic ||
		len(f.hooks.events) != 0 || f.builder.openRuntimeSessionCalls != 1 {
		t.Fatalf("warm read reopened/replaced runtime: requests=%d hooks=%+v opens=%d",
			len(f.runtimeManager.unpublishedRequests), f.hooks.events, f.builder.openRuntimeSessionCalls)
	}
	inspect, validate, change := f.control.counts()
	if inspect != 2 || validate != 0 || change != 0 {
		t.Fatalf("control calls inspect=%d validate=%d change=%d, want 2/0/0", inspect, validate, change)
	}
}

func TestInspectModelColdOpenFailuresDoNotMutate(t *testing.T) {
	t.Run("open error", func(t *testing.T) {
		f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady})
		f.runtimeManager.sessionErr = errors.New("secret provider failure details")
		got, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
		if !errors.Is(err, ErrRuntimeUnavailable) {
			t.Fatalf("InspectModel() error = %v, want unavailable", err)
		}
		if strings.Contains(err.Error(), "secret") || len(got.Models) != 0 || got.RequestedModel != nil ||
			got.ActiveModel != "" || got.ActiveModelKind != "" {
			t.Fatalf("failure result = %+v, %v", got, err)
		}
		if f.manager.activeTopicSession(f.record.SessionID) != nil || len(f.control.observedIdentities()) != 0 {
			t.Fatal("failed open published runtime or called controller")
		}
		if calls := f.operations.callOrder(); len(calls) != 0 {
			t.Fatalf("runtime operation mutations = %v", calls)
		}
		if gotStored := f.storedRecord(); !reflect.DeepEqual(gotStored, f.record) {
			t.Fatalf("durable record changed after failed open: %+v", gotStored)
		}
	})

	t.Run("binding mismatch aborts candidate", func(t *testing.T) {
		f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady})
		var closes atomic.Int32
		f.runtimeManager.sessionRuntime.ProviderBindingJSON = `{"RootProviderID":"provider","Entries":[{"ProviderID":"provider","Source":"managed","RevisionID":"other"}],"Reproducible":true,"Warnings":null}`
		f.runtimeManager.unpublishedClose = func() error { closes.Add(1); return nil }
		_, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
		if !errors.Is(err, ErrRuntimeUnavailable) {
			t.Fatalf("InspectModel() error = %v, want unavailable", err)
		}
		if closes.Load() != 1 || f.runtimeManager.lastCandidate == nil || !f.runtimeManager.lastCandidate.aborted {
			t.Fatalf("candidate cleanup = closes %d candidate %+v", closes.Load(), f.runtimeManager.lastCandidate)
		}
		if f.manager.activeTopicSession(f.record.SessionID) != nil || len(f.control.observedIdentities()) != 0 {
			t.Fatal("binding mismatch published runtime or called controller")
		}
		if gotStored := f.storedRecord(); !reflect.DeepEqual(gotStored, f.record) {
			t.Fatalf("durable record changed after binding mismatch: %+v", gotStored)
		}
	})
}

func TestInspectModelFailureMatrix(t *testing.T) {
	ready := agentproduct.SessionControlSnapshot{
		Status: agentproduct.ControlReady, CurrentModel: "model-1",
		Models: []agentproduct.ModelDescriptor{{ID: "model-1", Label: "Model One"}},
	}
	type mutation func(*inspectModelFixture)
	tests := []struct {
		name       string
		want       error
		snapshot   *agentproduct.SessionControlSnapshot
		setup      mutation
		wantOpened bool
	}{
		{name: "missing metadata", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			delete(f.store.recordsByID, f.record.SessionID)
		}},
		{name: "metadata read error", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			f.manager.sessionStore = &inspectErrorSessionStore{fakeSessionStore: f.store, getErr: errors.New("secret db error")}
		}},
		{name: "invalid locator", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			f.updateRecord(func(record *baldastate.SessionRecord) { record.ChannelType = "" })
		}},
		{name: "non-active status", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			f.updateRecord(func(record *baldastate.SessionRecord) { record.Status = "paused" })
		}},
		{name: "empty binding", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			f.updateRecord(func(record *baldastate.SessionRecord) { record.ProviderBindingJSON = "" })
		}},
		{name: "canonical binding mismatch", want: ErrRuntimeRecoveryRequired, setup: func(f *inspectModelFixture) {
			f.updateRecord(func(record *baldastate.SessionRecord) {
				record.ProviderBindingJSON = `{ "RootProviderID": "provider" }`
			})
		}},
		{name: "empty archive id", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			f.updateRecord(func(record *baldastate.SessionRecord) { record.ArchiveID = "" })
		}},
		{name: "archive missing", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			f.manager.archive = nil
		}},
		{name: "archive ended", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			f.archive.session.Status = chatarchivecmd.StatusEnded
		}},
		{name: "archive stable id mismatch", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			f.archive.session.StableID = "other-session"
		}},
		{name: "archive address mismatch", want: ErrRuntimeUnavailable, setup: func(f *inspectModelFixture) {
			f.archive.session.Location.AddressKey = "other-address"
		}},
		{name: "prepared unresolved operation", want: ErrRuntimeRecoveryRequired, setup: func(f *inspectModelFixture) {
			f.operations.operation = baldastate.RuntimeOperationRecord{
				OperationID: "pending", SessionID: f.record.SessionID, State: baldastate.RuntimeOperationPrepared,
			}
		}},
		{name: "applying unresolved operation", want: ErrRuntimeRecoveryRequired, setup: func(f *inspectModelFixture) {
			f.operations.operation = baldastate.RuntimeOperationRecord{
				OperationID: "pending", SessionID: f.record.SessionID, State: baldastate.RuntimeOperationApplying,
			}
		}},
		{name: "unresolved operation query error", want: ErrRuntimeRecoveryRequired, setup: func(f *inspectModelFixture) {
			f.operations.unresolvedErr = errors.New("journal secret")
		}},
		{name: "cleanup incomplete outcome", want: ErrRuntimeRecoveryRequired, setup: func(f *inspectModelFixture) {
			f.updateRecord(func(record *baldastate.SessionRecord) {
				record.RuntimeOutcome = string(baldastate.RuntimeOperationOutcomeCleanupIncomplete)
			})
		}},
		{name: "snapshot unsupported", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{Status: agentproduct.ControlUnsupported})
		}},
		{name: "snapshot busy", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{Status: agentproduct.ControlBusy})
		}},
		{name: "snapshot failed", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{Status: agentproduct.ControlFailed})
		}},
		{name: "snapshot closed", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{Status: agentproduct.ControlClosed})
		}},
		{name: "snapshot unknown status", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{Status: "future"})
		}},
		{name: "snapshot invalid control revision", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{
				Status: agentproduct.ControlReady, CurrentModel: "model-1", ControlRevision: "bad\nrevision",
				Models: []agentproduct.ModelDescriptor{{ID: "model-1"}},
			})
		}},
		{name: "snapshot over 64 models", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			models := make([]agentproduct.ModelDescriptor, 0, 65)
			for i := 0; i < 65; i++ {
				models = append(models, agentproduct.ModelDescriptor{ID: fmt.Sprintf("model-%02d", i)})
			}
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady, Models: models})
		}},
		{name: "snapshot duplicate ids", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{
				Status: agentproduct.ControlReady,
				Models: []agentproduct.ModelDescriptor{{ID: "model-1"}, {ID: " model-1 "}},
			})
		}},
		{name: "snapshot blank id", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{
				Status: agentproduct.ControlReady, Models: []agentproduct.ModelDescriptor{{ID: " "}},
			})
		}},
		{name: "snapshot control in id", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{
				Status: agentproduct.ControlReady, Models: []agentproduct.ModelDescriptor{{ID: "model\n1"}},
			})
		}},
		{name: "snapshot oversized id", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{
				Status: agentproduct.ControlReady, Models: []agentproduct.ModelDescriptor{{ID: strings.Repeat("x", 257)}},
			})
		}},
		{name: "snapshot untrimmed label", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{
				Status: agentproduct.ControlReady,
				Models: []agentproduct.ModelDescriptor{{ID: "model-1", Label: " Model One "}},
			})
		}},
		{name: "snapshot control in label", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{
				Status: agentproduct.ControlReady,
				Models: []agentproduct.ModelDescriptor{{ID: "model-1", Label: "bad\tlabel"}},
			})
		}},
		{name: "snapshot oversized label", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.control.setSnapshot(agentproduct.SessionControlSnapshot{
				Status: agentproduct.ControlReady,
				Models: []agentproduct.ModelDescriptor{{ID: "model-1", Label: strings.Repeat("x", 513)}},
			})
		}},
		{name: "missing model controller", want: ErrRuntimeUnavailable, wantOpened: true, setup: func(f *inspectModelFixture) {
			f.runtimeManager.sessionRuntime.ModelController = nil
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newInspectModelFixture(t, ready)
			if test.snapshot != nil {
				f.control.setSnapshot(*test.snapshot)
			}
			if test.setup != nil {
				test.setup(f)
			}
			_, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
			if !errors.Is(err, test.want) {
				t.Fatalf("InspectModel() error = %v, want %v", err, test.want)
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "journal") {
				t.Fatalf("InspectModel() leaked internal detail: %v", err)
			}
			topic := f.manager.activeTopicSession(f.record.SessionID)
			if test.wantOpened && topic == nil {
				t.Fatal("expected lazy exact runtime open before snapshot validation")
			}
			if !test.wantOpened && topic != nil {
				t.Fatal("failure opened a runtime unexpectedly")
			}
			if calls := f.operations.callOrder(); len(calls) != 0 {
				t.Fatalf("runtime operation mutations = %v", calls)
			}
			if test.wantOpened {
				if _, validate, change := f.control.counts(); validate != 0 || change != 0 {
					t.Fatalf("controller mutation calls validate=%d change=%d", validate, change)
				}
			}
			if stored, found := f.store.recordsByID[f.record.SessionID]; found {
				if !reflect.DeepEqual(stored, f.record) {
					t.Fatalf("durable record changed: %+v", stored)
				}
			} else if len(f.store.upsertedRecords) != 0 {
				t.Fatalf("failure upserted durable metadata: %+v", f.store.upsertedRecords)
			}
		})
	}
}

func TestInspectModelValidEdgeSnapshots(t *testing.T) {
	t.Run("zero models", func(t *testing.T) {
		f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady})
		f.updateRecord(func(record *baldastate.SessionRecord) { record.RequestedModel = nil })
		got, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
		if err != nil {
			t.Fatalf("InspectModel() error = %v", err)
		}
		if got.RequestedModel != nil || got.ActiveModel != "" || got.ActiveModelKind != "" || len(got.Models) != 0 {
			t.Fatalf("zero-model inspection = %+v", got)
		}
	})

	t.Run("blank label", func(t *testing.T) {
		f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{
			Status: agentproduct.ControlReady,
			Models: []agentproduct.ModelDescriptor{{ID: " model-1 "}},
		})
		got, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
		if err != nil {
			t.Fatalf("InspectModel() error = %v", err)
		}
		if len(got.Models) != 1 || got.Models[0] != (ModelOption{ID: "model-1"}) {
			t.Fatalf("blank-label models = %+v", got.Models)
		}
		if got.RequestedModel == nil || *got.RequestedModel != publicationOriginalModel {
			t.Fatalf("requested model = %v", got.RequestedModel)
		}
	})

	t.Run("64 models", func(t *testing.T) {
		models := make([]agentproduct.ModelDescriptor, 0, 64)
		for i := 0; i < 64; i++ {
			models = append(models, agentproduct.ModelDescriptor{ID: fmt.Sprintf("model-%02d", i), Label: fmt.Sprintf("Model %02d", i)})
		}
		f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{
			Status: agentproduct.ControlReady, CurrentModel: "model-63", Models: models,
		})
		got, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
		if err != nil {
			t.Fatalf("InspectModel() error = %v", err)
		}
		if len(got.Models) != 64 || got.Models[0].ID != "model-00" || got.Models[63].ID != "model-63" ||
			got.ActiveModel != "model-63" || got.ActiveModelKind != ModelObservationLocallyExecuted {
			t.Fatalf("64-model inspection = active %q/%q, count %d, first %q, last %q",
				got.ActiveModel, got.ActiveModelKind, len(got.Models), got.Models[0].ID, got.Models[63].ID)
		}
	})

	t.Run("blank requested pointer treated as no preference", func(t *testing.T) {
		f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady})
		f.updateRecord(func(record *baldastate.SessionRecord) {
			blank := "   "
			record.RequestedModel = &blank
		})
		got, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
		if err != nil || got.RequestedModel != nil {
			t.Fatalf("InspectModel() requested=%v err=%v", got.RequestedModel, err)
		}
	})
}

func TestInspectModelWarmMismatchAndFenceFailClosed(t *testing.T) {
	t.Run("runtime record mismatch", func(t *testing.T) {
		f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{
			Status: agentproduct.ControlReady, CurrentModel: "model-1",
			Models: []agentproduct.ModelDescriptor{{ID: "model-1"}},
		})
		if _, err := f.manager.InspectModel(t.Context(), f.record.SessionID); err != nil {
			t.Fatal(err)
		}
		f.runtimeManager.unpublishedRequests = nil
		f.control.setSnapshot(agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady})
		updated := f.updateRecord(func(record *baldastate.SessionRecord) {
			record.RuntimeGeneration = 2
			record.EffectiveModel = "model-2"
		})
		inspectBefore, _, _ := f.control.counts()
		_, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
		if !errors.Is(err, ErrRuntimeRecoveryRequired) {
			t.Fatalf("InspectModel() error = %v, want recovery required", err)
		}
		inspectAfter, validate, change := f.control.counts()
		if inspectAfter != inspectBefore || validate != 0 || change != 0 {
			t.Fatalf("mismatched warm read called controller: inspect %d->%d validate=%d change=%d",
				inspectBefore, inspectAfter, validate, change)
		}
		if len(f.runtimeManager.unpublishedRequests) != 0 || f.storedRecord().RuntimeGeneration != 2 {
			t.Fatal("mismatched warm read reopened runtime or mutated record")
		}
		if updated.RuntimeGeneration != 2 {
			t.Fatal("test mutation failed")
		}
	})

	t.Run("fenced runtime", func(t *testing.T) {
		f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{
			Status: agentproduct.ControlReady, CurrentModel: "model-1",
			Models: []agentproduct.ModelDescriptor{{ID: "model-1"}},
		})
		if _, err := f.manager.InspectModel(t.Context(), f.record.SessionID); err != nil {
			t.Fatal(err)
		}
		topic := f.manager.activeTopicSession(f.record.SessionID)
		topic.fenceRuntimeRecovery()
		f.runtimeManager.unpublishedRequests = nil
		inspectBefore, _, _ := f.control.counts()
		_, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
		if !errors.Is(err, ErrRuntimeRecoveryRequired) {
			t.Fatalf("InspectModel() error = %v, want recovery required", err)
		}
		inspectAfter, validate, change := f.control.counts()
		if inspectAfter != inspectBefore || validate != 0 || change != 0 {
			t.Fatalf("fenced read called controller: inspect %d->%d validate=%d change=%d",
				inspectBefore, inspectAfter, validate, change)
		}
		if len(f.runtimeManager.unpublishedRequests) != 0 || !topic.recoveryRequired {
			t.Fatal("fenced read reopened runtime or cleared recovery")
		}
	})
}

func TestInspectModelConcurrentReadsAreCoherent(t *testing.T) {
	f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{
		Status: agentproduct.ControlReady, ControlRevision: "revision-1", CurrentModel: "model-1",
		Models: []agentproduct.ModelDescriptor{
			{ID: "model-1", Label: "Model One"},
			{ID: "model-2", Label: "Model Two"},
		},
	})
	// Attach the exact runtime once, then require concurrent warm reads to stay
	// coherent without reopening or mutating state.
	if _, err := f.manager.InspectModel(t.Context(), f.record.SessionID); err != nil {
		t.Fatal(err)
	}
	f.runtimeManager.unpublishedRequests = nil
	f.hooks.events = nil
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				got, err := f.manager.InspectModel(t.Context(), f.record.SessionID)
				if err != nil {
					errs <- err
					return
				}
				if got.ActiveModel != "model-1" || len(got.Models) != 2 {
					errs <- fmt.Errorf("unexpected snapshot %+v", got)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	inspect, validate, change := f.control.counts()
	if inspect != 1+workers*5 || validate != 0 || change != 0 {
		t.Fatalf("control calls inspect=%d validate=%d change=%d", inspect, validate, change)
	}
	if len(f.runtimeManager.unpublishedRequests) != 0 || len(f.hooks.events) != 0 {
		t.Fatal("concurrent reads reopened runtime")
	}
	if calls := f.operations.callOrder(); len(calls) != 0 {
		t.Fatalf("concurrent reads mutated journal: %v", calls)
	}
}

func TestInspectModelSnapshotObservationMatchesSlotHelper(t *testing.T) {
	tests := []struct {
		name      string
		snapshot  agentproduct.SessionControlSnapshot
		wantOK    bool
		wantModel string
		wantKind  ModelObservationKind
		wantGen   uint64
	}{
		{name: "provider observed", snapshot: agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady, CurrentModel: " model-a ", ControlRevision: " rev "}, wantOK: true, wantModel: "model-a", wantKind: ModelObservationProviderObserved, wantGen: 7},
		{name: "locally executed", snapshot: agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady, CurrentModel: "model-a"}, wantOK: true, wantModel: "model-a", wantKind: ModelObservationLocallyExecuted, wantGen: 7},
		{name: "empty current model", snapshot: agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady, CurrentModel: " ", ControlRevision: "rev"}, wantOK: false},
		{name: "non-ready", snapshot: agentproduct.SessionControlSnapshot{Status: agentproduct.ControlBusy, CurrentModel: "model-a"}, wantOK: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			observation, ok := snapshotModelObservation(test.snapshot)
			if ok != test.wantOK {
				t.Fatalf("snapshotModelObservation() ok = %t, want %t", ok, test.wantOK)
			}
			if !ok {
				return
			}
			if observation.Model != test.wantModel || observation.Kind != test.wantKind ||
				observation.ControlRevision != strings.TrimSpace(test.snapshot.ControlRevision) {
				t.Fatalf("observation = %+v", observation)
			}
			service := adksession.InMemoryService()
			created, err := service.Create(context.Background(), &adksession.CreateRequest{AppName: "app", UserID: "user", SessionID: "session"})
			if err != nil {
				t.Fatal(err)
			}
			slot := newRuntimeSlot(runtimeSlotConfig{
				runtime: &BuiltRuntime{SessionSvc: service, AppName: "app", ModelController: &staticInspectController{snapshot: test.snapshot}},
				session: created.Session, userID: "user", sessionID: "session", generation: test.wantGen,
			})
			slot.refreshModelObservation(context.Background())
			got, valid := slot.modelObservation()
			if !valid || got.Generation != test.wantGen || got.Model != observation.Model || got.Kind != observation.Kind ||
				got.ControlRevision != observation.ControlRevision {
				t.Fatalf("slot observation = %+v, valid %t; want %+v generation %d", got, valid, observation, test.wantGen)
			}
		})
	}
}

type staticInspectController struct {
	snapshot agentproduct.SessionControlSnapshot
}

func (c *staticInspectController) InspectSessionControl(context.Context, RuntimeSessionIdentity) agentproduct.SessionControlSnapshot {
	return c.snapshot
}
func (*staticInspectController) ValidateModel(context.Context, RuntimeSessionIdentity, string) agentproduct.ModelValidation {
	return agentproduct.ModelValidation{}
}
func (*staticInspectController) ChangeModel(context.Context, RuntimeSessionIdentity, string) RuntimeModelChange {
	return RuntimeModelChange{}
}

func TestInspectModelRetainedControllerRecoversWithoutReset(t *testing.T) {
	ready := agentproduct.SessionControlSnapshot{
		Status: agentproduct.ControlReady, CurrentModel: "model-1",
		Models: []agentproduct.ModelDescriptor{{ID: "model-1"}},
	}
	f := newInspectModelFixture(t, ready)
	var log strings.Builder
	f.manager.logger = zerolog.New(&log)
	inspect := func() (ModelInspection, error) {
		return f.manager.InspectModel(t.Context(), f.record.SessionID)
	}
	before, err := inspect()
	if err != nil {
		t.Fatal(err)
	}
	topic := f.manager.activeTopicSession(f.record.SessionID)
	f.runtimeManager.unpublishedRequests = nil
	for stage, snapshot := range map[string]agentproduct.SessionControlSnapshot{
		"controller_not_ready": {CurrentModel: "private-value"},
		"snapshot_invalid":     {Status: agentproduct.ControlReady, CurrentModel: "private-value\ninvalid"},
		"model_limit":          {Status: agentproduct.ControlReady, Models: make([]agentproduct.ModelDescriptor, maxInspectionModels+1)},
	} {
		log.Reset()
		f.control.setSnapshot(snapshot)
		if _, err := inspect(); !errors.Is(err, ErrRuntimeUnavailable) {
			t.Fatalf("%s: %v", stage, err)
		}
		if !strings.Contains(log.String(), `"stage":"`+stage+`"`) || strings.Contains(log.String(), "private-value") {
			t.Fatalf("unsafe or missing stage %s", stage)
		}
	}
	f.control.setSnapshot(ready)
	after, err := inspect()
	if err != nil || !reflect.DeepEqual(before, after) || topic != f.manager.activeTopicSession(f.record.SessionID) || len(f.runtimeManager.unpublishedRequests) != 0 {
		t.Fatalf("retained runtime changed after failed inspection: %v", err)
	}
}

func TestProviderCapabilitiesUsesOnlyExactActiveRevision(t *testing.T) {
	f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{
		Status: agentproduct.ControlReady, Models: []agentproduct.ModelDescriptor{{ID: "dynamic"}}, FastForwardSupport: true,
	})
	entry := providers.Entry{ProviderID: "provider", RevisionID: "revision", Source: providers.SourceManaged}
	if got := f.manager.ProviderCapabilities(t.Context(), entry); got.Status != "inactive" || len(f.runtimeManager.unpublishedRequests) != 0 {
		t.Fatal("cold inspection opened a session")
	}
	if _, err := f.manager.InspectModel(t.Context(), f.record.SessionID); err != nil {
		t.Fatal(err)
	}
	got := f.manager.ProviderCapabilities(t.Context(), entry)
	if got.Status != "ready" || !got.FastForward || !reflect.DeepEqual(got.Models, []string{"dynamic"}) {
		t.Fatalf("active capabilities = %+v", got)
	}
	f.control.setSnapshot(agentproduct.SessionControlSnapshot{})
	if got := f.manager.ProviderCapabilities(t.Context(), entry); got.Status != "unavailable" || len(got.Models) != 0 {
		t.Fatal("stale capability data")
	}
	entry.RevisionID = "changed"
	if got := f.manager.ProviderCapabilities(t.Context(), entry); got.Status != "inactive" {
		t.Fatal("capabilities crossed provider revisions")
	}
}
