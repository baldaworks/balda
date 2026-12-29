//go:build integration

package session

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

func TestChangeModelColdResumeHookDenialClosesUnpublishedRuntime(t *testing.T) {
	f := newArchiveFixture(t)
	f.runtime.ProviderBindingJSON = publicationBinding
	f.runtime.RuntimeSnapshotID = modelColdSnapshotID
	f.runtime.RecipeModel = publicationOriginalModel
	initial := f.manager()
	initial.runtimeOperations = f.provider.RuntimeOperations()
	topic, err := initial.EnsureSession(t.Context(), archiveInput(), "saved")
	if err != nil {
		t.Fatal(err)
	}
	record, found, err := f.provider.Sessions().GetBySessionID(t.Context(), topic.GetSessionID())
	if err != nil || !found {
		t.Fatalf("persisted record = %+v, %t, %v", record, found, err)
	}

	var closes atomic.Int32
	restarted := f.manager()
	restarted.runtimeOperations = f.provider.RuntimeOperations()
	runtimeManager := restarted.runtimeManager.(*fakeScopedRuntimeManager)
	runtimeManager.unpublishedClose = func() error { closes.Add(1); return nil }
	runtimeManager.runtimeForSession = func(request SessionRuntimeRequest) (*BuiltRuntime, error) {
		runtime := *f.runtime
		runtime.RuntimeSnapshotID = request.RuntimeSnapshotID
		return &runtime, nil
	}
	hooks := &modelStartHooks{err: hookcmd.ErrDenied}
	restarted.hooks = hooks
	request := ModelChangeRequest{
		OperationID: "cold-model-hook-denial", SessionID: record.SessionID,
		InputHash: strings.Repeat("e", 64), TargetModel: modelChangeTargetModel,
	}
	result, err := restarted.ChangeModel(t.Context(), request)
	if err != nil || result.Status != ModelChangeUnavailable {
		t.Fatalf("ChangeModel() = %+v, %v", result, err)
	}
	if closes.Load() != 1 || runtimeManager.lastCandidate == nil || !runtimeManager.lastCandidate.aborted || restarted.activeTopicSession(record.SessionID) != nil {
		t.Fatalf("denied runtime close/visibility = %d/%v", closes.Load(), restarted.activeTopicSession(record.SessionID))
	}
	if len(hooks.events) != 1 || hooks.events[0].Source != sessionHookResume || hooks.events[0].AgentSessionID == "" {
		t.Fatalf("resume hooks = %+v", hooks.events)
	}
	if _, found, err := f.provider.RuntimeOperations().Get(t.Context(), request.OperationID); err != nil || found {
		t.Fatalf("operation after denied hook = found %t, err %v", found, err)
	}
}
