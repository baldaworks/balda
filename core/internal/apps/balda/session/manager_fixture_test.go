package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	adksession "google.golang.org/adk/v2/session"
)

const currentSnapshotID = "snapshot-current"

type trackingSessionService struct {
	adksession.Service
	deleteRequests []adksession.DeleteRequest
	deleteErr      error
	beforeDelete   func()
}

func (s *trackingSessionService) Delete(ctx context.Context, req *adksession.DeleteRequest) error {
	if s.beforeDelete != nil {
		s.beforeDelete()
	}
	s.deleteRequests = append(s.deleteRequests, *req)
	if s.deleteErr != nil {
		return s.deleteErr
	}
	return s.Service.Delete(ctx, req)
}

type fakeAgentBuilder struct {
	agentMetadata                     AgentMetadata
	metadataAgentNames                []string
	runtimeSession                    adksession.Session
	createRuntimeSessionCalls         int
	openRuntimeSessionCalls           int
	freshRuntimeSessionCalls          int
	createRuntimeSessionAgentNames    []string
	createRuntimeSessionUserIDs       []string
	createRuntimeSessionSessionIDs    []string
	createRuntimeSessionWorkspaceDirs []string
	createRuntimeSessionContexts      []RuntimeSessionContext
	createRuntimeSessionErr           error
	openRuntimeSessionErr             error
	beforeFreshRuntimeSession         func()
}

func (f *fakeAgentBuilder) GetAgentMetadata(agentName string) AgentMetadata {
	f.metadataAgentNames = append(f.metadataAgentNames, agentName)
	return f.agentMetadata
}

func (f *fakeAgentBuilder) CreateRuntimeSession(
	ctx context.Context,
	runtime *BuiltRuntime,
	agentName string,
	userID, sessionID, workspaceDir string,
	sessionCtx RuntimeSessionContext,
) (adksession.Session, error) {
	f.createRuntimeSessionCalls++
	return f.recordRuntimeSession(ctx, runtime, agentName, userID, sessionID, workspaceDir, sessionCtx)
}

func (f *fakeAgentBuilder) OpenExistingRuntimeSession(
	ctx context.Context,
	runtime *BuiltRuntime,
	agentName string,
	userID, sessionID, workspaceDir string,
	sessionCtx RuntimeSessionContext,
) (adksession.Session, error) {
	f.openRuntimeSessionCalls++
	if f.openRuntimeSessionErr != nil {
		return nil, f.openRuntimeSessionErr
	}
	return f.recordRuntimeSession(ctx, runtime, agentName, userID, sessionID, workspaceDir, sessionCtx)
}

func (f *fakeAgentBuilder) CreateFreshRuntimeSession(
	ctx context.Context,
	runtime *BuiltRuntime,
	agentName string,
	userID, sessionID, workspaceDir string,
	sessionCtx RuntimeSessionContext,
) (adksession.Session, error) {
	f.freshRuntimeSessionCalls++
	if f.beforeFreshRuntimeSession != nil {
		f.beforeFreshRuntimeSession()
	}
	return f.recordRuntimeSession(ctx, runtime, agentName, userID, sessionID, workspaceDir, sessionCtx)
}

func (f *fakeAgentBuilder) recordRuntimeSession(
	_ context.Context,
	_ *BuiltRuntime,
	agentName string,
	userID, sessionID, workspaceDir string,
	sessionCtx RuntimeSessionContext,
) (adksession.Session, error) {
	f.createRuntimeSessionAgentNames = append(f.createRuntimeSessionAgentNames, agentName)
	f.createRuntimeSessionUserIDs = append(f.createRuntimeSessionUserIDs, userID)
	f.createRuntimeSessionSessionIDs = append(f.createRuntimeSessionSessionIDs, sessionID)
	f.createRuntimeSessionWorkspaceDirs = append(f.createRuntimeSessionWorkspaceDirs, workspaceDir)
	f.createRuntimeSessionContexts = append(f.createRuntimeSessionContexts, sessionCtx)
	if f.createRuntimeSessionErr != nil {
		return nil, f.createRuntimeSessionErr
	}
	return f.runtimeSession, nil
}

