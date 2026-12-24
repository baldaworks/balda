package model

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/internal/apps/balda/modelapp"
	"github.com/baldaworks/balda/internal/apps/balda/modelfmt"
	"github.com/baldaworks/balda/internal/apps/balda/session"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

const testSessionID = "session-a"

type testInspector struct {
	mu       sync.Mutex
	response modelfmt.Response
	err      error
	calls    []string
}

func (i *testInspector) Inspect(_ context.Context, sessionID string) (modelfmt.Response, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.calls = append(i.calls, sessionID)
	return i.response, i.err
}

func (i *testInspector) callCount() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.calls)
}

type testRegistry struct {
	mu          sync.Mutex
	transport   string
	messageType deliveryfmt.MessageType
	descriptor  deliveryfmt.MessageType
	response    modelfmt.Response
	calls       int
	err         error
	text        string
	empty       bool
}

func (r *testRegistry) RenderStructured(
	_ context.Context,
	transport string,
	typ deliveryfmt.MessageType,
	env any,
) (deliveryfmt.StructuredPresentation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.transport = transport
	r.messageType = typ
	r.descriptor = ""
	r.response = modelfmt.Response{}
	if r.err != nil {
		return deliveryfmt.StructuredPresentation{}, r.err
	}
	typed, ok := env.(deliveryfmt.StructuredEnvelope[modelfmt.Response])
	if !ok {
		return deliveryfmt.StructuredPresentation{}, errors.New("unexpected envelope type")
	}
	r.descriptor = typed.Descriptor.Type
	r.response = typed.Body
	text := r.text
	if text == "" && !r.empty {
		text = "formatted-model"
	}
	return deliveryfmt.StructuredPresentation{Text: text, DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, nil
}

type testRegistrySnapshot struct {
	transport   string
	messageType deliveryfmt.MessageType
	descriptor  deliveryfmt.MessageType
	response    modelfmt.Response
	calls       int
	err         error
	text        string
	empty       bool
}

func (r *testRegistry) snapshot() testRegistrySnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return testRegistrySnapshot{
		transport: r.transport, messageType: r.messageType, descriptor: r.descriptor,
		response: r.response, calls: r.calls, err: r.err, text: r.text, empty: r.empty,
	}
}

type testSubmitter struct {
	mu        sync.Mutex
	requests  []modelapp.Request
	result    modelapp.Completion
	resultCh  <-chan modelapp.Completion
	nilResult bool
	err       error
}

func (s *testSubmitter) Submit(_ context.Context, request modelapp.Request) (<-chan modelapp.Completion, int, error) {
	s.mu.Lock()
	s.requests = append(s.requests, request)
	resultCh, result, nilResult, err := s.resultCh, s.result, s.nilResult, s.err
	s.mu.Unlock()
	if err != nil {
		return nil, 0, err
	}
	if nilResult {
		return nil, 1, nil
	}
	if resultCh != nil {
		return resultCh, 1, nil
	}
	completion := make(chan modelapp.Completion, 1)
	completion <- result
	close(completion)
	return completion, 1, nil
}

func (s *testSubmitter) snapshot() []modelapp.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]modelapp.Request(nil), s.requests...)
}

type testDispatcher struct {
	mu        sync.Mutex
	envelopes []actorlayer.Envelope
	contexts  []context.Context
	block     <-chan struct{}
	err       error
}

func (d *testDispatcher) Dispatch(ctx context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	if d.block != nil {
		select {
		case <-d.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if d.err != nil {
		return nil, d.err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.envelopes = append(d.envelopes, env)
	d.contexts = append(d.contexts, ctx)
	return &actortransport.DispatchReceipt{}, nil
}

func (d *testDispatcher) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.envelopes)
}

func (d *testDispatcher) last(t *testing.T) (actorlayer.Envelope, deliverycmd.Payload) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.envelopes) == 0 {
		t.Fatal("no delivery envelope")
	}
	env := d.envelopes[len(d.envelopes)-1]
	var payload deliverycmd.Payload
	if err := json.Unmarshal(env.Payload.Data, &payload); err != nil {
		t.Fatalf("decode delivery: %v", err)
	}
	return env, payload
}

