//go:build unit || (!integration && !e2e)

package handlersfx

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/ingressapp"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	baldatelegram "github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questions"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	"github.com/rs/zerolog"
	"github.com/tgbotkit/client"
	"github.com/tgbotkit/runtime/events"
	"github.com/tgbotkit/runtime/messagetype"
)

type fakeTelegramQuestionStore struct {
	record baldastate.QuestionRecord
}

func (f *fakeTelegramQuestionStore) CreatePendingQuestion(_ context.Context, record baldastate.QuestionRecord) error {
	f.record = record
	return nil
}

func (f *fakeTelegramQuestionStore) BindQuestionDeliveryRef(_ context.Context, _ string, ref questioncmd.DeliveryRef) error {
	f.record.Provider = ref.Provider
	f.record.ConversationKey = ref.ConversationKey
	f.record.ProviderMessageID = ref.ProviderMessageID
	return nil
}

func (f *fakeTelegramQuestionStore) GetQuestionByID(_ context.Context, questionID string) (baldastate.QuestionRecord, bool, error) {
	return f.record, f.record.QuestionID == questionID, nil
}

func (f *fakeTelegramQuestionStore) GetQuestionByReplyRef(_ context.Context, provider, conversationKey, replyToMessageID string) (baldastate.QuestionRecord, bool, error) {
	found := f.record.Provider == provider &&
		f.record.ConversationKey == conversationKey && f.record.ProviderMessageID == replyToMessageID
	return f.record, found, nil
}

func (f *fakeTelegramQuestionStore) MarkQuestionAnswered(_ context.Context, questionID string, answer questioncmd.Answer) (baldastate.QuestionRecord, bool, error) {
	if f.record.QuestionID != questionID || f.record.Status != questioncmd.StatusPending {
		return baldastate.QuestionRecord{}, false, nil
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		return baldastate.QuestionRecord{}, false, err
	}
	f.record.Status = questioncmd.StatusAnswered
	f.record.AnswerContinuationPending, f.record.AnswerControlsPending = true, true
	f.record.AnswerJSON = string(encoded)
	return f.record, true, nil
}

func (f *fakeTelegramQuestionStore) MarkQuestionTimedOut(_ context.Context, _ string, _ time.Time) (baldastate.QuestionRecord, bool, error) {
	return baldastate.QuestionRecord{}, false, nil
}

type fakeBootstrapWorkspace struct{ dir string }

func (f fakeBootstrapWorkspace) CanonicalWorkspaceDir(string) string { return f.dir }
func (f fakeBootstrapWorkspace) ForceRemountCanonicalWorkspace(context.Context, string, string) (baldasession.EnsureWorkspaceResult, error) {
	return baldasession.EnsureWorkspaceResult{Dir: f.dir, SyncSkipped: true}, nil
}
func (f fakeBootstrapWorkspace) EnsureWorkspace(context.Context, string, string, string) (baldasession.EnsureWorkspaceResult, error) {
	return baldasession.EnsureWorkspaceResult{Dir: f.dir, SyncSkipped: true}, nil
}
func (fakeBootstrapWorkspace) Import(context.Context, string) error                 { return nil }
func (fakeBootstrapWorkspace) Export(context.Context, string, string, string) error { return nil }
func (fakeBootstrapWorkspace) CleanupWorkspace(context.Context, string) error       { return nil }
func (fakeBootstrapWorkspace) DeleteBranch(context.Context, string) error           { return nil }

func TestTelegramInboundHandler_HandleMessage_PublishesTurn(t *testing.T) {
	h := newTestHarness(t)

	msgText := "hello balda"
	event := &events.MessageEvent{
		Type: messagetype.Text,
		Message: &client.Message{
			MessageId: 10,
			Chat:      client.Chat{Id: 9001, Type: "private"},
			From:      &client.User{Id: 101},
			Text:      &msgText,
		},
	}

	if err := h.server.HandleMessage(context.Background(), event); err != nil {
		t.Fatalf("HandleMessage() error = %v", err)
	}

	h.dispatcher.commandsMu.Lock()
	defer h.dispatcher.commandsMu.Unlock()
	if len(h.dispatcher.commands) != 1 {
		t.Fatalf("dispatched commands = %d, want 1 turn", len(h.dispatcher.commands))
	}
	cmd := h.dispatcher.commands[0]
	if cmd.Namespace != baldaexecution.NamespaceHumanInbound {
		t.Fatalf("Namespace = %q, want %q", cmd.Namespace, baldaexecution.NamespaceHumanInbound)
	}
}