type sqliteAgentBuilder struct {
	legacyCalls int
	freshCalls  int
	metadata    AgentMetadata
}

func (b *sqliteAgentBuilder) GetAgentMetadata(string) AgentMetadata { return b.metadata }

func (b *sqliteAgentBuilder) CreateRuntimeSession(
	ctx context.Context,
	runtime *BuiltRuntime,
	_, userID, sessionID, _ string,
	_ RuntimeSessionContext,
) (adksession.Session, error) {
	b.legacyCalls++
	response, err := runtime.SessionSvc.Get(ctx, &adksession.GetRequest{
		AppName: runtime.AppName, UserID: userID, SessionID: sessionID,
	})
	if err == nil {
		return response.Session, nil
	}
	if !errors.Is(err, adksession.ErrNotFound) {
		return nil, err
	}
	return createSQLiteTestSession(ctx, runtime, userID, sessionID)
}

func (b *sqliteAgentBuilder) OpenExistingRuntimeSession(
	ctx context.Context,
	runtime *BuiltRuntime,
	_, userID, sessionID, _ string,
	_ RuntimeSessionContext,
) (adksession.Session, error) {
	response, err := runtime.SessionSvc.Get(ctx, &adksession.GetRequest{
		AppName: runtime.AppName, UserID: userID, SessionID: sessionID,
	})
	if err != nil {
		return nil, err
	}
	return response.Session, nil
}

func (b *sqliteAgentBuilder) CreateFreshRuntimeSession(
	ctx context.Context,
	runtime *BuiltRuntime,
	_, userID, sessionID, _ string,
	_ RuntimeSessionContext,
) (adksession.Session, error) {
	b.freshCalls++
	return createSQLiteTestSession(ctx, runtime, userID, sessionID)
}

func createSQLiteTestSession(ctx context.Context, runtime *BuiltRuntime, userID, sessionID string) (adksession.Session, error) {
	response, err := runtime.SessionSvc.Create(ctx, &adksession.CreateRequest{
		AppName: runtime.AppName, UserID: userID, SessionID: sessionID,
	})
	if err != nil {
		return nil, err
	}
	return response.Session, nil
}

type fakeBaldaRuntimeManager struct {
	providerID   string
	runtime      *BuiltRuntime
	runtimeErr   error
	runtimeCalls int
}

func (f *fakeBaldaRuntimeManager) Runtime(context.Context) (*BuiltRuntime, error) {
	f.runtimeCalls++
	if f.runtimeErr != nil {
		return nil, f.runtimeErr
	}
	if f.runtime != nil {
		return f.runtime, nil
	}
	return &BuiltRuntime{}, nil
}

func (f *fakeBaldaRuntimeManager) ProviderID() string {
	return f.providerID
}

type fakeScopedRuntimeManager struct {
	currentSnapshot string
	snapshotCalls   int
	snapshotErr     error
	fakeBaldaRuntimeManager
	sessionRuntime      *BuiltRuntime
	sessionErr          error
	runtimeForSession   func(SessionRuntimeRequest) (*BuiltRuntime, error)
	unpublishedClose    func() error
	sessionRequests     []SessionRuntimeRequest
	unpublishedRequests []SessionRuntimeRequest
	adoptedCandidate    UnpublishedSessionRuntimeCandidate
	lastCandidate       *fakeUnpublishedRuntimeCandidate
	fenceCalls          int
	completeFenceCalls  int
	buildBeforeFence    bool
}

type fakeUnpublishedRuntimeCandidate struct {
	runtime       *BuiltRuntime
	expected      uint64
	claimed       bool
	promoted      bool
	aborted       bool
	markCalls     int
	completeCalls int
}