func (d *testDispatcher) lastContext(t *testing.T) context.Context {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.contexts) == 0 {
		t.Fatal("no delivery context")
	}
	return d.contexts[len(d.contexts)-1]
}

func sampleReadResponse() modelfmt.Response {
	return modelfmt.Response{
		HasRequestedModel: true,
		RequestedModel:    "model-requested",
		ActiveModel:       "model-requested",
		ActiveModelKind:   modelfmt.ActiveModelKindProviderObserved,
		AvailableModels: []modelfmt.AvailableModel{
			{ID: "model-requested", Label: "Model Requested", Active: true, Requested: true},
			{ID: "model-other", Label: "Model Other"},
		},
	}
}

func TestHandleAuthorizesBeforeProtectedWork(t *testing.T) {
	for _, test := range []struct {
		name   string
		access commandcmd.Access
		want   bool
	}{
		{name: "denied"},
		{name: "session commands", access: commandcmd.Access{SessionCommands: true}, want: true},
		{name: "owner", access: commandcmd.Access{Owner: true}, want: true},
		{name: "collaborator", access: commandcmd.Access{Collaborator: true}, want: true},
		{name: "workspace member", access: commandcmd.Access{WorkspaceMember: true}, want: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			inspector := &testInspector{response: sampleReadResponse()}
			models := &testSubmitter{}
			registry := &testRegistry{}
			dispatcher := &testDispatcher{}
			payload := modelPayload("")
			payload.Access = test.access
			if err := New(inspector, models, registry, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-1"}, payload); err != nil {
				t.Fatal(err)
			}
			if got := inspector.callCount(); (got == 1) != test.want {
				t.Fatalf("inspect calls = %d, authorized=%t", got, test.want)
			}
			_, delivered := dispatcher.last(t)
			if !test.want {
				if delivered.Text != msgDenied || registry.snapshot().calls != 0 {
					t.Fatalf("denied delivery = %q registry calls=%d", delivered.Text, registry.snapshot().calls)
				}
			} else if delivered.Text != "formatted-model" || delivered.Mode != deliverycmd.ModeMarkdown ||
				delivered.DeliveryFormat != deliveryfmt.DeliveryFormatMarkdown {
				t.Fatalf("structured read delivery = %+v", delivered)
			}
			if len(models.snapshot()) != 0 {
				t.Fatal("bare command submitted a model operation")
			}
		})
	}
}

func TestHandleRejectsMalformedTargetWithoutProtectedWork(t *testing.T) {
	for _, args := range []string{"model-a model-b", "model=model-a", "provider=model-a", "--model"} {
		t.Run(args, func(t *testing.T) {
			inspector, models, registry, dispatcher := &testInspector{}, &testSubmitter{}, &testRegistry{}, &testDispatcher{}
			if err := New(inspector, models, registry, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-1"}, modelPayload(args)); err != nil {
				t.Fatal(err)
			}
			if inspector.callCount() != 0 || len(models.snapshot()) != 0 || registry.snapshot().calls != 0 {
				t.Fatal("malformed command reached protected work")
			}
			env, delivered := dispatcher.last(t)
			if delivered.Text != "Usage: /model [model-id]" || env.DedupeKey != "op-1:delivery:model-usage" {
				t.Fatalf("usage delivery = %q, %q", delivered.Text, env.DedupeKey)
			}
		})
	}
}

func TestHandleDeniedTargetPerformsNoProtectedWork(t *testing.T) {
	inspector, models, registry, dispatcher := &testInspector{}, &testSubmitter{}, &testRegistry{}, &testDispatcher{}
	payload := modelPayload("target-secret")
	payload.Access = commandcmd.Access{}
	if err := New(inspector, models, registry, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-denied"}, payload); err != nil {
		t.Fatal(err)
	}
	if inspector.callCount() != 0 || len(models.snapshot()) != 0 || registry.snapshot().calls != 0 {
		t.Fatal("denied target reached protected work")
	}
	_, delivered := dispatcher.last(t)
	if delivered.Text != msgDenied || strings.Contains(delivered.Text, "target-secret") {
		t.Fatalf("denied delivery = %q", delivered.Text)
	}
}

