package jobexec

import (
	"context"
	"sync"

	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

type webhookDispatchFixture struct {
	mu        sync.Mutex
	attempts  []actorlayer.Envelope
	accepted  map[string]bool
	failNext  error
	onSuccess func()
}

func (f *webhookDispatchFixture) Dispatch(_ context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	f.mu.Lock()
	f.attempts = append(f.attempts, env)
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		f.mu.Unlock()
		return nil, err
	}
	if f.accepted == nil {
		f.accepted = make(map[string]bool)
	}
	duplicate := f.accepted[env.DedupeKey]
	f.accepted[env.DedupeKey] = true
	callback := f.onSuccess
	f.mu.Unlock()
	if callback != nil {
		callback()
	}
	return &actortransport.DispatchReceipt{MsgID: env.ID, Duplicate: duplicate}, nil
}
