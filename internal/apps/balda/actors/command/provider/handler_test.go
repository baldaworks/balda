package provider

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/baldaworks/balda/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/internal/apps/balda/providerapp"
	"github.com/baldaworks/balda/internal/apps/balda/session"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

type testDispatcher struct {
	mu        sync.Mutex
	envelopes []actorlayer.Envelope
}

func (d *testDispatcher) Dispatch(_ context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.envelopes = append(d.envelopes, env)
	return &actortransport.DispatchReceipt{}, nil
}

func (d *testDispatcher) lastDelivery(t *testing.T) deliverycmd.Payload {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.envelopes) == 0 {
		t.Fatal("expected at least one published delivery envelope")
	}
	var payload deliverycmd.Payload
	if err := json.Unmarshal(d.envelopes[len(d.envelopes)-1].Payload.Data, &payload); err != nil {
		t.Fatalf("unmarshal delivery payload: %v", err)
	}
	return payload
}

type testSessionReader struct {
	info session.TopicSessionInfo
	err  error
}

func (r *testSessionReader) GetSessionInfo(context.Context, string) (session.TopicSessionInfo, error) {
	return r.info, r.err
}

type testSubmitter struct {
	mu       sync.Mutex
	requests []providerapp.Request
	result   providerapp.Completion
	err      error
}

func (s *testSubmitter) Submit(_ context.Context, req providerapp.Request) (<-chan providerapp.Completion, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, req)
	if s.err != nil {
		return nil, 0, s.err
	}
	ch := make(chan providerapp.Completion, 1)
	ch <- s.result
	close(ch)
	return ch, 0, nil
}

func TestHandlerAccessAndGrammarValidation(t *testing.T) {
	disp := &testDispatcher{}
	sub := &testSubmitter{}
	h := New(&testSessionReader{}, sub, disp)

	// Denied without access.
	if err := h.Handle(t.Context(), actorlayer.Envelope{ID: "env-1"}, commandcmd.Payload{
		Name: "provider", Args: "provider-b",
		Locator: deliverycmd.Locator{ChannelType: "telegram", AddressKey: "1:0", SessionID: "tg-1-0"},
	}); err != nil {
		t.Fatalf("Handle denied: %v", err)
	}
	if got := disp.lastDelivery(t).Text; got != msgDenied {
		t.Fatalf("denied text = %q, want %q", got, msgDenied)
	}

	// Malformed/extra/named arguments return usage without mutation.
	for _, args := range []string{"a b", "provider=b", "model=m", "--provider"} {
		if err := h.Handle(t.Context(), actorlayer.Envelope{ID: "env-u"}, commandcmd.Payload{
			Name: "provider", Args: args,
			Access:     commandcmd.Access{Owner: true},
			Invocation: commandcmd.Invocation{Root: "/balda"},
			Locator:    deliverycmd.Locator{ChannelType: "slack", AddressKey: "C1:1", SessionID: "sl-1"},
		}); err != nil {
			t.Fatalf("Handle usage(%q): %v", args, err)
		}
		if got := disp.lastDelivery(t).Text; got != "Usage: /balda provider [provider-id]" {
			t.Fatalf("usage(%q) = %q", args, got)
		}
	}
	if len(sub.requests) != 0 {
		t.Fatalf("submitter calls = %d, want 0", len(sub.requests))
	}
}

func TestHandlerReadBareProvider(t *testing.T) {
	disp := &testDispatcher{}
	reader := &testSessionReader{info: session.TopicSessionInfo{
		ProviderID: "provider-a", Model: "model-a", Outcome: "context_preserved", Recovery: sessionRecoveryReady,
	}}
	submitter := &testSubmitter{}
	h := New(reader, submitter, disp)

	if err := h.Handle(t.Context(), actorlayer.Envelope{ID: "env-read"}, commandcmd.Payload{
		Name: "provider", Access: commandcmd.Access{Owner: true},
		Locator: deliverycmd.Locator{ChannelType: "telegram", AddressKey: "1:0", SessionID: "tg-1-0"},
	}); err != nil {
		t.Fatalf("Handle read: %v", err)
	}
	got := disp.lastDelivery(t).Text
	if !strings.Contains(got, "Provider: provider-a.") || !strings.Contains(got, "Model: model-a.") || !strings.Contains(got, "context_preserved") {
		t.Fatalf("read response = %q", got)
	}
	if len(submitter.requests) != 0 {
		t.Fatalf("bare /provider submitted work: %+v", submitter.requests)
	}
}

func TestHandlerSwitchOutcomesAndSecretExclusion(t *testing.T) {
	cases := []struct {
		name     string
		comp     providerapp.Completion
		wantText string
	}{
		{
			name: "preserved",
			comp: providerapp.Completion{Result: session.ProviderSwitchResult{
				Status: session.ProviderSwitchSwitchedPreserved, ProviderID: "provider-b", EffectiveModel: "model-b",
			}},
			wantText: "Conversation context was preserved.",
		},
		{
			name: "reset fallback explicitly reported",
			comp: providerapp.Completion{Result: session.ProviderSwitchResult{
				Status: session.ProviderSwitchSwitchedReset, ProviderID: "provider-b", EffectiveModel: "model-b",
			}},
			wantText: "Conversation context was reset in a fresh session epoch.",
		},
		{
			name: "error does not leak raw secret",
			comp: providerapp.Completion{
				Result: session.ProviderSwitchResult{Status: session.ProviderSwitchUnavailable},
				Err:    errors.New("raw provider error sk-secret-value"),
			},
			wantText: msgUnavailable,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			disp := &testDispatcher{}
			sub := &testSubmitter{result: tc.comp}
			h := New(&testSessionReader{}, sub, disp)
			if err := h.Handle(t.Context(), actorlayer.Envelope{ID: "env-" + tc.name}, commandcmd.Payload{
				Name: "provider", Args: "provider-b", Access: commandcmd.Access{Collaborator: true},
				Locator: deliverycmd.Locator{ChannelType: "zulip", AddressKey: "s:t", SessionID: "zu-1"},
			}); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			got := disp.lastDelivery(t).Text
			if !strings.Contains(got, tc.wantText) {
				t.Fatalf("response = %q, want substring %q", got, tc.wantText)
			}
			if strings.Contains(got, "sk-secret") {
				t.Fatalf("response leaked secret: %q", got)
			}
		})
	}
}
