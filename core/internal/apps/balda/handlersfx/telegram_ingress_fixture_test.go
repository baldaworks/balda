package handlersfx

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatfx"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	baldatelegram "github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/rs/zerolog"
	"github.com/tgbotkit/runtime/events"
	adksession "google.golang.org/adk/v2/session"
)

type fakeCollaboratorBackend struct {
	collaborators map[string]auth.Collaborator
	lookups       []string
	getErr        error
}

func newTestCollaboratorStore(subjects ...string) (*auth.CollaboratorStore, *fakeCollaboratorBackend) {
	backend := &fakeCollaboratorBackend{collaborators: make(map[string]auth.Collaborator)}
	for _, subject := range subjects {
		backend.collaborators[subject] = auth.Collaborator{UserID: subject}
	}
	return auth.NewCollaboratorStore(backend), backend
}

func (f *fakeCollaboratorBackend) AddCollaborator(_ context.Context, collaborator auth.Collaborator) error {
	f.collaborators[collaborator.UserID] = collaborator
	return nil
}

func (f *fakeCollaboratorBackend) RemoveCollaborator(_ context.Context, userID string) error {
	delete(f.collaborators, userID)
	return nil
}

func (f *fakeCollaboratorBackend) GetCollaborator(_ context.Context, userID string) (*auth.Collaborator, bool, error) {
	f.lookups = append(f.lookups, userID)
	if f.getErr != nil {
		return nil, false, f.getErr
	}
	collaborator, found := f.collaborators[userID]
	return &collaborator, found, nil
}

func (f *fakeCollaboratorBackend) ListCollaborators(context.Context) ([]auth.Collaborator, error) {
	result := make([]auth.Collaborator, 0, len(f.collaborators))
	for _, collaborator := range f.collaborators {
		result = append(result, collaborator)
	}
	return result, nil
}

