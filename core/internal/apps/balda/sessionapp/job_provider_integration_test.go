//go:build integration

package sessionapp

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionturn"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionturnapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/genai"
)

// Invoke the actual ADK runner selected by the session, without delivery side effects.
type privateJobExecutor struct{}

func (privateJobExecutor) ExecuteSessionTurn(ctx context.Context, req sessionturn.Request) error {
	runtime := req.Runtime
	for _, err := range runtime.Runner().Run(ctx, runtime.UserID(), runtime.SessionID(),
		genai.NewContentFromText(req.Payload.Text, genai.RoleUser), adkagent.RunConfig{}) {
		if err != nil {
			return err
		}
	}
	return nil
}

func TestPrivateJobProviderBinding(t *testing.T) {
	ctx := t.Context()
	db, err := state.NewSQLiteProvider(ctx, statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	configured := map[string]agentconfig.Config{
		"alpha": {Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "local"}},
	}
	catalog := providers.New(configured, db.ProviderManagement(), nil)
	version, err := catalog.Create(ctx, providers.Change{
		ID: "beta", Config: agentconfig.Config{Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "other"}},
		Audit: usercmd.AuditEvent{ID: "create", Source: "test", OccurredAt: time.Now().UTC()},
	})
	if err != nil {
		t.Fatal(err)
	}
	type invocation struct {
		provider string
		history  []string
	}
	var calls []invocation
	factory := &realSwitchScopedFactory{t: t, onRun: func(provider string, ic adkagent.InvocationContext) {
		call := invocation{provider: provider}
		for event := range ic.Session().Events().All() {
			if event.Content != nil && event.Content.Role == genai.RoleUser && len(event.Content.Parts) != 0 {
				call.history = append(call.history, event.Content.Parts[0].Text)
			}
		}
		calls = append(calls, call)
	}}
	workspace := t.TempDir()
	start := func(defaultID string) (*sessionturn.Runner, func()) {
		t.Helper()
		builder := baldaagent.NewBuilder(baldaagent.BuilderParams{
			Factory: agentfactory.New(configured, mcpregistry.New(nil)), ScopedFactory: factory,
			NormaCfg: runtimeconfig.RuntimeConfig{Providers: configured}, WorkingDir: workspace, SessionService: db.RuntimeSessions(),
		})
		rm := baldaagent.NewRuntimeManager(baldaagent.RuntimeManagerParams{
			Builder: builder, BaldaProviderID: defaultID, WorkingDir: workspace, StateDir: t.TempDir(),
			ProviderService: catalog, CapabilityBinder: &realSwitchCapabilityBinder{snapshotID: "jobs"},
			MCPRegistry: mcpregistry.New(nil), Logger: zerolog.Nop(),
		})

		manager, err := session.NewManager(session.ManagerParams{
			SessionStore: db.Sessions(), RuntimeOperations: db.RuntimeOperations(),
			RuntimeManager: SessionRuntimeManagerAdapter{Manager: rm}, AgentBuilder: SessionAgentBuilderAdapter{Builder: builder},
			WorkingDir: workspace, SessionsPersistent: true, Logger: zerolog.Nop(),
		})
		if err != nil {
			t.Fatal(err)
		}

		runner := sessionturn.New(sessionturnapp.NewSessionAccessor(manager), privateJobExecutor{}, nil, zerolog.Nop())
		return runner, func() {
			_ = manager.Stop(context.Background())
			_ = rm.Stop(context.Background())
		}
	}
	// An unavailable default must not prevent an explicit selection.
	runner, stop := start("unconfigured")
	t.Cleanup(func() { stop() })
	report := deliverycmd.Locator{SessionID: "tg-report", ChannelType: "telegram", AddressKey: "10:42", AddressJSON: `{"chat_id":10,"topic_id":42}`}
	schedule := func(job, provider string, generation int64) error {
		return runner.RunSessionTurnPayload(ctx, turncmd.SessionTurnPayload{
			JobID: job, ScheduledJobID: "daily", Source: turncmd.SourceSchedule, Text: job, ReportTo: &report,
			ScheduleKeepSession: true, SessionGeneration: generation, ProviderID: provider,
		})
	}
	run := func(job, provider string, generation int64) {
		t.Helper()
		if err := schedule(job, provider, generation); err != nil {
			t.Fatalf("%s: %v", job, err)
		}
	}
	run("initial", "alpha", 0)
	run("changed", "beta", 1)
	run("retained", "beta", 1)
	stop()
	runner, stop = start("alpha")
	run("restored", "beta", 1)
	if err := schedule("wrong", "alpha", 1); !errors.Is(err, session.ErrRuntimeUnavailable) {
		t.Fatalf("mismatched retained binding returned %v", err)
	}
	webhook := func(id, provider string) error {
		return runner.RunSessionTurnPayload(ctx, turncmd.SessionTurnPayload{
			JobID: "delivery-" + id, Source: turncmd.SourceWebhook, ProviderID: provider, Text: "webhook", UserID: id,
			Locator:  deliverycmd.Locator{SessionID: id, ChannelType: "webhook", AddressKey: id, AddressJSON: "{}"},
			ReportTo: &report,
		})
	}
	if err := webhook("wh-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "alpha"); err != nil {
		t.Fatal(err)
	}
	if err := webhook("wh-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "beta"); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.SetEnabled(ctx, version.Version, "beta", false, usercmd.AuditEvent{ID: "disable", Source: "test", OccurredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := webhook("wh-cccccccccccccccccccccccccccccccc", "beta"); !errors.Is(err, baldaagent.ErrProviderUnavailable) {
		t.Fatalf("disabled webhook provider returned %v", err)
	}
	for _, generation := range []int64{1, 2} {
		if err := schedule("disabled", "beta", generation); !errors.Is(err, baldaagent.ErrProviderUnavailable) {
			t.Fatalf("disabled beta in generation %d returned %v", generation, err)
		}
	}
	run("back", "alpha", 2)
	run("automatic", "", 3)
	want := []invocation{
		{"alpha", []string{"initial"}},
		{"beta", []string{"changed"}},
		{"beta", []string{"changed", "retained"}},
		{"beta", []string{"changed", "retained", "restored"}},
		{"alpha", []string{"webhook"}},
		{"beta", []string{"webhook"}},
		{"alpha", []string{"back"}},
		{"alpha", []string{"automatic"}},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("private job invocations = %+v, want %+v", calls, want)
	}
}
