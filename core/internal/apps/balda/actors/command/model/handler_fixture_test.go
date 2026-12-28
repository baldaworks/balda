package model

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

const testSessionID = "session-a"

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

func modelPayload(args string) commandcmd.Payload {
	return commandcmd.Payload{
		Version: commandcmd.SchemaVersion,
		Name:    commandName,
		Args:    args,
		Locator: deliverycmd.Locator{ChannelType: "telegram", AddressKey: "chat:topic", AddressJSON: `{}`, SessionID: testSessionID},
		Access:  commandcmd.Access{SessionCommands: true},
	}
}
