// Package providerapp queues command-neutral provider switches through the
// existing per-session turn admission path.
package providerapp

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/appports"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
)

var (
	// ErrInvalidRequest reports a structurally invalid provider switch request.
	ErrInvalidRequest = errors.New("invalid provider switch request")
	// ErrConflict reports queue-full or conflicting provider switch admission.
	ErrConflict = errors.New("conflict")
	// ErrUnavailable reports unavailable provider switch admission.
	ErrUnavailable = errors.New("unavailable")
)

const providerInputHashVersion = "balda:provider-switch:v1"

// Request identifies one idempotent provider switch submitted to the session FIFO.
type Request struct {
	OperationID string
	SessionID   string
	ProviderID  string
}

// Completion carries the bounded provider-switch result from the FIFO worker.
type Completion struct {
	Result baldasession.ProviderSwitchResult
	Err    error
}

type providerSwitcher interface {
	SwitchProvider(ctx context.Context, request baldasession.ProviderSwitchRequest) (baldasession.ProviderSwitchResult, error)
}

// Service queues provider switches through the existing per-session TurnQueue.
type Service struct {
	queue    appports.TurnQueue
	switcher providerSwitcher
}

// New constructs a provider-switch application service.
func New(queue appports.TurnQueue, manager *baldasession.Manager) *Service {
	return newService(queue, manager)
}

func newService(queue appports.TurnQueue, switcher providerSwitcher) *Service {
	return &Service{queue: queue, switcher: switcher}
}

// Submit queues one provider switch behind any active turn. SessionTurn is
// deliberately nil so the dispatcher cannot steering-merge it with a prompt.
func (s *Service) Submit(ctx context.Context, request Request) (<-chan Completion, int, error) {
	request.OperationID = strings.TrimSpace(request.OperationID)
	request.SessionID = strings.TrimSpace(request.SessionID)
	request.ProviderID = strings.TrimSpace(request.ProviderID)
	if s == nil || s.queue == nil || s.switcher == nil ||
		request.OperationID == "" || request.SessionID == "" || request.ProviderID == "" {
		return nil, 0, ErrInvalidRequest
	}

	completion := make(chan Completion, 1)
	runResult := make(chan Completion, 1)
	inputHash := providerInputHash(request)
	queued, position, err := s.queue.Enqueue(ctx, appports.TurnTask{
		SessionID: request.SessionID,
		Run: func(runCtx context.Context) error {
			result, switchErr := s.switcher.SwitchProvider(runCtx, baldasession.ProviderSwitchRequest{
				OperationID:      request.OperationID,
				SessionID:        request.SessionID,
				InputHash:        inputHash,
				TargetProviderID: request.ProviderID,
			})
			runResult <- Completion{Result: result, Err: switchErr}
			return switchErr
		},
	})
	if err != nil {
		if errors.Is(err, appports.ErrTurnQueueFull) {
			return nil, 0, ErrConflict
		}
		return nil, 0, ErrUnavailable
	}

	go func() {
		defer close(completion)
		queueErr := <-queued
		select {
		case result := <-runResult:
			completion <- result
		default:
			completion <- Completion{Err: queueErr}
		}
	}()
	return completion, position, nil
}

func providerInputHash(request Request) string {
	request.OperationID = strings.TrimSpace(request.OperationID)
	request.SessionID = strings.TrimSpace(request.SessionID)
	request.ProviderID = strings.TrimSpace(request.ProviderID)
	hash := sha256.New()
	_, _ = hash.Write([]byte(providerInputHashVersion))
	for _, field := range []string{request.OperationID, request.SessionID, request.ProviderID} {
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(field)))
		_, _ = hash.Write(size[:])
		_, _ = hash.Write([]byte(field))
	}
	return hex.EncodeToString(hash.Sum(nil))
}
