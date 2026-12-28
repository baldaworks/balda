//go:build unit || (!integration && !e2e)

package natsbus

import (
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/eventbus"
	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
)

func TestStreamBudgetsReserveCommandCapacity(t *testing.T) {
	cfg, err := resolveConfig(eventbus.Config{BoundedStreams: true, MaxStore: "2gb"}, baldaexecution.Config{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	used := int64(0)
	for _, spec := range []streamSpec{cfg.Commands, cfg.Events, cfg.DLQ, cfg.Memory} {
		if spec.MaxBytes <= 0 {
			t.Fatalf("unbounded stream: %+v", spec)
		}
		used += spec.MaxBytes
	}
	if used >= cfg.MaxStore || cfg.Events.MaxBytes >= cfg.Commands.MaxBytes {
		t.Fatalf("event history can exhaust command reserve: %+v", cfg)
	}
}