func TestHandleReadRendersStructuredModelResponse(t *testing.T) {
	response := sampleReadResponse()
	inspector := &testInspector{response: response}
	models, registry, dispatcher := &testSubmitter{}, &testRegistry{}, &testDispatcher{}
	payload := modelPayload("  \t ")
	payload.Locator.ChannelType = "Telegram"
	payload.Locator.SessionID = "session-42"
	if err := New(inspector, models, registry, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-read"}, payload); err != nil {
		t.Fatal(err)
	}
	if len(inspector.calls) != 1 || inspector.calls[0] != "session-42" {
		t.Fatalf("inspector calls = %v", inspector.calls)
	}
	gotRegistry := registry.snapshot()
	if gotRegistry.calls != 1 || gotRegistry.transport != "telegram" ||
		gotRegistry.messageType != modelfmt.ResponseDescriptor.Type ||
		gotRegistry.descriptor != modelfmt.ResponseDescriptor.Type ||
		!reflect.DeepEqual(gotRegistry.response, response) {
		t.Fatalf("registry call = %+v", gotRegistry)
	}
	env, delivered := dispatcher.last(t)
	if delivered.Text != "formatted-model" || delivered.Mode != deliverycmd.ModeMarkdown ||
		delivered.DeliveryFormat != deliveryfmt.DeliveryFormatMarkdown ||
		env.DedupeKey != "op-read:delivery:model-current" {
		t.Fatalf("structured delivery = %q, %+v, %q", delivered.Text, delivered, env.DedupeKey)
	}
	if len(models.snapshot()) != 0 {
		t.Fatal("bare read submitted a model operation")
	}
}

func TestHandleReadFailuresRemainPlainAndFailClosed(t *testing.T) {
	tests := []struct {
		name      string
		inspector *testInspector
		text      string
	}{
		{name: "lookup failed", inspector: &testInspector{err: errors.New("secret database failure")}, text: msgUnavailable},
		{name: "recovery error", inspector: &testInspector{err: session.ErrRuntimeRecoveryRequired}, text: msgRecoveryRequired},
		{name: "wrapped recovery error", inspector: &testInspector{err: errors.Join(session.ErrRuntimeRecoveryRequired, errors.New("secret"))}, text: msgRecoveryRequired},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			models, registry, dispatcher := &testSubmitter{}, &testRegistry{}, &testDispatcher{}
			if err := New(test.inspector, models, registry, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-1"}, modelPayload("")); err != nil {
				t.Fatal(err)
			}
			if test.inspector.callCount() != 1 || registry.snapshot().calls != 0 || len(models.snapshot()) != 0 {
				t.Fatalf("failure calls inspector=%d registry=%d submit=%d",
					test.inspector.callCount(), registry.snapshot().calls, len(models.snapshot()))
			}
			env, delivered := dispatcher.last(t)
			if delivered.Text != test.text || env.DedupeKey != "op-1:delivery:model-unavailable" &&
				env.DedupeKey != "op-1:delivery:model-recovery-required" {
				t.Fatalf("failure delivery = %q, %q", delivered.Text, env.DedupeKey)
			}
			if strings.Contains(delivered.Text, "secret") {
				t.Fatalf("failure leaked secret: %q", delivered.Text)
			}
		})
	}

	t.Run("nil inspector", func(t *testing.T) {
		dispatcher := &testDispatcher{}
		if err := New(nil, &testSubmitter{}, &testRegistry{}, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-1"}, modelPayload("")); err != nil {
			t.Fatal(err)
		}
		_, delivered := dispatcher.last(t)
		if delivered.Text != msgUnavailable {
			t.Fatalf("nil inspector delivery = %q", delivered.Text)
		}
	})
}

