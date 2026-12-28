//go:build unit || (!integration && !e2e)

package natsbus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	baldaeventbus "github.com/baldaworks/balda/core/internal/apps/balda/eventbus"
	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/baldaworks/go-actorlayer"
	"github.com/nats-io/nats.go/jetstream"
)

func TestIsRuntimeQueuePressure(t *testing.T) {
	t.Parallel()

	for _, err := range []error{
		fakeJetStreamAPIError{description: "maximum messages exceeded"},
		fakeJetStreamAPIError{description: "resource limits exceeded"},
		errors.New("nats: stream is full"),
	} {
		if !isRuntimeQueuePressure(err) {
			t.Fatalf("isRuntimeQueuePressure(%v) = false, want true", err)
		}
	}
	if isRuntimeQueuePressure(errors.New("stream not found")) {
		t.Fatal("isRuntimeQueuePressure(stream not found) = true, want false")
	}
}

func TestRetryDelayAppliesExponentialDelayWithJitter(t *testing.T) {
	t.Parallel()

	low := actorlayer.RetryDelay(0)
	baseDelay := time.Second
	if low < baseDelay || low > baseDelay+(baseDelay/4) {
		t.Fatalf("RetryDelay(0) = %s, want in [%s, %s]", low, baseDelay, baseDelay+(baseDelay/4))
	}

	high := actorlayer.RetryDelay(16)
	maxDelay := time.Minute
	if high < maxDelay || high > maxDelay+(maxDelay/4) {
		t.Fatalf("RetryDelay(16) = %s, want in [%s, %s]", high, maxDelay, maxDelay+(maxDelay/4))
	}
}

func TestBus_CommandWorkerLimitUsesFetchBatch(t *testing.T) {
	t.Parallel()

	bus := &Bus{cfg: resolvedConfig{
		Execution: baldaexecution.Config{Commands: baldaexecution.CommandConfig{
			FetchBatch:    3,
			MaxAckPending: 11,
		}},
	}}
	if got, want := bus.commandWorkerLimit(), 3; got != want {
		t.Fatalf("commandWorkerLimit() = %d, want %d", got, want)
	}
}

func TestBus_EnsureRuntimeRequiresTransport(t *testing.T) {
	cfg, err := resolveConfig(
		baldaeventbus.Config{Embedded: true},
		baldaexecution.Config{},
		t.TempDir(),
	)
	if err != nil {
		t.Fatalf("resolveConfig() error = %v", err)
	}
	bus := &Bus{cfg: cfg}
	err = bus.ensureRuntime(context.Background())
	if err == nil || !strings.Contains(err.Error(), "runtime transport is required") {
		t.Fatalf("ensureRuntime() error = %v, want runtime transport required", err)
	}
}

type fakeJetStreamAPIError struct {
	description string
}

func (e fakeJetStreamAPIError) Error() string {
	return e.description
}

func (e fakeJetStreamAPIError) APIError() *jetstream.APIError {
	return &jetstream.APIError{Code: 503, Description: e.description}
}