func testTelegramQuestionRecord(t *testing.T, userID int64) baldastate.QuestionRecord {
	t.Helper()
	encode := func(value any) string {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	locator := baldatelegram.NewLocator(9001, 0)
	return baldastate.QuestionRecord{
		QuestionID:        "q1",
		SessionID:         locator.SessionID,
		Status:            questioncmd.StatusPending,
		Provider:          "telegram",
		ConversationKey:   locator.AddressKey,
		ProviderMessageID: "42",
		InteractionJSON: encode(questioncmd.InteractionContext{
			SessionID:   locator.SessionID,
			Locator:     locator,
			RequestedBy: questioncmd.UserRef{UserID: baldatelegram.UserID(userID)},
		}),
		ResumeJSON: encode(questioncmd.ResumeTarget{To: "permission:review-1"}),
		RequestJSON: encode(questioncmd.Request{
			Responder:     questioncmd.ResponderRequester,
			AllowFreeText: true,
			Options:       []questioncmd.Option{{ID: "allow", Label: "Allow"}},
		}),
	}
}

type fakeTurnDispatcher struct {
	commandsMu sync.Mutex
	commands   []actorlayer.Envelope
}

func (f *fakeTurnDispatcher) Dispatch(_ context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	f.commandsMu.Lock()
	defer f.commandsMu.Unlock()
	f.commands = append(f.commands, env)
	return &actortransport.DispatchReceipt{
		MsgID: env.ID,
	}, nil
}

type fakeSessionStore struct {
	mu              sync.Mutex
	record          baldastate.SessionRecord
	foundByAddress  bool
	lastUpsert      baldastate.SessionRecord
	getByAddressErr error
}

func (f *fakeSessionStore) Upsert(_ context.Context, record baldastate.SessionRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastUpsert = record
	f.record = record
	f.foundByAddress = true
	return nil
}

func (f *fakeSessionStore) GetByAddress(_ context.Context, _ string, channelType, addressKey string) (baldastate.SessionRecord, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getByAddressErr != nil {
		return baldastate.SessionRecord{}, false, f.getByAddressErr
	}
	if !f.foundByAddress {
		return baldastate.SessionRecord{}, false, nil
	}
	if f.record.ChannelType != channelType || f.record.AddressKey != addressKey {
		return baldastate.SessionRecord{}, false, nil
	}
	return f.record, true, nil
}

func (f *fakeSessionStore) GetBySessionID(_ context.Context, sessionID string) (baldastate.SessionRecord, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.foundByAddress || f.record.SessionID != sessionID {
		return baldastate.SessionRecord{}, false, nil
	}
	return f.record, true, nil
}

func (*fakeSessionStore) DeleteBySessionID(context.Context, string) error { return nil }
func (f *fakeSessionStore) List(context.Context) ([]baldastate.SessionRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.foundByAddress {
		return nil, nil
	}
	return []baldastate.SessionRecord{f.record}, nil
}

type fakeAgentBuilder struct {
	metadata   baldasession.AgentMetadata
	openErr    error
	freshErr   error
	openCalls  int
	freshCalls int
}

func (f *fakeAgentBuilder) GetAgentMetadata(string) baldasession.AgentMetadata { return f.metadata }

func (f *fakeAgentBuilder) CreateRuntimeSession(
	ctx context.Context,
	runtime *baldasession.BuiltRuntime,
	agentName, userID, sessionID, workspaceDir string,
	sessionCtx baldasession.RuntimeSessionContext,
) (adksession.Session, error) {
	return f.CreateFreshRuntimeSession(ctx, runtime, agentName, userID, sessionID, workspaceDir, sessionCtx)
}

func (f *fakeAgentBuilder) OpenExistingRuntimeSession(
	ctx context.Context,
	runtime *baldasession.BuiltRuntime,
	agentName, userID, sessionID, workspaceDir string,
	sessionCtx baldasession.RuntimeSessionContext,
) (adksession.Session, error) {
	f.openCalls++
	if f.openErr != nil {
		return nil, f.openErr
	}
	return f.CreateFreshRuntimeSession(ctx, runtime, agentName, userID, sessionID, workspaceDir, sessionCtx)
}

func (f *fakeAgentBuilder) CreateFreshRuntimeSession(
	context.Context,
	*baldasession.BuiltRuntime,
	string,
	string,
	string,
	string,
	baldasession.RuntimeSessionContext,
) (adksession.Session, error) {
	f.freshCalls++
	return nil, f.freshErr
}

type fakeRuntimeManager struct {
	providerID string
	runtime    *baldasession.BuiltRuntime
}

func (f *fakeRuntimeManager) Runtime(context.Context) (*baldasession.BuiltRuntime, error) {
	if f.runtime != nil {
		return f.runtime, nil
	}
	return &baldasession.BuiltRuntime{AppName: "norma-balda", SessionSvc: adksession.InMemoryService()}, nil
}

func (f *fakeRuntimeManager) ProviderID() string { return f.providerID }

type fakeOwnerKVStore struct {
	mu    sync.Mutex
	value any
	ok    bool
	err   error
}

func (s *fakeOwnerKVStore) GetJSON(_ context.Context, _ string) (any, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, false, s.err
	}
	return s.value, s.ok, nil
}

func (s *fakeOwnerKVStore) SetJSON(_ context.Context, _ string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.value = value
	s.ok = true
	return nil
}

type fakeTestChannel struct {
	answerCalls []struct {
		queryID   string
		text      string
		showAlert bool
	}
}

func (c *fakeTestChannel) MessageContextFromEvent(event *events.MessageEvent) (baldatelegram.MessageContext, bool) {
	if event == nil || event.Message == nil {
		return baldatelegram.MessageContext{}, false
	}
	text := ""
	if event.Message.Text != nil {
		text = *event.Message.Text
	}
	return baldatelegram.MessageContext{
		Locator:   baldatelegram.NewLocator(event.Message.Chat.Id, 0),
		ChatID:    event.Message.Chat.Id,
		MessageID: event.Message.MessageId,
		UserID:    event.Message.From.Id,
		Text:      text,
		IsDM:      event.Message.Chat.Type == "private",
	}, true
}

func (c *fakeTestChannel) CommandContextFromEvent(*events.CommandEvent) (baldatelegram.CommandContext, bool) {
	return baldatelegram.CommandContext{}, false
}

func (c *fakeTestChannel) TopicLifecycleFromEvent(event *events.MessageEvent) (baldatelegram.TopicLifecycleContext, bool) {
	if event == nil || event.Message == nil || event.Message.MessageThreadId == nil {
		return baldatelegram.TopicLifecycleContext{}, false
	}
	return baldatelegram.TopicLifecycleContext{
		Locator:   baldatelegram.NewLocator(event.Message.Chat.Id, *event.Message.MessageThreadId),
		ChatID:    event.Message.Chat.Id,
		TopicID:   *event.Message.MessageThreadId,
		MessageID: event.Message.MessageId,
		Type:      event.Type,
	}, true
}

