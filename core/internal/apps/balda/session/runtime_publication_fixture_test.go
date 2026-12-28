package session

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func publicationManager(topic *TopicSession, store baldastate.RuntimeOperationStore) *Manager {
	if topic.runtime != nil {
		topic.runtime.markPublished()
	}
	return &Manager{
		sessions:          map[string]*TopicSession{topic.sessionID: topic},
		operations:        make(map[string]*sessionOperation),
		runtimeOperations: store,
	}
}

func publicationSlots(t *testing.T, closes *atomic.Int32) (*RuntimeSlot, *RuntimeSlot) {
	t.Helper()
	var closeFn func() error
	if closes != nil {
		closeFn = func() error { closes.Add(1); return nil }
	}
	incumbent := newRuntimeSlot(runtimeSlotConfig{
		runtime: publicationRuntime(closeFn), archiveID: publicationArchiveID, generation: 1, effectiveModel: publicationOriginalModel,
	})
	candidate, err := incumbent.sharedSuccessor(2, "model-2", publicationOutcome)
	if err != nil {
		t.Fatal(err)
	}
	return incumbent, candidate
}

func publicationRuntime(closeFn func() error) *BuiltRuntime {
	return &BuiltRuntime{
		RuntimeSnapshotID:   "snapshot",
		ProviderBindingJSON: publicationBinding,
		RecipeModel:         publicationOriginalModel,
		Close:               closeFn,
	}
}

func publicationIntent() baldastate.RuntimeOperationRecord {
	now := time.Now().UTC()
	return baldastate.RuntimeOperationRecord{
		OperationID: "operation", SessionID: "session", InputHash: strings.Repeat("a", 64),
		Kind: string(baldastate.RuntimeOperationKindModel), State: baldastate.RuntimeOperationPrepared,
		ExpectedArchiveID: publicationArchiveID, ExpectedGeneration: 1,
		TargetSnapshotID: "snapshot", TargetProviderBindingJSON: publicationBinding,
		TargetModel: "model-2", CreatedAt: now, UpdatedAt: now,
	}
}

const (
	publicationArchiveID     = "152da7ce-6d48-4ce7-a825-c8eb41d6c7ee"
	publicationBeginCall     = "begin"
	publicationBinding       = `{"RootProviderID":"provider","Entries":[{"ProviderID":"provider","Source":"managed","RevisionID":"revision"}],"Reproducible":true,"Warnings":null}`
	publicationOutcome       = string(baldastate.RuntimeOperationOutcomeContextPreserved)
	publicationOriginalModel = "model-1"
)
