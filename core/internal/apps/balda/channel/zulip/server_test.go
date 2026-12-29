//go:build unit || (!integration && !e2e)

package zulip

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/rs/zerolog"
)

func TestSupportedCommandsAdvertiseSessionControls(t *testing.T) {
	commands := SupportedCommands()
	for _, want := range []string{"model", "reset", "new"} {
		if !slices.Contains(commands, want) {
			t.Fatalf("SupportedCommands() = %v, want %s", commands, want)
		}
	}
	commands[0] = "mutated"
	if slices.Contains(SupportedCommands(), "mutated") {
		t.Fatal("SupportedCommands returned mutable registry storage")
	}
}

type mockInboundProcessor struct {
	mu           sync.Mutex
	inboundCalls []InboundMessage
	commandCalls []InboundCommand
	inboundErr   error
	commandErr   error
	settlement   turncmd.InboundSettlement
	blockInbound chan struct{}
}

func TestHTTPCallbackUsesExistingTokenCheck(t *testing.T) {
	server := &Server{enabled: true, webhookToken: "expected-token", logger: zerolog.Nop()}
	handler, legacyPath, err := server.HTTPCallback()
	if err != nil {
		t.Fatal(err)
	}
	if legacyPath != "/zulip/webhook" {
		t.Fatalf("legacy path = %q", legacyPath)
	}
	request := httptest.NewRequest(http.MethodPost, "/balda/gateway/zulip/webhook", strings.NewReader(`{"token":"wrong-token"}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
}

func TestHTTPCallbackDisabled(t *testing.T) {
	server := &Server{}
	handler, legacyPath, err := server.HTTPCallback()
	if err != nil || handler != nil || legacyPath != "" {
		t.Fatalf("HTTPCallback() = (%v, %q, %v), want no route", handler, legacyPath, err)
	}
}

func (m *mockInboundProcessor) ProcessInbound(_ context.Context, msg InboundMessage) (turncmd.InboundSettlement, error) {
	if m.blockInbound != nil {
		<-m.blockInbound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inboundCalls = append(m.inboundCalls, msg)
	if m.settlement.Outcome == "" {
		return turncmd.InboundSettlement{Outcome: turncmd.InboundAccepted}, m.inboundErr
	}
	return m.settlement, m.inboundErr
}

func (m *mockInboundProcessor) HandleCommand(_ context.Context, cmd InboundCommand) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.commandCalls = append(m.commandCalls, cmd)
	return m.commandErr
}

func (m *mockInboundProcessor) HandleUnsupportedCommand(_ context.Context, cmd InboundCommand) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.commandCalls = append(m.commandCalls, cmd)
	return m.commandErr
}

func TestServerRejectsInvalidWebhookToken(t *testing.T) {
	handler := &Server{
		webhookToken: "expected-token",
		logger:       zerolog.Nop(),
	}
	req := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(`{
		"token":"wrong-token",
		"message":{"sender_email":"user@example.com"}
	}`))
	rec := httptest.NewRecorder()

	handler.handleWebhook(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestServerRejectsMissingWebhookTokenConfiguration(t *testing.T) {
	handler := &Server{
		logger: zerolog.Nop(),
	}
	req := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(`{
		"token":"provided-token",
		"message":{"sender_email":"user@example.com"}
	}`))
	rec := httptest.NewRecorder()

	handler.handleWebhook(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestServerRejectsUnsupportedWebhookMethod(t *testing.T) {
	handler := &Server{
		webhookToken: "expected-token",
		logger:       zerolog.Nop(),
	}
	req := httptest.NewRequest(http.MethodGet, "/zulip/webhook", nil)
	rec := httptest.NewRecorder()

	handler.handleWebhook(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if got := rec.Header().Get("Allow"); got != http.MethodPost {
		t.Fatalf("Allow = %q, want %q", got, http.MethodPost)
	}
}

func TestServerOnStartRejectsInvalidWebhookPath(t *testing.T) {
	handler := &Server{
		listenAddr:   "127.0.0.1:0",
		webhookPath:  "invalid-path-without-slash",
		webhookToken: "token",
		enabled:      true,
		logger:       zerolog.Nop(),
	}

	err := handler.Start(context.Background())
	if err == nil {
		t.Fatal("Start() error = nil, want invalid webhook path error")
	}
	if !strings.Contains(err.Error(), "balda.zulip.webhook.path") {
		t.Fatalf("Start() error = %v, want path validation message", err)
	}
}

func TestServerRejectsOversizedWebhookBody(t *testing.T) {
	handler := &Server{
		webhookToken: "expected-token",
		logger:       zerolog.Nop(),
	}
	oversizedBody := strings.Repeat("a", zulipWebhookMaxBodyBytes+1)
	req := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(oversizedBody))
	rec := httptest.NewRecorder()

	handler.handleWebhook(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestServerReturnsBusyWhenProcessingSlotsFull(t *testing.T) {
	mockProc := &mockInboundProcessor{
		blockInbound: make(chan struct{}),
	}
	t.Cleanup(func() { close(mockProc.blockInbound) })

	handler := &Server{
		processor:    mockProc,
		webhookToken: "expected-token",
		processSem:   make(chan struct{}, 1),
		logger:       zerolog.Nop(),
	}

	body := `{
		"token":"expected-token",
		"message":{
			"sender_id":101,
			"sender_email":"user@example.com",
			"type":"stream",
			"stream_id":42,
			"subject":"ops",
			"content":"hello"
		}
	}`

	req1 := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(body))
	rec1 := httptest.NewRecorder()
	started := make(chan struct{})
	go func() {
		close(started)
		handler.handleWebhook(rec1, req1)
	}()

	<-started
	time.Sleep(50 * time.Millisecond)

	req2 := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(body))
	rec2 := httptest.NewRecorder()
	handler.handleWebhook(rec2, req2)

	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d for full processing queue", rec2.Code, http.StatusServiceUnavailable)
	}
}

func TestServerIgnoresBotEchoBeforeProcessingQueue(t *testing.T) {
	mockProc := &mockInboundProcessor{}
	handler := &Server{
		processor:    mockProc,
		webhookToken: "expected-token",
		processSem:   make(chan struct{}, 1),
		logger:       zerolog.Nop(),
	}

	body := `{
		"token":"expected-token",
		"bot_email":"bot@example.com",
		"message":{
			"sender_id":999,
			"sender_email":"bot@example.com",
			"type":"stream",
			"stream_id":42,
			"subject":"ops",
			"content":"bot echo"
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(body))
	rec := httptest.NewRecorder()

	handler.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if len(mockProc.inboundCalls) != 0 {
		t.Fatalf("inbound calls = %d, want 0 for bot echo", len(mockProc.inboundCalls))
	}
	if got := len(handler.processSem); got != 0 {
		t.Fatalf("process slot count = %d, want 0", got)
	}
}

type panickingProcessor struct{}

func (panickingProcessor) ProcessInbound(context.Context, InboundMessage) (turncmd.InboundSettlement, error) {
	panic("unexpected processor failure")
}

func (panickingProcessor) HandleCommand(context.Context, InboundCommand) error {
	panic("unexpected processor command failure")
}

func (panickingProcessor) HandleUnsupportedCommand(context.Context, InboundCommand) error {
	panic("unexpected processor unsupported command failure")
}

func TestServerRecoversProcessingPanicAndReleasesSlot(t *testing.T) {
	handler := &Server{
		processor:    panickingProcessor{},
		webhookToken: "expected-token",
		processSem:   make(chan struct{}, 1),
		logger:       zerolog.Nop(),
	}

	body := `{
		"token":"expected-token",
		"message":{
			"sender_id":101,
			"sender_email":"user@example.com",
			"type":"stream",
			"stream_id":42,
			"subject":"ops",
			"content":"hello"
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(body))
	rec := httptest.NewRecorder()

	handler.handleWebhook(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if got := len(handler.processSem); got != 0 {
		t.Fatalf("process slot count = %d, want 0 after recovered panic", got)
	}
}

func TestServerRejectsInvalidAuthenticatedPayload(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{
			name: "missing sender id",
			body: `{"token":"expected-token","message":{"sender_id":0,"sender_email":"user@example.com","type":"stream","stream_id":42}}`,
		},
		{
			name: "missing sender email",
			body: `{"token":"expected-token","message":{"sender_id":101,"sender_email":" ","type":"stream","stream_id":42}}`,
		},
		{
			name: "missing stream id for stream message",
			body: `{"token":"expected-token","message":{"sender_id":101,"sender_email":"user@example.com","type":"stream","stream_id":0}}`,
		},
		{
			name: "unsupported message type",
			body: `{"token":"expected-token","message":{"sender_id":101,"sender_email":"user@example.com","type":"channel"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := &Server{
				webhookToken: "expected-token",
				processSem:   make(chan struct{}, 1),
				logger:       zerolog.Nop(),
			}
			req := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()

			handler.handleWebhook(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
			if got := len(handler.processSem); got != 0 {
				t.Fatalf("process slot count = %d, want 0 for rejected payload", got)
			}
		})
	}
}

func TestValidateZulipWebhookPayloadAllowsEmptyStreamSubject(t *testing.T) {
	err := ValidateWebhookPayload(WebhookPayload{
		Message: WebhookMessage{
			SenderID:    101,
			SenderEmail: "user@example.com",
			Type:        "stream",
			StreamID:    42,
		},
	})
	if err != nil {
		t.Fatalf("ValidateWebhookPayload() error = %v, want nil for empty Zulip topic", err)
	}
}

func TestZulipServerForwardsSkillSelectorAndPromptToProcessor(t *testing.T) {
	mockProc := &mockInboundProcessor{}
	server := NewServer(ServerParams{
		Processor:         mockProc,
		ZulipWebhookToken: "token",
		Logger:            zerolog.Nop(),
	})

	body := `{
		"token":"token",
		"message":{
			"sender_id":101,
			"sender_email":"user@example.com",
			"type":"private",
			"content":"/skill prism:story implement this feature"
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(body))
	rec := httptest.NewRecorder()

	server.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if len(mockProc.commandCalls) != 1 {
		t.Fatalf("command calls = %d, want 1", len(mockProc.commandCalls))
	}
	cmd := mockProc.commandCalls[0]
	if cmd.Command != "skill" {
		t.Fatalf("cmd.Command = %q, want skill", cmd.Command)
	}
	if cmd.Args != "prism:story implement this feature" {
		t.Fatalf("cmd.Args = %q, want selector and prompt", cmd.Args)
	}
	if cmd.SenderID != 101 {
		t.Fatalf("cmd.SenderID = %d, want 101", cmd.SenderID)
	}
	if !cmd.Direct {
		t.Fatal("cmd.Direct = false, want true for private chat")
	}
}

func TestZulipServerForwardsModelTargetToProcessor(t *testing.T) {
	mockProc := &mockInboundProcessor{}
	server := NewServer(ServerParams{
		Processor:         mockProc,
		ZulipWebhookToken: "token",
		Logger:            zerolog.Nop(),
	})

	body := `{
		"token":"token",
		"message":{
			"sender_id":101,
			"sender_email":"user@example.com",
			"type":"private",
			"content":"/model vendor/model-v2"
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(body))
	rec := httptest.NewRecorder()

	server.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if len(mockProc.commandCalls) != 1 {
		t.Fatalf("command calls = %d, want 1", len(mockProc.commandCalls))
	}
	cmd := mockProc.commandCalls[0]
	if cmd.Command != "model" || cmd.Args != "vendor/model-v2" {
		t.Fatalf("command = %+v, want canonical model command and unchanged target", cmd)
	}
}

func TestZulipServerForwardsMessageToProcessor(t *testing.T) {
	mockProc := &mockInboundProcessor{}
	server := NewServer(ServerParams{
		Processor:         mockProc,
		ZulipWebhookToken: "token",
		Logger:            zerolog.Nop(),
	})

	body := `{
		"token":"token",
		"message":{
			"id":42,
			"sender_id":101,
			"sender_email":"user@example.com",
			"type":"stream",
			"stream_id":7,
			"subject":"general",
			"content":"hello world"
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/zulip/webhook", strings.NewReader(body))
	rec := httptest.NewRecorder()

	server.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if len(mockProc.inboundCalls) != 1 {
		t.Fatalf("inbound calls = %d, want 1", len(mockProc.inboundCalls))
	}
	msg := mockProc.inboundCalls[0]
	if msg.Text != "hello world" {
		t.Fatalf("msg.Text = %q, want 'hello world'", msg.Text)
	}
	if msg.MessageID != 42 {
		t.Fatalf("msg.MessageID = %d, want 42", msg.MessageID)
	}
	if msg.SenderID != 101 {
		t.Fatalf("msg.SenderID = %d, want 101", msg.SenderID)
	}
}
