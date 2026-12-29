package session

import (
	"context"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"

	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"

	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	adksession "google.golang.org/adk/v2/session"
)

// prepareColdFreshLifetime discards durable predecessor metadata without ever
// activating the conversation being discarded. The caller holds both operation locks.
func (m *Manager) prepareColdFreshLifetime(ctx context.Context, request FreshLifetimeRequest) (prepared *PreparedFreshLifetime, result FreshLifetimeResult, resultErr error) {
	if m.sessionStore == nil {
		return nil, freshLifetimeUnavailable(), ErrNoPersistedSession
	}
	if err := m.recoverRuntimeOperation(ctx, request.SessionID); err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	record, found, err := m.sessionStore.GetBySessionID(ctx, request.SessionID)
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	if !found || record.Status != baldastate.SessionStatusActive {
		return nil, freshLifetimeUnavailable(), ErrNoPersistedSession
	}
	locator, err := LocatorFromRecord(record)
	if err != nil || record.SessionID != request.SessionID || record.UserID == "" || record.ArchiveID == "" || record.RuntimeSnapshotID == "" ||
		record.ProviderBindingJSON == "" || record.RuntimeGeneration == math.MaxUint64 {
		return nil, freshLifetimeUnavailable(), err
	}
	canonical, err := providers.CanonicalBindingJSON(record.ProviderBindingJSON)
	if err != nil || canonical != record.ProviderBindingJSON {
		return nil, freshLifetimeUnavailable(), err
	}
	agentName := strings.TrimSpace(record.AgentName)
	if agentName == "" {
		agentName = defaultSessionLabel
	}
	workspaceDir := strings.TrimSpace(record.WorkspaceDir)
	if workspaceDir == "" && !m.workspaceEnabled {
		workspaceDir = m.workingDir
	}
	if workspaceDir == "" || m.unavailableProject(record) {
		return nil, freshLifetimeUnavailable(), ErrRuntimePublicationInvalid
	}
	workspaceDir, err = filepath.Abs(workspaceDir)
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	workspaceInfo, err := os.Stat(workspaceDir)
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	if !workspaceInfo.IsDir() {
		return nil, freshLifetimeUnavailable(), ErrRuntimePublicationInvalid
	}
	if m.workspaceEnabled && strings.TrimSpace(record.BranchName) == "" {
		return nil, freshLifetimeUnavailable(), ErrRuntimePublicationInvalid
	}
	sessionCtx, err := m.resolveExecutionContext(SessionContext{Locator: locator, UserID: record.UserID})
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	old, err := m.archive.Get(ctx, record.ArchiveID)
	if err != nil || old.Status != chatarchivecmd.StatusActive || old.StableID != record.SessionID || old.RuntimeID == "" ||
		old.Location.Channel != record.ChannelType || old.Location.IntegrationID != record.IntegrationID || old.Location.AddressKey != record.AddressKey {
		return nil, freshLifetimeUnavailable(), err
	}
	if _, err := m.archive.Pending(ctx, record.IntegrationID, record.ChannelType, record.AddressKey); !errors.Is(err, chatarchivecmd.ErrNotFound) {
		return nil, FreshLifetimeResult{Status: FreshLifetimeConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, err
	}
	localBuilder, ok := m.agentBuilder.(runtimeSessionServiceProvider)
	if !ok || localBuilder.RuntimeSessionService() == nil {
		return nil, freshLifetimeUnavailable(), nil
	}
	service, appName := localBuilder.RuntimeSessionService(), baldaRuntimeAppName
	operation, err := m.selectFreshLifetimeIntent(ctx, request, record, workspaceDir)
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	configuration, err := m.describeSessionConfiguration(ctx, SessionRuntimeRequest{
		WorkspaceDir: workspaceDir, RuntimeSnapshotID: operation.TargetSnapshotID,
		ProjectWorkspace:    m.projectWorkspace(record.BranchName),
		ProviderBindingJSON: operation.TargetProviderBindingJSON,
	})
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	configuration.RequestedModel = nil
	configurationJSON, err := encodeConfigurationSummary(configuration)
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	operation.TargetConfigurationSummaryJSON = configurationJSON
	expected := operation
	operation, err = m.runtimeOperations.Begin(ctx, operation)
	if err != nil {
		operation, found, err = m.readFreshLifetimeOperation(ctx, request.OperationID)
		if err != nil || !found {
			return nil, freshLifetimeUnavailable(), err
		}
	}
	if operation.State != baldastate.RuntimeOperationPrepared || !samePublicationIntent(operation, expected) {
		return nil, FreshLifetimeResult{Status: FreshLifetimeConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, nil
	}
	var topic *TopicSession
	defer func() {
		if prepared != nil {
			return
		}
		_, result, err = m.rollbackFreshLifetimeRecord(ctx, record, operation, service, appName)
		resultErr = errors.Join(resultErr, err)
		m.endSessionHooksForRuntime(context.WithoutCancel(ctx), topic, operation.TargetArchiveID, configuration.ProviderID)
	}()
	intent, err := m.beginFreshLifetimeArchive(ctx, old, operation)
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	topic = &TopicSession{
		sessionID: record.SessionID, userID: record.UserID, locator: locator,
		kind: sessionCtx.Kind, ownerJobID: sessionCtx.OwnerJobID,
		agentName: agentName, workspaceDir: workspaceDir, branchName: record.BranchName,
	}
	get := &adksession.GetRequest{AppName: appName, UserID: record.UserID, SessionID: operation.TargetArchiveID}
	response, err := service.Get(ctx, get)
	if errors.Is(err, adksession.ErrNotFound) {
		// The target is created only after its startup gate. Applying recovery
		// can therefore validate its existence without repeating this hook.
		if err := m.startSessionHooksForRuntime(ctx, topic, operation.TargetArchiveID, configuration.ProviderID, sessionHookStartup); err != nil {
			return nil, freshLifetimeUnavailable(), err
		}
		_, createErr := localBuilder.CreateFreshLocalSession(ctx, agentName, record.UserID, operation.TargetArchiveID, workspaceDir,
			RuntimeSessionContext{ArchiveID: operation.TargetArchiveID, BaldaSessionID: record.SessionID, SessionBranch: record.BranchName})
		response, err = service.Get(ctx, get)
		if err != nil && createErr != nil {
			return nil, freshLifetimeUnavailable(), createErr
		}
	}
	if err != nil || response == nil || !freshLifetimeSessionMatches(response.Session, appName, record.UserID, operation.TargetArchiveID, record.SessionID) {
		return nil, freshLifetimeUnavailable(), ErrRuntimeUnavailable
	}
	configuration, err = decodeConfigurationSummary(operation.TargetConfigurationSummaryJSON, operation.TargetRequestedModel)
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	activation, err := buildActivationFromReceipt(topic, sessioncmd.ActivationCreated, sessioncmd.PublicRuntimeMetadata{}, "", configuration, nil)
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	return &PreparedFreshLifetime{
		request: request, operation: operation, archiveToken: intent.Token, ownsPreparation: true,
		activation: activation, coldTopic: topic, coldProviderID: configuration.ProviderID, predecessor: &record,
	}, FreshLifetimeResult{}, nil
}

func (m *Manager) coldFreshLifetimeGuard(ctx context.Context, predecessor baldastate.SessionRecord, operation baldastate.RuntimeOperationRecord) bool {
	if m.activeTopicSession(operation.SessionID) != nil {
		return false
	}
	record, found, err := m.sessionStore.GetBySessionID(ctx, operation.SessionID)
	return err == nil && found && freshLifetimeIncumbentRecordMatches(record, operation) &&
		record.Status == baldastate.SessionStatusActive && record.UserID == predecessor.UserID &&
		record.IntegrationID == predecessor.IntegrationID && record.ChannelType == predecessor.ChannelType && record.AddressKey == predecessor.AddressKey && record.AddressJSON == predecessor.AddressJSON &&
		record.AgentName == predecessor.AgentName && record.WorkspaceDir == predecessor.WorkspaceDir && record.BranchName == predecessor.BranchName &&
		record.RuntimeSnapshotID == predecessor.RuntimeSnapshotID
}

func (m *Manager) publishFreshLifetimeSlot(topic *TopicSession, prepared *PreparedFreshLifetime, operation baldastate.RuntimeOperationRecord) bool {
	return topic.swapRuntime(prepared.incumbent, prepared.candidate, operation.ExpectedArchiveID, operation.ExpectedGeneration)
}
