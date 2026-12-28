//go:build integration

package sessionmemoryapp

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemorycmd"
	"github.com/baldaworks/balda/core/sessionmemory"
	badgerstore "github.com/baldaworks/balda/core/sessionmemory/store/badger"
)

type emptyMemoryExtractor struct{}

func (emptyMemoryExtractor) ExtractCanonicalSemantics(context.Context, sessionmemory.CanonicalExtractionRequest) ([]sessionmemory.SemanticCandidate, error) {
	return nil, nil
}

func TestImportedAndNewMemorySurviveRestartForgetAndReplay(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "scopes.badger")
	open := func() *badgerstore.BadgerSessionMemoryStore {
		t.Helper()
		store, err := badgerstore.OpenBadgerSessionMemoryStore(path)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	publisher := &capturePublisher{}
	original := testCaptureLocator(t, "telegram", "101:7", "tg-101-7")
	second := original
	second.IntegrationID, second.SessionID = addedID, "second-session"
	// Capture the old wire event before the import mapping exists.
	r := memoryResolver()
	capture := func(resolver ScopeResolver, loc deliverycmd.Locator) sessionmemory.Turn {
		t.Helper()
		_, err := NewTurnCapture(publisher, resolver).Capture(ctx, CaptureRequest{
			Locator: loc, AgentSessionID: "agent", SourceTurnID: "message-1", UserText: "question", AssistantText: "answer",
		})
		if err != nil {
			t.Fatal(err)
		}
		export := publisher.exports[len(publisher.exports)-1]
		data, err := sessionmemorycmd.Marshal(export)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := sessionmemorycmd.Unmarshal(data)
		if err != nil || exportScopeKey(decoded) != exportScopeKey(export) {
			t.Fatalf("decode = %v", err)
		}
		return *decoded.Turn
	}
	old := capture(r.WithOrigins(nil), original)
	original.IntegrationID = originalID
	imported := capture(r, original)
	added := capture(r, second)
	if old.ExportID != imported.ExportID || old.Scope != imported.Scope || old.Scope == added.Scope {
		t.Fatal("import lost ownership or shared an export")
	}
	result, err := NewBoundaryCapture(publisher, r).Capture(ctx, BoundaryCaptureRequest{
		Locator: second, TransitionID: "close-1", Reason: sessionmemory.BoundaryReasonClose,
	})
	if err != nil || result.Scope != added.Scope {
		t.Fatalf("boundary scope = %+v, %v", result.Scope, err)
	}

	store := open()
	defer func() { _ = store.Close() }()
	ingest := func(turn sessionmemory.Turn) {
		t.Helper()
		processor, err := sessionmemory.NewCanonicalTurnProcessor(store, emptyMemoryExtractor{}, sessionmemory.PolicyRegistry{Version: "test"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := processor.ProcessTurn(ctx, turn, sessionmemory.LegacyDerivationRef()); err != nil {
			t.Fatal(err)
		}
	}
	ingest(old)
	refs, _, err := store.ListCanonicalSourceRefs(ctx, added.Scope, "", 10)
	if err != nil || len(refs) != 0 {
		t.Fatalf("new integration inherited memory: %+v, %v", refs, err)
	}
	ingest(added)
	forget, err := NewCanonicalForgetService(store, store, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := forget.ForgetScope(ctx, sessionmemory.ForgetScopeCommand{SchemaVersion: sessionmemory.DerivedSchemaVersionV1, Scope: added.Scope, RequestID: "clear-second", ForgottenAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = open()
	ingest(old)
	ingest(added)
	for _, test := range []struct {
		loc    deliverycmd.Locator
		turn   sessionmemory.Turn
		denied bool
	}{{original, old, false}, {second, added, true}} {
		scope, err := memoryResolver().Resolve(ctx, test.loc)
		if err != nil || scope != test.turn.Scope {
			t.Fatalf("reopened scope = %+v, %v", scope, err)
		}
		denied, err := store.IsSourceDenied(ctx, scope, test.turn.SourceID)
		if err != nil || denied != test.denied {
			t.Fatalf("denied %s = %v, %v", scope.Key, denied, err)
		}
	}
	refs, _, err = store.ListCanonicalSourceRefs(ctx, old.Scope, "", 10)
	if err != nil || len(refs) != 1 || refs[0].ExportID != old.ExportID {
		t.Fatalf("original memory = %+v, %v", refs, err)
	}
}
