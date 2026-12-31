//go:build integration && (sqlite || postgres)

package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/aliascmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/aliases"
	"github.com/baldaworks/balda/core/internal/apps/balda/authcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemorycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/turnstatuscmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	"github.com/baldaworks/balda/core/sessionmemory"
	"github.com/baldaworks/runtime/v2/agentconfig"
	adksession "google.golang.org/adk/v2/session"
)

const firstPluginRevision = "rev-1"
const secondPluginRevision = "rev-2"

type contractOpener func(context.Context, string) (Provider, error)

func runProviderContract(t *testing.T, factory func(*testing.T) contractOpener) {
	t.Run("ChatArchiveBrowser", func(t *testing.T) { checkChatArchiveBrowser(t, factory) })
	t.Run("ChatArchiveFinal", func(t *testing.T) { checkChatArchiveFinal(t, factory(t)) })
	t.Run("ChatArchiveMemoryBoot", func(t *testing.T) { checkChatArchiveMemoryBoot(t, factory(t)) })
	t.Run("ChatArchiveExactRuntimeLoss", func(t *testing.T) { checkChatArchiveExactRuntimeLoss(t, factory(t)) })
	t.Run("ChatArchiveExactRecovery", func(t *testing.T) { checkChatArchiveExactRecovery(t, factory(t)) })
	t.Run("ChatArchiveLifecycleFences", func(t *testing.T) { checkChatArchiveLifecycleFences(t, factory(t)) })
	t.Run("ChatArchiveLifecycle", func(t *testing.T) { checkChatArchiveLifecycle(t, factory(t)) })
	t.Run("ChatArchiveReplacementCompatibility", func(t *testing.T) {
		checkChatArchiveReplacementCompatibility(t, factory(t))
	})
	t.Run("ChatArchiveRuntimeMetadata", func(t *testing.T) { checkChatArchiveRuntimeMetadata(t, factory(t)) })
	t.Run("ChatArchive", func(t *testing.T) { checkChatArchive(t, factory(t)) })
	t.Run("SkillManagement", func(t *testing.T) { checkSkillManagement(t, factory(t)) })
	t.Run("SkillCLIAuthority", func(t *testing.T) { checkSkillCLIAuthority(t, factory(t)) })
	t.Run("HookManagement", func(t *testing.T) { checkHookManagement(t, factory(t)) })
	t.Run("PackageHookAuthority", func(t *testing.T) { checkPackageHookAuthority(t, factory(t)) })
	t.Run("PluginManagementAuthorityWait", func(t *testing.T) { checkPluginManagementAuthorityWhileWaiting(t, factory(t)) })
	t.Run("PluginManagementStateFences", func(t *testing.T) { checkPluginManagementStateFences(t, factory) })
	t.Run("PluginManagementPurge", func(t *testing.T) { checkPluginManagementPurge(t, factory(t)) })
	t.Run("PluginManagement", func(t *testing.T) { checkPluginManagement(t, factory(t)) })
	t.Run("PluginMarketplaceManagement", func(t *testing.T) { checkPluginMarketplaceManagement(t, factory(t)) })
	t.Run("MemoryAuthorityFences", func(t *testing.T) { checkMemoryAuthorityFences(t, factory) })
	t.Run("MemoryManagement", func(t *testing.T) { checkMemoryManagement(t, factory(t)) })
	t.Run("WebhookTurnClaimSurvivesRestart", func(t *testing.T) { checkWebhookTurnClaimSurvivesRestart(t, factory(t)) })
	t.Run("MCPAuthorityWhileWaitingForConnection", func(t *testing.T) { checkMCPAuthorityWhileWaitingForConnection(t, factory) })
	t.Run("MCPGrantsSurviveRestart", func(t *testing.T) { checkMCPGrantsSurviveRestart(t, factory(t)) })
	t.Run("MCPDefinitionEditFencesCompletion", func(t *testing.T) { checkMCPDefinitionEditFencesCompletion(t, factory(t)) })
	t.Run("MCPGrantTransitionsAreAtomic", func(t *testing.T) { checkMCPGrantTransitionsAreAtomic(t, factory(t)) })
	t.Run("MCPGrantMetadataSecurityTime", func(t *testing.T) { checkMCPGrantMetadataUsesIndependentSecurityTime(t, factory(t)) })
	t.Run("MCPDisconnectFencesCompletion", func(t *testing.T) { checkMCPDisconnectFencesCompletion(t, factory(t)) })
	t.Run("MCPConcurrentGrantRenewalCommitsOnce", func(t *testing.T) { checkMCPConcurrentGrantRenewalCommitsOnce(t, factory(t)) })
	t.Run("MCPRevisionsSurviveRestart", func(t *testing.T) { checkMCPRevisionsSurviveRestart(t, factory(t)) })
	t.Run("MCPMutationIsAtomic", func(t *testing.T) { checkMCPMutationIsAtomic(t, factory(t)) })
	t.Run("MCPAuthorityFences", func(t *testing.T) { checkMCPAuthorityFences(t, factory(t)) })
	t.Run("MCPSelectionAndPublicationSurviveRestart", func(t *testing.T) { checkMCPSelectionAndPublicationSurviveRestart(t, factory(t)) })
	t.Run("MCPConcurrentEditsCommitOnce", func(t *testing.T) { checkMCPConcurrentEditsCommitOnce(t, factory(t)) })
	t.Run("MCPConcurrentRecreateRetainsHistory", func(t *testing.T) { checkMCPConcurrentRecreateRetainsHistory(t, factory(t)) })
	t.Run("MCPProtectedBindingsAndSafeAudit", func(t *testing.T) { checkMCPProtectedBindingsAndSafeAudit(t, factory(t)) })
	t.Run("EncryptedStateMixedFramesSurviveRestart", func(t *testing.T) { checkEncryptedStateMixedFramesSurviveRestart(t, factory(t)) })
	t.Run("MCPEnrolledFactorAndRevocation", func(t *testing.T) { checkMCPEnrolledFactorAndRevocation(t, factory(t)) })
	t.Run("MFAStoreLifecycle", func(t *testing.T) { checkMFAStoreLifecycle(t, factory(t)) })
	t.Run("UserStoreCanonicalLifecycle", func(t *testing.T) { checkUserStoreCanonicalLifecycle(t, factory(t)) })
	t.Run("Installation", func(t *testing.T) { checkInstallation(t, factory(t), false) })
	t.Run("InstallationWithCLI", func(t *testing.T) { checkInstallation(t, factory(t), true) })
	t.Run("ManagedBindings", func(t *testing.T) { checkManagedBindings(t, factory(t)) })
	t.Run("BindingInvitations", func(t *testing.T) { checkBindingInvitations(t, factory) })
	t.Run("UserStoreRefreshRotationAndReplay", func(t *testing.T) { checkUserStoreRefreshRotationAndReplay(t, factory(t)) })
	t.Run("UserStoreCredentialAndSessionRevocation", func(t *testing.T) { checkUserStoreCredentialAndSessionRevocation(t, factory(t)) })
	t.Run("UserStoreActiveSessions", func(t *testing.T) { checkUserStoreActiveSessions(t, factory(t)) })
	t.Run("UserStoreAuditTimeOrder", func(t *testing.T) { checkUserStoreAuditTimeOrder(t, factory(t)) })
	t.Run("UserStoreConcurrentRefreshReplay", func(t *testing.T) { checkUserStoreConcurrentRefreshReplay(t, factory(t)) })
	t.Run("Collaborators", func(t *testing.T) { checkCollaborators(t, factory(t)) })
	t.Run("Provider_KVRoundTrip", func(t *testing.T) { checkProvider_KVRoundTrip(t, factory(t)) })
	t.Run("Provider_KVConsumeJSONConcurrentConsumeOnce", func(t *testing.T) { checkProvider_KVConsumeJSONConcurrentConsumeOnce(t, factory(t)) })
	t.Run("Provider_SessionStoreRoundTrip", func(t *testing.T) { checkProvider_SessionStoreRoundTrip(t, factory(t)) })
	t.Run("Provider_SessionStoreUpsertPreservesGuardedRuntime", func(t *testing.T) { checkProviderSessionStoreUpsertPreservesGuardedRuntime(t, factory(t)) })
	t.Run("Provider_RequestedModelPreference", func(t *testing.T) { checkProviderRequestedModelPreference(t, factory(t)) })
	t.Run("Provider_SessionStoreRejectsInvalidRuntimeMetadata", func(t *testing.T) { checkProviderSessionStoreRejectsInvalidRuntimeMetadata(t, factory(t)) })
	t.Run("Provider_RuntimeOperationStore", func(t *testing.T) {
		provider := newContractProvider(t, factory(t))
		defer closeContractProvider(t, provider)
		checkRuntimeOperationStore(t, provider)
	})
	t.Run("Provider_RuntimeOperationFinalizeRollback", func(t *testing.T) {
		provider := newContractProvider(t, factory(t))
		defer closeContractProvider(t, provider)
		checkRuntimeOperationFinalizeRollback(t, provider)
	})
	t.Run("Provider_RuntimeOperationFinalizeConcurrentGenericUpsert", func(t *testing.T) {
		provider := newContractProvider(t, factory(t))
		defer closeContractProvider(t, provider)
		checkRuntimeOperationFinalizeConcurrentGenericUpsert(t, provider)
	})
	t.Run("SnapshotPins", func(t *testing.T) { checkSnapshotPins(t, factory(t)) })
	t.Run("Provider_RuntimeOperationRestart", func(t *testing.T) {
		checkRuntimeOperationRestart(t, factory(t))
	})
	t.Run("Provider_TurnStatus", func(t *testing.T) { checkProvider_TurnStatus(t, factory(t)) })
	t.Run("Provider_ManagedProviderState", func(t *testing.T) { checkProviderManagedProviderState(t, factory(t)) })
	t.Run("DefaultProvider", func(t *testing.T) { checkDefaultProvider(t, factory(t)) })
	t.Run("SSHConnections", func(t *testing.T) { checkSSHConnections(t, factory(t)) })
	t.Run("SSHProviderReferences", func(t *testing.T) { checkSSHProviderReferences(t, factory(t)) })
	t.Run("SSHProviderRaces", func(t *testing.T) { checkSSHProviderRaces(t, factory(t)) })
	t.Run("Provider_SessionStoreUpsert_AllowsMultipleTelegramSessions", func(t *testing.T) { checkProvider_SessionStoreUpsert_AllowsMultipleTelegramSessions(t, factory(t)) })
	t.Run("Provider_QuestionStoreRoundTrip", func(t *testing.T) { checkProvider_QuestionStoreRoundTrip(t, factory(t)) })
	t.Run("Provider_ConversationQuestionLookup", func(t *testing.T) { checkProvider_ConversationQuestionLookup(t, factory(t)) })
	t.Run("QuestionThreadReplyLookup", func(t *testing.T) { checkQuestionThreadReplyLookup(t, factory(t)) })
	t.Run("QuestionAnswerHandoffSurvivesRestart", func(t *testing.T) { checkQuestionAnswerHandoffSurvivesRestart(t, factory(t)) })
	t.Run("Provider_SessionStoreUpsert_DoesNotDecodeAddressJSON", func(t *testing.T) { checkProvider_SessionStoreUpsert_DoesNotDecodeAddressJSON(t, factory(t)) })
	t.Run("Provider_ScheduledJobStoreRoundTrip", func(t *testing.T) { checkProvider_ScheduledJobStoreRoundTrip(t, factory(t)) })
	t.Run("Provider_ScheduleProvider", func(t *testing.T) { checkScheduleProvider(t, factory(t)) })
	t.Run("Provider_ScheduleManagementAuthorityAndVersion", func(t *testing.T) { checkProvider_ScheduleManagementAuthorityAndVersion(t, factory(t)) })
	t.Run("Provider_IntegrationManagement", func(t *testing.T) { checkIntegrationManagement(t, factory(t)) })
	t.Run("Provider_ManagedAliasAuthorityAndVersion", func(t *testing.T) { checkProvider_ManagedAliasAuthorityAndVersion(t, factory(t)) })
	t.Run("Provider_WebhookAdmissionSnapshot", func(t *testing.T) { checkProvider_WebhookAdmissionSnapshot(t, factory(t)) })
	t.Run("Provider_WebhookHistory", func(t *testing.T) { checkProvider_WebhookHistory(t, factory(t)) })
	t.Run("Provider_WebhookTestAudit", func(t *testing.T) { checkProvider_WebhookTestAudit(t, factory(t)) })
	t.Run("Provider_WebhookRouteManagement", func(t *testing.T) { checkProvider_WebhookRouteManagement(t, factory(t)) })
	t.Run("Provider_ScheduleRunStoreRoundTrip", func(t *testing.T) { checkProvider_ScheduleRunStoreRoundTrip(t, factory(t)) })
	t.Run("Provider_ScheduleRunAdmissions", func(t *testing.T) { checkProvider_ScheduleRunAdmissions(t, factory(t)) })
	t.Run("Provider_OffsetPersistsAcrossReopen", func(t *testing.T) { checkProvider_OffsetPersistsAcrossReopen(t, factory(t)) })
	t.Run("Provider_RuntimeSessionPersistsAcrossReopen", func(t *testing.T) { checkProvider_RuntimeSessionPersistsAcrossReopen(t, factory(t)) })
	t.Run("JobStore_JobLifecycle", func(t *testing.T) { checkJobStore_JobLifecycle(t, factory(t)) })
	t.Run("JobStore_JobStatusTransitionsAreGuarded", func(t *testing.T) { checkJobStore_JobStatusTransitionsAreGuarded(t, factory(t)) })
	t.Run("JobStore_JobMutationAndEventOutboxAreAtomic", func(t *testing.T) { checkJobStore_JobMutationAndEventOutboxAreAtomic(t, factory(t)) })
	t.Run("JobStore_SetJobResultTransitionGuarded", func(t *testing.T) { checkJobStore_SetJobResultTransitionGuarded(t, factory(t)) })
	t.Run("JobStore_DeliveryOutboxLifecycle", func(t *testing.T) { checkJobStore_DeliveryOutboxLifecycle(t, factory(t)) })
	t.Run("JobStore_AgentStepLifecycle", func(t *testing.T) { checkJobStore_AgentStepLifecycle(t, factory(t)) })
	t.Run("PluginStoreActivationSurvivesRestart", func(t *testing.T) { checkPluginStoreActivationSurvivesRestart(t, factory(t)) })
	t.Run("PluginStoreActivationIsAtomicAndOriginLocked", func(t *testing.T) { checkPluginStoreActivationIsAtomicAndOriginLocked(t, factory(t)) })
	t.Run("PluginStoreRetainsAndSafelyPurgesRevisions", func(t *testing.T) { checkPluginStoreRetainsAndSafelyPurgesRevisions(t, factory(t)) })
	t.Run("PluginStoreRejectsConflictingRevisionAndTraversal", func(t *testing.T) { checkPluginStoreRejectsConflictingRevisionAndTraversal(t, factory(t)) })
	t.Run("SessionMemoryIngressOutboxPersistsFIFOClaimsAcrossRestart", func(t *testing.T) { checkSessionMemoryIngressOutboxPersistsFIFOClaimsAcrossRestart(t, factory(t)) })
	t.Run("SessionMemoryIngressOutboxReplaysTypedToolEvidenceWithoutDuplication", func(t *testing.T) {
		checkSessionMemoryIngressOutboxReplaysTypedToolEvidenceWithoutDuplication(t, factory(t))
	})
	t.Run("SessionMemoryIngressOutboxRecoversExpiredLeaseAndRejectsForeignSettlement", func(t *testing.T) {
		checkSessionMemoryIngressOutboxRecoversExpiredLeaseAndRejectsForeignSettlement(t, factory(t))
	})
	t.Run("SessionMemoryIngressOutboxReplaysTerminalWithAuditAndStats", func(t *testing.T) { checkSessionMemoryIngressOutboxReplaysTerminalWithAuditAndStats(t, factory(t)) })
}

func checkWebhookTurnClaimSurvivesRestart(t *testing.T, open contractOpener) {
	path := filepath.Join(t.TempDir(), "webhook-claim.db")
	p, err := open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeContractProvider(t, p) }()
	const jobID = "webhook-route-claim"
	if created, err := p.Jobs().CreateJob(t.Context(), JobRecord{
		ID: jobID, SessionID: "wh-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Objective: "input", Status: JobStatusRunning, PrivateRunKind: PrivateRunKindWebhook,
	}); err != nil || !created {
		t.Fatalf("create webhook job = %t, %v", created, err)
	}
	claimed, err := p.Jobs().ClaimWebhookTurn(t.Context(), jobID)
	if err != nil || !claimed {
		t.Fatalf("first claim = %t, %v", claimed, err)
	}
	closeContractProvider(t, p)
	p, err = open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err = p.Jobs().ClaimWebhookTurn(t.Context(), jobID)
	if err != nil || claimed {
		t.Fatalf("replayed claim = %t, %v", claimed, err)
	}
}