func TestTelegramInboundHandler_HandleMessage_IgnoresUnauthorizedUser(t *testing.T) {
	h := newTestHarness(t)
	h.handler.sessionPreparer = ingressapp.SessionPreparerFunc(func(context.Context, ingressapp.InboundContext) (ingressapp.SessionPreparation, error) {
		t.Fatal("unauthorized input reached session preparation")
		return ingressapp.SessionPreparation{}, nil
	})

	msgText := "unauthorized hello"
	event := &events.MessageEvent{
		Type: messagetype.Text,
		Message: &client.Message{
			MessageId: 11,
			Chat:      client.Chat{Id: 9001, Type: "private"},
			From:      &client.User{Id: 999}, // not owner or collaborator
			Text:      &msgText,
		},
	}

	if err := h.server.HandleMessage(context.Background(), event); err != nil {
		t.Fatalf("HandleMessage() error = %v", err)
	}

	h.dispatcher.commandsMu.Lock()
	defer h.dispatcher.commandsMu.Unlock()
	if len(h.dispatcher.commands) != 0 {
		t.Fatalf("dispatched commands = %d, want 0 for unauthorized user", len(h.dispatcher.commands))
	}
}

func TestTelegramInboundHandler_CollaboratorMessages(t *testing.T) {
	tests := []struct {
		name    string
		context baldatelegram.MessageContext
	}{
		{
			name: "direct message",
			context: baldatelegram.MessageContext{
				Locator: baldatelegram.NewLocator(9303, 0), ChatID: 9303, MessageID: 10,
				UserID: 303, Text: "hello", IsDM: true,
			},
		},
		{
			name: "group mention",
			context: baldatelegram.MessageContext{
				Locator: baldatelegram.NewLocator(-9303, 0), ChatID: -9303, MessageID: 11,
				UserID: 303, Text: "@testbot hello",
				Entities: []client.MessageEntity{{Type: "mention", Offset: 0, Length: len("@testbot")}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestHarness(t)
			collaborators, backend := newTestCollaboratorStore(auth.TelegramSubject(303))
			h.handler.collaboratorStore = collaborators

			if err := h.handler.HandleMessage(context.Background(), tt.context); err != nil {
				t.Fatalf("HandleMessage() error = %v", err)
			}
			if len(h.dispatcher.commands) == 0 {
				t.Fatal("HandleMessage() dispatched no collaborator work")
			}
			if len(backend.lookups) == 0 || backend.lookups[0] != "telegram:303" {
				t.Fatalf("collaborator lookups = %v, want telegram:303", backend.lookups)
			}
		})
	}
}

func TestTelegramInboundHandler_CollaboratorAnswersQuestions(t *testing.T) {
	t.Run("free text", func(t *testing.T) {
		h := newTestHarness(t)
		collaborators, _ := newTestCollaboratorStore(auth.TelegramSubject(303))
		h.handler.collaboratorStore = collaborators
		questionStore := &fakeTelegramQuestionStore{record: testTelegramQuestionRecord(t, 303)}
		h.handler.questionService = questions.New(questionStore, nil, zerolog.Nop())

		err := h.handler.HandleMessage(context.Background(), baldatelegram.MessageContext{
			Locator: baldatelegram.NewLocator(9001, 0), ChatID: 9001, MessageID: 43,
			ReplyToMessageID: 42, UserID: 303, Text: "allow", IsDM: true,
		})
		if err != nil {
			t.Fatalf("HandleMessage() error = %v", err)
		}
		if questionStore.record.Status != questioncmd.StatusAnswered {
			t.Fatalf("question status = %q, want answered", questionStore.record.Status)
		}
		if len(h.dispatcher.commands) != 1 {
			t.Fatalf("continuations = %d, want 1", len(h.dispatcher.commands))
		}
	})

	t.Run("callback", func(t *testing.T) {
		h := newTestHarness(t)
		collaborators, _ := newTestCollaboratorStore(auth.TelegramSubject(303))
		h.handler.collaboratorStore = collaborators
		questionStore := &fakeTelegramQuestionStore{record: testTelegramQuestionRecord(t, 303)}
		h.handler.questionService = questions.New(questionStore, nil, zerolog.Nop())

		err := h.handler.HandleCallback(context.Background(), baldatelegram.CallbackContext{
			Locator: baldatelegram.NewLocator(9001, 0), CallbackQueryID: "callback-1",
			QuestionID: "q1", ProviderMessageID: "42", UserID: 303, OptionIndex: 1,
		})
		if err != nil {
			t.Fatalf("HandleCallback() error = %v", err)
		}
		if questionStore.record.Status != questioncmd.StatusAnswered {
			t.Fatalf("question status = %q, want answered", questionStore.record.Status)
		}
		if len(h.dispatcher.commands) != 1 {
			t.Fatalf("continuations = %d, want 1", len(h.dispatcher.commands))
		}
		if len(h.channel.answerCalls) != 1 || h.channel.answerCalls[0].showAlert {
			t.Fatalf("callback answers = %+v, want one successful acknowledgement", h.channel.answerCalls)
		}
	})
}

func TestTelegramInboundHandler_HandleForumTopic_ClosedPublishesCancel(t *testing.T) {
	h := newTestHarness(t)
	locator := baldatelegram.NewLocator(9001, 77)
	// Create session first
	_, err := h.sessions.EnsureSession(context.Background(), baldasession.SessionContext{Locator: locator, UserID: "101"}, "topic")
	if err != nil {
		t.Fatalf("EnsureSession() error = %v", err)
	}

	if err := h.handler.HandleForumTopic(context.Background(), baldatelegram.TopicLifecycleContext{
		Locator:   locator,
		ChatID:    9001,
		TopicID:   77,
		MessageID: 42,
		Type:      messagetype.ForumTopicClosed,
	}); err != nil {
		t.Fatalf("HandleForumTopic() error = %v", err)
	}

	h.dispatcher.commandsMu.Lock()
	defer h.dispatcher.commandsMu.Unlock()
	if len(h.dispatcher.commands) != 1 {
		t.Fatalf("dispatched commands = %d, want 1 for forum topic close", len(h.dispatcher.commands))
	}
	cmd := h.dispatcher.commands[0]
	if cmd.Namespace != baldaexecution.NamespaceJobControl || cmd.Kind != baldaexecution.KindCancel {
		t.Fatalf("cmd = %+v, want job control cancel", cmd)
	}
}

func TestTelegramInboundHandler_OnBotStarted_RestoresPersistedOwner(t *testing.T) {
	h := newTestHarness(t)
	openCalls, freshCalls := h.agentBuilder.openCalls, h.agentBuilder.freshCalls

	if err := h.handler.OnBotStarted(context.Background(), 4242, "testbot"); err != nil {
		t.Fatalf("OnBotStarted() error = %v", err)
	}

	ownerID, chatID := h.handler.getOwnerBinding()
	if ownerID != 101 || chatID != 9001 {
		t.Fatalf("owner binding = (%d, %d), want (101, 9001)", ownerID, chatID)
	}
	if h.agentBuilder.openCalls != openCalls || h.agentBuilder.freshCalls != freshCalls {
		t.Fatalf("OnBotStarted() prepared a session: open %d -> %d, fresh %d -> %d", openCalls, h.agentBuilder.openCalls, freshCalls, h.agentBuilder.freshCalls)
	}
	h.dispatcher.commandsMu.Lock()
	defer h.dispatcher.commandsMu.Unlock()
	if len(h.dispatcher.commands) != 0 {
		t.Fatalf("OnBotStarted() dispatched %d commands, want 0", len(h.dispatcher.commands))
	}
}

func TestTelegramInboundHandler_ActivateOwner(t *testing.T) {
	h := newTestHarness(t)

	if err := h.handler.ActivateOwner(context.Background(), 101, baldatelegram.NewLocator(9001, 0)); err != nil {
		t.Fatalf("ActivateOwner() error = %v", err)
	}

	ownerID, chatID := h.handler.getOwnerBinding()
	if ownerID != 101 || chatID != 9001 {
		t.Fatalf("owner binding = (%d, %d), want (101, 9001)", ownerID, chatID)
	}
	payloads := telegramDispatchedPayloads(t, h.dispatcher)
	if len(payloads) != 1 || payloads[0].Settlement != deliverycmd.SettlementBypass ||
		payloads[0].Mode != deliverycmd.ModeMarkdown || !strings.Contains(payloads[0].Text, "Session Started") ||
		!strings.Contains(payloads[0].Text, "Name:** `balda`") || !strings.Contains(payloads[0].Text, "Model:** `gpt-5`") {
		t.Fatalf("owner bootstrap payloads = %+v", payloads)
	}
	prepared, err := h.handler.sessionPreparer.Prepare(t.Context(), ingressapp.InboundContext{
		SessionID: "tg-9001-0", ChannelType: "telegram", AddressKey: "9001:0",
		AddressJSON: `{"chat_id":9001,"topic_id":0}`, UserID: "tg-101", Direct: true,
	})
	if err != nil || prepared.Activation != nil {
		t.Fatalf("ordinary preparation after bootstrap = %+v, %v; want no stale activation", prepared, err)
	}
}

func TestTelegramInboundHandler_ActivateOwnerActiveReuseDoesNotRepeatWelcome(t *testing.T) {
	h := newTestHarness(t)
	if err := h.handler.ActivateOwner(t.Context(), 101, baldatelegram.NewLocator(9001, 0)); err != nil {
		t.Fatal(err)
	}
	if err := h.handler.ActivateOwner(t.Context(), 101, baldatelegram.NewLocator(9001, 0)); err != nil {
		t.Fatal(err)
	}
	if got := len(telegramDispatchedPayloads(t, h.dispatcher)); got != 1 {
		t.Fatalf("owner bootstrap dispatches = %d, want one for the first activation", got)
	}
}

func TestTelegramInboundHandler_ActivateOwnerRestoredSendsWelcome(t *testing.T) {
	h := newTestHarness(t)
	locator := baldatelegram.NewLocator(9001, 0)
	h.sessionStore.record = baldastate.SessionRecord{
		SessionID: locator.SessionID, UserID: baldatelegram.UserID(101),
		ChannelType: locator.ChannelType, AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON,
		AgentName: ownerSessionLabel, Status: baldastate.SessionStatusActive,
	}
	h.sessionStore.foundByAddress = true
	if err := h.handler.ActivateOwner(t.Context(), 101, baldatelegram.NewLocator(9001, 0)); err != nil {
		t.Fatal(err)
	}
	payloads := telegramDispatchedPayloads(t, h.dispatcher)
	if len(payloads) != 1 || !strings.Contains(payloads[0].Text, "Session Started") {
		t.Fatalf("restored owner bootstrap payloads = %+v", payloads)
	}
}

func TestTelegramOwnerBootstrapSendsWorkspaceWarningAfterWelcome(t *testing.T) {
	h := newTestHarness(t)
	workspaceDir := t.TempDir()
	sessions, err := baldasession.NewManager(baldasession.ManagerParams{
		AgentBuilder:     h.agentBuilder,
		RuntimeManager:   &fakeRuntimeManager{providerID: "alpha"},
		BaldaProviderID:  "alpha",
		WorkingDir:       workspaceDir,
		WorkspaceEnabled: true,
		Workspaces:       fakeBootstrapWorkspace{dir: workspaceDir},
		SessionStore:     h.sessionStore,
		Logger:           zerolog.Nop(),
	})
	if err != nil {
		t.Fatal(err)
	}
	h.sessions = sessions
	h.handler.sessionManager = sessions
	h.handler.sessionPreparer = chatfx.NewIngressSessionAdapter(sessions)
	if err := h.handler.ActivateOwner(t.Context(), 101, baldatelegram.NewLocator(9001, 0)); err != nil {
		t.Fatal(err)
	}
	payloads := telegramDispatchedPayloads(t, h.dispatcher)
	if len(payloads) != 2 || payloads[0].Mode != deliverycmd.ModeMarkdown ||
		payloads[1].Mode != deliverycmd.ModePlain || !strings.Contains(payloads[1].Text, "Workspace restore hit a sync conflict") {
		t.Fatalf("workspace warning payloads = %+v", payloads)
	}
}

func TestTelegramInboundHandler_ActivateOwnerContinuesAfterRestoreFallback(t *testing.T) {
	h := newTestHarness(t)
	locator := baldatelegram.NewLocator(9001, 0)
	h.sessionStore.record = baldastate.SessionRecord{
		SessionID: locator.SessionID, UserID: baldatelegram.UserID(101),
		ChannelType: locator.ChannelType, AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON,
		AgentName: ownerSessionLabel, RuntimeSnapshotID: "snapshot-retired", Status: baldastate.SessionStatusActive,
	}
	h.sessionStore.foundByAddress = true
	h.agentBuilder.openErr = errors.New("saved MCP attachment unavailable")
	if _, found, err := h.sessionStore.GetByAddress(t.Context(), locator.IntegrationID, locator.ChannelType, locator.AddressKey); err != nil || !found {
		t.Fatalf("persisted owner fixture unavailable: found=%t err=%v", found, err)
	}

	if err := h.handler.ActivateOwner(context.Background(), 101, baldatelegram.NewLocator(9001, 0)); err != nil {
		t.Fatalf("ActivateOwner() error = %v", err)
	}
	if h.agentBuilder.openCalls != 1 || h.agentBuilder.freshCalls != 1 {
		t.Fatalf("builder calls = open %d, fresh %d; want 1, 1", h.agentBuilder.openCalls, h.agentBuilder.freshCalls)
	}
	if _, err := h.sessions.GetSession(locator); err != nil {
		t.Fatalf("owner session was not activated after fallback: %v", err)
	}
}

func telegramDispatchedPayloads(t *testing.T, dispatcher *fakeTurnDispatcher) []deliverycmd.Payload {
	t.Helper()
	dispatcher.commandsMu.Lock()
	defer dispatcher.commandsMu.Unlock()
	payloads := make([]deliverycmd.Payload, 0, len(dispatcher.commands))
	for _, envelope := range dispatcher.commands {
		var payload deliverycmd.Payload
		if err := actorlayer.UnmarshalPayload(envelope.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		payloads = append(payloads, payload)
	}
	return payloads
}

func TestInboundTurnExecutor_SubmitSessionTurn(t *testing.T) {
	dispatcher := &fakeTurnDispatcher{}
	executor := newInboundTurnExecutor(dispatcher)

	receipt, err := executor.SubmitSessionTurn(context.Background(), turncmd.SessionTurnPayload{
		Text: "test",
		Locator: baldasession.SessionLocator{
			ChannelType: "telegram",
			AddressKey:  "9001:0",
			SessionID:   "s-123",
		},
		Source: turncmd.SourceTelegram,
	})
	if err != nil {
		t.Fatalf("SubmitSessionTurn() error = %v", err)
	}
	if receipt == nil {
		t.Fatal("receipt is nil")
	}

	dispatcher.commandsMu.Lock()
	defer dispatcher.commandsMu.Unlock()
	if len(dispatcher.commands) != 1 {
		t.Fatalf("dispatched commands = %d, want 1", len(dispatcher.commands))
	}
}

func TestInboundTurnExecutor_SubmitWebhookTask(t *testing.T) {
	dispatcher := &fakeTurnDispatcher{}
	executor := newInboundTurnExecutor(dispatcher)

	receipt, jobID, err := executor.SubmitWebhookTask(context.Background(), turncmd.SessionTurnPayload{
		Text: "webhook task",
		Locator: baldasession.SessionLocator{
			ChannelType: "telegram",
			AddressKey:  "9001:0",
			SessionID:   "s-123",
		},
		Source: turncmd.SourceWebhook,
	}, "route1", "req-123")
	if err != nil {
		t.Fatalf("SubmitWebhookTask() error = %v", err)
	}
	if receipt == nil {
		t.Fatal("receipt is nil")
	}
	if strings.TrimSpace(jobID) == "" {
		t.Fatal("jobID is empty")
	}

	dispatcher.commandsMu.Lock()
	defer dispatcher.commandsMu.Unlock()
	if len(dispatcher.commands) != 1 {
		t.Fatalf("dispatched commands = %d, want 1", len(dispatcher.commands))
	}
}

func (*fakeTelegramQuestionStore) PendingQuestionAnswerIDs(context.Context, string, int) ([]string, error) {
	return nil, nil
}
func (*fakeTelegramQuestionStore) MarkQuestionAnswerAdmitted(context.Context, string) error {
	return nil
}
func (*fakeTelegramQuestionStore) MarkQuestionAnswerControlsCleared(context.Context, string, questioncmd.DeliveryRef) error {
	return nil
}