func (c *fakeUnpublishedRuntimeCandidate) Runtime() *BuiltRuntime    { return c.runtime }
func (c *fakeUnpublishedRuntimeCandidate) ExpectedBaseToken() uint64 { return c.expected }
func (c *fakeUnpublishedRuntimeCandidate) ClaimForPublication() error {
	if c.aborted {
		return ErrRuntimeUnavailable
	}
	c.claimed = true
	return nil
}
func (c *fakeUnpublishedRuntimeCandidate) Promote() error {
	if !c.claimed || c.aborted {
		return ErrRuntimeUnavailable
	}
	c.promoted = true
	return nil
}
func (c *fakeUnpublishedRuntimeCandidate) MarkPublished()             { c.markCalls++ }
func (c *fakeUnpublishedRuntimeCandidate) CompletePublication() error { c.completeCalls++; return nil }
func (c *fakeUnpublishedRuntimeCandidate) Abort(context.Context) error {
	if c.promoted {
		return ErrRuntimeUnavailable
	}
	if c.aborted {
		return nil
	}
	c.aborted = true
	if c.runtime != nil && c.runtime.Close != nil {
		return c.runtime.Close()
	}
	return nil
}

func (f *fakeScopedRuntimeManager) CurrentSessionProvider(context.Context) (string, string, error) {
	r := f.sessionRuntime
	if r == nil {
		r = f.runtime
	}
	return r.ProviderBindingJSON, r.RecipeModel, nil
}

func (f *fakeScopedRuntimeManager) CurrentSessionSnapshot(context.Context, string) (string, error) {
	f.snapshotCalls++
	if f.snapshotErr != nil {
		return "", f.snapshotErr
	}
	if f.currentSnapshot != "" {
		return f.currentSnapshot, nil
	}
	if f.sessionRuntime != nil {
		return f.sessionRuntime.RuntimeSnapshotID, nil
	}
	return f.runtime.RuntimeSnapshotID, nil
}

func (f *fakeScopedRuntimeManager) BuildUnpublishedSessionRuntime(_ context.Context, request SessionRuntimeRequest) (UnpublishedSessionRuntimeCandidate, error) {
	f.unpublishedRequests = append(f.unpublishedRequests, request)
	if request.RecoveryFence && f.fenceCalls == 0 {
		f.buildBeforeFence = true
	}
	if f.sessionErr != nil {
		return nil, f.sessionErr
	}
	runtime := f.sessionRuntime
	if f.runtimeForSession != nil {
		var err error
		runtime, err = f.runtimeForSession(request)
		if err != nil {
			return nil, err
		}
	}
	if runtime == nil {
		runtime = &BuiltRuntime{}
	}
	copyRuntime := *runtime
	copyRuntime.Close = f.unpublishedClose
	if copyRuntime.RuntimeBaseToken == 0 {
		copyRuntime.RuntimeBaseToken = 1
	}
	if copyRuntime.ProviderID == "" {
		copyRuntime.ProviderID = f.providerID
	}
	if request.ModelOverride != nil {
		copyRuntime.RecipeModel = *request.ModelOverride
	}
	candidate := &fakeUnpublishedRuntimeCandidate{runtime: &copyRuntime}
	f.lastCandidate = candidate
	return candidate, nil
}

func (f *fakeScopedRuntimeManager) FenceSessionRuntimeBase(string) error { f.fenceCalls++; return nil }
func (f *fakeScopedRuntimeManager) CompleteSessionRuntimeRecovery(string, uint64) error {
	f.completeFenceCalls++
	return nil
}
func (f *fakeScopedRuntimeManager) AdoptPromotedSessionRuntime(string, uint64, SessionRuntimeRequest) (UnpublishedSessionRuntimeCandidate, bool) {
	return f.adoptedCandidate, f.adoptedCandidate != nil
}

