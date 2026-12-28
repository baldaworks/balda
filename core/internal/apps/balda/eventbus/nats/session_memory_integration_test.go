//go:build integration

package natsbus

import (
	"context"
	"errors"
	"testing"
	"time"

	baldaeventbus "github.com/baldaworks/balda/core/internal/apps/balda/eventbus"
	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemorycmd"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/rs/zerolog"
	"go.uber.org/fx/fxtest"
)

func TestBus_SessionMemoryTopologyPublishFetchAndAck(t *testing.T) {
	h := StartTestRuntime(t, enabledSessionMemoryExecutionConfig())
	bus := h.Bus

	stream, err := bus.js.Stream(context.Background(), baldaexecution.DefaultSessionMemoryStream)
	if err != nil {
		t.Fatalf("Stream(session memory) error = %v", err)
	}
	streamInfo, err := stream.Info(context.Background())
	if err != nil {
		t.Fatalf("Stream.Info(session memory) error = %v", err)
	}
	if streamInfo.Config.Retention != jetstream.WorkQueuePolicy {
		t.Fatalf("session-memory retention = %v, want %v", streamInfo.Config.Retention, jetstream.WorkQueuePolicy)
	}
	if len(streamInfo.Config.Subjects) != 1 || streamInfo.Config.Subjects[0] != sessionmemorycmd.SubjectAll {
		t.Fatalf("session-memory subjects = %#v, want [%q]", streamInfo.Config.Subjects, sessionmemorycmd.SubjectAll)
	}
	consumerInfo, err := bus.memoryConsumer.Info(context.Background())
	if err != nil {
		t.Fatalf("memory consumer Info() error = %v", err)
	}
	if consumerInfo.Config.MaxAckPending != 1 || consumerInfo.Config.AckPolicy != jetstream.AckExplicitPolicy {
		t.Fatalf("memory consumer config = %+v", consumerInfo.Config)
	}

	export := testSessionMemoryTurn(t, "turn-topology")
	first, err := bus.PublishSessionMemory(context.Background(), export)
	if err != nil {
		t.Fatalf("PublishSessionMemory(first) error = %v", err)
	}
	second, err := bus.PublishSessionMemory(context.Background(), export)
	if err != nil {
		t.Fatalf("PublishSessionMemory(duplicate) error = %v", err)
	}
	if first.ExportID != export.ExportID() || second.ExportID != export.ExportID() || !second.Duplicate {
		t.Fatalf("publish receipts = %+v / %+v", first, second)
	}
	_ = waitForSessionMemoryStats(t, bus, func(s SessionMemoryStats) bool {
		return s.Messages == 1 && s.Pending == 1 && s.Acknowledging == 0 && !s.OldestPendingAt.IsZero()
	}, "before fetch")

	delivery, err := bus.FetchSessionMemory(context.Background())
	if err != nil {
		t.Fatalf("FetchSessionMemory() error = %v", err)
	}
	metadata, err := delivery.Metadata()
	if err != nil {
		t.Fatalf("delivery.Metadata() error = %v", err)
	}
	if metadata.StreamSequence != first.Sequence || metadata.DeliveryCount != 1 {
		t.Fatalf("delivery metadata = %+v, want stream sequence %d and first delivery", metadata, first.Sequence)
	}
	decoded, err := delivery.Export()
	if err != nil {
		t.Fatalf("delivery.Export() error = %v", err)
	}
	if decoded.ExportID() != export.ExportID() || delivery.Subject() != sessionmemorycmd.SubjectTurn {
		t.Fatalf("delivery = %q on %q", decoded.ExportID(), delivery.Subject())
	}
	_ = waitForSessionMemoryStats(t, bus, func(s SessionMemoryStats) bool {
		return s.Pending == 0 && s.Acknowledging == 1
	}, "after fetch")
	if err := delivery.Ack(context.Background()); err != nil {
		t.Fatalf("delivery.Ack() error = %v", err)
	}
	waitForSessionMemoryEmpty(t, bus)
}