func checkProvider_WebhookAdmissionSnapshot(t *testing.T, open contractOpener) {
	path := filepath.Join(t.TempDir(), "webhook-admissions.db")
	p, err := open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeContractProvider(t, p) }()
	now := time.Now().UTC()
	first := webhookcmd.Admission{RouteName: "event", DedupeKey: "webhook:event:one", RequestID: "one",
		Prompt: "first input", JobID: "webhook-event-one", SessionID: "wh-one",
		ReportTo: &deliverycmd.Locator{ChannelType: "telegram", AddressKey: "9001:0", AddressJSON: `{}`,
			SessionID: "tg-9001-0"}, CreatedAt: now}
	selected, created, err := p.WebhookAdmissions().Create(t.Context(), first)
	if err != nil || !created || selected.Prompt != first.Prompt || selected.ReportTo.AddressKey != first.ReportTo.AddressKey {
		t.Fatalf("first admission = %+v, created=%t, error=%v", selected, created, err)
	}
	second := first
	second.Prompt, second.RequestID, second.JobID, second.SessionID = "changed input", "later", "webhook-event-two", "wh-two"
	second.ReportTo = &deliverycmd.Locator{ChannelType: "telegram", AddressKey: "9002:0", AddressJSON: `{}`, SessionID: "tg-9002-0"}
	selected, created, err = p.WebhookAdmissions().Create(t.Context(), second)
	if err != nil || created || selected.Prompt != first.Prompt || selected.RequestID != first.RequestID ||
		selected.SessionID != first.SessionID || selected.ReportTo.AddressKey != first.ReportTo.AddressKey {
		t.Fatalf("duplicate admission changed snapshot: %+v, created=%t, error=%v", selected, created, err)
	}
	for _, invalid := range []webhookcmd.Receipt{
		{MessageID: strings.Repeat("m", webhookcmd.MaxReceiptMessageBytes+1), Stream: "BALDA_CMDS", Sequence: 1},
		{MessageID: "message", Stream: strings.Repeat("s", webhookcmd.MaxReceiptStreamBytes+1), Sequence: 1},
		{MessageID: "message", Stream: "BALDA_CMDS", Sequence: math.MaxUint64},
	} {
		if _, err := p.WebhookAdmissions().RecordReceipt(t.Context(), first.RouteName, first.DedupeKey, invalid); err == nil {
			t.Fatalf("invalid receipt %+v accepted", invalid)
		}
	}
	selected, err = p.WebhookAdmissions().RecordReceipt(t.Context(), first.RouteName, first.DedupeKey,
		webhookcmd.Receipt{MessageID: "message-one", Stream: "BALDA_CMDS", Sequence: 7})
	if err != nil || selected.MessageID != "message-one" || selected.Sequence != 7 {
		t.Fatalf("record receipt = %+v, %v", selected, err)
	}
	selected, err = p.WebhookAdmissions().RecordReceipt(t.Context(), first.RouteName, first.DedupeKey,
		webhookcmd.Receipt{MessageID: "message-two", Stream: "OTHER", Sequence: 8})
	if err != nil || selected.MessageID != "message-one" || selected.Sequence != 7 {
		t.Fatalf("receipt must be immutable: %+v, %v", selected, err)
	}
	pending := webhookcmd.Admission{RouteName: "event", DedupeKey: "webhook:event:pending",
		RequestID: "pending", Prompt: "pending input", JobID: "webhook-event-pending",
		SessionID: "wh-pending", CreatedAt: now}
	if _, created, err := p.WebhookAdmissions().Create(t.Context(), pending); err != nil || !created {
		t.Fatalf("pending admission created=%t, error=%v", created, err)
	}
	closeContractProvider(t, p)
	p, err = open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	selected, found, err := p.WebhookAdmissions().Get(t.Context(), first.RouteName, first.DedupeKey)
	if err != nil || !found || selected.Prompt != first.Prompt || selected.MessageID != "message-one" ||
		selected.ReportTo.AddressKey != first.ReportTo.AddressKey {
		t.Fatalf("reopened admission = %+v, found=%t, error=%v", selected, found, err)
	}
	selected, found, err = p.WebhookAdmissions().Get(t.Context(), pending.RouteName, pending.DedupeKey)
	if err != nil || !found || selected.MessageID != "" || selected.JobID != pending.JobID ||
		selected.SessionID != pending.SessionID || selected.Prompt != pending.Prompt {
		t.Fatalf("pending admission after restart = %+v, found=%t, error=%v", selected, found, err)
	}
	const contenders = 12
	results := make([]webhookcmd.Admission, contenders)
	createdCount := atomic.Int32{}
	errs := make([]error, contenders)
	var group sync.WaitGroup
	for i := range results {
		group.Add(1)
		go func() {
			defer group.Done()
			candidate := webhookcmd.Admission{RouteName: "event", DedupeKey: "webhook:event:race",
				RequestID: fmt.Sprintf("race-%d", i), Prompt: fmt.Sprintf("input-%d", i),
				JobID: fmt.Sprintf("webhook-event-race-%d", i), SessionID: fmt.Sprintf("wh-race-%d", i),
				CreatedAt: now}
			var created bool
			results[i], created, errs[i] = p.WebhookAdmissions().Create(t.Context(), candidate)
			if created {
				createdCount.Add(1)
			}
		}()
	}
	group.Wait()
	if createdCount.Load() != 1 {
		t.Fatalf("created count = %d, want one", createdCount.Load())
	}
	for i := range results {
		if errs[i] != nil || results[i].JobID != results[0].JobID ||
			results[i].SessionID != results[0].SessionID || results[i].Prompt != results[0].Prompt {
			t.Fatalf("contender %d = %+v, error = %v", i, results[i], errs[i])
		}
	}
}

