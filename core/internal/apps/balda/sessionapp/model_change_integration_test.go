//go:build integration

package sessionapp

import (
	"context"
	"errors"
	"iter"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/actors"
	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	"github.com/baldaworks/runtime/v2/agentproduct"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/plugin"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

const (
	integrationRuntimeSnapshotID   = "snapshot"
	integrationProviderBindingJSON = `{"RootProviderID":"provider","Entries":[{"ProviderID":"provider","Source":"managed","RevisionID":"revision"}],"Reproducible":true,"Warnings":null}`
)

type integrationSessionService struct {
	adksession.Service
	createCalls atomic.Int32
	deleteCalls atomic.Int32
	failGet     atomic.Bool
}

func (s *integrationSessionService) Get(ctx context.Context, request *adksession.GetRequest) (*adksession.GetResponse, error) {
	if s.failGet.Load() {
		return nil, errors.New("synthetic local session read failure")
	}
	return s.Service.Get(ctx, request)
}

func (s *integrationSessionService) Create(ctx context.Context, request *adksession.CreateRequest) (*adksession.CreateResponse, error) {
	s.createCalls.Add(1)
	return s.Service.Create(ctx, request)
}

func (s *integrationSessionService) Delete(ctx context.Context, request *adksession.DeleteRequest) error {
	s.deleteCalls.Add(1)
	return s.Service.Delete(ctx, request)
}

type integrationModelControl struct {
	replacement   *agentproduct.Product
	currentModel  string
	unavailable   bool
	inspectCalls  atomic.Int32
	validateCalls atomic.Int32
	changeCalls   atomic.Int32
}

func (c *integrationModelControl) Inspect(context.Context, adksession.Session) agentproduct.SessionControlSnapshot {
	c.inspectCalls.Add(1)
	if c.unavailable {
		return agentproduct.SessionControlSnapshot{Status: agentproduct.ControlUnsupported, Reason: agentproduct.ReasonUnavailable}
	}
	return agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady, CurrentModel: c.currentModel}
}

func (c *integrationModelControl) ValidateModel(_ context.Context, _ adksession.Session, model string) agentproduct.ModelValidation {
	c.validateCalls.Add(1)
	if c.unavailable {
		return agentproduct.ModelValidation{Status: agentproduct.ModelUnsupported, Reason: agentproduct.ReasonUnavailable}
	}
	return agentproduct.ModelValidation{Status: agentproduct.ModelSupported, Model: model}
}

func (c *integrationModelControl) ChangeModel(_ context.Context, _ adksession.Session, model string) agentproduct.ModelChange {
	c.changeCalls.Add(1)
	if c.currentModel == model {
		return agentproduct.ModelChange{Status: agentproduct.ModelApplied, EffectiveModel: model}
	}
	return agentproduct.ModelChange{Status: agentproduct.ModelReplacement, EffectiveModel: model, Replacement: c.replacement}
}

func (*integrationModelControl) FastForward(context.Context, adksession.Session, agentproduct.ContextPackage) agentproduct.ContextChange {
	return agentproduct.UnsupportedFastForward()
}

type integrationProductFactory struct {
	product *baldaagent.RuntimeProduct
}

func (f *integrationProductFactory) BuildScoped(context.Context, agentfactory.BuildRequest, map[string][]string) (adkagent.Agent, error) {
	return f.product.Agent, nil
}

func (f *integrationProductFactory) BuildSessionProduct(context.Context, agentfactory.BuildRequest, map[string][]string, string) (*baldaagent.RuntimeProduct, error) {
	return f.product, nil
}

func (f *integrationProductFactory) BuildScopedProduct(context.Context, agentfactory.BuildRequest, map[string][]string) (*baldaagent.RuntimeProduct, error) {
	return f.product, nil
}

func (f *integrationProductFactory) WithProviders(map[string]agentconfig.Config) baldaagent.ScopedRuntimeFactory {
	return f
}

type integrationRuntimeManager struct{ runtime *baldasession.BuiltRuntime }

func (m integrationRuntimeManager) Runtime(context.Context) (*baldasession.BuiltRuntime, error) {
	return m.runtime, nil
}

func (integrationRuntimeManager) ProviderID() string { return "provider" }

type integrationCapabilityBinder struct {
	closeCalls atomic.Int32
}

func (*integrationCapabilityBinder) CurrentSessionSnapshot(context.Context, string) (string, error) {
	return integrationRuntimeSnapshotID, nil
}

func (b *integrationCapabilityBinder) BindSessionCapabilities(
	context.Context,
	string,
	baldaagent.SessionRuntimeRequest,
) (baldaagent.SessionCapabilityBinding, error) {
	return baldaagent.SessionCapabilityBinding{
		SnapshotID: runtimecatalogcmd.SnapshotID(integrationRuntimeSnapshotID),
		Skills:     baldaagent.SkillMetadataProjection{Snapshot: runtimecatalogcmd.SnapshotID(integrationRuntimeSnapshotID)},
		Close: func() error {
			b.closeCalls.Add(1)
			return nil
		},
	}, nil
}

type integrationScopedRuntimeManager struct {
	runtime    *baldaagent.BuiltRuntime
	closeCalls atomic.Int32
	mu         sync.Mutex
	requests   []baldasession.SessionRuntimeRequest
}

type integrationUnpublishedRuntime struct {
	runtime  *baldasession.BuiltRuntime
	claimed  bool
	promoted bool
}

func (c *integrationUnpublishedRuntime) Runtime() *baldasession.BuiltRuntime { return c.runtime }
func (*integrationUnpublishedRuntime) ExpectedBaseToken() uint64             { return 0 }
func (c *integrationUnpublishedRuntime) ClaimForPublication() error {
	c.claimed = true
	return nil
}
func (c *integrationUnpublishedRuntime) Promote() error {
	if !c.claimed {
		return baldasession.ErrRuntimeUnavailable
	}
	c.promoted = true
	return nil
}
func (*integrationUnpublishedRuntime) MarkPublished()             {}
func (*integrationUnpublishedRuntime) CompletePublication() error { return nil }
func (c *integrationUnpublishedRuntime) Abort(context.Context) error {
	if c.promoted || c.runtime == nil || c.runtime.Close == nil {
		return nil
	}
	return c.runtime.Close()
}