func TestHandleReadStructuredFailClosedWithoutPlainFallback(t *testing.T) {
	invalid := sampleReadResponse()
	invalid.ActiveModel = "missing"
	tests := []struct {
		name      string
		inspector *testInspector
		registry  *testRegistry
	}{
		{name: "missing registry", inspector: &testInspector{response: sampleReadResponse()}, registry: nil},
		{name: "registry error", inspector: &testInspector{response: sampleReadResponse()}, registry: &testRegistry{err: errors.New("renderer unavailable")}},
		{name: "empty presentation", inspector: &testInspector{response: sampleReadResponse()}, registry: &testRegistry{empty: true}},
		{name: "invalid response", inspector: &testInspector{response: invalid}, registry: &testRegistry{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dispatcher := &testDispatcher{}
			var registry deliveryfmt.StructuredMessageRegistry
			if test.registry != nil {
				registry = test.registry
			}
			err := New(test.inspector, &testSubmitter{}, registry, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-1"}, modelPayload(""))
			if err == nil || !actorlayer.IsRetryableError(err) {
				t.Fatalf("Handle() error = %v, want retryable transient error", err)
			}
			if dispatcher.count() != 0 {
				t.Fatalf("fail-closed delivery count = %d, want 0", dispatcher.count())
			}
		})
	}
}

func TestHandleMapsEveryModelResult(t *testing.T) {
	for _, test := range []struct {
		name       string
		result     session.ModelChangeResult
		err        error
		text       string
		suffix     string
		structured bool
		outcome    string
		effective  string
	}{
		{name: "changed live", result: session.ModelChangeResult{Status: session.ModelChangeChangedLive, EffectiveModel: "model-next"}, suffix: "model-changed-live", structured: true, outcome: modelfmt.OutcomeChangedLive, effective: "model-next"},
		{name: "changed replacement", result: session.ModelChangeResult{Status: session.ModelChangeChangedReplacement, EffectiveModel: "model-next"}, suffix: "model-changed-replacement", structured: true, outcome: modelfmt.OutcomeChangedReplacement, effective: "model-next"},
		{name: "live missing effective model", result: session.ModelChangeResult{Status: session.ModelChangeChangedLive}, text: msgUnavailable, suffix: "model-unavailable"},
		{name: "replacement missing effective model", result: session.ModelChangeResult{Status: session.ModelChangeChangedReplacement}, text: msgUnavailable, suffix: "model-unavailable"},
		{name: "unsupported", result: session.ModelChangeResult{Status: session.ModelChangeUnsupported}, text: msgUnsupported, suffix: "model-unsupported"},
		{name: "incompatible", result: session.ModelChangeResult{Status: session.ModelChangeIncompatible}, text: msgIncompatible, suffix: "model-incompatible"},
		{name: "rejected", result: session.ModelChangeResult{Status: session.ModelChangeRejected, Reason: "secret provider reason"}, text: msgRejected, suffix: "model-rejected"},
		{name: "busy", result: session.ModelChangeResult{Status: session.ModelChangeBusy}, text: msgBusy, suffix: "model-busy"},
		{name: "conflict", result: session.ModelChangeResult{Status: session.ModelChangeConflict}, text: msgConflict, suffix: "model-conflict"},
		{name: "unavailable", result: session.ModelChangeResult{Status: session.ModelChangeUnavailable}, text: msgUnavailable, suffix: "model-unavailable"},
		{name: "recovery", result: session.ModelChangeResult{Status: session.ModelChangeRecoveryRequired}, text: msgRecoveryRequired, suffix: "model-recovery-required"},
		{name: "recovery beats error", result: session.ModelChangeResult{Status: session.ModelChangeRecoveryRequired}, err: errors.New("secret provider error"), text: msgRecoveryRequired, suffix: "model-recovery-required"},
		{name: "error without recovery", result: session.ModelChangeResult{Status: session.ModelChangeRejected}, err: errors.New("secret provider error"), text: msgUnavailable, suffix: "model-unavailable"},
		{name: "unknown", result: session.ModelChangeResult{Status: "future", EffectiveModel: "secret-model"}, text: msgUnavailable, suffix: "model-unavailable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			models := &testSubmitter{result: modelapp.Completion{Result: test.result, Err: test.err}}
			registry, dispatcher := &testRegistry{}, &testDispatcher{}
			if err := New(&testInspector{}, models, registry, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-1"}, modelPayload("target-secret")); err != nil {
				t.Fatal(err)
			}
			env, delivered := dispatcher.last(t)
			if env.DedupeKey != "op-1:delivery:"+test.suffix {
				t.Fatalf("dedupe key = %q, want suffix %q", env.DedupeKey, test.suffix)
			}
			gotRegistry := registry.snapshot()
			if test.structured {
				if gotRegistry.calls != 1 || gotRegistry.response.Change == nil ||
					gotRegistry.response.Change.Outcome != test.outcome ||
					gotRegistry.response.Change.EffectiveModel != test.effective ||
					!gotRegistry.response.Change.ContextPreserved ||
					len(gotRegistry.response.AvailableModels) != 0 ||
					gotRegistry.response.ActiveModel != "" || gotRegistry.response.HasRequestedModel {
					t.Fatalf("structured change response = %+v", gotRegistry.response)
				}
				if delivered.Text != "formatted-model" || delivered.Mode != deliverycmd.ModeMarkdown ||
					delivered.DeliveryFormat != deliveryfmt.DeliveryFormatMarkdown {
					t.Fatalf("structured delivery = %+v", delivered)
				}
			} else if gotRegistry.calls != 0 || delivered.Text != test.text || delivered.Mode == deliverycmd.ModeMarkdown {
				t.Fatalf("plain delivery = %q, registry=%d", delivered.Text, gotRegistry.calls)
			}
			if strings.Contains(delivered.Text, "target-secret") && test.structured {
				t.Fatalf("structured delivery leaked target: %q", delivered.Text)
			}
			if strings.Contains(delivered.Text, "provider error") || strings.Contains(delivered.Text, "secret") {
				t.Fatalf("delivery leaked protected input: %q", delivered.Text)
			}
			requests := models.snapshot()
			if len(requests) != 1 || requests[0].SessionID != testSessionID || requests[0].Model != "target-secret" {
				t.Fatalf("request = %+v", requests)
			}
		})
	}
}