func TestBus_SessionMemoryRestartPreservesPendingExport(t *testing.T) {
	stateDir := t.TempDir()
	params := Params{
		LC:        fxtest.NewLifecycle(t),
		Config:    baldaeventbus.Config{Embedded: true},
		Execution: enabledSessionMemoryExecutionConfig(),
		StateDir:  stateDir,
		Logger:    zerolog.Nop(),
	}
	firstBus, err := newStartedBus(t, params)
	if err != nil {
		t.Fatalf("first NewBus() error = %v", err)
	}
	export := testSessionMemoryTurn(t, "turn-restart")
	if _, err := firstBus.PublishSessionMemory(context.Background(), export); err != nil {
		t.Fatalf("PublishSessionMemory() error = %v", err)
	}
	if err := firstBus.Drain(context.Background()); err != nil {
		t.Fatalf("first Drain() error = %v", err)
	}

	secondBus, err := newStartedBus(t, params)
	if err != nil {
		t.Fatalf("second NewBus() error = %v", err)
	}
	defer func() { _ = secondBus.Drain(context.Background()) }()
	_ = waitForSessionMemoryStats(t, secondBus, func(s SessionMemoryStats) bool {
		return s.Messages == 1 && s.Pending == 1
	}, "after restart")
	delivery, err := secondBus.FetchSessionMemory(context.Background())
	if err != nil {
		t.Fatalf("FetchSessionMemory(after restart) error = %v", err)
	}
	decoded, err := delivery.Export()
	if err != nil {
		t.Fatalf("delivery.Export(after restart) error = %v", err)
	}
	if decoded.ExportID() != export.ExportID() {
		t.Fatalf("recovered export id = %q, want %q", decoded.ExportID(), export.ExportID())
	}
	if err := delivery.Ack(context.Background()); err != nil {
		t.Fatalf("delivery.Ack(after restart) error = %v", err)
	}
}

func TestBus_FetchSessionMemoryHonorsCanceledContext(t *testing.T) {
	h := StartTestRuntime(t, enabledSessionMemoryExecutionConfig())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := h.Bus.FetchSessionMemory(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("FetchSessionMemory(canceled) error = %v, want context.Canceled", err)
	}
}

func TestBus_SessionMemoryStatsRequiresConsumer(t *testing.T) {
	h := StartTestRuntime(t, enabledSessionMemoryExecutionConfig())
	h.Bus.memoryConsumer = nil
	_, err := h.Bus.SessionMemoryStats(context.Background())
	if !errors.Is(err, ErrSessionMemoryConsumerUnavailable) {
		t.Fatalf("SessionMemoryStats() error = %v, want ErrSessionMemoryConsumerUnavailable", err)
	}
}

func TestBus_DisabledSessionMemoryHasNoStreamOrConsumer(t *testing.T) {
	h := StartTestRuntime(t, baldaexecution.Config{})
	if h.Bus.memoryConsumer != nil {
		t.Fatal("disabled session-memory created a consumer")
	}
	if _, err := h.Bus.js.Stream(context.Background(), baldaexecution.DefaultSessionMemoryStream); err == nil {
		t.Fatal("disabled session-memory created a stream")
	}
	export := testSessionMemoryTurn(t, "disabled")
	if _, err := h.Bus.PublishSessionMemory(context.Background(), export); !errors.Is(err, ErrSessionMemoryDisabled) {
		t.Fatalf("PublishSessionMemory(disabled) error = %v, want ErrSessionMemoryDisabled", err)
	}
	if _, err := h.Bus.FetchSessionMemory(context.Background()); !errors.Is(err, ErrSessionMemoryDisabled) {
		t.Fatalf("FetchSessionMemory(disabled) error = %v, want ErrSessionMemoryDisabled", err)
	}
	if _, err := h.Bus.SessionMemoryStats(context.Background()); !errors.Is(err, ErrSessionMemoryDisabled) {
		t.Fatalf("SessionMemoryStats(disabled) error = %v, want ErrSessionMemoryDisabled", err)
	}
}

func waitForSessionMemoryStats(t *testing.T, bus *Bus, match func(stats SessionMemoryStats) bool, desc string) SessionMemoryStats {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var lastStats SessionMemoryStats
	for {
		stats, err := bus.SessionMemoryStats(ctx)
		if err == nil {
			lastStats = stats
			if match(stats) {
				return stats
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for session-memory stats (%s): last = %+v", desc, lastStats)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func waitForSessionMemoryEmpty(t *testing.T, bus *Bus) {
	t.Helper()
	waitForSessionMemoryStats(t, bus, func(s SessionMemoryStats) bool {
		return s.Messages == 0 && s.Pending == 0 && s.Acknowledging == 0
	}, "empty")
}

func TestBus_SessionMemoryPublishReportsDiscardNewPressure(t *testing.T) {
	bus, err := NewBus(Params{
		LC:        fxtest.NewLifecycle(t),
		Config:    baldaeventbus.Config{Embedded: true},
		Execution: enabledSessionMemoryExecutionConfig(),
		StateDir:  t.TempDir(),
		Logger:    zerolog.Nop(),
	})
	if err != nil {
		t.Fatalf("NewBus() error = %v", err)
	}
	bus.cfg.Memory.MaxBytes = 1
	if err := bus.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer func() { _ = bus.Drain(context.Background()) }()
	_, err = bus.PublishSessionMemory(context.Background(), testSessionMemoryTurn(t, "turn-pressure"))
	if !errors.Is(err, ErrSessionMemoryQueueFull) {
		t.Fatalf("PublishSessionMemory() error = %v, want ErrSessionMemoryQueueFull", err)
	}
}
