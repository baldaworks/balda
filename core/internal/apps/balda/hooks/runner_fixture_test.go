package hooks

import (
	"context"
	"os"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

type snapshotReaderFunc func(context.Context) (hookcmd.ExecutionSnapshot, error)

func (f snapshotReaderFunc) LoadExecutionSnapshot(ctx context.Context) (hookcmd.ExecutionSnapshot, error) {
	return f(ctx)
}

type recordFixture struct {
	record hookcmd.Record
	err    error
}

func (f recordFixture) Load(context.Context) (hookcmd.Record, error) { return f.record, f.err }

func helperDefinition(t *testing.T, name, mode string) hookcmd.Definition {
	t.Helper()
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return hookcmd.Definition{Name: name, Event: hookcmd.UserPromptSubmit, Enabled: true, Command: command, Args: []string{"-test.run=^TestHookCommandHelper$", "--", "balda-hook-helper", mode}, TimeoutSeconds: 3}
}