func TestHandleChangeStructuredFailClosedWithoutPlainFallback(t *testing.T) {
	for _, test := range []struct {
		name     string
		registry *testRegistry
	}{
		{name: "missing registry", registry: nil},
		{name: "registry error", registry: &testRegistry{err: errors.New("renderer unavailable")}},
		{name: "empty presentation", registry: &testRegistry{empty: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			models := &testSubmitter{result: modelapp.Completion{Result: session.ModelChangeResult{
				Status: session.ModelChangeChangedLive, EffectiveModel: "model-next",
			}}}
			dispatcher := &testDispatcher{}
			var registry deliveryfmt.StructuredMessageRegistry
			if test.registry != nil {
				registry = test.registry
			}
			err := New(&testInspector{}, models, registry, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-1"}, modelPayload("model-next"))
			if err == nil || !actorlayer.IsRetryableError(err) {
				t.Fatalf("Handle() error = %v, want retryable transient error", err)
			}
			if dispatcher.count() != 0 {
				t.Fatalf("fail-closed delivery count = %d, want 0", dispatcher.count())
			}
			if len(models.snapshot()) != 1 {
				t.Fatalf("submit calls = %d, want 1", len(models.snapshot()))
			}
		})
	}
}

func TestHandleMapsSubmissionFailuresAndCanceledCompletion(t *testing.T) {
	for _, test := range []struct {
		name   string
		models *testSubmitter
		text   string
	}{
		{name: "queue conflict", models: &testSubmitter{err: modelapp.ErrConflict}, text: msgConflict},
		{name: "service unavailable", models: &testSubmitter{err: errors.New("secret admission failure")}, text: msgUnavailable},
		{name: "nil completion", models: &testSubmitter{nilResult: true}, text: msgUnavailable},
		{name: "closed completion", models: &testSubmitter{resultCh: closedCompletion()}, text: msgUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			dispatcher := &testDispatcher{}
			if err := New(&testInspector{}, test.models, &testRegistry{}, dispatcher).Handle(t.Context(), actorlayer.Envelope{ID: "op-1"}, modelPayload("model-next")); err != nil {
				t.Fatal(err)
			}
			_, delivered := dispatcher.last(t)
			if delivered.Text != test.text || strings.Contains(delivered.Text, "secret") {
				t.Fatalf("delivery = %q", delivered.Text)
			}
		})
	}

	waiting := make(chan modelapp.Completion)
	models, dispatcher := &testSubmitter{resultCh: waiting}, &testDispatcher{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := New(&testInspector{}, models, nil, dispatcher).Handle(ctx, actorlayer.Envelope{ID: "op-1"}, modelPayload("model-next")); err != nil {
		t.Fatal(err)
	}
	_, delivered := dispatcher.last(t)
	if delivered.Text != msgUnavailable {
		t.Fatalf("canceled delivery = %q", delivered.Text)
	}
}

func TestModelOperationIDIsVersionedBoundedAndStable(t *testing.T) {
	const want = "model-command:v1:71a0ef7195df486543f63f0cb1dff83ee245c10fb566219b128a7fa99a8bbbac"
	if got := modelOperationID("op-1"); got != want {
		t.Fatalf("modelOperationID() = %q, want %q", got, want)
	}
	if got := modelOperationID("op-2"); got == want {
		t.Fatal("different envelope IDs collided")
	}
	if len(want) > 128 {
		t.Fatalf("operation ID length = %d", len(want))
	}
}

func TestConcurrentRedeliveryUsesOneSemanticOperation(t *testing.T) {
	models := &deduplicatingSubmitter{seen: make(map[string]modelapp.Completion)}
	registry := &testRegistry{}
	dispatcher := &testDispatcher{}
	handler := New(&testInspector{}, models, registry, dispatcher)
	const calls = 32
	var wg sync.WaitGroup
	for range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := handler.Handle(context.Background(), actorlayer.Envelope{ID: "same-envelope"}, modelPayload("model-next")); err != nil {
				t.Errorf("Handle() = %v", err)
			}
		}()
	}
	wg.Wait()
	if models.mutations.Load() != 1 {
		t.Fatalf("semantic mutations = %d, want 1", models.mutations.Load())
	}
	if models.wrongSession.Load() != 0 {
		t.Fatalf("wrong-session submissions = %d", models.wrongSession.Load())
	}
	if registry.snapshot().calls != calls {
		t.Fatalf("structured renders = %d, want %d", registry.snapshot().calls, calls)
	}
	if dispatcher.count() != calls {
		t.Fatalf("structured deliveries = %d, want %d", dispatcher.count(), calls)
	}
}

