//go:build integration

package session

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/google/uuid"
)

func TestApplyingProviderRecoveryFinalizesCommittedTarget(t *testing.T) {
	env := newProviderSwitchTestEnv(t, nil)
	bindingB := `{"RootProviderID":"provider-b","Entries":[{"ProviderID":"provider-b","Source":"managed","RevisionID":"rev-provider-b"}],"Reproducible":true,"Warnings":null}`
	now := time.Now().UTC()
	sessionID := "tg-rec-committed-0"
	archiveID := uuid.NewString()

	// Seed canonical metadata already committed by a prior provider switch
	// (no manual RequestedModel override remains).
	if err := env.provider.Sessions().Upsert(t.Context(), baldastate.SessionRecord{
		SessionID: sessionID, UserID: "user-1", ChannelType: baldastate.ChannelTypeTelegram,
		AddressKey: "101:0", AddressJSON: `{}`, AgentName: "balda",
		RuntimeSnapshotID: "snapshot-1", ProviderBindingJSON: bindingB,
		ArchiveID: archiveID, RuntimeGeneration: 2, RequestedModel: nil,
		EffectiveModel: "model-b-default", RuntimeOutcome: string(baldastate.RuntimeOperationOutcomeContextPreserved),
		Status: baldastate.SessionStatusActive,
	}); err != nil {
		t.Fatalf("Upsert committed target: %v", err)
	}

	op := baldastate.RuntimeOperationRecord{
		OperationID: "op-rec-committed", SessionID: sessionID,
		InputHash: strings.Repeat("1", 64), Kind: string(baldastate.RuntimeOperationKindProvider),
		State: baldastate.RuntimeOperationPrepared, ExpectedArchiveID: archiveID, ExpectedGeneration: 1,
		TargetArchiveID: archiveID, TargetSnapshotID: "snapshot-1",
		TargetProviderBindingJSON: bindingB, TargetModel: "model-b-default",
		CreatedAt: now, UpdatedAt: now,
	}
	if _, err := env.provider.RuntimeOperations().Begin(t.Context(), op); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := env.provider.RuntimeOperations().MarkApplying(t.Context(), op.OperationID, op.InputHash); err != nil {
		t.Fatalf("MarkApplying: %v", err)
	}
	op.State = baldastate.RuntimeOperationApplying

	if err := env.manager.recoverApplyingProviderOperation(t.Context(), op); err != nil {
		t.Fatalf("recoverApplyingProviderOperation() error = %v", err)
	}
	got, found, err := env.provider.RuntimeOperations().Get(t.Context(), op.OperationID)
	if err != nil || !found || got.State != baldastate.RuntimeOperationTerminal ||
		got.Outcome != string(baldastate.RuntimeOperationOutcomeContextPreserved) {
		t.Fatalf("recovered operation = %+v, %t, %v", got, found, err)
	}
}

