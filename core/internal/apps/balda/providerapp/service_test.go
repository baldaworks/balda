//go:build unit || (!integration && !e2e)

package providerapp

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/appports"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
)

type fakeTurnQueue struct {
	mu       sync.Mutex
	tasks    []appports.TurnTask
	enqErr   error
	position int
}

func (q *fakeTurnQueue) Enqueue(_ context.Context, task appports.TurnTask) (<-chan error, int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.enqErr != nil {
		return nil, 0, q.enqErr
	}
	q.tasks = append(q.tasks, task)
	ch := make(chan error, 1)
	go func() {
		ch <- task.Run(context.Background())
		close(ch)
	}()
	return ch, q.position, nil
}

func (q *fakeTurnQueue) CancelSession(baldasession.SessionLocator, bool) (bool, int, error) {
	return false, 0, nil
}

type fakeSwitcher struct {
	mu       sync.Mutex
	requests []baldasession.ProviderSwitchRequest
	result   baldasession.ProviderSwitchResult
	err      error
}

func (s *fakeSwitcher) SwitchProvider(_ context.Context, req baldasession.ProviderSwitchRequest) (baldasession.ProviderSwitchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, req)
	return s.result, s.err
}

func TestSubmitQueuesNonSteeringTaskAndNormalizesHash(t *testing.T) {
	queue := &fakeTurnQueue{position: 2}
	switcher := &fakeSwitcher{
		result: baldasession.ProviderSwitchResult{
			Status:         baldasession.ProviderSwitchSwitchedPreserved,
			ProviderID:     "provider-b",
			EffectiveModel: "model-b",
			Generation:     3,
		},
	}
	svc := newService(queue, switcher)

	completion, pos, err := svc.Submit(t.Context(), Request{
		OperationID: " op-1 ",
		SessionID:   " sess-1 ",
		ProviderID:  " provider-b ",
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	if pos != 2 {
		t.Fatalf("position = %d, want 2", pos)
	}
	got := <-completion
	if got.Err != nil || got.Result.Status != baldasession.ProviderSwitchSwitchedPreserved || got.Result.ProviderID != "provider-b" {
		t.Fatalf("completion = %+v, want switched_preserved/provider-b", got)
	}

	queue.mu.Lock()
	if len(queue.tasks) != 1 || queue.tasks[0].SessionTurn != nil || queue.tasks[0].SessionID != "sess-1" {
		t.Fatalf("queued tasks = %+v, want 1 non-steering task for sess-1", queue.tasks)
	}
	queue.mu.Unlock()

	switcher.mu.Lock()
	defer switcher.mu.Unlock()
	if len(switcher.requests) != 1 {
		t.Fatalf("switch calls = %d, want 1", len(switcher.requests))
	}
	req := switcher.requests[0]
	wantHash := providerInputHash(Request{OperationID: "op-1", SessionID: "sess-1", ProviderID: "provider-b"})
	if req.OperationID != "op-1" || req.SessionID != "sess-1" || req.TargetProviderID != "provider-b" || req.InputHash != wantHash {
		t.Fatalf("switch request = %+v, want normalized fields and hash %q", req, wantHash)
	}
}

func TestSubmitQueueRejectionHasZeroDownstreamCalls(t *testing.T) {
	cases := []struct {
		name   string
		enqErr error
		want   error
	}{
		{name: "queue full", enqErr: appports.ErrTurnQueueFull, want: ErrConflict},
		{name: "unavailable", enqErr: errors.New("closed"), want: ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			switcher := &fakeSwitcher{}
			svc := newService(&fakeTurnQueue{enqErr: tc.enqErr}, switcher)
			if _, _, err := svc.Submit(t.Context(), Request{
				OperationID: "op-1", SessionID: "sess-1", ProviderID: "provider-b",
			}); !errors.Is(err, tc.want) {
				t.Fatalf("Submit() error = %v, want %v", err, tc.want)
			}
			switcher.mu.Lock()
			defer switcher.mu.Unlock()
			if len(switcher.requests) != 0 {
				t.Fatalf("downstream calls = %d, want 0", len(switcher.requests))
			}
		})
	}
}

func TestSubmitRejectsInvalidRequests(t *testing.T) {
	svc := newService(&fakeTurnQueue{}, &fakeSwitcher{})
	for _, req := range []Request{
		{SessionID: "sess-1", ProviderID: "p"},
		{OperationID: "op-1", ProviderID: "p"},
		{OperationID: "op-1", SessionID: "sess-1"},
	} {
		if _, _, err := svc.Submit(t.Context(), req); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("Submit(%+v) error = %v, want ErrInvalidRequest", req, err)
		}
	}
}