type deduplicatingSubmitter struct {
	mu           sync.Mutex
	seen         map[string]modelapp.Completion
	mutations    atomic.Int32
	wrongSession atomic.Int32
}

func (s *deduplicatingSubmitter) Submit(_ context.Context, request modelapp.Request) (<-chan modelapp.Completion, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if request.SessionID != testSessionID {
		s.wrongSession.Add(1)
	}
	completion, ok := s.seen[request.OperationID]
	if !ok {
		s.mutations.Add(1)
		completion = modelapp.Completion{Result: session.ModelChangeResult{Status: session.ModelChangeChangedLive, EffectiveModel: "model-next"}}
		s.seen[request.OperationID] = completion
	}
	result := make(chan modelapp.Completion, 1)
	result <- completion
	close(result)
	return result, 0, nil
}

func modelPayload(args string) commandcmd.Payload {
	return commandcmd.Payload{
		Version: commandcmd.SchemaVersion,
		Name:    commandName,
		Args:    args,
		Locator: deliverycmd.Locator{ChannelType: "telegram", AddressKey: "chat:topic", AddressJSON: `{}`, SessionID: testSessionID},
		Access:  commandcmd.Access{SessionCommands: true},
	}
}

func closedCompletion() <-chan modelapp.Completion {
	completion := make(chan modelapp.Completion)
	close(completion)
	return completion
}