func (m *integrationScopedRuntimeManager) Runtime(context.Context) (*baldasession.BuiltRuntime, error) {
	return sessionRuntime(m.runtime), nil
}

func (*integrationScopedRuntimeManager) ProviderID() string { return "provider" }

func (m *integrationScopedRuntimeManager) RuntimeForSession(_ context.Context, request baldasession.SessionRuntimeRequest) (*baldasession.BuiltRuntime, error) {
	m.mu.Lock()
	m.requests = append(m.requests, request)
	m.mu.Unlock()
	runtime := sessionRuntime(m.runtime)
	runtime.Close = func() error {
		m.closeCalls.Add(1)
		return nil
	}
	return runtime, nil
}

func (m *integrationScopedRuntimeManager) BuildUnpublishedSessionRuntime(ctx context.Context, request baldasession.SessionRuntimeRequest) (baldasession.UnpublishedSessionRuntimeCandidate, error) {
	runtime, err := m.RuntimeForSession(ctx, request)
	if err != nil {
		return nil, err
	}
	runtime.RuntimeBaseToken = 1
	return &integrationUnpublishedRuntime{runtime: runtime}, nil
}

func (*integrationScopedRuntimeManager) FenceSessionRuntimeBase(string) error { return nil }
func (*integrationScopedRuntimeManager) CompleteSessionRuntimeRecovery(string, uint64) error {
	return nil
}
func (*integrationScopedRuntimeManager) AdoptPromotedSessionRuntime(string, uint64, baldasession.SessionRuntimeRequest) (baldasession.UnpublishedSessionRuntimeCandidate, bool) {
	return nil, false
}

func (m *integrationScopedRuntimeManager) sessionRequests() []baldasession.SessionRuntimeRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]baldasession.SessionRuntimeRequest(nil), m.requests...)
}

type integrationHostFactory struct{ calls atomic.Int32 }

func (f *integrationHostFactory) NewToolPlugin(baldaagent.ToolHookScope) (*plugin.Plugin, error) {
	f.calls.Add(1)
	return plugin.New(plugin.Config{Name: "integration-host"})
}

type failBeforeCommitRuntimeOperations struct {
	baldastate.RuntimeOperationStore
	operationID string
	errored     atomic.Bool
}

func (s *failBeforeCommitRuntimeOperations) Finalize(
	ctx context.Context,
	finalization baldastate.RuntimeOperationFinalization,
) (baldastate.RuntimeOperationRecord, error) {
	if finalization.OperationID == s.operationID && s.errored.CompareAndSwap(false, true) {
		return baldastate.RuntimeOperationRecord{}, errors.New("synthetic pre-commit failure")
	}
	return s.RuntimeOperationStore.Finalize(ctx, finalization)
}