func TestApplyingProviderRecoveryForwardCompletesActiveFallbackArchive(t *testing.T) {
	env := newProviderSwitchTestEnv(t, nil)
	bindingB := `{"RootProviderID":"provider-b","Entries":[{"ProviderID":"provider-b","Source":"managed","RevisionID":"rev-provider-b"}],"Reproducible":true,"Warnings":null}`
	newArchiveID := uuid.NewString()
	now := time.Now().UTC()

	// Activate fallback archive epoch before crash.
	intent, err := env.provider.ChatArchive().Begin(t.Context(), chatarchivecmd.Intent{
		Token: "fallback-" + newArchiveID, Kind: chatarchivecmd.KindFresh, OldID: env.archiveID, At: now,
		Session: chatarchivecmd.Session{
			ID: newArchiveID, StableID: env.sessionID, RuntimeID: newArchiveID, PredecessorID: env.archiveID,
			Location:    chatarchivecmd.Location{Channel: baldastate.ChannelTypeTelegram, AddressKey: "100:0", Locator: "telegram:100:0"},
			Persistence: chatarchivecmd.PersistenceDurable, BootID: "test-boot", StartedAt: now, ObservedAt: now,
		},
	})
	if err != nil {
		t.Fatalf("archive Begin: %v", err)
	}
	if _, err := env.provider.ChatArchive().Activate(t.Context(), intent.Token, nil); err != nil {
		t.Fatalf("archive Activate: %v", err)
	}

	op := baldastate.RuntimeOperationRecord{
		OperationID: "op-rec-fallback", SessionID: env.sessionID,
		InputHash: strings.Repeat("2", 64), Kind: string(baldastate.RuntimeOperationKindProvider),
		State: baldastate.RuntimeOperationPrepared, ExpectedArchiveID: env.archiveID, ExpectedGeneration: 1,
		TargetArchiveID: newArchiveID, TargetSnapshotID: "snapshot-1",
		TargetProviderBindingJSON: bindingB, TargetModel: "model-b-default",
		CreatedAt: now, UpdatedAt: now,
	}
	if _, err := env.provider.RuntimeOperations().Begin(t.Context(), op); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := env.provider.RuntimeOperations().MarkApplying(t.Context(), op.OperationID, op.InputHash); err != nil {
		t.Fatalf("MarkApplying: %v", err)
	}
	op.State = baldastate.RuntimeOperationApplying

	if err := env.manager.recoverApplyingProviderOperation(t.Context(), op); err != nil {
		t.Fatalf("recoverApplyingProviderOperation() error = %v", err)
	}
	rec, found, err := env.provider.Sessions().GetBySessionID(t.Context(), env.sessionID)
	if err != nil || !found || rec.ArchiveID != newArchiveID || rec.RuntimeGeneration != 2 ||
		rec.RequestedModel != nil || rec.EffectiveModel != "model-b-default" ||
		rec.RuntimeOutcome != string(baldastate.RuntimeOperationOutcomeContextReset) {
		t.Fatalf("forward-completed session = %+v, %t, %v", rec, found, err)
	}
}

func TestApplyingProviderRecoveryKeepsAmbiguousStateFenced(t *testing.T) {
	env := newProviderSwitchTestEnv(t, nil)
	bindingB := `{"RootProviderID":"provider-b","Entries":[{"ProviderID":"provider-b","Source":"managed","RevisionID":"rev-provider-b"}],"Reproducible":true,"Warnings":null}`
	now := time.Now().UTC()

	op := baldastate.RuntimeOperationRecord{
		OperationID: "op-rec-ambig", SessionID: env.sessionID,
		InputHash: strings.Repeat("3", 64), Kind: string(baldastate.RuntimeOperationKindProvider),
		State: baldastate.RuntimeOperationPrepared, ExpectedArchiveID: env.archiveID, ExpectedGeneration: 1,
		TargetArchiveID: env.archiveID, TargetSnapshotID: "snapshot-1",
		TargetProviderBindingJSON: bindingB, TargetModel: "model-b-default",
		CreatedAt: now, UpdatedAt: now,
	}
	if _, err := env.provider.RuntimeOperations().Begin(t.Context(), op); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := env.provider.RuntimeOperations().MarkApplying(t.Context(), op.OperationID, op.InputHash); err != nil {
		t.Fatalf("MarkApplying: %v", err)
	}
	op.State = baldastate.RuntimeOperationApplying

	if err := env.manager.recoverApplyingProviderOperation(t.Context(), op); !errors.Is(err, ErrRuntimeRecoveryRequired) {
		t.Fatalf("ambiguous recovery error = %v, want ErrRuntimeRecoveryRequired", err)
	}
	rec, _, _ := env.provider.Sessions().GetBySessionID(t.Context(), env.sessionID)
	if rec.RuntimeGeneration != 1 || rec.ArchiveID != env.archiveID {
		t.Fatalf("ambiguous recovery mutated session: %+v", rec)
	}
}