func TestHandleCanceledCompletionDoesNotWait(t *testing.T) {
	waiting := make(chan modelapp.Completion)
	models, dispatcher := &testSubmitter{resultCh: waiting}, &testDispatcher{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- New(&testInspector{}, models, nil, dispatcher).Handle(ctx, actorlayer.Envelope{ID: "op-1"}, modelPayload("model-next"))
	}()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Handle did not stop after cancellation")
	}
}

func TestCancellationPrefersReadyRecoveryAndUsesBoundedDetachedDelivery(t *testing.T) {
	completion := make(chan modelapp.Completion, 1)
	completion <- modelapp.Completion{
		Result: session.ModelChangeResult{Status: session.ModelChangeRecoveryRequired},
		Err:    errors.New("secret provider uncertainty"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dispatcher := &testDispatcher{}
	handler := New(&testInspector{}, &testSubmitter{resultCh: completion}, nil, dispatcher)
	handler.deliveryTimeout = 100 * time.Millisecond
	if err := handler.Handle(ctx, actorlayer.Envelope{ID: "op-1"}, modelPayload("target-secret")); err != nil {
		t.Fatal(err)
	}
	_, delivered := dispatcher.last(t)
	if delivered.Text != msgRecoveryRequired || strings.Contains(delivered.Text, "secret") {
		t.Fatalf("delivery = %q", delivered.Text)
	}
	deliveryCtx := dispatcher.lastContext(t)
	select {
	case <-deliveryCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("detached delivery context was not canceled after dispatch")
	}
}

func TestCanceledContextCanDeliverUnavailable(t *testing.T) {
	completion := make(chan modelapp.Completion, 1)
	completion <- modelapp.Completion{Err: context.Canceled}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dispatcher := &testDispatcher{}
	handler := New(&testInspector{}, &testSubmitter{resultCh: completion}, nil, dispatcher)
	handler.deliveryTimeout = 100 * time.Millisecond
	if err := handler.Handle(ctx, actorlayer.Envelope{ID: "op-1"}, modelPayload("model-next")); err != nil {
		t.Fatal(err)
	}
	_, delivered := dispatcher.last(t)
	if delivered.Text != msgUnavailable {
		t.Fatalf("delivery = %q", delivered.Text)
	}
}

func TestDetachedDeliveryTimeoutAndFailureRemainRetryable(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		dispatcher := &testDispatcher{block: make(chan struct{})}
		handler := New(&testInspector{}, &testSubmitter{result: modelapp.Completion{Result: session.ModelChangeResult{Status: session.ModelChangeUnavailable}}}, nil, dispatcher)
		handler.deliveryTimeout = 10 * time.Millisecond
		started := time.Now()
		err := handler.Handle(ctx, actorlayer.Envelope{ID: "op-1"}, modelPayload("model-next"))
		if !actorlayer.IsRetryableError(err) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Handle() = %v, want retryable deadline", err)
		}
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("detached delivery elapsed = %v", elapsed)
		}
	})

	t.Run("dispatcher failure", func(t *testing.T) {
		wantErr := errors.New("secret dispatch failure")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		dispatcher := &testDispatcher{err: wantErr}
		handler := New(&testInspector{}, &testSubmitter{result: modelapp.Completion{Result: session.ModelChangeResult{Status: session.ModelChangeUnavailable}}}, nil, dispatcher)
		err := handler.Handle(ctx, actorlayer.Envelope{ID: "op-1"}, modelPayload("model-next"))
		if !actorlayer.IsRetryableError(err) || !errors.Is(err, wantErr) {
			t.Fatalf("Handle() = %v, want retryable dispatcher failure", err)
		}
	})
}