func TestSSHModelChangeColdAndActive(t *testing.T) {
	c := newSSHChats(t, "east")
	first := c.create(t, "first")
	otherChat := c.create(t, "other")
	c.start(t, "west", false)
	original := c.record(t, "first")
	initial, err := c.svc.Get(t.Context(), &adksession.GetRequest{AppName: "norma-balda", UserID: "user", SessionID: "first"})
	if err != nil || initial.Session.Events().Len() != 1 {
		t.Fatalf("archive readiness event missing: %v", err)
	}
	marker := initial.Session.Events().At(0).InvocationID
	for i := 0; i < 2; i++ {
		got, err := c.models.Inspect(t.Context(), "first")
		if err != nil || got.ActiveModel != "alpha" || got.HasRequestedModel || len(got.AvailableModels) != 2 {
			t.Fatalf("inspect %d = %+v, %v; trace: %s", i, got, err, c.hosts.log())
		}
	}
	trace := c.hosts.log()
	if !strings.Contains(trace, sshEast+" session/new /srv/east") || strings.Contains(trace, "session/prompt") || strings.Contains(trace, "set_config_option") || strings.Contains(trace, sshWest) {
		t.Fatalf("inspection dispatched or changed provider/model: %s", trace)
	}
	if raw := c.hosts.messages(); strings.Contains(raw, "{cwd}") || !strings.Contains(raw, "Global scope /srv/east.") || !strings.Contains(raw, "Your working directory is /srv/east.") {
		t.Fatalf("literal template on inspection: %s", raw)
	}
	checked, err := c.svc.Get(t.Context(), &adksession.GetRequest{AppName: "norma-balda", UserID: "user", SessionID: "first"})
	if err != nil || checked.Session.Events().Len() != 1 || checked.Session.Events().At(0).InvocationID != marker || c.record(t, "first").RequestedModel != nil {
		t.Fatalf("inspection changed history or preference: %v", err)
	}
	change := func(model string) baldasession.ModelChangeResultStatus {
		done, _, err := c.models.Submit(t.Context(), modelapp.Request{OperationID: uuid.NewString(), SessionID: "first", Model: model})
		if err != nil {
			t.Fatal(err)
		}
		result := <-done
		if result.Err != nil {
			t.Fatal(result.Err)
		}
		return result.Result.Status
	}
	if status := change("beta"); status != baldasession.ModelChangeChangedLive {
		t.Fatalf("change = %s: %s", status, c.hosts.log())
	}
	if status := change("unknown"); status != baldasession.ModelChangeRejected && status != baldasession.ModelChangeIncompatible {
		t.Fatalf("unknown = %s", status)
	}
	current, err := c.models.Inspect(t.Context(), "first")
	if err != nil || current.ActiveModel != "beta" || current.RequestedModel != "beta" || !current.HasRequestedModel {
		t.Fatalf("active = %+v %v: %s", current, err, c.hosts.log())
	}
	if _, err := c.manager.RestoreSession(t.Context(), otherChat); err != nil {
		t.Fatal(err)
	}
	restoredEmpty, err := c.svc.Get(t.Context(), &adksession.GetRequest{AppName: "norma-balda", UserID: "user", SessionID: "other"})
	if err != nil || restoredEmpty.Session.Events().Len() != 2 {
		t.Fatalf("expected repeated readiness: %v", err)
	}
	other, err := c.models.Inspect(t.Context(), "other")
	if err != nil || other.ActiveModel != "alpha" || other.HasRequestedModel {
		t.Fatalf("other = %+v %v", other, err)
	}
	updated := c.record(t, "first")
	if updated.ArchiveID != original.ArchiveID || updated.ProviderBindingJSON != original.ProviderBindingJSON || updated.WorkspaceDir != c.dir || updated.RequestedModel == nil || *updated.RequestedModel != "beta" || strings.Contains(c.hosts.log(), "session/prompt") {
		t.Fatalf("wrong state after change: %+v", updated)
	}
	if answer, err := c.run(t, first); err != nil || !strings.Contains(answer, sshEast) {
		t.Fatalf("run = %q %v %s", answer, err, c.hosts.log())
	}
	c.start(t, "west", false)
	if raw := c.hosts.messages(); strings.Contains(raw, "{cwd}") || strings.Contains(raw, c.dir) {
		t.Fatalf("unresolved template or local directory in prompt: %s", raw)
	}
	restored, err := c.models.Inspect(t.Context(), "first")
	if err != nil || restored.RequestedModel != "beta" || !strings.Contains(c.hosts.log(), sshEast+" session/resume /srv/east native-"+sshEast) {
		t.Fatalf("restart = %+v %v: %s", restored, err, c.hosts.log())
	}
	if err = c.manager.UpdateRuntimeState(t.Context(), first.Locator, map[string]any{"acp_session_v3": map[string]any{"owner": "foreign-agent", "session_id": "foreign-session"}}); err != nil {
		t.Fatal(err)
	}
	c.start(t, "west", false)
	if _, err = c.models.Inspect(t.Context(), "first"); err == nil {
		t.Fatal("foreign history without a matching ACP attachment treated as fresh")
	}
	if status := change("alpha"); status != baldasession.ModelChangeUnsupported {
		t.Fatalf("unsupported control = %s", status)
	}
	if current := c.record(t, "first"); current.RequestedModel == nil || *current.RequestedModel != "beta" || current.ArchiveID != updated.ArchiveID || current.RuntimeGeneration != updated.RuntimeGeneration {
		t.Fatalf("unsupported control changed session: %+v", current)
	}
	if answer, err := c.run(t, first); err != nil || !strings.Contains(answer, sshEast) {
		t.Fatalf("run under new owner: %q %v: %s", answer, err, c.hosts.log())
	}
	if trace := c.hosts.log(); strings.Contains(trace, "foreign-session") || strings.Count(trace, sshEast+" session/new /srv/east") != 3 {
		t.Fatalf("foreign ID reused or extra session created: %s", trace)
	}
}