func (f *fakeScopedRuntimeManager) RuntimeForSession(_ context.Context, request SessionRuntimeRequest) (*BuiltRuntime, error) {
	f.sessionRequests = append(f.sessionRequests, request)
	if f.runtimeForSession != nil {
		return f.runtimeForSession(request)
	}
	if f.sessionErr != nil {
		return nil, f.sessionErr
	}
	if f.sessionRuntime != nil {
		return f.sessionRuntime, nil
	}
	return &BuiltRuntime{}, nil
}

func testTelegramLocator(chatID int64, topicID int) SessionLocator {
	address := struct {
		ChatID  int64 `json:"chat_id"`
		TopicID int   `json:"topic_id"`
	}{
		ChatID:  chatID,
		TopicID: topicID,
	}
	raw, _ := json.Marshal(address)
	locator, err := NewSessionLocator(
		baldastate.ChannelTypeTelegram,
		fmt.Sprintf("%d:%d", chatID, topicID),
		string(raw),
		fmt.Sprintf("tg-%d-%d", chatID, topicID),
	)
	if err != nil {
		panic(err)
	}
	return locator
}

type fakeBoundaryObserver struct {
	boundaries         []SessionBoundary
	err                error
	before             func(context.Context, SessionBoundary)
	runtimeStillExists bool
}

func (f *fakeBoundaryObserver) BeforeSessionBoundary(ctx context.Context, boundary SessionBoundary) error {
	f.boundaries = append(f.boundaries, boundary)
	if f.before != nil {
		f.before(ctx, boundary)
	}
	return f.err
}

type fakeSessionStore struct {
	deletedSessionID string
	deleteCtxErr     error
	getByAddressErr  error
	recordsByAddress map[string]baldastate.SessionRecord
	recordsByID      map[string]baldastate.SessionRecord
	listRecords      []baldastate.SessionRecord
	upsertedRecords  []baldastate.SessionRecord
	upsertErr        error
	beforeUpsert     func()
}

func (f *fakeSessionStore) Upsert(_ context.Context, record baldastate.SessionRecord) error {
	if f.beforeUpsert != nil {
		f.beforeUpsert()
	}
	if f.upsertErr != nil {
		return f.upsertErr
	}
	f.upsertedRecords = append(f.upsertedRecords, record)
	if f.recordsByAddress != nil {
		f.recordsByAddress[sessionAddressKey(record.ChannelType, record.AddressKey)] = record
	}
	if f.recordsByID != nil {
		f.recordsByID[record.SessionID] = record
	}
	return nil
}

func sessionAddressKey(channelType, addressKey string) string {
	return channelType + "|" + addressKey
}

func (f *fakeSessionStore) GetByAddress(_ context.Context, _ string, channelType, addressKey string) (baldastate.SessionRecord, bool, error) {
	if f.getByAddressErr != nil {
		return baldastate.SessionRecord{}, false, f.getByAddressErr
	}
	if f.recordsByAddress == nil {
		return baldastate.SessionRecord{}, false, nil
	}
	record, ok := f.recordsByAddress[sessionAddressKey(channelType, addressKey)]
	return record, ok, nil
}

func (f *fakeSessionStore) GetBySessionID(_ context.Context, sessionID string) (baldastate.SessionRecord, bool, error) {
	if f.recordsByID == nil {
		return baldastate.SessionRecord{}, false, nil
	}
	record, ok := f.recordsByID[sessionID]
	return record, ok, nil
}

func (f *fakeSessionStore) DeleteBySessionID(ctx context.Context, sessionID string) error {
	f.deletedSessionID = sessionID
	f.deleteCtxErr = ctx.Err()
	return nil
}

func (f *fakeSessionStore) List(context.Context) ([]baldastate.SessionRecord, error) {
	if f.listRecords == nil {
		return nil, nil
	}
	return append([]baldastate.SessionRecord(nil), f.listRecords...), nil
}
