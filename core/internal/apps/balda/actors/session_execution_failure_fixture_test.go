package actors

import (
	"context"
	"iter"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/automode"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionturn"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionturnapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	adkrunner "google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
)

func executionFailureActor(t *testing.T, run func(adkagent.InvocationContext) iter.Seq2[*adksession.Event, error], build ...func(*recordingHandlerCommandBus) *sessionturnapp.TurnExecutionService) (*SessionActorExecutor, *recordingHandlerCommandBus, turncmd.SessionTurnPayload) {
	t.Helper()
	const appName = "execution-failure"
	sessions := adksession.InMemoryService()
	agent, err := adkagent.New(adkagent.Config{Name: appName, Run: run})
	if err != nil {
		t.Fatal(err)
	}
	runner, err := adkrunner.New(adkrunner.Config{AppName: appName, Agent: agent, SessionService: sessions})
	if err != nil {
		t.Fatal(err)
	}
	created, err := sessions.Create(t.Context(), &adksession.CreateRequest{AppName: appName, UserID: "telegram-user"})
	if err != nil {
		t.Fatal(err)
	}
	active := &failureActiveSession{runner: runner, id: created.Session.ID()}
	bus := &recordingHandlerCommandBus{}
	execution := sessionturnapp.NewTurnExecutionServiceWithJobEvents(bus, nil, nil, zerolog.Nop(), automode.DefaultMaxTurns)
	if len(build) != 0 {
		execution = build[0](bus)
	}
	registry := deliveryfmt.NewStructuredRegistry()
	if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportTelegram, deliveryfmt.TurnFailureDescriptor, acceptedFinalFailureRenderer{}); err != nil {
		t.Fatal(err)
	}
	execution.SetStructuredMessageRegistry(registry)
	queued := sessionturn.New(failureSessionAccessor{active}, sessionturnapp.NewProviderTurnExecutorFromService(execution), nil, zerolog.Nop())
	turns := NewTurnDispatcher(zerolog.Nop())
	t.Cleanup(func() { _ = turns.Shutdown(context.Background()) })
	actor := NewSessionActor(SessionActorConfig{Turns: turns, Runner: queued, Dispatcher: bus})
	payload := turncmd.SessionTurnPayload{Text: "message", UserID: "telegram-user", MessageID: 5316, Source: turncmd.SourceTelegram, Deliver: true,
		Locator: deliverycmd.Locator{SessionID: "tg-10001-0", ChannelType: "telegram", AddressKey: "10001:0", AddressJSON: `{"chat_id":10001,"topic_id":0}`}}
	return actor, bus, payload
}

// acceptedFinalFailureRenderer keeps the actor settlement fixture independent
// of transport-specific presentation while exercising the required registry seam.
type acceptedFinalFailureRenderer struct{}

func (acceptedFinalFailureRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[deliveryfmt.TurnFailure]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{Text: env.Body.Text, DeliveryFormat: deliveryfmt.DeliveryFormatNone}, nil
}

type failureActiveSession struct {
	runner *adkrunner.Runner
	id     string
}

func (*failureActiveSession) GetSessionID() string { return "tg-10001-0" }
func (*failureActiveSession) RuntimeStateValue(context.Context, string) (any, bool, error) {
	return nil, false, nil
}
func (s *failureActiveSession) AcquireRuntime() (sessionturn.RuntimeLease, error) { return s, nil }
func (s *failureActiveSession) Runner() *adkrunner.Runner                         { return s.runner }
func (*failureActiveSession) UserID() string                                      { return "telegram-user" }
func (s *failureActiveSession) SessionID() string                                 { return s.id }
func (*failureActiveSession) ArchiveID() string                                   { return "" }
func (*failureActiveSession) RuntimeSnapshotID() string                           { return "" }
func (*failureActiveSession) Release()                                            {}

type failureSessionAccessor struct{ active sessionturn.ActiveSession }

func (s failureSessionAccessor) GetSession(sessionturn.SessionLocator) (sessionturn.ActiveSession, error) {
	return s.active, nil
}
func (s failureSessionAccessor) RestoreSession(context.Context, sessionturn.SessionContext) (sessionturn.ActiveSession, error) {
	return s.active, nil
}
func (s failureSessionAccessor) EnsureSession(context.Context, sessionturn.SessionContext, string) (sessionturn.ActiveSession, error) {
	return s.active, nil
}
func (s failureSessionAccessor) EnsureTransientSession(context.Context, sessionturn.SessionContext, string) (sessionturn.ActiveSession, error) {
	return s.active, nil
}