func TestSSHDisconnectNoReplayAndWorkspaceGuard(t *testing.T) {
	c := newSSHChats(t, "east")
	chat := c.create(t, "first")
	change, _, err := c.models.Submit(t.Context(), modelapp.Request{OperationID: uuid.NewString(), SessionID: "first", Model: "beta"})
	if err != nil {
		t.Fatal(err)
	}
	if result := <-change; result.Err != nil || result.Result.Status != baldasession.ModelChangeChangedLive {
		t.Fatalf("set explicit model: %+v", result)
	}
	if _, err := c.run(t, chat); err != nil {
		t.Fatal(err)
	}
	c.hosts.mu.Lock()
	c.hosts.disconnect = true
	c.hosts.mu.Unlock()
	if _, err := c.run(t, chat); err == nil {
		t.Fatal("lost response did not fail")
	}
	if trace := c.hosts.log(); strings.Count(trace, "session/prompt") != 2 || strings.Count(trace, "directory ") != 1 {
		t.Fatalf("unexpected replay or redial: %s", trace)
	}
	if answer, err := c.run(t, chat); err != nil || !strings.Contains(answer, sshEast) {
		t.Fatalf("explicit retry: %q %v %s", answer, err, c.hosts.log())
	}
	trace := c.hosts.log()
	if strings.Count(trace, "session/prompt") != 3 || strings.Count(trace, "directory ") != 2 || strings.Count(trace, "session/set_config_option") != 2 || !strings.Contains(trace, sshEast+" session/resume /srv/east native-"+sshEast) {
		t.Fatalf("retry did not revalidate and resume: %s", trace)
	}
	if err := c.manager.UpdateRuntimeState(t.Context(), chat.Locator, map[string]any{baldaagent.BaldaSessionBranchStateKey: "pinned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.models.Inspect(t.Context(), "first"); err == nil {
		t.Fatal("inspected a pinned project")
	}
	if _, err := c.run(t, chat); err == nil || trace != c.hosts.log() {
		t.Fatalf("pinned project reached remote host: %v %s", err, c.hosts.log())
	}
	c.hosts.directories[sshWest] = "/srv/{artifact.secret}"
	c.start(t, "west", false)
	c.create(t, "braces")
	before := c.hosts.messages()
	if _, err := c.models.Inspect(t.Context(), "braces"); err == nil || c.hosts.messages() != before {
		t.Fatal("directory became an instruction template")
	}
}

func TestQueuedHostedModelChangeUsesProductionBoundaries(t *testing.T) {
	baseService := adksession.InMemoryService()
	service := &integrationSessionService{Service: baseService}
	var sawPriorEvent atomic.Bool
	var sawPriorState atomic.Bool
	replacementAgent, err := adkagent.New(adkagent.Config{
		Name: "replacement-agent",
		Run: func(ctx adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
			return func(yield func(*adksession.Event, error) bool) {
				if value, stateErr := ctx.Session().State().Get("retained"); stateErr == nil && value == "state" {
					sawPriorState.Store(true)
				}
				for event := range ctx.Session().Events().All() {
					if event.Content != nil && len(event.Content.Parts) > 0 && event.Content.Parts[0].Text == "prior event" {
						sawPriorEvent.Store(true)
					}
				}
				response := adksession.NewEvent(ctx, ctx.InvocationID())
				response.Author = "replacement-agent"
				response.Content = genai.NewContentFromText("replacement response", genai.RoleModel)
				yield(response, nil)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := agentproduct.New(replacementAgent, nil)
	if err != nil {
		t.Fatal(err)
	}
	incumbentAgent, err := adkagent.New(adkagent.Config{Name: "incumbent-agent"})
	if err != nil {
		t.Fatal(err)
	}
	control := &integrationModelControl{replacement: replacement}
	product, err := baldaagent.NewRuntimeProduct(incumbentAgent, control, nil)
	if err != nil {
		t.Fatal(err)
	}
	host := &integrationHostFactory{}
	builder := baldaagent.NewBuilder(baldaagent.BuilderParams{
		ScopedFactory: &integrationProductFactory{product: product},
		WorkingDir:    t.TempDir(), SessionService: service,
		RunnerFactory: baldaagent.NewRunnerFactory(baldaagent.RunnerFactoryParams{Host: host}),
	})
	agentRuntime, err := builder.BuildRuntimeWithCapabilities(
		t.Context(), "provider", t.TempDir(), nil, nil,
		baldaagent.SkillMetadataProjection{}, baldaagent.SessionInstructionContext{SessionID: "session"},
	)
	if err != nil {
		t.Fatal(err)
	}
	agentRuntime.RuntimeSnapshotID = integrationRuntimeSnapshotID
	agentRuntime.ProviderBindingJSON = integrationProviderBindingJSON
	t.Cleanup(func() { _ = agentRuntime.Close() })

	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	manager, err := baldasession.NewManager(baldasession.ManagerParams{
		AgentBuilder:       SessionAgentBuilderAdapter{Builder: builder},
		RuntimeManager:     integrationRuntimeManager{runtime: sessionRuntime(agentRuntime)},
		WorkingDir:         t.TempDir(),
		SessionsPersistent: true,
		SessionStore:       provider.Sessions(),
		RuntimeOperations:  provider.RuntimeOperations(),
		Logger:             zerolog.Nop(),
	})
	if err != nil {
		t.Fatal(err)
	}
	locator, err := baldasession.NewSessionLocator("telegram", "chat:topic", `{}`, "session")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.CreateSession(t.Context(), baldasession.SessionContext{Locator: locator, UserID: "user", Kind: baldasession.KindChat}, "label"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Stop(context.Background()) })
	created, err := service.Get(t.Context(), &adksession.GetRequest{AppName: agentRuntime.AppName, UserID: "user", SessionID: "session"})
	if err != nil {
		t.Fatal(err)
	}
	prior := adksession.NewEvent(t.Context(), "prior-invocation")
	prior.Author = "incumbent-agent"
	prior.Content = genai.NewContentFromText("prior event", genai.RoleModel)
	prior.Actions.StateDelta = map[string]any{"retained": "state"}
	if err := service.AppendEvent(t.Context(), created.Session, prior); err != nil {
		t.Fatal(err)
	}
	service.createCalls.Store(0)
	service.deleteCalls.Store(0)
	topic, err := manager.GetSession(locator)
	if err != nil {
		t.Fatal(err)
	}
	incumbentLease, err := topic.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	wantSession := incumbentLease.Session()
	incumbentLease.Release()

	dispatcher := actors.NewTurnDispatcher(zerolog.Nop())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = dispatcher.Shutdown(ctx)
	})
	application := modelapp.New(dispatcher, manager)
	completion, _, err := application.Submit(t.Context(), modelapp.Request{
		OperationID: "operation", SessionID: "session", Model: "model-next",
	})
	if err != nil {
		t.Fatal(err)
	}
	completed := <-completion
	if completed.Err != nil || completed.Result.Status != baldasession.ModelChangeChangedReplacement {
		t.Fatalf("completion = %+v", completed)
	}
	if service.createCalls.Load() != 0 || service.deleteCalls.Load() != 0 {
		t.Fatalf("model change session mutations: Create=%d Delete=%d", service.createCalls.Load(), service.deleteCalls.Load())
	}
	if host.calls.Load() != 2 {
		t.Fatalf("RunnerFactory host calls = %d, want initial+replacement", host.calls.Load())
	}
	replay, _, err := application.Submit(t.Context(), modelapp.Request{
		OperationID: "operation", SessionID: "session", Model: "model-next",
	})
	if err != nil {
		t.Fatal(err)
	}
	replayed := <-replay
	if replayed.Err != nil || replayed.Result != completed.Result {
		t.Fatalf("terminal replay = %+v, want %+v", replayed, completed)
	}
	if control.validateCalls.Load() != 1 || control.changeCalls.Load() != 1 || host.calls.Load() != 2 {
		t.Fatalf("replay repeated work: validate=%d change=%d runner=%d", control.validateCalls.Load(), control.changeCalls.Load(), host.calls.Load())
	}
	lease, err := topic.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if lease.SessionService() != service || lease.Session() != wantSession || lease.AppName() != agentRuntime.AppName ||
		lease.UserID() != "user" || lease.SessionID() != "session" {
		t.Fatal("published replacement changed exact ADK identity")
	}
	for _, runErr := range lease.Runner().Run(t.Context(), "user", "session",
		genai.NewContentFromText("next turn", genai.RoleUser), adkagent.RunConfig{}) {
		if runErr != nil {
			t.Fatal(runErr)
		}
	}
	if !sawPriorEvent.Load() || !sawPriorState.Load() {
		t.Fatalf("replacement saw prior event/state = %t/%t", sawPriorEvent.Load(), sawPriorState.Load())
	}
}

func TestHostedReplacementTransfersRealRuntimeBaseAcrossDrainAndReset(t *testing.T) {
	service := &integrationSessionService{Service: adksession.InMemoryService()}
	replacementAgent, err := adkagent.New(adkagent.Config{Name: "replacement-agent"})
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := agentproduct.New(replacementAgent, nil)
	if err != nil {
		t.Fatal(err)
	}
	incumbentAgent, err := adkagent.New(adkagent.Config{Name: "incumbent-agent"})
	if err != nil {
		t.Fatal(err)
	}
	control := &integrationModelControl{replacement: replacement}
	product, err := baldaagent.NewRuntimeProduct(incumbentAgent, control, nil)
	if err != nil {
		t.Fatal(err)
	}
	builder := baldaagent.NewBuilder(baldaagent.BuilderParams{
		ScopedFactory:  &integrationProductFactory{product: product},
		WorkingDir:     t.TempDir(),
		SessionService: service,
	})
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	providerService := providers.New(map[string]agentconfig.Config{
		"provider": {Type: agentconfig.AgentTypeOpenAI, OpenAI: &agentconfig.LocalAPIConfig{Model: "recipe-model"}},
	}, provider.ProviderManagement(), nil)
	capabilities := &integrationCapabilityBinder{}
	runtimeManager := baldaagent.NewRuntimeManager(baldaagent.RuntimeManagerParams{
		Builder:          builder,
		BaldaProviderID:  "provider",
		WorkingDir:       t.TempDir(),
		StateDir:         t.TempDir(),
		CapabilityBinder: capabilities,
		ProviderService:  providerService,
		MCPRegistry:      mcpregistry.New(nil),
		Logger:           zerolog.Nop(),
	})
	// Scoped sessions no longer warm the root. Keep it live here to
	// verify independent cleanup of both the root and replacement.
	if _, err := runtimeManager.Runtime(t.Context()); err != nil {
		t.Fatal(err)
	}
	manager, err := baldasession.NewManager(baldasession.ManagerParams{
		Archive:            provider.ChatArchive(),
		AgentBuilder:       SessionAgentBuilderAdapter{Builder: builder},
		RuntimeManager:     SessionRuntimeManagerAdapter{Manager: runtimeManager},
		BaldaProviderID:    "provider",
		WorkingDir:         t.TempDir(),
		SessionsPersistent: true,
		SessionStore:       provider.Sessions(),
		RuntimeOperations:  provider.RuntimeOperations(),
		Logger:             zerolog.Nop(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Stop(context.Background()) })
	locator, err := baldasession.NewSessionLocator("telegram", "chat:topic", `{}`, "session")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.CreateSession(t.Context(), baldasession.SessionContext{
		Locator: locator,
		UserID:  "user",
		Kind:    baldasession.KindChat,
	}, "display-label"); err != nil {
		t.Fatal(err)
	}
	topic, err := manager.GetSession(locator)
	if err != nil {
		t.Fatal(err)
	}
	heldPredecessor, err := topic.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	predecessorReleased := false
	defer func() {
		if !predecessorReleased {
			heldPredecessor.Release()
		}
	}()
	dispatcher := actors.NewTurnDispatcher(zerolog.Nop())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = dispatcher.Shutdown(ctx)
	})
	application := modelapp.New(dispatcher, manager)
	completion, _, err := application.Submit(t.Context(), modelapp.Request{
		OperationID: "hosted-model-change",
		SessionID:   locator.SessionID,
		Model:       "model-next",
	})
	if err != nil {
		t.Fatal(err)
	}
	completed := <-completion
	if completed.Err != nil || completed.Result.Status != baldasession.ModelChangeChangedReplacement {
		t.Fatalf("hosted model change = %+v", completed)
	}
	if capabilities.closeCalls.Load() != 0 {
		t.Fatalf("published base closed before predecessor release: %d", capabilities.closeCalls.Load())
	}
	heldPredecessor.Release()
	predecessorReleased = true
	if capabilities.closeCalls.Load() != 0 {
		t.Fatalf("predecessor drain closed transferred base: %d", capabilities.closeCalls.Load())
	}
	prepared, result, err := manager.PrepareFreshLifetime(t.Context(), baldasession.FreshLifetimeRequest{
		OperationID: "reset-after-hosted-model",
		SessionID:   locator.SessionID,
		InputHash:   strings.Repeat("d", 64),
	})
	if err != nil || prepared == nil || result.Status != "" {
		t.Fatalf("reset preparation after hosted drain = %#v, %+v, %v", prepared, result, err)
	}
	if _, err := manager.AbortFreshLifetime(t.Context(), prepared); err != nil {
		t.Fatal(err)
	}
	if capabilities.closeCalls.Load() != 1 {
		t.Fatalf("aborted reset candidate close count = %d, want 1", capabilities.closeCalls.Load())
	}
	if err := manager.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := runtimeManager.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if capabilities.closeCalls.Load() != 3 {
		t.Fatalf("active replacement aggregate close count = %d, want 3 including root and reset abort", capabilities.closeCalls.Load())
	}
	if err := manager.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := runtimeManager.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if capabilities.closeCalls.Load() != 3 {
		t.Fatalf("repeated cleanup close count = %d, want 3", capabilities.closeCalls.Load())
	}
}

func TestApplyingHostedReplacementRecoveryAdoptsPromotedBaseAfterPreCommitFailure(t *testing.T) {
	service := &integrationSessionService{Service: adksession.InMemoryService()}
	replacementAgent, err := adkagent.New(adkagent.Config{Name: "recovery-replacement"})
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := agentproduct.New(replacementAgent, nil)
	if err != nil {
		t.Fatal(err)
	}
	incumbentAgent, err := adkagent.New(adkagent.Config{Name: "recovery-incumbent"})
	if err != nil {
		t.Fatal(err)
	}
	control := &integrationModelControl{replacement: replacement}
	product, err := baldaagent.NewRuntimeProduct(incumbentAgent, control, nil)
	if err != nil {
		t.Fatal(err)
	}
	builder := baldaagent.NewBuilder(baldaagent.BuilderParams{
		ScopedFactory:  &integrationProductFactory{product: product},
		WorkingDir:     t.TempDir(),
		SessionService: service,
	})
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	providerService := providers.New(map[string]agentconfig.Config{
		"provider": {Type: agentconfig.AgentTypeOpenAI, OpenAI: &agentconfig.LocalAPIConfig{Model: "recipe-model"}},
	}, provider.ProviderManagement(), nil)
	capabilities := &integrationCapabilityBinder{}
	runtimeManager := baldaagent.NewRuntimeManager(baldaagent.RuntimeManagerParams{
		Builder: builder, BaldaProviderID: "provider", WorkingDir: t.TempDir(), StateDir: t.TempDir(),
		CapabilityBinder: capabilities, ProviderService: providerService,
		MCPRegistry: mcpregistry.New(nil), Logger: zerolog.Nop(),
	})
	operations := &failBeforeCommitRuntimeOperations{
		RuntimeOperationStore: provider.RuntimeOperations(), operationID: "hosted-recovery",
	}
	// Scoped sessions no longer warm the root. Keep it live here to
	// verify independent cleanup of both the root and replacement.
	if _, err := runtimeManager.Runtime(t.Context()); err != nil {
		t.Fatal(err)
	}
	manager, err := baldasession.NewManager(baldasession.ManagerParams{
		Archive: provider.ChatArchive(), AgentBuilder: SessionAgentBuilderAdapter{Builder: builder},
		RuntimeManager: SessionRuntimeManagerAdapter{Manager: runtimeManager}, BaldaProviderID: "provider",
		WorkingDir: t.TempDir(), SessionsPersistent: true, SessionStore: provider.Sessions(),
		RuntimeOperations: operations, Logger: zerolog.Nop(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Stop(context.Background()) })
	locator, err := baldasession.NewSessionLocator("telegram", "chat:recovery", `{}`, "session-recovery")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.CreateSession(t.Context(), baldasession.SessionContext{
		Locator: locator, UserID: "user", Kind: baldasession.KindChat,
	}, "display-not-provider"); err != nil {
		t.Fatal(err)
	}
	topic, err := manager.GetSession(locator)
	if err != nil {
		t.Fatal(err)
	}
	heldPredecessor, err := topic.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	recoveryPredecessorReleased := false
	defer func() {
		if !recoveryPredecessorReleased {
			heldPredecessor.Release()
		}
	}()
	record, found, err := provider.Sessions().GetBySessionID(t.Context(), locator.SessionID)
	if err != nil || !found {
		t.Fatalf("session record = %+v, %t, %v", record, found, err)
	}
	target := "model-recovered"
	at := time.Now().UTC().Add(-time.Minute)
	intent := baldastate.RuntimeOperationRecord{
		OperationID: "hosted-recovery", SessionID: locator.SessionID, InputHash: strings.Repeat("e", 64),
		Kind: string(baldastate.RuntimeOperationKindModel), State: baldastate.RuntimeOperationPrepared,
		ExpectedArchiveID: record.ArchiveID, ExpectedGeneration: record.RuntimeGeneration,
		TargetSnapshotID: record.RuntimeSnapshotID, TargetProviderBindingJSON: record.ProviderBindingJSON,
		TargetModel: target, TargetRequestedModel: &target, CreatedAt: at, UpdatedAt: at,
	}
	if _, err := operations.Begin(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	if err := operations.MarkApplying(t.Context(), intent.OperationID, intent.InputHash); err != nil {
		t.Fatal(err)
	}
	restored, err := manager.RestoreSession(t.Context(), baldasession.SessionContext{
		Locator: locator, UserID: "user", Kind: baldasession.KindChat,
	})
	if !errors.Is(err, baldasession.ErrRuntimeRecoveryRequired) || restored != nil {
		t.Fatalf("first RestoreSession() = %p, %v; want fenced pre-commit failure", restored, err)
	}
	if control.changeCalls.Load() != 1 {
		t.Fatalf("ChangeModel calls = %d, want 1", control.changeCalls.Load())
	}
	if _, err := topic.AcquireRuntime(); !errors.Is(err, baldasession.ErrRuntimeRecoveryRequired) {
		t.Fatalf("AcquireRuntime after pre-commit failure = %v", err)
	}
	if _, ok := runtimeManager.AdoptPromotedModelReplacement(
		locator.SessionID, 1, record.RuntimeSnapshotID, record.ProviderBindingJSON, "wrong-target",
	); ok {
		t.Fatal("mismatched target adopted promoted replacement")
	}
	adopted, ok := runtimeManager.AdoptPromotedModelReplacement(
		locator.SessionID, 1, record.RuntimeSnapshotID, record.ProviderBindingJSON, target,
	)
	if !ok || adopted == nil || adopted.RecipeModel != "recipe-model" || adopted.ConfirmedModel != target {
		t.Fatalf("promoted receipt = %#v, %t; want recipe %q confirmed %q", adopted, ok, "recipe-model", target)
	}
	restored, err = manager.RestoreSession(t.Context(), baldasession.SessionContext{
		Locator: locator, UserID: "user", Kind: baldasession.KindChat,
	})
	if err != nil || restored != topic {
		t.Fatalf("second RestoreSession() = %p, %v; want active topic %p", restored, err, topic)
	}
	if control.changeCalls.Load() != 1 {
		t.Fatalf("adoption repeated ChangeModel: %d calls", control.changeCalls.Load())
	}
	if capabilities.closeCalls.Load() != 0 {
		t.Fatalf("replacement base closed before predecessor release: %d", capabilities.closeCalls.Load())
	}
	lease, err := topic.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if lease.Generation() != record.RuntimeGeneration+1 || lease.EffectiveModel() != target {
		t.Fatalf("recovered runtime = generation %d model %q", lease.Generation(), lease.EffectiveModel())
	}
	lease.Release()
	heldPredecessor.Release()
	recoveryPredecessorReleased = true
	if capabilities.closeCalls.Load() != 0 {
		t.Fatalf("predecessor drain closed promoted base: %d", capabilities.closeCalls.Load())
	}
	result, err := manager.ChangeModel(t.Context(), baldasession.ModelChangeRequest{
		OperationID: intent.OperationID, SessionID: intent.SessionID, InputHash: intent.InputHash, TargetModel: target,
	})
	if err != nil || result.Status != baldasession.ModelChangeChangedReplacement || control.changeCalls.Load() != 1 {
		t.Fatalf("terminal replay = %+v, %v; change calls %d", result, err, control.changeCalls.Load())
	}
	beforeReset, found, err := provider.Sessions().GetBySessionID(t.Context(), locator.SessionID)
	if err != nil || !found || beforeReset.RequestedModel == nil || *beforeReset.RequestedModel != target {
		t.Fatal("recovered user preference unavailable before reset")
	}
	prepared, resetResult, err := manager.PrepareFreshLifetime(t.Context(), baldasession.FreshLifetimeRequest{
		OperationID: "reset-after-recovered-hosted-model", SessionID: locator.SessionID, InputHash: strings.Repeat("f", 64),
	})
	if err != nil || prepared == nil || resetResult.Status != "" {
		t.Fatalf("reset preparation = %#v, %+v, %v", prepared, resetResult, err)
	}
	resetResult, err = manager.PublishFreshLifetime(t.Context(), prepared)
	if err != nil || resetResult.Status != baldasession.FreshLifetimeReset {
		t.Fatalf("reset publication=%+v,%v", resetResult, err)
	}
	afterReset, found, err := provider.Sessions().GetBySessionID(t.Context(), locator.SessionID)
	if err != nil || !found || afterReset.RequestedModel != nil || afterReset.EffectiveModel != "recipe-model" ||
		afterReset.ArchiveID == beforeReset.ArchiveID || afterReset.RuntimeGeneration != beforeReset.RuntimeGeneration+1 ||
		afterReset.ProviderBindingJSON != beforeReset.ProviderBindingJSON || afterReset.WorkspaceDir != beforeReset.WorkspaceDir {
		t.Fatalf("reset after model recovery = %+v, want active recipe and cleared preference", afterReset)
	}

	if capabilities.closeCalls.Load() != 1 {
		t.Fatalf("retired predecessor close count after reset = %d, want 1", capabilities.closeCalls.Load())
	}
	if err := manager.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := runtimeManager.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if capabilities.closeCalls.Load() != 3 {
		t.Fatalf("recovered replacement aggregate close count = %d, want 3 including root and published reset", capabilities.closeCalls.Load())
	}
	if err := manager.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := runtimeManager.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if capabilities.closeCalls.Load() != 3 {
		t.Fatalf("repeated recovered cleanup close count = %d, want 3", capabilities.closeCalls.Load())
	}
}

func TestApplyingModelRecoveryUsesProductionTargetAwareAdapter(t *testing.T) {
	service := &integrationSessionService{Service: adksession.InMemoryService()}
	incumbentAgent, err := adkagent.New(adkagent.Config{Name: "incumbent-agent"})
	if err != nil {
		t.Fatal(err)
	}
	control := &integrationModelControl{currentModel: "model-next"}
	product, err := baldaagent.NewRuntimeProduct(incumbentAgent, control, nil)
	if err != nil {
		t.Fatal(err)
	}
	builder := baldaagent.NewBuilder(baldaagent.BuilderParams{
		ScopedFactory: &integrationProductFactory{product: product},
		WorkingDir:    t.TempDir(), SessionService: service,
		RunnerFactory: baldaagent.NewRunnerFactory(baldaagent.RunnerFactoryParams{Host: &integrationHostFactory{}}),
	})
	agentRuntime, err := builder.BuildRuntimeWithCapabilities(
		t.Context(), "provider", t.TempDir(), nil, nil,
		baldaagent.SkillMetadataProjection{}, baldaagent.SessionInstructionContext{SessionID: "session"},
	)
	if err != nil {
		t.Fatal(err)
	}
	agentRuntime.RuntimeSnapshotID = integrationRuntimeSnapshotID
	agentRuntime.ProviderBindingJSON = integrationProviderBindingJSON
	t.Cleanup(func() { _ = agentRuntime.Close() })
	runtimeManager := &integrationScopedRuntimeManager{runtime: agentRuntime}
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	workspaceDir := t.TempDir()
	newManager := func() *baldasession.Manager {
		manager, managerErr := baldasession.NewManager(baldasession.ManagerParams{
			Archive: provider.ChatArchive(), AgentBuilder: SessionAgentBuilderAdapter{Builder: builder}, RuntimeManager: runtimeManager,
			WorkingDir: workspaceDir, SessionsPersistent: true, SessionStore: provider.Sessions(),
			RuntimeOperations: provider.RuntimeOperations(), Logger: zerolog.Nop(),
		})
		if managerErr != nil {
			t.Fatal(managerErr)
		}
		return manager
	}
	locator, err := baldasession.NewSessionLocator("telegram", "chat:topic", `{}`, "session")
	if err != nil {
		t.Fatal(err)
	}
	wantSession, err := builder.CreateFreshRuntimeSession(
		t.Context(), agentRuntime, "provider", "user", "session", workspaceDir,
		baldaagent.RuntimeSessionContext{ArchiveID: "0b3d577e-f3dc-4571-b4a7-bff21a280e35", BaldaSessionID: "session"},
	)
	if err != nil {
		t.Fatal(err)
	}
	prior := adksession.NewEvent(t.Context(), "prior-invocation")
	prior.Author = "incumbent-agent"
	prior.Content = genai.NewContentFromText("prior recovery event", genai.RoleModel)
	prior.Actions.StateDelta = map[string]any{"retained": "state"}
	if err := service.AppendEvent(t.Context(), wantSession, prior); err != nil {
		t.Fatal(err)
	}
	record := baldastate.SessionRecord{
		SessionID: "session", UserID: "user", ChannelType: locator.ChannelType, AddressKey: locator.AddressKey,
		AddressJSON: locator.AddressJSON, AgentName: "provider", WorkspaceDir: workspaceDir,
		RuntimeSnapshotID: integrationRuntimeSnapshotID, ProviderBindingJSON: agentRuntime.ProviderBindingJSON,
		Status: baldastate.SessionStatusActive,
	}
	archiveID := "0b3d577e-f3dc-4571-b4a7-bff21a280e35"
	now := time.Now().UTC()
	archiveIntent := chatarchivecmd.Intent{
		Token: "model-adapter-archive", Kind: chatarchivecmd.KindFresh, At: now,
		Session: chatarchivecmd.Session{
			ID: archiveID, StableID: record.SessionID, RuntimeID: "session",
			Persistence: chatarchivecmd.PersistenceDurable, BootID: "model-adapter", StartedAt: now, ObservedAt: now,
			Location: chatarchivecmd.Location{Channel: locator.ChannelType, AddressKey: locator.AddressKey, Locator: locator.ChannelType + ":" + locator.AddressKey},
		},
	}
	if _, err := provider.ChatArchive().Begin(t.Context(), archiveIntent); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.ChatArchive().Activate(t.Context(), archiveIntent.Token, &record); err != nil {
		t.Fatal(err)
	}
	operationAt := time.Now().UTC().Add(-time.Minute)
	intent := baldastate.RuntimeOperationRecord{
		OperationID: "operation", SessionID: "session", InputHash: strings.Repeat("a", 64),
		Kind: string(baldastate.RuntimeOperationKindModel), State: baldastate.RuntimeOperationPrepared,
		ExpectedArchiveID: archiveID,
		TargetSnapshotID:  integrationRuntimeSnapshotID, TargetProviderBindingJSON: agentRuntime.ProviderBindingJSON, TargetModel: "model-next",
		CreatedAt: operationAt, UpdatedAt: operationAt,
	}
	if _, err := provider.RuntimeOperations().Begin(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	if err := provider.RuntimeOperations().MarkApplying(t.Context(), intent.OperationID, intent.InputHash); err != nil {
		t.Fatal(err)
	}
	service.createCalls.Store(0)
	service.deleteCalls.Store(0)
	runtimeManager.closeCalls.Store(0)

	restarted := newManager()
	t.Cleanup(func() { _ = restarted.Stop(context.Background()) })
	restored, err := restarted.RestoreSession(t.Context(), baldasession.SessionContext{Locator: locator, UserID: "user"})
	if err != nil || restored == nil {
		t.Fatalf("RestoreSession() = %p, %v", restored, err)
	}
	restoredLease, err := restored.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	defer restoredLease.Release()
	if restoredLease.SessionService() != service || restoredLease.AppName() != agentRuntime.AppName ||
		restoredLease.UserID() != "user" || restoredLease.SessionID() != "session" ||
		restoredLease.Generation() != 1 || restoredLease.EffectiveModel() != "model-next" ||
		restoredLease.RuntimeSnapshotID() != integrationRuntimeSnapshotID || restoredLease.ProviderBindingJSON() != agentRuntime.ProviderBindingJSON {
		t.Fatalf("restored runtime identity/generation/model = %q/%q/%q/%d/%q", restoredLease.AppName(), restoredLease.UserID(), restoredLease.SessionID(), restoredLease.Generation(), restoredLease.EffectiveModel())
	}
	stateValue, stateErr := restoredLease.Session().State().Get("retained")
	if stateErr != nil || stateValue != "state" {
		t.Fatalf("restored state = %v, %v", stateValue, stateErr)
	}
	foundPrior := false
	for event := range restoredLease.Session().Events().All() {
		if event.Content != nil && len(event.Content.Parts) > 0 && event.Content.Parts[0].Text == "prior recovery event" {
			foundPrior = true
		}
	}
	if !foundPrior {
		t.Fatal("restored session lost prior event")
	}
	if control.inspectCalls.Load() != 1 || control.validateCalls.Load() != 0 || control.changeCalls.Load() != 1 {
		t.Fatalf("control calls inspect/validate/change = %d/%d/%d", control.inspectCalls.Load(), control.validateCalls.Load(), control.changeCalls.Load())
	}
	if service.createCalls.Load() != 0 || service.deleteCalls.Load() != 0 {
		t.Fatalf("recovery session mutations: Create=%d Delete=%d", service.createCalls.Load(), service.deleteCalls.Load())
	}
	if runtimeManager.closeCalls.Load() != 0 {
		t.Fatalf("published recovery runtime closes = %d, want 0", runtimeManager.closeCalls.Load())
	}
	for _, request := range runtimeManager.sessionRequests() {
		if request.RuntimeSnapshotID != integrationRuntimeSnapshotID || request.ProviderBindingJSON != agentRuntime.ProviderBindingJSON {
			t.Fatalf("legacy RuntimeForSession() request = snapshot %q binding %q", request.RuntimeSnapshotID, request.ProviderBindingJSON)
		}
	}
}
