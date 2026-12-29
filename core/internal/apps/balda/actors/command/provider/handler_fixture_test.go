package provider

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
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
