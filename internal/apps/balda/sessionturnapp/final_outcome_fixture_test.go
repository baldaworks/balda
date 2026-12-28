package sessionturnapp

import (
	"context"

	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

type finalOutcomeDispatcher struct {
	err       error
	envelopes []actorlayer.Envelope
}

func (d *finalOutcomeDispatcher) Dispatch(_ context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	if d.err != nil {
		return nil, d.err
	}
	d.envelopes = append(d.envelopes, env)
	return &actortransport.DispatchReceipt{}, nil
}
