//go:build integration

package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

type auditFixture struct {
	snapshotReaderFunc
	fail     string
	attempts []hookcmd.Attempt
	outcomes []string
}

func (a *auditFixture) BeginHookExecution(_ context.Context, v hookcmd.Attempt) error {
	a.attempts = append(a.attempts, v)
	if a.fail == "begin" {
		return hookcmd.ErrExecution
	}
	return nil
}

func (a *auditFixture) FinishHookExecution(_ context.Context, _, outcome, _ string) error {
	a.outcomes = append(a.outcomes, outcome)
	if a.fail == "finish" {
		return hookcmd.ErrExecution
	}
	return nil
}

func TestPackageHookAuditFailureAndScopes(t *testing.T) {
	d := helperDefinition(t, "guard", hookcmd.DecisionDeny)
	d.Event = hookcmd.PreToolUse
	d.Matcher = "^read"
	item := hookcmd.EffectiveDefinition{ID: "plugin/demo/guard", Definition: d, PluginID: "demo", PluginRevision: "r1", ApprovalVersion: 1, Providers: []string{"codex"}, AdditionalMatcher: "file$"}
	a := &auditFixture{snapshotReaderFunc: func(context.Context) (hookcmd.ExecutionSnapshot, error) {
		return hookcmd.ExecutionSnapshot{Definitions: []hookcmd.EffectiveDefinition{item}}, nil
	}}
	r := NewRunner(a)
	e := hookcmd.Event{Name: hookcmd.PreToolUse, SessionID: "secret-session", ToolInput: json.RawMessage(`{"secret":"secret-input"}`), ToolName: "readfile", Provider: "other", CWD: t.TempDir()}
	run := func() error { _, err := r.Run(t.Context(), e); return err }
	if err := run(); err != nil {
		t.Fatal(err)
	}
	e.Provider = "codex"
	for _, e.ToolName = range []string{"readlink", "writefile"} {
		if err := run(); err != nil {
			t.Fatal(err)
		}
	}
	if len(a.attempts) != 0 {
		t.Fatal("scope extended")
	}
	e.ToolName = "readfile"
	if _, err := NewRunner(a.snapshotReaderFunc).Run(t.Context(), e); !errors.Is(err, hookcmd.ErrUnavailable) {
		t.Fatal("package ran without an audit port")
	}
	a.fail = "begin"
	if !errors.Is(run(), hookcmd.ErrUnavailable) || len(a.outcomes) != 0 {
		t.Fatal("missing audit reservation did not fail closed")
	}
	a.fail = "finish"
	if !errors.Is(run(), hookcmd.ErrUnavailable) || len(a.outcomes) != 1 || a.outcomes[0] != "deny" {
		t.Fatal("missing audit completion did not fail closed")
	}
	raw, err := json.Marshal(a.attempts)
	if err != nil || strings.Contains(string(raw), "secret") {
		t.Fatal("sensitive audit")
	}
}