func checkProvider_ManagedAliasAuthorityAndVersion(t *testing.T, open contractOpener) {
	path := filepath.Join(t.TempDir(), "aliases.db")
	p, err := open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeContractProvider(t, p) }()
	base := contractMCPMutation(t, p)
	a := aliascmd.Authority{UserID: base.Authority.UserID, UserVersion: base.Authority.UserVersion,
		CredentialVersion: base.Authority.CredentialVersion, MFAVersion: base.Authority.MFAVersion,
		SessionID: base.Authority.SessionID, SessionVersion: base.Authority.SessionVersion, At: base.Authority.At}
	audit := usercmd.AuditEvent{ID: "alias-create", Action: usercmd.AuditActionAliasCreated,
		Outcome: usercmd.AuditOutcomeSucceeded, ActorUserID: a.UserID, ActorSessionID: a.SessionID,
		TargetType: usercmd.AuditTargetAlias, TargetID: "main_chat", Source: "provider-contract", OccurredAt: a.At}
	m := aliascmd.Mutation{Kind: aliascmd.MutationCreate, Record: aliascmd.Record{Name: "main_chat", IntegrationID: "a", LocatorRef: "telegram:-1003953132277:0", Version: 1}, Authority: a, Audit: audit}
	if err := p.Aliases().Save(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	closeContractProvider(t, p)
	p, err = open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Aliases().Save(t.Context(), m); !errors.Is(err, aliascmd.ErrConflict) {
		t.Fatalf("duplicate alias = %v, want conflict", err)
	}
	m.Kind, m.ExpectedVersion, m.Record.Version, m.Record.LocatorRef, m.Audit.ID = aliascmd.MutationRetarget, 1, 2, "telegram:-1003953132278:0", "alias-retarget"
	m.Audit.Action = usercmd.AuditActionAliasRetargeted
	m.Record.IntegrationID = "b"
	stale := m
	stale.Authority.UserVersion++
	if err := p.Aliases().Save(t.Context(), stale); !errors.Is(err, aliascmd.ErrConflict) {
		t.Fatalf("stale administrator = %v, want conflict", err)
	}
	if err := p.Aliases().Save(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if err := p.Aliases().Save(t.Context(), m); !errors.Is(err, aliascmd.ErrConflict) {
		t.Fatalf("stale alias version = %v, want conflict", err)
	}
	record, found, err := p.Aliases().Get(t.Context(), "main_chat")
	if err != nil || !found || record.IntegrationID != "b" || record.LocatorRef != "telegram:-1003953132278:0" || record.Version != 2 {
		t.Fatalf("retargeted alias = %+v, %v, %v", record, found, err)
	}
	m.Kind, m.ExpectedVersion, m.Record.Version, m.Audit.ID = aliascmd.MutationDelete, 2, 3, "alias-delete"
	m.Audit.Action = usercmd.AuditActionAliasDeleted
	if err := p.Aliases().Save(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	_, found, err = p.Aliases().Get(t.Context(), "main_chat")
	if err != nil || found {
		t.Fatalf("deleted alias found = %v, error = %v", found, err)
	}
	service := aliases.New(p.Aliases())
	recreated, err := service.Create(t.Context(), aliascmd.Create{Name: "main_chat", LocatorRef: "telegram:-1003953132279:0", Authority: a})
	if err != nil {
		t.Fatal(err)
	}
	record, found, err = p.Aliases().Get(t.Context(), "main_chat")
	if err != nil || !found || record.Version <= 2 || recreated.Version != record.Version {
		t.Fatalf("recreated alias must return advanced generation: returned %+v, stored %+v, %v, %v", recreated, record, found, err)
	}
	stale = m
	stale.Kind, stale.ExpectedVersion, stale.Record.Version, stale.Audit.ID = aliascmd.MutationRetarget, 1, 2, "alias-stale-old-generation"
	stale.Audit.Action = usercmd.AuditActionAliasRetargeted
	if err := p.Aliases().Save(t.Context(), stale); !errors.Is(err, aliascmd.ErrConflict) {
		t.Fatalf("old generation edit = %v, want conflict", err)
	}
	updated, err := service.Retarget(t.Context(), aliascmd.Retarget{Name: "main_chat", LocatorRef: "telegram:-1003953132280:0", ExpectedVersion: recreated.Version, Authority: a})
	if err != nil || updated.Version != recreated.Version+1 {
		t.Fatalf("retarget recreated alias = %+v, %v", updated, err)
	}
	admin, found, err := p.Users().GetUser(t.Context(), a.UserID)
	if err != nil || !found {
		t.Fatal(err)
	}
	keeper := contractUser("alias-keeper", "alias-keeper", false, a.At)
	if err := p.Users().CreateUser(t.Context(), keeper, contractSecret(keeper.ID), contractAudit("alias-keeper-create", usercmd.AuditActionUserCreated, keeper.ID, a.At)); err != nil {
		t.Fatal(err)
	}
	admin.Role, admin.Version = usercmd.RoleOperator, admin.Version+1
	if err := p.Users().UpdateUser(t.Context(), admin, admin.Version-1, contractAudit("alias-admin-demote", usercmd.AuditActionUserRoleChanged, admin.ID, a.At)); err != nil {
		t.Fatal(err)
	}
	a.UserVersion = admin.Version
	if _, err := service.List(t.Context(), a); !errors.Is(err, aliascmd.ErrForbidden) {
		t.Fatalf("operator list = %v, want forbidden", err)
	}
	if _, err := service.Retarget(t.Context(), aliascmd.Retarget{Name: "main_chat", LocatorRef: "telegram:1:0", ExpectedVersion: updated.Version, Authority: a}); !errors.Is(err, aliascmd.ErrForbidden) {
		t.Fatalf("operator retarget = %v, want forbidden", err)
	}
}

func checkProvider_ScheduleManagementAuthorityAndVersion(t *testing.T, open contractOpener) {
	p := newContractProvider(t, open)
	defer closeContractProvider(t, p)
	base := contractMCPMutation(t, p)
	a := schedulecmd.Authority{UserID: base.Authority.UserID, UserVersion: base.Authority.UserVersion,
		CredentialVersion: base.Authority.CredentialVersion, MFAVersion: base.Authority.MFAVersion,
		SessionID: base.Authority.SessionID, SessionVersion: base.Authority.SessionVersion, At: base.Authority.At}
	next := a.At.Add(time.Hour)
	r := ScheduledJobRecord{JobID: "managed-daily", Source: ScheduledJobSourceManaged, IntegrationID: "target-a",
		Enabled: true, DefinitionVersion: 1, SessionID: "tg-1-0", ChannelType: ChannelTypeTelegram,
		AddressKey: "1:0", AddressJSON: `{}`, Content: "review", ScheduleSpec: "0 9 * * *",
		Status: ScheduledJobStatusActive, TargetKind: "locator", TargetKey: "telegram:1:0", NextRunAt: next}
	audit := usercmd.AuditEvent{ID: "schedule-create", Action: usercmd.AuditActionScheduleDefinitionChanged,
		Outcome: usercmd.AuditOutcomeSucceeded, ActorUserID: a.UserID, ActorSessionID: a.SessionID,
		TargetType: usercmd.AuditTargetSchedule, TargetID: r.JobID, Source: "provider-contract", OccurredAt: a.At}
	m := ScheduleMutation{Kind: ScheduleCreate, Record: r, Authority: a, Audit: audit}
	if err := p.ScheduleManagement().Save(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if err := p.ScheduleManagement().Save(t.Context(), m); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("duplicate create = %v, want conflict", err)
	}
	current, found, err := p.ScheduledJobs().GetByID(t.Context(), r.JobID)
	if err != nil || !found || current.IntegrationID != "target-a" || current.Source != ScheduledJobSourceManaged || current.DefinitionVersion != 1 {
		t.Fatalf("created = %+v, %v, %v", current, found, err)
	}
	m.Kind, m.ExpectedVersion, m.Record.DefinitionVersion, m.Audit.ID = ScheduleEdit, 1, 2, "schedule-edit"
	m.Record.Content = "updated"
	m.Record.IntegrationID = "target-b"
	stale := m
	stale.Authority.UserVersion++
	if err := p.ScheduleManagement().Save(t.Context(), stale); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("stale administrator = %v, want conflict", err)
	}
	if err := p.ScheduleManagement().Save(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	current, _, err = p.ScheduledJobs().GetByID(t.Context(), r.JobID)
	if err != nil || current.Content != "updated" || current.IntegrationID != "target-b" || current.DefinitionVersion != 2 {
		t.Fatalf("edited = %+v, %v", current, err)
	}
	if err := p.ScheduleManagement().Save(t.Context(), m); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("stale edit = %v, want conflict", err)
	}
	m.Kind, m.ExpectedVersion, m.Record.DefinitionVersion, m.Audit.ID = ScheduleSelection, 2, 3, "schedule-disable"
	m.Record.Enabled = false
	if err := p.ScheduleManagement().Save(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	current, _, err = p.ScheduledJobs().GetByID(t.Context(), r.JobID)
	if err != nil || current.Enabled || current.DefinitionVersion != 3 {
		t.Fatalf("disabled = %+v, %v", current, err)
	}
	m.Kind, m.ExpectedVersion, m.Record.DefinitionVersion, m.Audit.ID = ScheduleDelete, 3, 4, "schedule-delete"
	m.Record.Deleted = true
	if err := p.ScheduleManagement().Save(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	current, _, err = p.ScheduledJobs().GetByID(t.Context(), r.JobID)
	if err != nil || !current.Deleted || current.Enabled || current.DefinitionVersion != 4 {
		t.Fatalf("archived = %+v, %v", current, err)
	}
	lastRunAt := a.At.Add(-time.Hour)
	current.Status = ScheduledJobStatusPaused
	current.RetryCount = 2
	current.LastDispatchKey = "old-dispatch"
	current.LastError = "old-safe-error"
	current.LastRunAt = lastRunAt
	if err := p.ScheduledJobs().Upsert(t.Context(), current); err != nil {
		t.Fatalf("seed archived runtime state: %v", err)
	}
	run := ScheduleRunRecord{RunID: "schedule-run-before-recreate", ScheduleID: r.JobID,
		Trigger: ScheduleRunTriggerManual, TriggerKey: "manual:before-recreate", DefinitionVersion: 3,
		RequestedAt: a.At, DispatchState: ScheduleRunPending, PayloadJSON: `{"content":"updated"}`,
		ReportLocatorRef: "telegram:1:0"}
	if created, err := p.ScheduleRuns().Create(t.Context(), run); err != nil || !created {
		t.Fatalf("create retained run = %v, %v", created, err)
	}

	recreate := m
	recreate.Kind, recreate.ExpectedVersion, recreate.Record.DefinitionVersion = ScheduleRecreate, 4, 5
	recreate.Record.Enabled, recreate.Record.Deleted = true, false
	recreate.Record.Content = "fresh generation"
	recreate.Record.ScheduleSpec = "30 10 * * *"
	recreate.Record.Status = ScheduledJobStatusActive
	recreate.Record.RetryCount = 0
	recreate.Record.LastDispatchKey = ""
	recreate.Record.LastError = ""
	recreate.Record.NextRunAt = next.Add(time.Hour)
	recreate.Record.TargetKey = "telegram:2:0"
	recreate.Audit.ID = "schedule-recreate-a"
	other := recreate
	other.Audit.ID = "schedule-recreate-b"

	results := make(chan error, 2)
	start := make(chan struct{})
	for _, mutation := range []ScheduleMutation{recreate, other} {
		mutation := mutation
		go func() {
			<-start
			results <- p.ScheduleManagement().Save(t.Context(), mutation)
		}()
	}
	close(start)
	succeeded, conflicted := 0, 0
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, schedulecmd.ErrConflict):
			conflicted++
		default:
			t.Fatalf("concurrent recreate = %v", err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("concurrent recreate outcomes: success=%d conflict=%d", succeeded, conflicted)
	}
	current, _, err = p.ScheduledJobs().GetByID(t.Context(), r.JobID)
	if err != nil || current.Deleted || !current.Enabled || current.DefinitionVersion != 5 ||
		current.Content != "fresh generation" || current.ScheduleSpec != "30 10 * * *" ||
		current.TargetKey != "telegram:2:0" || current.Status != ScheduledJobStatusActive || current.RetryCount != 0 ||
		current.LastDispatchKey != "" || current.LastError != "" {
		t.Fatalf("recreated = %+v, %v", current, err)
	}
	if !current.LastRunAt.Equal(lastRunAt) {
		t.Fatalf("recreate lost last run metadata: got %v want %v", current.LastRunAt, lastRunAt)
	}
	retained, found, err := p.ScheduleRuns().GetByID(t.Context(), run.RunID)
	if err != nil || !found || retained.DefinitionVersion != run.DefinitionVersion ||
		retained.PayloadJSON != run.PayloadJSON || retained.ReportLocatorRef != run.ReportLocatorRef {
		t.Fatalf("retained run = %+v, %v, %v", retained, found, err)
	}
	stale = recreate
	stale.Kind = ScheduleEdit
	stale.Audit.ID = "schedule-stale-old-generation"
	if err := p.ScheduleManagement().Save(t.Context(), stale); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("old generation edit = %v, want conflict", err)
	}
	stale.Kind = ScheduleDelete
	stale.Record.Enabled, stale.Record.Deleted = false, true
	stale.Audit.ID = "schedule-stale-old-generation-delete"
	if err := p.ScheduleManagement().Save(t.Context(), stale); !errors.Is(err, schedulecmd.ErrConflict) {
		t.Fatalf("old generation delete = %v, want conflict", err)
	}
	audits, err := p.Users().ListAuditEvents(t.Context(), usercmd.PageRequest{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	reasons := map[string]bool{}
	for _, event := range audits.Events {
		if event.TargetType == usercmd.AuditTargetSchedule {
			count++
			reasons[event.Reason] = true
		}
	}
	if count != 5 {
		t.Fatalf("schedule audits = %d, want five committed changes", count)
	}
	for _, reason := range []string{"Schedule created", "Schedule edited", "Schedule disabled", "Schedule deleted", "Schedule recreated"} {
		if !reasons[reason] {
			t.Errorf("missing audit operation %q", reason)
		}
	}
}

func checkProvider_ScheduleRunAdmissions(t *testing.T, open contractOpener) {
	p := newContractProvider(t, open)
	defer closeContractProvider(t, p)
	base := contractMCPMutation(t, p)
	a := schedulecmd.Authority{UserID: base.Authority.UserID, UserVersion: base.Authority.UserVersion,
		CredentialVersion: base.Authority.CredentialVersion, MFAVersion: base.Authority.MFAVersion,
		SessionID: base.Authority.SessionID, SessionVersion: base.Authority.SessionVersion, At: base.Authority.At}
	now := a.At
	job := ScheduledJobRecord{JobID: "configured-daily", Source: ScheduledJobSourceConfig, Enabled: true,
		DefinitionVersion: 1, SessionID: "tg-1-0", ChannelType: ChannelTypeTelegram,
		AddressKey: "1:0", AddressJSON: `{}`, Content: "review", ScheduleSpec: "0 9 * * *",
		Status: ScheduledJobStatusActive, NextRunAt: now.Add(time.Hour)}
	if err := p.ScheduledJobs().Upsert(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	cron := ScheduleRunRecord{RunID: "cron-1", ScheduleID: job.JobID, Trigger: ScheduleRunTriggerCron,
		TriggerKey: "cron-slot", DefinitionVersion: 1, RequestedAt: now, DueAt: job.NextRunAt,
		DispatchState: ScheduleRunPending, PayloadJSON: `{}`}
	created, err := p.ScheduleRuns().CreateCron(t.Context(), cron, job.NextRunAt)
	if err != nil || !created {
		t.Fatalf("CreateCron() = %v, %v", created, err)
	}
	created, err = p.ScheduleRuns().CreateCron(t.Context(), cron, job.NextRunAt)
	if err != nil || created {
		t.Fatalf("duplicate CreateCron() = %v, %v", created, err)
	}
	selected, found, err := p.ScheduleRuns().GetByID(t.Context(), cron.RunID)
	if err != nil || !found {
		t.Fatalf("load cron intent = %+v, %v", selected, err)
	}
	leaseAt := job.NextRunAt
	claimed, err := p.ScheduleRuns().ClaimCron(t.Context(), selected, leaseAt, leaseAt.Add(30*time.Second))
	if err != nil || !claimed {
		t.Fatalf("ClaimCron() = %v, %v", claimed, err)
	}
	claimed, err = p.ScheduleRuns().ClaimCron(t.Context(), selected, leaseAt.Add(time.Second), leaseAt.Add(time.Minute))
	if err != nil || claimed {
		t.Fatalf("duplicate ClaimCron() = %v, %v", claimed, err)
	}
	selected, found, err = p.ScheduleRuns().GetByID(t.Context(), cron.RunID)
	if err != nil || !found || selected.DispatchState != ScheduleRunPublishing {
		t.Fatalf("publishing cron intent = %+v, %v", selected, err)
	}
	claimed, err = p.ScheduleRuns().ClaimCron(t.Context(), selected, leaseAt.Add(31*time.Second), leaseAt.Add(time.Minute))
	if err != nil || !claimed {
		t.Fatalf("expired ClaimCron() = %v, %v", claimed, err)
	}
	stale := cron
	stale.RunID, stale.TriggerKey, stale.DefinitionVersion = "cron-2", "stale-slot", 2
	created, err = p.ScheduleRuns().CreateCron(t.Context(), stale, job.NextRunAt)
	if err != nil || created {
		t.Fatalf("stale CreateCron() = %v, %v", created, err)
	}
	job.Enabled = false
	if err := p.ScheduledJobs().Upsert(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	selected, found, err = p.ScheduleRuns().GetByID(t.Context(), cron.RunID)
	if err != nil || !found {
		t.Fatalf("load disabled cron intent = %+v, %v", selected, err)
	}
	claimed, err = p.ScheduleRuns().ClaimCron(t.Context(), selected, leaseAt.Add(time.Minute), leaseAt.Add(2*time.Minute))
	if err != nil || !claimed {
		t.Fatalf("recover claimed run after disable = %v, %v", claimed, err)
	}
	stale.DefinitionVersion, stale.RunID, stale.TriggerKey = 1, "cron-3", "disabled-slot"
	created, err = p.ScheduleRuns().CreateCron(t.Context(), stale, job.NextRunAt)
	if err != nil || created {
		t.Fatalf("disabled CreateCron() = %v, %v", created, err)
	}
	manual := ScheduleRunRecord{RunID: "manual-1", ScheduleID: job.JobID, Trigger: ScheduleRunTriggerManual,
		TriggerKey: "manual:nonce-1", DefinitionVersion: 1, RequestedAt: now,
		DispatchState: ScheduleRunPending, PayloadJSON: `{}`}
	audit := usercmd.AuditEvent{ID: "manual-audit", Action: usercmd.AuditActionScheduleRunRequested,
		Outcome: usercmd.AuditOutcomeSucceeded, ActorUserID: a.UserID, ActorSessionID: a.SessionID,
		TargetType: usercmd.AuditTargetSchedule, TargetID: job.JobID, Source: "provider-contract", OccurredAt: a.At}
	admission := ScheduleManualAdmission{Run: manual, ExpectedVersion: 1, Authority: a, Audit: audit}
	created, err = p.ScheduleManagement().AdmitManualRun(t.Context(), admission)
	if !errors.Is(err, schedulecmd.ErrConflict) || created {
		t.Fatalf("unconfirmed disabled run = %v, %v", created, err)
	}
	admission.ConfirmDisabled = true
	created, err = p.ScheduleManagement().AdmitManualRun(t.Context(), admission)
	if err != nil || !created {
		t.Fatalf("confirmed manual run = %v, %v", created, err)
	}
	created, err = p.ScheduleManagement().AdmitManualRun(t.Context(), admission)
	if err != nil || created {
		t.Fatalf("duplicate manual run = %v, %v", created, err)
	}
	current, found, err := p.ScheduledJobs().GetByID(t.Context(), job.JobID)
	if err != nil || !found || current.Enabled || !current.NextRunAt.Equal(job.NextRunAt) {
		t.Fatalf("manual changed cron selection = %+v, %v", current, err)
	}
	got, found, err := p.ScheduleRuns().GetByTriggerKey(t.Context(), job.JobID, manual.TriggerKey)
	if err != nil || !found || got.RunID != manual.RunID {
		t.Fatalf("manual run = %+v, %v", got, err)
	}
	failed := manual
	failed.RunID, failed.TriggerKey = "manual-missing-alias", "manual:missing-alias"
	failed.DispatchState = ScheduleRunFailed
	failed.SafeFailureCode = "report_alias_unavailable"
	failed.ReportLocatorRef = ""
	admission.Run = failed
	admission.Audit.ID = "missing-alias-audit"
	created, err = p.ScheduleManagement().AdmitManualRun(t.Context(), admission)
	if err != nil || !created {
		t.Fatalf("missing alias admission = %v, %v", created, err)
	}
	got, found, err = p.ScheduleRuns().GetByID(t.Context(), failed.RunID)
	if err != nil || !found || got.DispatchState != ScheduleRunFailed || got.SafeFailureCode != "report_alias_unavailable" {
		t.Fatalf("missing alias run = %+v, found=%t err=%v", got, found, err)
	}
}

func checkCollaborators(t *testing.T, open contractOpener) {
	path := filepath.Join(t.TempDir(), "state.db")
	p, err := open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	want := authcmd.Collaborator{UserID: "telegram:12345", Username: "alice", FirstName: "Alice", AddedBy: "owner", AddedAt: time.Now().UTC().Truncate(time.Second)}
	if err := p.Collaborators().AddCollaborator(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	want.Username = "alice-updated"
	if err := p.Collaborators().AddCollaborator(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	closeContractProvider(t, p)
	p, err = open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeContractProvider(t, p)
	got, found, err := p.Collaborators().GetCollaborator(t.Context(), want.UserID)
	if err != nil || !found || got == nil || *got != want {
		t.Fatalf("reopened collaborator = %v, %v, %v", got, found, err)
	}
	all, err := p.Collaborators().ListCollaborators(t.Context())
	if err != nil || len(all) != 1 || all[0] != want {
		t.Fatalf("collaborators = %v, %v", all, err)
	}
	if err := p.Collaborators().RemoveCollaborator(t.Context(), want.UserID); err != nil {
		t.Fatal(err)
	}
	_, found, err = p.Collaborators().GetCollaborator(t.Context(), want.UserID)
	if err != nil || found {
		t.Fatalf("removed collaborator found=%v, error=%v", found, err)
	}
}

func checkProvider_KVRoundTrip(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.SessionMCPKV()

	if err := store.Set(ctx, "alpha", "one"); err != nil {
		t.Fatalf("Set() error = %v", err)
	}

	got, ok, err := store.Get(ctx, "alpha")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !ok {
		t.Fatal("Get() found = false, want true")
	}
	if got != "one" {
		t.Fatalf("Get() value = %q, want %q", got, "one")
	}

	if err := store.SetJSON(ctx, "json", map[string]any{"count": 2}); err != nil {
		t.Fatalf("SetJSON() error = %v", err)
	}
	merged, err := store.MergeJSON(ctx, "json", map[string]any{"name": "balda"})
	if err != nil {
		t.Fatalf("MergeJSON() error = %v", err)
	}
	if merged["count"] != float64(2) {
		t.Fatalf("merged[count] = %v, want 2", merged["count"])
	}
	if merged["name"] != "balda" {
		t.Fatalf("merged[name] = %v, want balda", merged["name"])
	}
}

func checkProvider_KVConsumeJSONConcurrentConsumeOnce(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.AppKV()
	if err := store.SetJSON(ctx, "token", map[string]any{"channel": "slack"}); err != nil {
		t.Fatalf("SetJSON() error = %v", err)
	}

	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, consumed, err := store.ConsumeJSON(ctx, "token", func(value any) (bool, error) {
				return true, nil
			})
			if err != nil {
				t.Errorf("ConsumeJSON() error = %v", err)
				return
			}
			if consumed {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := successes.Load(); got != 1 {
		t.Fatalf("successful consumes = %d, want 1", got)
	}
	_, ok, err := store.GetJSON(ctx, "token")
	if err != nil {
		t.Fatalf("GetJSON() error = %v", err)
	}
	if ok {
		t.Fatal("GetJSON() found token after consume, want false")
	}
}

func checkProvider_SessionStoreRoundTrip(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.Sessions()

	record := SessionRecord{
		SessionID:           "tg-1-2",
		UserID:              "tg-101",
		ChannelType:         ChannelTypeTelegram,
		AddressKey:          "1:2",
		AddressJSON:         `{"chat_id":1,"topic_id":2}`,
		AgentName:           "agent",
		WorkspaceDir:        "/tmp/ws",
		BranchName:          "norma/balda/tg-1-2",
		RuntimeSnapshotID:   "snapshot-1",
		ProviderBindingJSON: `{"RootProviderID":"managed","Entries":[{"ProviderID":"managed","Source":"managed","RevisionID":"revision-managed"}],"Reproducible":true,"Warnings":null}`,
		RuntimeGeneration:   7,
		EffectiveModel:      "public-model",
		RuntimeOutcome:      "context_preserved",
		Status:              SessionStatusActive,
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	got, ok, err := store.GetByAddress(ctx, "", ChannelTypeTelegram, "1:2")
	if err != nil {
		t.Fatalf("GetByAddress() error = %v", err)
	}
	if !ok {
		t.Fatal("GetByAddress() found = false, want true")
	}
	if got.SessionID != record.SessionID {
		t.Fatalf("session_id = %q, want %q", got.SessionID, record.SessionID)
	}
	if got.AgentName != record.AgentName {
		t.Fatalf("agent_name = %q, want %q", got.AgentName, record.AgentName)
	}
	if got.UserID != record.UserID {
		t.Fatalf("user_id = %q, want %q", got.UserID, record.UserID)
	}
	if got.RuntimeSnapshotID != record.RuntimeSnapshotID {
		t.Fatalf("runtime_snapshot_id = %q, want %q", got.RuntimeSnapshotID, record.RuntimeSnapshotID)
	}
	if got.ProviderBindingJSON != record.ProviderBindingJSON {
		t.Fatalf("provider_binding_json = %q, want %q", got.ProviderBindingJSON, record.ProviderBindingJSON)
	}
	if got.RuntimeGeneration != record.RuntimeGeneration {
		t.Fatalf("runtime_generation = %d, want %d", got.RuntimeGeneration, record.RuntimeGeneration)
	}
	if got.EffectiveModel != record.EffectiveModel || got.RuntimeOutcome != record.RuntimeOutcome {
		t.Fatalf("runtime metadata = %q/%q, want %q/%q", got.EffectiveModel, got.RuntimeOutcome, record.EffectiveModel, record.RuntimeOutcome)
	}
}

func checkProviderSessionStoreUpsertPreservesGuardedRuntime(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	store := provider.Sessions()
	requested := "model-requested"
	original := SessionRecord{
		ArchiveID: "archive-exact", SessionID: "runtime-guarded", UserID: "user-1",
		ChannelType: ChannelTypeTelegram, AddressKey: "91:0", AddressJSON: `{}`,
		AgentName: "agent", WorkspaceDir: "/workspace/one", BranchName: "branch-one",
		RuntimeSnapshotID: "snapshot-exact", ProviderBindingJSON: `{"RootProviderID":"provider-exact","Entries":[{"ProviderID":"provider-exact","Source":"managed","RevisionID":"revision-exact"}],"Reproducible":true,"Warnings":null}`,
		RuntimeGeneration: 9, RequestedModel: &requested, EffectiveModel: "model-exact", RuntimeOutcome: "context_preserved",
		Status: SessionStatusActive,
	}
	if err := store.Upsert(t.Context(), original); err != nil {
		t.Fatalf("initial Upsert() error = %v", err)
	}
	update := original
	update.UserID = "user-2"
	update.WorkspaceDir = "/workspace/two"
	update.BranchName = "branch-two"
	update.Status = "archived"
	update.ArchiveID = "archive-overwrite"
	update.RuntimeSnapshotID = "snapshot-overwrite"
	update.ProviderBindingJSON = `{"RootProviderID":"provider-overwrite","Entries":[{"ProviderID":"provider-overwrite","Source":"managed","RevisionID":"revision-overwrite"}],"Reproducible":true,"Warnings":null}`
	update.RuntimeGeneration = 10
	overwriteRequested := "model-overwrite"
	update.RequestedModel = &overwriteRequested
	update.EffectiveModel = "model-overwrite"
	update.RuntimeOutcome = "context_reset"
	if err := store.Upsert(t.Context(), update); err != nil {
		t.Fatalf("generic Upsert() error = %v", err)
	}

	got, found, err := store.GetBySessionID(t.Context(), original.SessionID)
	if err != nil || !found {
		t.Fatalf("GetBySessionID() = %+v, %t, %v", got, found, err)
	}
	if got.UserID != update.UserID || got.WorkspaceDir != update.WorkspaceDir || got.BranchName != update.BranchName || got.Status != update.Status {
		t.Fatalf("ordinary metadata not updated: %+v", got)
	}
	if got.ArchiveID != original.ArchiveID || got.RuntimeSnapshotID != original.RuntimeSnapshotID || got.ProviderBindingJSON != original.ProviderBindingJSON ||
		got.RuntimeGeneration != original.RuntimeGeneration || !sameOptionalString(got.RequestedModel, original.RequestedModel) ||
		got.EffectiveModel != original.EffectiveModel || got.RuntimeOutcome != original.RuntimeOutcome {
		t.Fatalf("generic upsert changed guarded runtime metadata: %+v", got)
	}
}

func checkProviderRequestedModelPreference(t *testing.T, open contractOpener) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "requested-model-preference.db")
	provider, err := open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	legacy := SessionRecord{
		SessionID: "preference-legacy", UserID: "user", ChannelType: ChannelTypeTelegram,
		AddressKey: "93:0", AddressJSON: `{}`, ArchiveID: "archive-legacy",
		RuntimeSnapshotID: "snapshot", EffectiveModel: "legacy-display", Status: SessionStatusActive,
	}
	if err := provider.Sessions().Upsert(t.Context(), legacy); err != nil {
		t.Fatal(err)
	}
	got, found, err := provider.Sessions().GetBySessionID(t.Context(), legacy.SessionID)
	if err != nil || !found || got.RequestedModel != nil || got.EffectiveModel != legacy.EffectiveModel {
		t.Fatalf("legacy preference = %+v, %t, %v", got, found, err)
	}
	db, bind, _ := runtimeOperationTestSQL(provider)
	if _, err := db.ExecContext(t.Context(), bind(`UPDATE balda_session_metadata SET effective_model=? WHERE session_id=?`),
		"old-binary-display-write", legacy.SessionID); err != nil {
		t.Fatal(err)
	}
	closeContractProvider(t, provider)
	provider, err = open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	got, found, err = provider.Sessions().GetBySessionID(t.Context(), legacy.SessionID)
	if err != nil || !found || got.RequestedModel != nil || got.EffectiveModel != "old-binary-display-write" {
		t.Fatalf("re-upgraded legacy preference = %+v, %t, %v", got, found, err)
	}

	requested := "model-old"
	record := legacy
	record.SessionID = "preference-rotation"
	record.AddressKey = "94:0"
	record.ArchiveID = "archive-old"
	record.RequestedModel = &requested
	record.EffectiveModel = requested
	if err := provider.Sessions().Upsert(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	intent := RuntimeOperationRecord{
		OperationID: "preference-rotation", SessionID: record.SessionID, InputHash: strings.Repeat("d", 64),
		Kind: string(RuntimeOperationKindLifetimePreference), State: RuntimeOperationPrepared,
		ExpectedArchiveID: record.ArchiveID, TargetArchiveID: "archive-new",
		TargetSnapshotID: record.RuntimeSnapshotID, TargetRequestedModel: nil, TargetModel: "",
		CreatedAt: at, UpdatedAt: at,
	}
	stored, err := provider.RuntimeOperations().Begin(t.Context(), intent)
	if err != nil || stored.TargetRequestedModel != nil {
		t.Fatalf("Begin() = %+v, %v", stored, err)
	}
	applying := markRuntimeOperationApplying(t, provider.RuntimeOperations(), intent)
	if _, err := provider.RuntimeOperations().Finalize(t.Context(), RuntimeOperationFinalization{
		OperationID: intent.OperationID, InputHash: intent.InputHash,
		Outcome: RuntimeOperationOutcomeContextReset, At: applying.UpdatedAt.Add(runtimeOperationTestStep),
	}); err != nil {
		t.Fatal(err)
	}
	got, found, err = provider.Sessions().GetBySessionID(t.Context(), record.SessionID)
	if err != nil || !found || got.RequestedModel != nil || got.EffectiveModel != "" ||
		got.ArchiveID != intent.TargetArchiveID || got.RuntimeGeneration != 1 {
		t.Fatalf("cleared preference projection = %+v, %t, %v", got, found, err)
	}

	unresolvedPreference := "model-pinned"
	unresolvedRecord := legacy
	unresolvedRecord.SessionID = "preference-unresolved"
	unresolvedRecord.AddressKey = "95:0"
	unresolvedRecord.ArchiveID = "archive-unresolved"
	if err := provider.Sessions().Upsert(t.Context(), unresolvedRecord); err != nil {
		t.Fatal(err)
	}
	unresolved := RuntimeOperationRecord{
		OperationID: "preference-unresolved", SessionID: unresolvedRecord.SessionID, InputHash: strings.Repeat("e", 64),
		Kind: string(RuntimeOperationKindLifetimePreference), State: RuntimeOperationPrepared,
		ExpectedArchiveID: unresolvedRecord.ArchiveID, TargetArchiveID: unresolvedRecord.ArchiveID,
		TargetSnapshotID: unresolvedRecord.RuntimeSnapshotID, TargetModel: unresolvedPreference,
		TargetRequestedModel: &unresolvedPreference, CreatedAt: at, UpdatedAt: at,
	}
	if _, err := provider.RuntimeOperations().Begin(t.Context(), unresolved); err != nil {
		t.Fatal(err)
	}
	closeContractProvider(t, provider)
	provider, err = open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeContractProvider(t, provider)
	restored, found, err := provider.RuntimeOperations().Get(t.Context(), unresolved.OperationID)
	if err != nil || !found || restored.State != RuntimeOperationPrepared ||
		restored.Kind != string(RuntimeOperationKindLifetimePreference) ||
		restored.TargetRequestedModel == nil || *restored.TargetRequestedModel != unresolvedPreference {
		t.Fatalf("re-upgraded unresolved preference = %+v, %t, %v", restored, found, err)
	}
}

func checkRuntimeOperationRestart(t *testing.T, open contractOpener) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runtime-operation-restart.db")
	provider, err := open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	putRuntimeSession(t, provider, "runtime-operation-restart", "archive-one", 4)
	intent := testRuntimeIntent("operation-restart", "runtime-operation-restart", "a", time.Now().UTC())
	if _, err := provider.RuntimeOperations().Begin(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	applying := markRuntimeOperationApplying(t, provider.RuntimeOperations(), intent)
	finalization := RuntimeOperationFinalization{
		OperationID: intent.OperationID, InputHash: intent.InputHash,
		Outcome: RuntimeOperationOutcomeContextReset, ReasonCode: RuntimeOperationReasonChangedReplacement,
		At: applying.UpdatedAt.Add(runtimeOperationTestStep),
	}
	terminal, err := provider.RuntimeOperations().Finalize(t.Context(), finalization)
	if err != nil {
		t.Fatal(err)
	}
	preparedIntent := testRuntimeIntent("operation-restart-prepared", "runtime-operation-restart-prepared", "b", time.Now().UTC())
	prepared, err := provider.RuntimeOperations().Begin(t.Context(), preparedIntent)
	if err != nil {
		t.Fatal(err)
	}
	applyingIntent := testRuntimeIntent("operation-restart-applying", "runtime-operation-restart-applying", "c", time.Now().UTC())
	if _, err := provider.RuntimeOperations().Begin(t.Context(), applyingIntent); err != nil {
		t.Fatal(err)
	}
	pendingApplying := markRuntimeOperationApplying(t, provider.RuntimeOperations(), applyingIntent)
	closeContractProvider(t, provider)

	provider, err = open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeContractProvider(t, provider)
	restoredOperation := getRuntimeOperation(t, provider.RuntimeOperations(), intent.OperationID)
	if !reflect.DeepEqual(restoredOperation, terminal) {
		t.Fatalf("operation after restart = %+v, want %+v", restoredOperation, terminal)
	}
	for _, expected := range []RuntimeOperationRecord{prepared, pendingApplying} {
		restored := getRuntimeOperation(t, provider.RuntimeOperations(), expected.OperationID)
		if !reflect.DeepEqual(restored, expected) {
			t.Errorf("unresolved operation after restart = %+v, want %+v", restored, expected)
		}
		unresolved, found, err := provider.RuntimeOperations().GetUnresolvedBySession(t.Context(), expected.SessionID)
		if err != nil || !found || !reflect.DeepEqual(unresolved, expected) {
			t.Errorf("GetUnresolvedBySession(%q) = %+v, %t, %v, want %+v", expected.SessionID, unresolved, found, err, expected)
		}
	}
	restoredSession, found, err := provider.Sessions().GetBySessionID(t.Context(), intent.SessionID)
	if err != nil || !found {
		t.Fatalf("session after restart = %+v, %t, %v", restoredSession, found, err)
	}
	if restoredSession.ArchiveID != intent.TargetArchiveID || restoredSession.RuntimeSnapshotID != intent.TargetSnapshotID ||
		restoredSession.ProviderBindingJSON != intent.TargetProviderBindingJSON || restoredSession.EffectiveModel != intent.TargetModel ||
		restoredSession.RuntimeGeneration != intent.ExpectedGeneration+1 || restoredSession.RuntimeOutcome != string(finalization.Outcome) {
		t.Fatalf("runtime metadata after restart = %+v", restoredSession)
	}
}

func checkProviderSessionStoreRejectsInvalidRuntimeMetadata(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	base := SessionRecord{
		SessionID: "invalid-runtime", UserID: "user", ChannelType: ChannelTypeTelegram,
		AddressKey: "92:0", AddressJSON: `{}`, Status: SessionStatusActive,
	}
	tests := []struct {
		name   string
		mutate func(*SessionRecord)
	}{
		{"oversized model", func(record *SessionRecord) { record.EffectiveModel = strings.Repeat("m", maxEffectiveModelBytes+1) }},
		{"oversized outcome", func(record *SessionRecord) { record.RuntimeOutcome = strings.Repeat("o", maxRuntimeOutcomeBytes+1) }},
		{"control character in model", func(record *SessionRecord) { record.EffectiveModel = "model\nsecret" }},
		{"generation outside signed storage", func(record *SessionRecord) { record.RuntimeGeneration = math.MaxUint64 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			record := base
			test.mutate(&record)
			if err := provider.Sessions().Upsert(t.Context(), record); err == nil {
				t.Fatal("Upsert() error = nil, want invalid runtime metadata")
			}
		})
	}
}

func checkProvider_TurnStatus(t *testing.T, open contractOpener) {
	dbPath := filepath.Join(t.TempDir(), "turn-status.db")
	provider, err := open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	record := SessionRecord{
		ArchiveID: "archive-1", SessionID: "tg-turn-status", UserID: "tg-user",
		ChannelType: ChannelTypeTelegram, AddressKey: "42:0", AddressJSON: `{}`,
		AgentName: "agent", WorkspaceDir: "/tmp/ws", BranchName: "branch", Status: SessionStatusActive,
	}
	if err := provider.Sessions().Upsert(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	startedAt := time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC)
	identity := turnstatuscmd.Identity{SessionID: record.SessionID, ArchiveID: record.ArchiveID, TurnID: "turn-1"}
	if changed, err := provider.TurnStatus().Start(t.Context(), turnstatuscmd.Start{Identity: identity, StartedAt: startedAt, BootID: "boot-1"}); err != nil || !changed {
		t.Fatalf("Start() = %t, %v", changed, err)
	}
	if changed, err := provider.TurnStatus().Observe(t.Context(), turnstatuscmd.Activity{Identity: identity, Kind: turnstatuscmd.ActivityToolResult, OccurredAt: startedAt.Add(time.Second)}); err != nil || !changed {
		t.Fatalf("Observe() = %t, %v", changed, err)
	}
	if changed, err := provider.TurnStatus().Observe(t.Context(), turnstatuscmd.Activity{Identity: turnstatuscmd.Identity{SessionID: record.SessionID, ArchiveID: record.ArchiveID, TurnID: "stale"}, Kind: turnstatuscmd.ActivityProvider, OccurredAt: startedAt.Add(2 * time.Second)}); err != nil || changed {
		t.Fatalf("stale Observe() = %t, %v", changed, err)
	}
	snapshot, found, err := provider.TurnStatus().Snapshot(t.Context(), record.SessionID, "boot-1")
	if err != nil || !found || snapshot.State != turnstatuscmd.StateActive || snapshot.ActivityKind != turnstatuscmd.ActivityToolResult {
		t.Fatalf("Snapshot() = %+v, %t, %v", snapshot, found, err)
	}
	closeContractProvider(t, provider)
	provider, err = open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer closeContractProvider(t, provider)
	snapshot, found, err = provider.TurnStatus().Snapshot(t.Context(), record.SessionID, "boot-2")
	if err != nil || !found || snapshot.State != turnstatuscmd.StateTerminal || snapshot.Outcome != turnstatuscmd.OutcomeInterrupted || !snapshot.CompletedAt.IsZero() {
		t.Fatalf("restarted Snapshot() = %+v, %t, %v", snapshot, found, err)
	}
	if changed, err := provider.TurnStatus().Complete(t.Context(), turnstatuscmd.Completion{Identity: identity, Outcome: turnstatuscmd.OutcomeSucceeded, CompletedAt: startedAt.Add(3 * time.Second)}); err != nil || changed {
		t.Fatalf("late Complete() = %t, %v", changed, err)
	}
	operationAt := time.Now().UTC()
	operation := RuntimeOperationRecord{
		OperationID: "turn-status-archive-cutover", SessionID: record.SessionID,
		InputHash: strings.Repeat("7", 64), Kind: string(RuntimeOperationKindLifetime), State: RuntimeOperationPrepared,
		ExpectedArchiveID: record.ArchiveID, ExpectedGeneration: 0, TargetArchiveID: "archive-2",
		CreatedAt: operationAt, UpdatedAt: operationAt,
	}
	if _, err := provider.RuntimeOperations().Begin(t.Context(), operation); err != nil {
		t.Fatal(err)
	}
	if err := provider.RuntimeOperations().MarkApplying(t.Context(), operation.OperationID, operation.InputHash); err != nil {
		t.Fatal(err)
	}
	applying, found, err := provider.RuntimeOperations().Get(t.Context(), operation.OperationID)
	if err != nil || !found || applying.State != RuntimeOperationApplying {
		t.Fatalf("Get() = %+v, %t, %v", applying, found, err)
	}
	if _, err := provider.RuntimeOperations().Finalize(t.Context(), RuntimeOperationFinalization{
		OperationID: operation.OperationID, InputHash: operation.InputHash,
		Outcome: RuntimeOperationOutcomeContextReset, At: applying.UpdatedAt.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := provider.TurnStatus().Snapshot(t.Context(), record.SessionID, "boot-2"); err != nil || found {
		t.Fatalf("epoch-fenced Snapshot() found=%t, err=%v", found, err)
	}
	if changed, err := provider.TurnStatus().Start(t.Context(), turnstatuscmd.Start{Identity: identity, StartedAt: startedAt, BootID: "boot-2"}); err != nil || changed {
		t.Fatalf("old-epoch Start() = %t, %v", changed, err)
	}
}

func checkProvider_ConversationQuestionLookup(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)
	store := provider.Questions()
	base := QuestionRecord{
		SessionID: "session-wait", ChannelKind: "telegram", AddressKey: "42:0", AddressJSON: `{}`,
		Prompt: "waiting", Status: questioncmd.StatusPending, InteractionJSON: `{}`, ResumeJSON: `{}`, RequestJSON: `{}`,
	}
	createdAt := time.Date(2026, 10, 23, 11, 0, 0, 0, time.UTC)
	rows := []QuestionRecord{
		{QuestionID: "eligible-session", ResumeTargetKind: "session", ResumeTargetKey: "session-wait", CreatedAt: createdAt},
		{QuestionID: "legacy", CreatedAt: createdAt.Add(time.Second)},
		{QuestionID: "goalkeeper", ResumeTargetKind: "goalkeeper", ResumeTargetKey: "job", CreatedAt: createdAt.Add(2 * time.Second)},
		{QuestionID: "eligible-permission", ResumeTargetKind: "permission", ResumeTargetKey: "session-wait", CreatedAt: createdAt.Add(3 * time.Second)},
		{QuestionID: "unknown", ResumeTargetKind: "other", ResumeTargetKey: "session-wait", CreatedAt: createdAt.Add(4 * time.Second)},
	}
	for _, row := range rows {
		record := base
		record.QuestionID, record.ResumeTargetKind, record.ResumeTargetKey, record.CreatedAt = row.QuestionID, row.ResumeTargetKind, row.ResumeTargetKey, row.CreatedAt
		if err := store.CreatePendingQuestion(t.Context(), record); err != nil {
			t.Fatalf("create %s: %v", row.QuestionID, err)
		}
	}
	got, found, err := store.LatestPendingConversationQuestion(t.Context(), base.SessionID)
	if err != nil || !found || got.QuestionID != "eligible-permission" || got.ResumeTargetKind != "permission" {
		t.Fatalf("LatestPendingConversationQuestion() = %+v, %t, %v", got, found, err)
	}
}

func checkProviderManagedProviderState(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)
	ctx := t.Context()
	store := provider.ProviderManagement()
	initial, err := store.Read(ctx)
	if err != nil || initial.Version != 0 || len(initial.Records) != 0 {
		t.Fatalf("initial provider state = %+v, %v", initial, err)
	}
	now := time.Date(2026, 10, 19, 10, 0, 0, 0, time.UTC)
	audit := func(id string) usercmd.AuditEvent {
		return usercmd.AuditEvent{ID: id, Action: usercmd.AuditActionProviderChanged, Outcome: usercmd.AuditOutcomeSucceeded,
			TargetType: usercmd.AuditTargetProvider, TargetID: "managed", Source: "test", OccurredAt: now}
	}
	first := providers.Revision{ID: "revision-1", ProviderID: "managed", DriverType: agentconfig.AgentTypeCodexACP,
		ContractVersion: 1, FormatVersion: providers.StorageFormatVersion, CreatedAt: now,
		Definition: providers.Definition{Config: agentconfig.Config{Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "first"}}, Reproducible: true}}
	state, err := store.Apply(ctx, providers.Mutation{Record: providers.Record{ID: "managed", CurrentRevisionID: first.ID, Enabled: true}, Revision: &first, Audit: audit("provider-1")})
	if err != nil || state.Version != 1 || len(state.Revisions) != 1 {
		t.Fatalf("first mutation = %+v, %v", state, err)
	}
	stale := providers.Mutation{ExpectedVersion: 0, Record: providers.Record{ID: "managed", CurrentRevisionID: first.ID}, Audit: audit("provider-stale")}
	if _, err := store.Apply(ctx, stale); !errors.Is(err, providers.ErrConflict) {
		t.Fatalf("stale mutation error = %v", err)
	}
	failed := providers.Mutation{ExpectedVersion: 1, Record: providers.Record{ID: "managed", CurrentRevisionID: first.ID, Enabled: false}, Audit: audit("provider-1")}
	if _, err := store.Apply(ctx, failed); err == nil {
		t.Fatal("duplicate audit mutation succeeded")
	}
	afterFailure, err := store.Read(ctx)
	if err != nil || afterFailure.Version != 1 || !afterFailure.Records[0].Enabled {
		t.Fatalf("failed mutation changed state = %+v, %v", afterFailure, err)
	}
	second := first
	second.ID = "revision-2"
	second.FormatVersion = providers.StorageFormatVersionOptions
	second.Definition.Options = []providers.ACPOption{{ID: "effort", Kind: "select", Value: "max"}, {ID: "speed", Kind: "boolean", Value: false}}
	second.Definition.Config = agentconfig.Config{Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "second"}}
	second.CreatedAt = now.Add(time.Second)
	state, err = store.Apply(ctx, providers.Mutation{ExpectedVersion: 1, Record: providers.Record{ID: "managed", CurrentRevisionID: second.ID, Enabled: true}, Revision: &second, Audit: audit("provider-2")})
	if err != nil || state.Version != 2 || state.Revisions[0].ID != second.ID {
		t.Fatalf("second mutation = %+v, %v", state, err)
	}
	if got := state.Revisions[0]; got.FormatVersion != second.FormatVersion || len(got.Definition.Options) != 2 ||
		got.Definition.Options[0] != second.Definition.Options[0] || got.Definition.Options[1] != second.Definition.Options[1] {
		t.Fatal("local typed options changed on read")
	}
	retained, err := store.Revisions(ctx, []providers.RevisionRef{{ProviderID: "managed", RevisionID: first.ID}})
	if err != nil || len(retained) != 1 || retained[0].Definition.Config.CodexACP.Model != "first" {
		t.Fatalf("retained revisions = %+v, %v", retained, err)
	}

	state, err = store.Apply(ctx, providers.Mutation{ExpectedVersion: state.Version,
		Record: providers.Record{ID: "managed", CurrentRevisionID: second.ID, Deleted: true}, Audit: audit("provider-delete")})
	if err != nil || state.Version != 3 || !state.Records[0].Deleted {
		t.Fatalf("delete mutation = %+v, %v", state, err)
	}
	current := state.Version
	results := make(chan error, 2)
	for i := range 2 {
		go func(index int) {
			recreated := second
			recreated.ID = fmt.Sprintf("revision-recreated-%d", index)
			recreated.Definition.Config = agentconfig.Config{Type: agentconfig.AgentTypeCodexACP,
				CodexACP: &agentconfig.ACPConfig{Model: fmt.Sprintf("recreated-%d", index)}}
			recreated.CreatedAt = now.Add(time.Duration(index+2) * time.Second)
			_, applyErr := store.Apply(ctx, providers.Mutation{ExpectedVersion: current,
				Record: providers.Record{ID: "managed", CurrentRevisionID: recreated.ID, Enabled: true}, Revision: &recreated,
				Audit: audit(fmt.Sprintf("provider-recreate-%d", index))})
			results <- applyErr
		}(i)
	}
	successes, conflicts := 0, 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			successes++
		case errors.Is(err, providers.ErrConflict):
			conflicts++
		default:
			t.Fatalf("concurrent mutation error = %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent mutations = %d success, %d conflict", successes, conflicts)
	}
	final, err := store.Read(ctx)
	if err != nil || final.Version != current+1 || len(final.Revisions) != 1 || final.Records[0].Deleted || !final.Records[0].Enabled || final.Revisions[0].ID != final.Records[0].CurrentRevisionID {
		t.Fatalf("final provider snapshot = %+v, %v", final, err)
	}
	retained, err = store.Revisions(ctx, []providers.RevisionRef{
		{ProviderID: "managed", RevisionID: first.ID},
		{ProviderID: "managed", RevisionID: second.ID},
	})
	if err != nil || len(retained) != 2 || retained[0].Definition.Config.CodexACP.Model != "first" || retained[1].Definition.Config.CodexACP.Model != "second" {
		t.Fatalf("recreate lost retained revisions = %+v, %v", retained, err)
	}
}

func checkProvider_SessionStoreUpsert_AllowsMultipleTelegramSessions(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.Sessions()

	records := []SessionRecord{
		{
			SessionID:    "tg--1002667079342-8939",
			UserID:       "tg-101",
			ChannelType:  ChannelTypeTelegram,
			AddressKey:   "-1002667079342:8939",
			AddressJSON:  `{"chat_id":-1002667079342,"topic_id":8939}`,
			AgentName:    "agent",
			WorkspaceDir: "/tmp/ws-1",
			BranchName:   "norma/balda/tg--1002667079342-8939",
			Status:       SessionStatusActive,
		},
		{
			SessionID:    "tg--1002667079342-8940",
			UserID:       "tg-101",
			ChannelType:  ChannelTypeTelegram,
			AddressKey:   "-1002667079342:8940",
			AddressJSON:  `{"chat_id":-1002667079342,"topic_id":8940}`,
			AgentName:    "agent",
			WorkspaceDir: "/tmp/ws-2",
			BranchName:   "norma/balda/tg--1002667079342-8940",
			Status:       SessionStatusActive,
		},
	}
	for _, record := range records {
		if err := store.Upsert(ctx, record); err != nil {
			t.Fatalf("Upsert(%q) error = %v", record.SessionID, err)
		}
	}
}

func checkProvider_QuestionStoreRoundTrip(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.Questions()
	publishedAt := time.Date(2026, 1, 1, 1, 2, 3, 456000000, time.UTC)

	record := QuestionRecord{
		QuestionID:      "question-1",
		SessionID:       "tg-1-0",
		ChannelKind:     ChannelTypeTelegram,
		AddressKey:      "1:0",
		AddressJSON:     `{"chat_id":1,"topic_id":0}`,
		Prompt:          "continue?",
		Status:          questioncmd.StatusPending,
		InteractionJSON: `{"session_id":"tg-1-0"}`,
		ResumeJSON:      `{"to":"goalkeeper:job-1"}`,
		RequestJSON:     `{"prompt":"continue?"}`,
	}
	if err := store.CreatePendingQuestion(ctx, record); err != nil {
		t.Fatalf("CreatePendingQuestion() error = %v", err)
	}
	if err := store.BindQuestionDeliveryRef(ctx, record.QuestionID, questioncmd.DeliveryRef{
		Provider:          "telegram",
		ConversationKey:   "1:0",
		ProviderMessageID: "42",
		ProviderCreatedAt: publishedAt,
	}); err != nil {
		t.Fatalf("BindQuestionDeliveryRef() error = %v", err)
	}
	got, ok, err := store.GetQuestionByReplyRef(ctx, "telegram", "1:0", "42")
	if err != nil {
		t.Fatalf("GetQuestionByReplyRef() error = %v", err)
	}
	if !ok {
		t.Fatal("GetQuestionByReplyRef() found = false, want true")
	}
	if !got.ProviderCreatedAt.Equal(publishedAt) {
		t.Fatalf("persisted provider timestamp=%v, want %v", got.ProviderCreatedAt, publishedAt)
	}
	if got.QuestionID != record.QuestionID {
		t.Fatalf("question_id = %q, want %q", got.QuestionID, record.QuestionID)
	}
	answered, settled, err := store.MarkQuestionAnswered(ctx, record.QuestionID, questioncmd.Answer{
		Text:       "yes",
		AnsweredAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("MarkQuestionAnswered() error = %v", err)
	}
	if !settled {
		t.Fatal("MarkQuestionAnswered() settled = false, want true")
	}
	if answered.Status != questioncmd.StatusAnswered {
		t.Fatalf("status = %q, want answered", answered.Status)
	}
	got, ok, err = store.GetQuestionByReplyRef(ctx, "telegram", "1:0", "42")
	if err != nil || !ok || got.AnswerJSON != answered.AnswerJSON {
		t.Fatalf("answered question unavailable for continuation recovery: %+v %v %v", got, ok, err)
	}
}

func checkQuestionAnswerHandoffSurvivesRestart(t *testing.T, open contractOpener) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	p, err := open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	record := QuestionRecord{QuestionID: "handoff", SessionID: "session", ChannelKind: "telegram", AddressKey: "1:0", AddressJSON: `{"chat_id":1}`, Prompt: "Allow?", Status: questioncmd.StatusPending, InteractionJSON: `{}`, ResumeJSON: `{}`, RequestJSON: `{}`}
	if err := p.Questions().CreatePendingQuestion(ctx, record); err != nil {
		t.Fatal(err)
	}
	answer := questioncmd.Answer{Text: "Allow", SelectedOption: "allow", AnsweredBy: questioncmd.UserRef{UserID: "user"}}
	settled, changed, err := p.Questions().MarkQuestionAnswered(ctx, record.QuestionID, answer)
	if err != nil || !changed || !settled.AnswerContinuationPending || !settled.AnswerControlsPending {
		t.Fatalf("answer/marker not atomic: %+v %v", settled, err)
	}
	closeContractProvider(t, p)
	p, err = open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeContractProvider(t, p)
	store := p.Questions()
	ids, err := store.PendingQuestionAnswerIDs(ctx, "", 32)
	if err != nil || len(ids) != 1 || ids[0] != record.QuestionID {
		t.Fatalf("restart lost pending answer: %v %v", ids, err)
	}
	if err := store.MarkQuestionAnswerControlsCleared(ctx, record.QuestionID, questioncmd.DeliveryRef{}); err != nil {
		t.Fatal(err)
	}
	got, _, err := store.GetQuestionByID(ctx, record.QuestionID)
	if err != nil || !got.AnswerControlsPending {
		t.Fatal("cleanup completed before continuation admission")
	}
	if err := store.MarkQuestionAnswerAdmitted(ctx, record.QuestionID); err != nil {
		t.Fatal(err)
	}
	got, _, err = store.GetQuestionByID(ctx, record.QuestionID)
	if err != nil || got.AnswerContinuationPending || !got.AnswerControlsPending || got.AnswerJSON != settled.AnswerJSON {
		t.Fatalf("admission changed answer or lost cleanup: %+v %v", got, err)
	}
	ids, err = store.PendingQuestionAnswerIDs(ctx, "", 32)
	if err != nil || len(ids) != 1 {
		t.Fatal("cleanup recovery was not retained")
	}
	if err := store.MarkQuestionAnswerControlsCleared(ctx, record.QuestionID, questioncmd.DeliveryRef{}); err != nil {
		t.Fatal(err)
	}
	ids, err = store.PendingQuestionAnswerIDs(ctx, "", 32)
	if err != nil || len(ids) != 0 {
		t.Fatalf("completed handoff retained: %v %v", ids, err)
	}
	_, changed, err = store.MarkQuestionAnswered(ctx, record.QuestionID, questioncmd.Answer{Text: "changed"})
	if err != nil || changed {
		t.Fatal("duplicate settlement replaced answer")
	}
	ids, err = store.PendingQuestionAnswerIDs(ctx, "", 32)
	if err != nil || len(ids) != 0 {
		t.Fatal("duplicate settlement reopened admission")
	}
	ref := questioncmd.DeliveryRef{Provider: "telegram", ConversationKey: "1:0", ProviderMessageID: "42"}
	if err := store.BindQuestionDeliveryRef(ctx, record.QuestionID, ref); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkQuestionAnswerControlsCleared(ctx, record.QuestionID, questioncmd.DeliveryRef{}); err != nil {
		t.Fatal(err)
	}
	got, _, err = store.GetQuestionByID(ctx, record.QuestionID)
	if err != nil || got.AnswerContinuationPending || !got.AnswerControlsPending {
		t.Fatal("late binding lost cleanup or reopened continuation")
	}
	if err := store.MarkQuestionAnswerControlsCleared(ctx, record.QuestionID, ref); err != nil {
		t.Fatal(err)
	}
	ids, err = store.PendingQuestionAnswerIDs(ctx, "", 32)
	if err != nil || len(ids) != 0 {
		t.Fatal("matching cleanup did not complete")
	}
	if err := store.BindQuestionDeliveryRef(ctx, record.QuestionID, ref); err != nil {
		t.Fatal(err)
	}
	ids, err = store.PendingQuestionAnswerIDs(ctx, "", 32)
	if err != nil || len(ids) != 0 {
		t.Fatal("identical delivery replay reopened completed cleanup")
	}
}

func checkProvider_SessionStoreUpsert_DoesNotDecodeAddressJSON(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.Sessions()

	record := SessionRecord{
		SessionID:    "tg-9-9",
		UserID:       "tg-900",
		ChannelType:  ChannelTypeTelegram,
		AddressKey:   "9:9",
		AddressJSON:  "{",
		AgentName:    "agent",
		WorkspaceDir: "/tmp/ws",
		BranchName:   "norma/balda/tg-9-9",
		Status:       SessionStatusActive,
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	got, ok, err := store.GetByAddress(ctx, "", ChannelTypeTelegram, "9:9")
	if err != nil {
		t.Fatalf("GetByAddress() error = %v", err)
	}
	if !ok {
		t.Fatal("GetByAddress() found = false, want true")
	}
	if got.AddressJSON != record.AddressJSON {
		t.Fatalf("address_json = %q, want %q", got.AddressJSON, record.AddressJSON)
	}
}

func checkProvider_ScheduledJobStoreRoundTrip(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.ScheduledJobs()
	nextRunAt := time.Now().UTC().Add(5 * time.Minute).Truncate(time.Second)
	const scheduledJobID = "task-1"

	record := ScheduledJobRecord{
		IntegrationID: "target", ReportToIntegrationID: "report",
		JobID:               scheduledJobID,
		SessionID:           "tg-1-2",
		ChannelType:         ChannelTypeTelegram,
		AddressKey:          "1:2",
		AddressJSON:         `{"chat_id":1,"topic_id":2}`,
		ReportToEnabled:     true,
		ReportToSessionID:   "tg-1-0",
		ReportToChannelType: ChannelTypeTelegram,
		ReportToAddressKey:  "1:0",
		ReportToAddressJSON: `{"chat_id":1,"topic_id":0}`,
		Content:             "check deployment",
		ScheduleSpec:        "*/5 * * * *",
		Timezone:            "UTC",
		Status:              ScheduledJobStatusActive,
		MaxRetries:          4,
		KeepSession:         true,
		NextRunAt:           nextRunAt,
	}
	if err := store.Upsert(ctx, record); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	collision := record
	collision.Source = ScheduledJobSourceManaged
	collision.Content = "unexpected overwrite"
	if err := store.Upsert(ctx, collision); !errors.Is(err, ErrScheduledJobSourceConflict) {
		t.Fatalf("Upsert(other source) = %v, want source conflict", err)
	}

	got, ok, err := store.GetByID(ctx, scheduledJobID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if !ok {
		t.Fatal("GetByID() found = false, want true")
	}
	if got.IntegrationID != "target" || got.ReportToIntegrationID != "report" {
		t.Fatalf("lost target/report connections: %q/%q", got.IntegrationID, got.ReportToIntegrationID)
	}
	if got.Content != record.Content {
		t.Fatalf("content = %q, want %q", got.Content, record.Content)
	}
	if got.ScheduleSpec != record.ScheduleSpec {
		t.Fatalf("schedule_spec = %q, want %q", got.ScheduleSpec, record.ScheduleSpec)
	}
	if !got.ReportToEnabled || got.ReportToAddressKey != record.ReportToAddressKey {
		t.Fatalf("report_to fields = %+v, want enabled address %q", got, record.ReportToAddressKey)
	}
	if !got.KeepSession {
		t.Fatal("keep_session = false, want true")
	}
	allTasks, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(allTasks) != 1 || allTasks[0].JobID != scheduledJobID {
		t.Fatalf("List() = %#v, want single %s", allTasks, scheduledJobID)
	}

	dueTasks, err := store.ListDue(ctx, nextRunAt.Add(time.Second), 10)
	if err != nil {
		t.Fatalf("ListDue() error = %v", err)
	}
	if len(dueTasks) != 1 || dueTasks[0].JobID != scheduledJobID {
		t.Fatalf("ListDue() = %#v, want single %s", dueTasks, scheduledJobID)
	}
	updated, err := store.UpdateRuntime(ctx, ScheduledJobRuntimeUpdate{
		JobID: scheduledJobID, DefinitionVersion: got.DefinitionVersion,
		ExpectedNextRunAt: got.NextRunAt, ExpectedLastDispatchKey: got.LastDispatchKey,
		Status: ScheduledJobStatusActive, NextRunAt: nextRunAt.Add(5 * time.Minute),
		LastDispatchKey: "task-1@slot", LastRunAt: nextRunAt,
	})
	if err != nil || !updated {
		t.Fatalf("UpdateRuntime() = %v, %v, want true, nil", updated, err)
	}
	got, ok, err = store.GetByID(ctx, scheduledJobID)
	if err != nil || !ok || got.LastDispatchKey != "task-1@slot" ||
		!got.NextRunAt.Equal(nextRunAt.Add(5*time.Minute)) {
		t.Fatalf("GetByID(after runtime update) = %+v, %v, %v", got, ok, err)
	}

	if err := store.Delete(ctx, scheduledJobID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	_, ok, err = store.GetByID(ctx, scheduledJobID)
	if err != nil {
		t.Fatalf("GetByID(after delete) error = %v", err)
	}
	if ok {
		t.Fatal("GetByID(after delete) found = true, want false")
	}
}

func checkProvider_ScheduleRunStoreRoundTrip(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	run := ScheduleRunRecord{
		RunID: "run-1", ScheduleID: "daily-review", Trigger: ScheduleRunTriggerManual,
		TriggerKey: "manual:request-1", DefinitionVersion: 1,
		RequestedAt:   time.Date(2026, 10, 7, 9, 30, 0, 0, time.UTC),
		DispatchState: ScheduleRunPending, PayloadJSON: `{"content":"review"}`,
	}
	created, err := provider.ScheduleRuns().Create(t.Context(), run)
	if err != nil || !created {
		t.Fatalf("Create() = %v, %v, want true, nil", created, err)
	}
	got, found, err := provider.ScheduleRuns().GetByTriggerKey(t.Context(), run.ScheduleID, run.TriggerKey)
	if err != nil || !found || got.RunID != run.RunID || got.Version != 1 {
		t.Fatalf("GetByTriggerKey() = %+v, %v, %v", got, found, err)
	}
	got.DispatchState = ScheduleRunDispatched
	got.ExecutionJobID = "execution-1"
	updated, err := provider.ScheduleRuns().Update(t.Context(), got, got.Version)
	if err != nil || !updated {
		t.Fatalf("Update() = %v, %v, want true, nil", updated, err)
	}
	got, found, err = provider.ScheduleRuns().GetByID(t.Context(), run.RunID)
	if err != nil || !found || got.Version != 2 || got.ExecutionJobID != "execution-1" {
		t.Fatalf("GetByID() = %+v, %v, %v", got, found, err)
	}
	history, err := provider.ScheduleRuns().ListBySchedule(t.Context(), run.ScheduleID, time.Time{}, "", 50)
	if err != nil || len(history) != 1 || history[0].RunID != run.RunID {
		t.Fatalf("ListBySchedule() = %+v, %v", history, err)
	}
}

func checkProvider_OffsetPersistsAcrossReopen(t *testing.T, open contractOpener) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	ctx := context.Background()

	providerA, err := open(ctx, dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteProvider(A) error = %v", err)
	}
	if err := providerA.PollingOffsetStore().Save(ctx, 99); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	closeContractProvider(t, providerA)

	providerB, err := open(ctx, dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteProvider(B) error = %v", err)
	}
	defer closeContractProvider(t, providerB)

	offset, err := providerB.PollingOffsetStore().Load(ctx)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if offset != 99 {
		t.Fatalf("offset = %d, want 99", offset)
	}
}

func checkProvider_RuntimeSessionPersistsAcrossReopen(t *testing.T, open contractOpener) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	ctx := context.Background()

	providerA, err := open(ctx, dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteProvider(A) error = %v", err)
	}
	svcA := providerA.RuntimeSessions()
	created, err := svcA.Create(ctx, &adksession.CreateRequest{
		AppName:   "norma-balda",
		UserID:    "tg-101",
		SessionID: "tg-1-2",
		State: map[string]any{
			"cwd":        "/workspace",
			"app:shared": "app-value",
			"user:name":  "owner",
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	event := adksession.NewEvent(context.Background(), "invocation-1")
	event.Author = "user"
	event.IsolationScope = "scope-1"
	event.Routes = []string{"start", "worker", "done"}
	event.RequestedInput = &adksession.RequestInput{InterruptID: "approve-1", Message: "Approve?"}
	event.Output = map[string]any{"result": "ok"}
	event.NodeInfo = &adksession.NodeInfo{
		Path:            "goal/worker",
		MessageAsOutput: true,
		OutputFor:       []string{"goal"},
	}
	event.Actions.StateDelta = map[string]any{
		"cwd":       "/workspace/session",
		"temp:skip": "drop",
	}
	if err := svcA.AppendEvent(ctx, created.Session, event); err != nil {
		t.Fatalf("AppendEvent() error = %v", err)
	}
	closeContractProvider(t, providerA)

	providerB, err := open(ctx, dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteProvider(B) error = %v", err)
	}
	defer closeContractProvider(t, providerB)

	got, err := providerB.RuntimeSessions().Get(ctx, &adksession.GetRequest{
		AppName:   "norma-balda",
		UserID:    "tg-101",
		SessionID: "tg-1-2",
	})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Session.Events().Len() != 1 {
		t.Fatalf("events len = %d, want 1", got.Session.Events().Len())
	}
	gotEvent := got.Session.Events().At(0)
	if gotEvent.IsolationScope != "scope-1" {
		t.Fatalf("event IsolationScope = %q, want scope-1", gotEvent.IsolationScope)
	}
	if len(gotEvent.Routes) != 3 || gotEvent.Routes[1] != "worker" {
		t.Fatalf("event Routes = %#v, want start/worker/done", gotEvent.Routes)
	}
	if gotEvent.RequestedInput == nil || gotEvent.RequestedInput.InterruptID != "approve-1" {
		t.Fatalf("event RequestedInput = %#v, want approve-1", gotEvent.RequestedInput)
	}
	output, ok := gotEvent.Output.(map[string]any)
	if !ok || output["result"] != "ok" {
		t.Fatalf("event Output = %#v, want result ok", gotEvent.Output)
	}
	if gotEvent.NodeInfo == nil || gotEvent.NodeInfo.Path != "goal/worker" || !gotEvent.NodeInfo.MessageAsOutput {
		t.Fatalf("event NodeInfo = %#v, want goal/worker message output", gotEvent.NodeInfo)
	}
	if len(gotEvent.NodeInfo.OutputFor) != 1 || gotEvent.NodeInfo.OutputFor[0] != "goal" {
		t.Fatalf("event NodeInfo.OutputFor = %#v, want [goal]", gotEvent.NodeInfo.OutputFor)
	}
	if value, err := got.Session.State().Get("cwd"); err != nil || value != "/workspace/session" {
		t.Fatalf("state cwd = %v, err = %v, want /workspace/session", value, err)
	}
	if value, err := got.Session.State().Get("app:shared"); err != nil || value != "app-value" {
		t.Fatalf("state app:shared = %v, err = %v, want app-value", value, err)
	}
	if _, err := got.Session.State().Get("temp:skip"); err == nil {
		t.Fatal("temp state key persisted, want missing key")
	}
}

func checkJobStore_JobLifecycle(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.Jobs()

	created, err := store.CreateJob(ctx, JobRecord{
		ID:            "task-1",
		SessionID:     "session-1",
		Title:         "Goal: test",
		Objective:     "test",
		Status:        JobStatusCreated,
		AssignedActor: "agent:executor",
		CreatedBy:     "tg-101",
	})
	if err != nil {
		t.Fatalf("CreateJob() error = %v", err)
	}
	if !created {
		t.Fatal("CreateJob() created = false, want true")
	}
	created, err = store.CreateJob(ctx, JobRecord{
		ID:        "task-1",
		Objective: "duplicate",
	})
	if err != nil {
		t.Fatalf("CreateJob(duplicate) error = %v", err)
	}
	if created {
		t.Fatal("CreateJob(duplicate) created = true, want false")
	}

	if err := store.UpdateJobStatus(ctx, "task-1", JobStatusWaitingForAgent, "waiting"); err != nil {
		t.Fatalf("UpdateJobStatus(waiting) error = %v", err)
	}
	if err := store.AppendJobEvent(ctx, JobEventRecord{
		ID:        "event-1",
		JobID:     "task-1",
		EventType: "agent.started",
		Actor:     "task.actor",
		Payload:   `{"role":"executor"}`,
	}); err != nil {
		t.Fatalf("AppendJobEvent() error = %v", err)
	}

	active, err := store.ListActiveJobsBySession(ctx, "session-1")
	if err != nil {
		t.Fatalf("ListActiveJobsBySession() error = %v", err)
	}
	if len(active) != 1 || active[0].ID != "task-1" {
		t.Fatalf("active tasks = %+v, want task-1", active)
	}

	if err := store.SetJobResult(ctx, "task-1", `{"ok":true}`, JobStatusCompleted, ""); err != nil {
		t.Fatalf("SetJobResult() error = %v", err)
	}
	got, ok, err := store.GetJob(ctx, "task-1")
	if err != nil {
		t.Fatalf("GetJob() error = %v", err)
	}
	if !ok || got.Status != JobStatusCompleted || got.Result == "" || got.StartedAt.IsZero() || got.CompletedAt.IsZero() {
		t.Fatalf("job = %+v, found=%v, want completed with result/timestamps", got, ok)
	}

	active, err = store.ListActiveJobsBySession(ctx, "session-1")
	if err != nil {
		t.Fatalf("ListActiveJobsBySession(after complete) error = %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("active tasks after complete = %+v, want none", active)
	}
	events, err := store.ListJobEvents(ctx, "task-1")
	if err != nil {
		t.Fatalf("ListJobEvents() error = %v", err)
	}
	if len(events) != 1 || events[0].EventType != "agent.started" {
		t.Fatalf("events = %+v, want agent.started", events)
	}
}

func checkJobStore_JobStatusTransitionsAreGuarded(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.Jobs()

	_, err := store.CreateJob(ctx, JobRecord{
		ID:        "task-guarded",
		SessionID: "session-1",
		Objective: "guard transitions",
		Status:    JobStatusRunning,
	})
	if err != nil {
		t.Fatalf("CreateJob() error = %v", err)
	}
	if err := store.UpdateJobStatus(ctx, "task-guarded", JobStatusCompleted, "done"); err != nil {
		t.Fatalf("UpdateJobStatus(completed) error = %v", err)
	}

	err = store.UpdateJobStatus(ctx, "task-guarded", JobStatusRunning, "reopen")
	if err == nil || !strings.Contains(err.Error(), "invalid runtime job transition") {
		t.Fatalf("UpdateJobStatus(reopen) error = %v, want invalid transition", err)
	}
	got, ok, err := store.GetJob(ctx, "task-guarded")
	if err != nil {
		t.Fatalf("GetJob() error = %v", err)
	}
	if !ok || got.Status != JobStatusCompleted {
		t.Fatalf("job = %+v found=%v, want status completed", got, ok)
	}

	if err := store.UpdateJobStatus(ctx, "task-guarded", JobStatusCompleted, "idempotent"); err != nil {
		t.Fatalf("UpdateJobStatus(idempotent terminal) error = %v", err)
	}
}

func checkJobStore_JobMutationAndEventOutboxAreAtomic(t *testing.T, open contractOpener) {
	t.Parallel()

	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)
	ctx := context.Background()
	store := provider.Jobs()

	created, err := store.CreateJobWithEvent(ctx, JobRecord{
		ID:        "job-outbox-1",
		SessionID: "session-1",
		Objective: "publish durable event",
		Status:    JobStatusCreated,
	}, JobEventOutboxRecord{
		ID:       "event-outbox-1",
		JobID:    "job-outbox-1",
		Subject:  "BALDA_EVENTS.job.created",
		Envelope: `{"id":"event-outbox-1"}`,
	})
	if err != nil {
		t.Fatalf("CreateJobWithEvent() error = %v", err)
	}
	if !created {
		t.Fatal("CreateJobWithEvent() created = false, want true")
	}
	pending, err := store.ListPendingJobEvents(ctx, 10)
	if err != nil {
		t.Fatalf("ListPendingJobEvents() error = %v", err)
	}
	if len(pending) != 1 || pending[0].ID != "event-outbox-1" {
		t.Fatalf("pending events = %+v, want event-outbox-1", pending)
	}
	if err := store.EnqueueJobEvent(ctx, pending[0]); err != nil {
		t.Fatalf("EnqueueJobEvent(duplicate) error = %v", err)
	}
	pending, err = store.ListPendingJobEvents(ctx, 10)
	if err != nil {
		t.Fatalf("ListPendingJobEvents(after duplicate) error = %v", err)
	}
	if len(pending) != 1 || pending[0].ID != "event-outbox-1" {
		t.Fatalf("pending events after duplicate = %+v, want one event-outbox-1", pending)
	}
	const concurrentRetries = 8
	errs := make(chan error, concurrentRetries)
	var retryGroup sync.WaitGroup
	for range concurrentRetries {
		retryGroup.Add(1)
		go func() {
			defer retryGroup.Done()
			errs <- store.EnqueueJobEvent(ctx, pending[0])
		}()
	}
	retryGroup.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("EnqueueJobEvent(concurrent duplicate) error = %v", err)
		}
	}
	pending, err = store.ListPendingJobEvents(ctx, 10)
	if err != nil {
		t.Fatalf("ListPendingJobEvents(after concurrent duplicates) error = %v", err)
	}
	if len(pending) != 1 || pending[0].ID != "event-outbox-1" {
		t.Fatalf("pending events after concurrent duplicates = %+v, want one event-outbox-1", pending)
	}

	invalidEvent := JobEventOutboxRecord{
		ID:       "event-outbox-invalid",
		JobID:    "job-outbox-1",
		Envelope: `{"id":"event-outbox-invalid"}`,
	}
	if err := store.UpdateJobStatusWithEvent(ctx, "job-outbox-1", JobStatusRunning, "", invalidEvent); err == nil {
		t.Fatal("UpdateJobStatusWithEvent(invalid event) error = nil, want validation error")
	}
	job, ok, err := store.GetJob(ctx, "job-outbox-1")
	if err != nil || !ok {
		t.Fatalf("GetJob() = %+v found=%v err=%v", job, ok, err)
	}
	if job.Status != JobStatusCreated {
		t.Fatalf("job status after rejected atomic mutation = %q, want %q", job.Status, JobStatusCreated)
	}

	if err := store.MarkJobEventPublishFailed(ctx, "event-outbox-1", "stream unavailable"); err != nil {
		t.Fatalf("MarkJobEventPublishFailed() error = %v", err)
	}
	pending, err = store.ListPendingJobEvents(ctx, 10)
	if err != nil {
		t.Fatalf("ListPendingJobEvents(after failure) error = %v", err)
	}
	if len(pending) != 1 || pending[0].Attempts != 1 || pending[0].LastError != "stream unavailable" {
		t.Fatalf("pending event after failure = %+v, want attempts=1 with error", pending)
	}
	if err := store.MarkJobEventPublished(ctx, "event-outbox-1"); err != nil {
		t.Fatalf("MarkJobEventPublished() error = %v", err)
	}
	pending, err = store.ListPendingJobEvents(ctx, 10)
	if err != nil {
		t.Fatalf("ListPendingJobEvents(after publish) error = %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending events after publish = %+v, want none", pending)
	}
}

func checkJobStore_SetJobResultTransitionGuarded(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.Jobs()

	_, err := store.CreateJob(ctx, JobRecord{
		ID:        "task-canceled",
		SessionID: "session-1",
		Objective: "canceled",
		Status:    JobStatusCanceled,
	})
	if err != nil {
		t.Fatalf("CreateJob() error = %v", err)
	}

	err = store.SetJobResult(ctx, "task-canceled", `{"ok":true}`, JobStatusCompleted, "should fail")
	if err == nil || !strings.Contains(err.Error(), "invalid runtime job transition") {
		t.Fatalf("SetJobResult() error = %v, want invalid transition", err)
	}
	got, ok, err := store.GetJob(ctx, "task-canceled")
	if err != nil {
		t.Fatalf("GetJob() error = %v", err)
	}
	if !ok || got.Status != JobStatusCanceled {
		t.Fatalf("job = %+v found=%v, want status canceled", got, ok)
	}
}

func checkJobStore_DeliveryOutboxLifecycle(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.Jobs()
	publishedAt := time.Date(2026, 1, 1, 1, 2, 3, 456000000, time.UTC)
	if _, sent, err := store.SentFinalDelivery(ctx, "task-1"); err != nil || sent {
		t.Fatalf("initial final delivery = sent %v, err %v", sent, err)
	}

	record, created, err := store.ReserveDelivery(ctx, DeliveryRecord{
		ID:          "delivery-1",
		DeliveryKey: "task-1:delivery:started",
		JobID:       "task-1",
		SessionID:   "session-1",
		Channel:     "telegram",
		AddressKey:  "9001:1",
		Kind:        "delivery",
		Payload:     `{"text":"hello"}`,
		PayloadHash: "hash-1",
	})
	if err != nil {
		t.Fatalf("ReserveDelivery() error = %v", err)
	}
	if !created || record.Status != DeliveryStatusPending {
		t.Fatalf("ReserveDelivery() = %+v created=%v, want pending created", record, created)
	}

	again, created, err := store.ReserveDelivery(ctx, DeliveryRecord{
		ID:          "delivery-duplicate",
		DeliveryKey: "task-1:delivery:started",
		JobID:       "task-1",
		SessionID:   "session-1",
		Channel:     "telegram",
		AddressKey:  "9001:1",
		Kind:        "delivery",
		Payload:     `{"text":"hello"}`,
		PayloadHash: "hash-1",
	})
	if err != nil {
		t.Fatalf("ReserveDelivery(duplicate) error = %v", err)
	}
	if created || again.ID != "delivery-1" {
		t.Fatalf("ReserveDelivery(duplicate) = %+v created=%v, want existing", again, created)
	}

	if err := store.MarkDeliverySent(ctx, record.DeliveryKey, deliverycmd.Result{ProviderMessageID: "tg-42", ProviderCreatedAt: publishedAt}); err != nil {
		t.Fatalf("MarkDeliverySent() error = %v", err)
	}
	sent, created, err := store.ReserveDelivery(ctx, DeliveryRecord{
		ID:          "delivery-after-sent",
		DeliveryKey: record.DeliveryKey,
		JobID:       "task-1",
		SessionID:   "session-1",
		Channel:     "telegram",
		AddressKey:  "9001:1",
		Kind:        "delivery",
		Payload:     `{"text":"hello"}`,
		PayloadHash: "hash-1",
	})
	if err != nil {
		t.Fatalf("ReserveDelivery(after sent) error = %v", err)
	}
	if !sent.ProviderCreatedAt.Equal(publishedAt) {
		t.Fatalf("outbox publication timestamp=%v, want %v", sent.ProviderCreatedAt, publishedAt)
	}
	if created || sent.Status != DeliveryStatusSent || sent.ProviderMessageID != "tg-42" || sent.SentAt.IsZero() {
		t.Fatalf("ReserveDelivery(after sent) = %+v created=%v, want sent existing", sent, created)
	}

	if err := store.MarkDeliveryFailed(ctx, record.DeliveryKey, "provider timeout"); err != nil {
		t.Fatalf("MarkDeliveryFailed() error = %v", err)
	}
	if delivery, created, err := store.ReserveDelivery(ctx, record); err != nil {
		t.Fatalf("ReserveDelivery(after failed) error = %v", err)
	} else if created || delivery.Status != DeliveryStatusFailed || delivery.Error != "provider timeout" {
		t.Fatalf("ReserveDelivery(after failed) = %+v created=%v, want failed existing", delivery, created)
	}
	final, _, err := store.ReserveDelivery(ctx, DeliveryRecord{
		ID: "final-delivery", DeliveryKey: "task-1:delivery:final", JobID: "task-1", SessionID: "session-1",
		Channel: "mattermost", AddressKey: "channel:thread", Kind: "delivery", Payload: `{"mode":"agent_reply"}`, PayloadHash: "hash-final",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, sent, err := store.SentFinalDelivery(ctx, "task-1"); err != nil || sent {
		t.Fatalf("pending final delivery = sent %v, err %v", sent, err)
	}
	if err := store.MarkDeliverySent(ctx, final.DeliveryKey, deliverycmd.Result{ProviderMessageID: "mm-post-1"}); err != nil {
		t.Fatal(err)
	}
	if id, sent, err := store.SentFinalDelivery(ctx, "task-1"); err != nil || !sent || id != "mm-post-1" {
		t.Fatalf("sent final delivery = id %q, sent %v, err %v", id, sent, err)
	}
}

func checkJobStore_AgentStepLifecycle(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)

	ctx := context.Background()
	store := provider.Jobs()

	record, created, err := store.ReserveAgentStep(ctx, AgentStepRecord{
		ID:          "step-1",
		StepKey:     "task-1:agent:executor:executor:1",
		JobID:       "task-1",
		AgentName:   "executor",
		Role:        "executor",
		Iteration:   1,
		PayloadHash: "hash-1",
	})
	if err != nil {
		t.Fatalf("ReserveAgentStep() error = %v", err)
	}
	if !created || record.Status != AgentStepStatusRunning {
		t.Fatalf("ReserveAgentStep() = %+v created=%v, want running created", record, created)
	}

	again, created, err := store.ReserveAgentStep(ctx, AgentStepRecord{
		ID:          "step-duplicate",
		StepKey:     record.StepKey,
		JobID:       "task-1",
		AgentName:   "executor",
		Role:        "executor",
		Iteration:   1,
		PayloadHash: "hash-1",
	})
	if err != nil {
		t.Fatalf("ReserveAgentStep(duplicate) error = %v", err)
	}
	if created || again.ID != "step-1" || again.Status != AgentStepStatusRunning {
		t.Fatalf("ReserveAgentStep(duplicate) = %+v created=%v, want existing running", again, created)
	}

	if err := store.CompleteAgentStep(ctx, record.StepKey, `{"kind":"agent_result"}`); err != nil {
		t.Fatalf("CompleteAgentStep() error = %v", err)
	}
	completed, created, err := store.ReserveAgentStep(ctx, AgentStepRecord{
		ID:          "step-after-complete",
		StepKey:     record.StepKey,
		JobID:       "task-1",
		AgentName:   "executor",
		Role:        "executor",
		Iteration:   1,
		PayloadHash: "hash-1",
	})
	if err != nil {
		t.Fatalf("ReserveAgentStep(after complete) error = %v", err)
	}
	if created || completed.Status != AgentStepStatusSucceeded || completed.Result == "" || completed.CompletedAt.IsZero() {
		t.Fatalf("ReserveAgentStep(after complete) = %+v created=%v, want stored succeeded result", completed, created)
	}
}

func checkPluginStoreActivationSurvivesRestart(t *testing.T, open contractOpener) {
	t.Parallel()
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "state.db")
	provider, err := open(ctx, databasePath)
	if err != nil {
		t.Fatal(err)
	}
	store := provider.Plugins()
	now := time.Date(2026, 9, 13, 5, 0, 0, 123, time.UTC)
	revision := PluginRevisionRecord{PluginID: "demo", RevisionID: "rev-1", Version: "1.0.0", RelativeRoot: "plugin-revisions/demo/rev-1", CapabilityJSON: `{"skills":1}`, CreatedAt: now}
	if err := store.PutPluginRevision(ctx, revision); err != nil {
		t.Fatal(err)
	}
	intent := PluginActivationIntent{IntentID: "intent-1", PluginID: "demo", ToRevisionID: "rev-1", Operation: "install", State: PluginActivationIntentPending, CreatedAt: now, UpdatedAt: now}
	install := PluginInstallRecord{PluginID: "demo", OriginMarketplace: "market", OriginSource: "https://example.com/repo.git", OriginPath: "plugins/demo", ActiveRevisionID: "rev-1", Enabled: true, Version: "1.0.0", CapabilityJSON: `{"skills":1}`, DataRelativePath: "plugin-data/demo", UpdatedAt: now}
	if err := store.ActivatePlugin(ctx, intent, install); err != nil {
		t.Fatal(err)
	}
	if err := provider.Close(); err != nil {
		t.Fatal(err)
	}

	provider, err = open(ctx, databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()
	stored, found, err := provider.Plugins().GetPluginInstall(ctx, "demo")
	if err != nil || !found {
		t.Fatalf("GetPluginInstall() = (%#v, %t, %v)", stored, found, err)
	}
	if stored != install {
		t.Fatalf("install = %#v, want %#v", stored, install)
	}
	incomplete, err := provider.Plugins().ListIncompletePluginActivations(ctx)
	if err != nil || len(incomplete) != 1 || incomplete[0].IntentID != "intent-1" {
		t.Fatalf("incomplete = %#v, err = %v", incomplete, err)
	}
	if err := provider.Plugins().CompletePluginActivation(ctx, "intent-1", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	incomplete, err = provider.Plugins().ListIncompletePluginActivations(ctx)
	if err != nil || len(incomplete) != 0 {
		t.Fatalf("incomplete after complete = %#v, err = %v", incomplete, err)
	}
}

func checkPluginStoreActivationIsAtomicAndOriginLocked(t *testing.T, open contractOpener) {
	t.Parallel()
	ctx := context.Background()
	provider, err := open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()
	store := provider.Plugins()
	now := time.Now().UTC()
	base := PluginInstallRecord{PluginID: "demo", OriginMarketplace: "market", OriginSource: "source", OriginPath: "plugins/demo", ActiveRevisionID: "missing", Enabled: true, CapabilityJSON: `{}`, DataRelativePath: "plugin-data/demo", UpdatedAt: now}
	intent := PluginActivationIntent{IntentID: "missing", PluginID: "demo", ToRevisionID: "missing", Operation: "install", State: PluginActivationIntentPending, CreatedAt: now, UpdatedAt: now}
	if err := store.ActivatePlugin(ctx, intent, base); err == nil {
		t.Fatal("ActivatePlugin() missing revision error = nil")
	}
	if pending, err := store.ListIncompletePluginActivations(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("pending = %#v, err = %v", pending, err)
	}

	for _, revisionID := range []string{firstPluginRevision, secondPluginRevision} {
		if err := store.PutPluginRevision(ctx, PluginRevisionRecord{PluginID: "demo", RevisionID: revisionID, RelativeRoot: "plugin-revisions/demo/" + revisionID, CapabilityJSON: `{}`, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	base.ActiveRevisionID = firstPluginRevision
	intent.IntentID = "install"
	intent.ToRevisionID = firstPluginRevision
	if err := store.ActivatePlugin(ctx, intent, base); err != nil {
		t.Fatal(err)
	}
	changed := base
	changed.OriginSource = "other"
	changed.ActiveRevisionID = secondPluginRevision
	upgrade := PluginActivationIntent{IntentID: "upgrade", PluginID: "demo", FromRevisionID: firstPluginRevision, ToRevisionID: secondPluginRevision, Operation: "upgrade", State: PluginActivationIntentPending, CreatedAt: now, UpdatedAt: now}
	if err := store.ActivatePlugin(ctx, upgrade, changed); err == nil {
		t.Fatal("ActivatePlugin() origin change error = nil")
	}
	changed = base
	changed.ActiveRevisionID = "rev-2"
	changed.DataRelativePath = "other-data/demo"
	upgrade.IntentID = "move-data"
	if err := store.ActivatePlugin(ctx, upgrade, changed); err == nil {
		t.Fatal("ActivatePlugin() data path change error = nil")
	}
	stored, _, err := store.GetPluginInstall(ctx, "demo")
	if err != nil || stored.ActiveRevisionID != firstPluginRevision {
		t.Fatalf("stored = %#v, err = %v", stored, err)
	}
	validInstall := base
	validInstall.ActiveRevisionID = secondPluginRevision
	validUpgrade := upgrade
	validUpgrade.IntentID = "upgrade-ok"
	var wait sync.WaitGroup
	wait.Add(2)
	var activationErr, purgeErr error
	go func() { defer wait.Done(); activationErr = store.ActivatePlugin(ctx, validUpgrade, validInstall) }()
	go func() { defer wait.Done(); purgeErr = store.PurgePluginRevision(ctx, "demo", firstPluginRevision) }()
	wait.Wait()
	if activationErr != nil || purgeErr == nil {
		t.Fatalf("concurrent activation error = %v, purge error = %v", activationErr, purgeErr)
	}
	if _, found, err := store.GetPluginRevision(ctx, "demo", firstPluginRevision); err != nil || !found {
		t.Fatalf("referenced old revision found = %t, err = %v", found, err)
	}
}

func checkPluginStoreRetainsAndSafelyPurgesRevisions(t *testing.T, open contractOpener) {
	t.Parallel()
	ctx := context.Background()
	provider, err := open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()
	store := provider.Plugins()
	now := time.Now().UTC()
	for _, id := range []string{"active", "old"} {
		if err := store.PutPluginRevision(ctx, PluginRevisionRecord{PluginID: "demo", RevisionID: id, RelativeRoot: "revisions/" + id, CapabilityJSON: `{}`, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	install := PluginInstallRecord{PluginID: "demo", OriginSource: "source", OriginPath: "demo", ActiveRevisionID: "active", Enabled: true, CapabilityJSON: `{}`, DataRelativePath: "data/demo", UpdatedAt: now}
	intent := PluginActivationIntent{IntentID: "install", PluginID: "demo", ToRevisionID: "active", Operation: "install", State: PluginActivationIntentPending, CreatedAt: now, UpdatedAt: now}
	if err := store.ActivatePlugin(ctx, intent, install); err != nil {
		t.Fatal(err)
	}
	if can, err := store.CanPurgePluginRevision(ctx, "demo", "active"); err != nil || can {
		t.Fatalf("active can purge = %t, err = %v", can, err)
	}
	if err := store.RetirePluginRevision(ctx, "demo", "old", now); err != nil {
		t.Fatal(err)
	}
	if can, err := store.CanPurgePluginRevision(ctx, "demo", "old"); err != nil || !can {
		t.Fatalf("old can purge = %t, err = %v", can, err)
	}
	if err := store.PurgePluginRevision(ctx, "demo", "old"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.GetPluginRevision(ctx, "demo", "old"); err != nil || found {
		t.Fatalf("old found = %t, err = %v", found, err)
	}
}

func checkPluginStoreRejectsConflictingRevisionAndTraversal(t *testing.T, open contractOpener) {
	t.Parallel()
	ctx := context.Background()
	provider, err := open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()
	now := time.Now().UTC()
	record := PluginRevisionRecord{PluginID: "demo", RevisionID: "rev", RelativeRoot: "revisions/demo/rev", CapabilityJSON: `{}`, CreatedAt: now}
	if err := provider.Plugins().PutPluginRevision(ctx, record); err != nil {
		t.Fatal(err)
	}
	conflict := record
	conflict.CapabilityJSON = `{"skills":1}`
	if err := provider.Plugins().PutPluginRevision(ctx, conflict); err == nil {
		t.Fatal("conflicting immutable revision error = nil")
	}
	record.RevisionID = "escape"
	record.RelativeRoot = "../outside"
	if err := provider.Plugins().PutPluginRevision(ctx, record); err == nil {
		t.Fatal("traversing revision root error = nil")
	}
}

func checkSessionMemoryIngressOutboxPersistsFIFOClaimsAcrossRestart(t *testing.T, open contractOpener) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	provider, err := open(ctx, dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	store := provider.SessionMemoryIngressOutbox()
	now := time.Date(2026, time.August, 5, 12, 0, 0, 0, time.UTC)
	first := testIngressRecord(t, "turn-1", now)
	second := testIngressRecord(t, "turn-2", now.Add(time.Second))
	storedFirst, created, err := store.EnqueueSessionMemoryIngress(ctx, first)
	if err != nil || !created || storedFirst.ScopeSequence != 1 {
		t.Fatalf("first EnqueueSessionMemoryIngress() = %#v, created %t, error %v", storedFirst, created, err)
	}
	storedSecond, created, err := store.EnqueueSessionMemoryIngress(ctx, second)
	if err != nil || !created || storedSecond.ScopeSequence != 2 {
		t.Fatalf("second EnqueueSessionMemoryIngress() = %#v, created %t, error %v", storedSecond, created, err)
	}
	replay, created, err := store.EnqueueSessionMemoryIngress(ctx, first)
	if err != nil || created || replay.ScopeSequence != 1 {
		t.Fatalf("replay EnqueueSessionMemoryIngress() = %#v, created %t, error %v", replay, created, err)
	}
	leaseUntil := now.Add(time.Minute)
	claimed, err := store.ClaimSessionMemoryIngress(ctx, "worker-1", now, leaseUntil, 10)
	if err != nil || len(claimed) != 1 || claimed[0].ExportID() != first.ExportID() || claimed[0].Attempts != 1 {
		t.Fatalf("first ClaimSessionMemoryIngress() = %#v, error %v", claimed, err)
	}
	if err := store.MarkSessionMemoryIngressPublished(ctx, first.ExportID(), "worker-1", now); err != nil {
		t.Fatalf("MarkSessionMemoryIngressPublished() error = %v", err)
	}
	if err := provider.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	provider, err = open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	claimed, err = provider.SessionMemoryIngressOutbox().ClaimSessionMemoryIngress(ctx, "worker-2", now.Add(time.Second), now.Add(2*time.Minute), 10)
	if err != nil || len(claimed) != 1 || claimed[0].ExportID() != second.ExportID() || claimed[0].ScopeSequence != 2 {
		t.Fatalf("reopened ClaimSessionMemoryIngress() = %#v, error %v", claimed, err)
	}
}

func checkSessionMemoryIngressOutboxReplaysTypedToolEvidenceWithoutDuplication(t *testing.T, open contractOpener) {
	ctx := context.Background()
	provider, err := open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	completedAt := time.Date(2026, time.August, 6, 12, 0, 0, 0, time.UTC)
	turn, err := sessionmemory.NewTerminalTurnWithTools(
		sessionmemory.Scope{Key: "telegram:ingress-tools:0", Kind: sessionmemory.ScopeKindPersonal},
		sessionmemory.SessionRef{SessionID: "session-tools", AgentSessionID: "agent-tools"},
		"turn-tools", completedAt, "question", "answer",
		[]sessionmemory.Message{{ToolName: "calendar.lookup", ToolCallID: "call-1", Text: "2026-08-06"}},
		sessionmemory.TurnTerminalStatusSuccess,
	)
	if err != nil {
		t.Fatalf("NewTerminalTurnWithTools() error = %v", err)
	}
	export, err := sessionmemorycmd.NewTurn(turn)
	if err != nil {
		t.Fatalf("NewTurn() error = %v", err)
	}
	record, err := sessionmemorycmd.NewIngressRecord(export, completedAt)
	if err != nil {
		t.Fatalf("NewIngressRecord() error = %v", err)
	}
	store := provider.SessionMemoryIngressOutbox()
	stored, created, err := store.EnqueueSessionMemoryIngress(ctx, record)
	if err != nil || !created {
		t.Fatalf("first EnqueueSessionMemoryIngress() = %#v, created %t, error %v", stored, created, err)
	}
	replay, created, err := store.EnqueueSessionMemoryIngress(ctx, record)
	if err != nil || created || replay.ScopeSequence != stored.ScopeSequence || replay.Export.Turn == nil || len(replay.Export.Turn.Messages) != 3 {
		t.Fatalf("replay EnqueueSessionMemoryIngress() = %#v, created %t, error %v", replay, created, err)
	}
	tool := replay.Export.Turn.Messages[2]
	if tool.Role != sessionmemory.MessageRoleTool || tool.MessageID != sessionmemory.TurnToolMessageID(turn.ExportID, "calendar.lookup", "call-1") || tool.Text != "2026-08-06" {
		t.Fatalf("replayed tool evidence = %#v", tool)
	}
}

func checkSessionMemoryIngressOutboxRecoversExpiredLeaseAndRejectsForeignSettlement(t *testing.T, open contractOpener) {
	ctx := context.Background()
	provider, err := open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	store := provider.SessionMemoryIngressOutbox()
	now := time.Date(2026, time.August, 5, 12, 0, 0, 0, time.UTC)
	record := testIngressRecord(t, "turn-1", now)
	stored, _, err := store.EnqueueSessionMemoryIngress(ctx, record)
	if err != nil {
		t.Fatalf("EnqueueSessionMemoryIngress() error = %v", err)
	}
	if _, err := store.ClaimSessionMemoryIngress(ctx, "worker-1", now, now.Add(time.Minute), 1); err != nil {
		t.Fatalf("ClaimSessionMemoryIngress() error = %v", err)
	}
	if err := store.MarkSessionMemoryIngressPublished(ctx, stored.ExportID(), "worker-2", now); err == nil {
		t.Fatal("foreign worker settled ingress lease")
	}
	claimed, err := store.ClaimSessionMemoryIngress(ctx, "worker-2", now.Add(time.Minute+time.Second), now.Add(2*time.Minute), 1)
	if err != nil || len(claimed) != 1 || claimed[0].Attempts != 2 || claimed[0].LeaseOwner != "worker-2" {
		t.Fatalf("recovered ClaimSessionMemoryIngress() = %#v, error %v", claimed, err)
	}
	releasedAt := now.Add(time.Minute + 2*time.Second)
	retryAt := releasedAt.Add(10 * time.Second)
	if err := store.ReleaseSessionMemoryIngress(ctx, stored.ExportID(), "worker-2", "temporary", false, &retryAt, releasedAt); err != nil {
		t.Fatalf("ReleaseSessionMemoryIngress() error = %v", err)
	}
	claimed, err = store.ClaimSessionMemoryIngress(ctx, "worker-3", retryAt.Add(-time.Nanosecond), retryAt.Add(time.Minute), 1)
	if err != nil || len(claimed) != 0 {
		t.Fatalf("early ClaimSessionMemoryIngress() = %#v, error %v", claimed, err)
	}
	claimed, err = store.ClaimSessionMemoryIngress(ctx, "worker-3", retryAt, retryAt.Add(time.Minute), 1)
	if err != nil || len(claimed) != 1 || claimed[0].Attempts != 3 {
		t.Fatalf("retry ClaimSessionMemoryIngress() = %#v, error %v", claimed, err)
	}
}

func checkSessionMemoryIngressOutboxReplaysTerminalWithAuditAndStats(t *testing.T, open contractOpener) {
	ctx := context.Background()
	provider, err := open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	store := provider.SessionMemoryIngressOutbox()
	now := time.Date(2026, time.August, 5, 12, 0, 0, 0, time.UTC)
	stored, _, err := store.EnqueueSessionMemoryIngress(ctx, testIngressRecord(t, "turn-terminal", now))
	if err != nil {
		t.Fatalf("EnqueueSessionMemoryIngress() error = %v", err)
	}
	if _, err := store.ClaimSessionMemoryIngress(ctx, "worker-1", now, now.Add(time.Minute), 1); err != nil {
		t.Fatalf("ClaimSessionMemoryIngress() error = %v", err)
	}
	if err := store.ReleaseSessionMemoryIngress(ctx, stored.ExportID(), "worker-1", "limit reached", true, nil, now.Add(time.Second)); err != nil {
		t.Fatalf("ReleaseSessionMemoryIngress() error = %v", err)
	}
	stats, err := store.SessionMemoryIngressStats(ctx, now.Add(2*time.Minute))
	if err != nil || stats.PendingCount != 0 || stats.TerminalCount != 1 {
		t.Fatalf("SessionMemoryIngressStats() = %#v, error %v", stats, err)
	}
	if err := store.ReplaySessionMemoryIngress(ctx, stored.ExportID(), "operator-1", "fixed transport", now.Add(2*time.Minute)); err != nil {
		t.Fatalf("ReplaySessionMemoryIngress() error = %v", err)
	}
	stats, err = store.SessionMemoryIngressStats(ctx, now.Add(2*time.Minute))
	if err != nil || stats.PendingCount != 1 || stats.TerminalCount != 0 || stats.OldestPendingAge != 2*time.Minute {
		t.Fatalf("SessionMemoryIngressStats() after replay = %#v, error %v", stats, err)
	}
	claimed, err := store.ClaimSessionMemoryIngress(ctx, "worker-2", now.Add(2*time.Minute), now.Add(3*time.Minute), 1)
	if err != nil || len(claimed) != 1 || claimed[0].Attempts != 1 {
		t.Fatalf("replayed ClaimSessionMemoryIngress() = %#v, error %v", claimed, err)
	}
	concrete := contractDatabase(provider)
	var auditCount int
	if err := concrete.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_memory_ingress_audit WHERE export_id = $1 AND action = 'replay_terminal' AND actor = 'operator-1'`, stored.ExportID()).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("replay audit count = %d, error %v", auditCount, err)
	}
}

func testIngressRecord(t *testing.T, sourceTurnID string, completedAt time.Time) sessionmemorycmd.IngressRecord {
	t.Helper()
	turn, err := sessionmemory.NewTurn(
		sessionmemory.Scope{Key: "telegram:ingress:0", Kind: sessionmemory.ScopeKindPersonal},
		sessionmemory.SessionRef{SessionID: "session-1", AgentSessionID: "session-1"},
		sourceTurnID, completedAt, "hello", "hi",
	)
	if err != nil {
		t.Fatalf("NewTurn() error = %v", err)
	}
	export, err := sessionmemorycmd.NewTurn(turn)
	if err != nil {
		t.Fatalf("NewTurn export error = %v", err)
	}
	record, err := sessionmemorycmd.NewIngressRecord(export, completedAt)
	if err != nil {
		t.Fatalf("NewIngressRecord() error = %v", err)
	}
	return record
}
func newContractProvider(t *testing.T, open contractOpener) Provider {
	t.Helper()
	p, err := open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func closeContractProvider(t *testing.T, p Provider) {
	t.Helper()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}
func contractDatabase(p Provider) struct{ db *sql.DB } {
	switch v := p.(type) {
	case *sqliteProvider:
		return struct{ db *sql.DB }{v.db}
	case *postgresProvider:
		return struct{ db *sql.DB }{v.db}
	default:
		panic("unknown contract provider")
	}
}

func checkQuestionThreadReplyLookup(t *testing.T, open contractOpener) {
	provider := newContractProvider(t, open)
	defer closeContractProvider(t, provider)
	ctx := t.Context()
	store := provider.Questions()
	const transport = "mattermost"
	const conversation = "d:fixture-channel"
	const root = "fixture-user-post"
	const currentID = "a-current"
	createdAt := time.Date(2026, time.January, 1, 12, 0, 0, 123456789, time.UTC)
	create := func(id, addressKey string) {
		t.Helper()
		record := QuestionRecord{
			QuestionID: id, SessionID: "fixture-session", ChannelKind: transport,
			AddressKey: addressKey, AddressJSON: `{"type":"dm","channel_id":"fixture-channel"}`,
			Prompt: "Continue?", Status: questioncmd.StatusPending,
			InteractionJSON: `{}`, ResumeJSON: `{}`, RequestJSON: `{}`, CreatedAt: createdAt,
		}
		if err := store.CreatePendingQuestion(ctx, record); err != nil {
			t.Fatal(err)
		}
		if err := store.BindQuestionDeliveryRef(ctx, id, questioncmd.DeliveryRef{Provider: transport, ConversationKey: addressKey, ProviderMessageID: root}); err != nil {
			t.Fatal(err)
		}
	}
	create("z-history", conversation)
	if _, settled, err := store.MarkQuestionAnswered(ctx, "z-history", questioncmd.Answer{Text: "yes", AnsweredAt: createdAt}); err != nil || !settled {
		t.Fatalf("answer previous question: settled=%v error=%v", settled, err)
	}
	create(currentID, conversation)
	create("another-conversation", "d:another-channel")
	current, found, err := store.GetQuestionByReplyRef(ctx, transport, conversation, root)
	if err != nil || !found || current.QuestionID != currentID || !current.CreatedAt.Equal(createdAt) {
		t.Fatalf("lookup must select the pending question in this conversation: %+v found=%v error=%v", current, found, err)
	}
	create("concurrent", conversation)
	_, found, err = store.GetQuestionByReplyRef(ctx, transport, conversation, root)
	if err == nil || found {
		t.Fatalf("ambiguous pending questions must not select an operation: found=%v error=%v", found, err)
	}
	for _, id := range []string{currentID, "concurrent"} {
		record, found, err := store.GetQuestionByID(ctx, id)
		if err != nil || !found || record.Status != questioncmd.StatusPending {
			t.Fatalf("ambiguous lookup changed question %q: %+v found=%v error=%v", id, record, found, err)
		}
	}
}
