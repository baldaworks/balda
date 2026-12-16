package sessionmemoryapp

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/internal/apps/balda/sessionmemorycmd"
	"github.com/baldaworks/balda/sessionmemory"
	badgerstore "github.com/baldaworks/balda/sessionmemory/store/badger"
)

const (
	originalID = "02c6074d-6a2e-4ade-afd1-52ce2d229ed0"
	addedID    = "999263c9-9b22-410b-b02c-b66159780d50"
)

func memoryResolver() ScopeResolver {
	classify := func(deliverycmd.Locator) (deliverycmd.LocatorScopeKind, error) {
		return deliverycmd.LocatorScopePersonal, nil
	}
	return NewScopeResolver(map[string]ScopeClassifier{"telegram": classify, "zulip": classify, memoryNamespace: classify}).WithOrigins(
		func(_ context.Context, channel string) (string, bool, error) {
			if channel == "telegram" {
				return originalID, true, nil
			}
			return "", true, nil
		})
}

func TestScopeNamespaceAndOrigin(t *testing.T) {
	ctx := t.Context()
	r := memoryResolver()
	loc := testCaptureLocator(t, "telegram", "12:4", "session")
	for _, id := range []string{"", "bad", strings.ToUpper(addedID), "00000000-0000-0000-0000-000000000000"} {
		loc.IntegrationID = id
		if _, err := r.Resolve(ctx, loc); err == nil {
			t.Fatalf("accepted invalid managed identity %q", id)
		}
	}
	loc.IntegrationID = originalID
	scope, err := r.Resolve(ctx, loc)
	if err != nil || scope.Key != "telegram:12:4" {
		t.Fatalf("original mapping = %+v, %v", scope, err)
	}
	loc.IntegrationID = addedID
	keys := map[string]bool{scope.Key: true}
	for _, channel := range []string{"telegram", "zulip"} {
		loc.ChannelType = channel
		for _, address := range []string{"12:4", "12:0", "12:4.π", "telegram:12:4", memoryNamespace + ":x"} {
			loc.AddressKey = address
			scope, err := r.Resolve(ctx, loc)
			if err != nil || scope.Validate() != nil || keys[scope.Key] || !strings.HasPrefix(scope.Key, memoryNamespace+":") {
				t.Fatalf("collision or invalid scope = %+v, %v", scope, err)
			}
			keys[scope.Key] = true
		}
	}
	loc.ChannelType = memoryNamespace
	if _, err := r.Resolve(ctx, loc); err == nil {
		t.Fatal("accepted reserved channel")
	}
	loc.ChannelType = "telegram"
	r = r.WithOrigins(func(context.Context, string) (string, bool, error) { return "", false, errors.New("offline") })
	if _, err := r.Resolve(ctx, loc); err == nil {
		t.Fatal("fell back to public key during lookup failure")
	}
}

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