func (c *fakeTestChannel) CallbackContextFromEvent(event *events.CallbackQueryEvent) (baldatelegram.CallbackContext, bool) {
	if event == nil || event.CallbackQuery == nil || event.CallbackQuery.Data == nil {
		return baldatelegram.CallbackContext{}, false
	}
	return baldatelegram.CallbackContext{
		Locator:         baldatelegram.NewLocator(9001, 0),
		CallbackQueryID: event.CallbackQuery.Id,
		QuestionID:      "q1",
		OptionIndex:     1,
		UserID:          event.CallbackQuery.From.Id,
	}, true
}

func (c *fakeTestChannel) CollectMediaGroup(baldatelegram.MessageContext, func(context.Context, baldatelegram.MessageContext)) bool {
	return false
}

func (c *fakeTestChannel) CreateTopicLocator(context.Context, int64, string) (deliverycmd.Locator, error) {
	return deliverycmd.Locator{}, nil
}

func (c *fakeTestChannel) Close(context.Context, deliverycmd.Locator) error { return nil }

func (c *fakeTestChannel) AnswerQuestionCallback(_ context.Context, callbackQueryID, text string, showAlert bool) error {
	c.answerCalls = append(c.answerCalls, struct {
		queryID   string
		text      string
		showAlert bool
	}{queryID: callbackQueryID, text: text, showAlert: showAlert})
	return nil
}

func newTestOwnerStore(t *testing.T) *auth.OwnerStore {
	t.Helper()
	store, err := auth.NewOwnerStore(&fakeOwnerKVStore{})
	if err != nil {
		t.Fatalf("NewOwnerStore() error = %v", err)
	}
	if _, err := store.RegisterOwner(101, 9001); err != nil {
		t.Fatalf("RegisterOwner() error = %v", err)
	}
	return store
}

func newTestSessionManager(t *testing.T, store *fakeSessionStore) (*baldasession.Manager, *fakeAgentBuilder) {
	t.Helper()
	builder := &fakeAgentBuilder{metadata: baldasession.AgentMetadata{Type: "opencode_acp", Model: "gpt-5", MCPServers: []string{"provider_mcp"}}}
	m, err := baldasession.NewManager(baldasession.ManagerParams{
		AgentBuilder:    builder,
		RuntimeManager:  &fakeRuntimeManager{providerID: "alpha"},
		BaldaProviderID: "alpha",
		SessionStore:    store,
		Logger:          zerolog.Nop(),
	})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	return m, builder
}

type testHarness struct {
	handler      *telegramInboundHandler
	server       *baldatelegram.Server
	dispatcher   *fakeTurnDispatcher
	channel      *fakeTestChannel
	sessions     *baldasession.Manager
	sessionStore *fakeSessionStore
	agentBuilder *fakeAgentBuilder
	ownerStore   *auth.OwnerStore
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	ownerStore := newTestOwnerStore(t)
	sessionStore := &fakeSessionStore{}
	sessions, agentBuilder := newTestSessionManager(t, sessionStore)
	dispatcher := &fakeTurnDispatcher{}
	ch := &fakeTestChannel{}

	handler := newTelegramInboundHandler(telegramInboundHandlerParams{
		OwnerStore:         ownerStore,
		SessionManager:     sessions,
		SessionPreparer:    chatfx.NewIngressSessionAdapter(sessions),
		Dispatcher:         dispatcher,
		QuestionDispatcher: dispatcher,
		BaldaProviderID:    "alpha",
		Logger:             zerolog.Nop(),
	})
	handler.channel = ch
	handler.setOwner(101, 9001)
	handler.botUsername = "testbot"
	handler.botUserID = 4242

	server := baldatelegram.NewServer(baldatelegram.ServerParams{
		Channel:          ch,
		InboundHandler:   handler,
		LifecycleHandler: handler,
		TelegramEnabled:  true,
		Logger:           zerolog.Nop(),
	})

	return &testHarness{
		handler:      handler,
		server:       server,
		dispatcher:   dispatcher,
		channel:      ch,
		sessions:     sessions,
		sessionStore: sessionStore,
		agentBuilder: agentBuilder,
		ownerStore:   ownerStore,
	}
}
