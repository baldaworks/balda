package balda

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/backoffice"
	"github.com/baldaworks/balda/internal/apps/balda/appports"
	"github.com/baldaworks/balda/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/internal/apps/balda/mcpfx"
	"github.com/baldaworks/balda/internal/apps/balda/mcpmanage"
	"github.com/baldaworks/balda/internal/apps/balda/state"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type lifecycleGrantStore struct{}

func (lifecycleGrantStore) CheckMCPAuthority(context.Context, mcpcmd.Authority) error { return nil }
func (lifecycleGrantStore) GetMCPGrant(context.Context, mcpcmd.AuthBinding) (mcpcmd.Grant, bool, error) {
	return mcpcmd.Grant{}, false, nil
}
func (lifecycleGrantStore) ListMCPGrants(context.Context) ([]mcpcmd.Grant, error)    { return nil, nil }
func (lifecycleGrantStore) SaveGrant(context.Context, mcpmanage.GrantMutation) error { return nil }

type lifecycleAuthorizationBinding struct{}

func (lifecycleAuthorizationBinding) BindAuthorization(context.Context, mcpcmd.SelectAuthorization) (mcpcmd.Item, error) {
	return mcpcmd.Item{}, nil
}

func TestCommandRecoveryWorkersFollowReadinessAndPrecedeStateClose(t *testing.T) {
	t.Parallel()

	readinessErr := errors.New("administrator missing")
	var calls []string
	workerStages := commandRecoveryStages(
		func() { calls = append(calls, "start dispatcher") },
		func(context.Context) error { calls = append(calls, "stop dispatcher"); return nil },
		func() { calls = append(calls, "start answer recovery") },
		func(context.Context) error { calls = append(calls, "stop answer recovery"); return nil },
	)
	stages := append([]lifecycleStage{
		{name: "state provider", stop: func(context.Context) error {
			calls = append(calls, "close state")
			return nil
		}},
		{name: "user readiness", start: func(context.Context) error { return readinessErr }},
	}, workerStages...)
	coordinator := newApplicationLifecycle(zerolog.Nop(), stages)
	if err := coordinator.Start(t.Context()); !errors.Is(err, readinessErr) {
		t.Fatalf("Start() error = %v, want %v", err, readinessErr)
	}
	if want := []string{"close state"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls after readiness failure = %v, want %v", calls, want)
	}

	calls = nil
	stages[1].start = func(context.Context) error {
		calls = append(calls, "ready")
		return nil
	}
	coordinator = newApplicationLifecycle(zerolog.Nop(), stages)
	if err := coordinator.Start(t.Context()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := coordinator.Stop(t.Context()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	want := []string{
		"ready",
		"start dispatcher",
		"start answer recovery",
		"stop answer recovery",
		"stop dispatcher",
		"close state",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("normal lifecycle calls = %v, want %v", calls, want)
	}
}

func TestMCPAuthorizationsCloseWhenEarlyStartupFails(t *testing.T) {
	credentials, err := newMCPService(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	grants, err := mcpmanage.NewGrants(credentials, lifecycleGrantStore{}, mcpfx.NewOAuthProvider(nil))
	if err != nil {
		t.Fatal(err)
	}
	authorizations, err := mcpmanage.NewAuthorizations(grants, "https://example.test/backoffice/mcp/oauth/callback", lifecycleAuthorizationBinding{})
	if err != nil {
		t.Fatal(err)
	}
	stages := applicationLifecycleStages(applicationLifecycleParams{MCPAuthorizations: authorizations}, &telegramLifecycle{})
	if stages[0].name != "MCP authorization attempts" {
		t.Fatalf("first lifecycle stage = %q, want authorization cleanup", stages[0].name)
	}
	coordinator := newApplicationLifecycle(zerolog.Nop(), []lifecycleStage{stages[0], {
		name: "user readiness", start: func(context.Context) error { return errors.New("administrator missing") },
	}})
	if err := coordinator.Start(t.Context()); err == nil {
		t.Fatal("early startup unexpectedly succeeded")
	}
	_, err = authorizations.BeginBrowser(t.Context(), mcpcmd.Revision{ConnectionID: "protected"}, "", mcpmanage.OAuthClient{}, mcpcmd.Authority{})
	if !errors.Is(err, mcpcmd.ErrUnavailable) {
		t.Fatalf("authorization after startup rollback = %v, want unavailable", err)
	}
}

func TestApplicationLifecycleStartsInOrderAndStopsInReverse(t *testing.T) {
	t.Parallel()

	var calls []string
	stage := func(name string) lifecycleStage {
		return lifecycleStage{
			name: name,
			start: func(context.Context) error {
				calls = append(calls, "start "+name)
				return nil
			},
			stop: func(context.Context) error {
				calls = append(calls, "stop "+name)
				return nil
			},
		}
	}
	lifecycle := newApplicationLifecycle(zerolog.Nop(), []lifecycleStage{
		stage("mcp"),
		stage("provider"),
		stage("actors"),
		stage("ingress"),
	})

	if err := lifecycle.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := lifecycle.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}

	want := []string{
		"start mcp",
		"start provider",
		"start actors",
		"start ingress",
		"stop ingress",
		"stop actors",
		"stop provider",
		"stop mcp",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("lifecycle calls = %v, want %v", calls, want)
	}
}

func TestApplicationLifecycleStagesStartQuestionProjectorAfterTransport(t *testing.T) {
	t.Parallel()

	stages := applicationLifecycleStages(applicationLifecycleParams{
		TransportStages: []appports.TransportLifecycleStage{
			{Name: "zulip ingress"},
			{Name: "slack agent ingress"},
		},
	}, &telegramLifecycle{})
	names := make([]string, 0, len(stages))
	for _, stage := range stages {
		names = append(names, stage.name)
		if stage.name == "provider runtime" && stage.start != nil {
			t.Fatal("provider runtime has an eager startup hook")
		}
	}

	want := []string{
		"MCP authorization attempts",
		"user readiness",
		"SSH credential readiness",
		"integration credential readiness",
		"command ingress outbox",
		"question answer recovery",
		"bundled MCP",
		"managed MCP credential readiness",
		"managed provider credential readiness",
		"MCP credential bridge",
		"runtime contribution catalog",
		"session-memory runtime",
		"provider runtime",
		"session manager",
		"durable transport",
		"session-memory ingress outbox",
		"session memory",
		"turn dispatcher",
		"question delivery binding projector",
		"job event projector",
		"job event outbox",
		"actor host",
		"webhook run finalizer",
		"scheduled jobs",
		sharedHTTPIngressStage,
		"zulip ingress",
		"slack agent ingress",
		"telegram ingress",
		"startup readiness notification",
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("lifecycle stages = %v, want %v", names, want)
	}
}

func TestBackofficeReadinessAndSharedIngressRollback(t *testing.T) {
	provider, err := state.NewSQLiteProvider(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	if err := reserved.Close(); err != nil {
		t.Fatal(err)
	}
	runtime, err := backoffice.NewRuntime(backoffice.ResolvedConfig{Server: backoffice.ResolvedServerConfig{
		ListenAddr: address, PublicURL: "http://127.0.0.1:8095",
		AccessTokenTTL: 15 * time.Minute, RefreshTokenTTL: 12 * time.Hour,
	}}, provider)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := httpfx.NewRegistry("")
	if err != nil {
		t.Fatal(err)
	}
	params := applicationLifecycleParams{
		Backoffice: runtime, HTTPRegistry: registry,
		HTTPConfig:  ResolvedHTTPConfig{ListenAddr: address, BaseURL: "http://" + address},
		Config:      BaldaConfig{HTTP: HTTPConfig{ListenAddr: address, BaseURL: "http://" + address}},
		WebhookHTTP: func(context.Context, *httpfx.Registry) error { return nil },
	}
	var server *httpfx.Server
	workerStarted := false
	coordinator := newApplicationLifecycle(zerolog.Nop(), []lifecycleStage{
		{name: "user readiness", start: runtime.ValidateReady},
		{name: sharedHTTPIngressStage, start: func(ctx context.Context) error {
			var err error
			server, err = startSharedHTTPIngress(ctx, params)
			return err
		}, stop: func(ctx context.Context) error { return server.Stop(ctx) }},
		{name: "dependent worker", start: func(context.Context) error {
			workerStarted = true
			return errors.New("worker failed")
		}},
	})
	if err := coordinator.Start(t.Context()); err == nil || workerStarted {
		t.Fatalf("startup without admin = %v, worker started = %t", err, workerStarted)
	}
	if _, err := runtime.BootstrapAdmin(t.Context(), backoffice.BootstrapInput{
		Username: "superuser", Password: []byte("correct horse battery staple"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Start(t.Context()); err == nil || !workerStarted {
		t.Fatalf("dependent worker failure = %v, worker started = %t", err, workerStarted)
	}
	connection, err := net.DialTimeout("tcp", address, time.Second)
	if err == nil {
		_ = connection.Close()
		t.Fatal("Backoffice listener remained open after ingress rollback")
	}
}

func TestApplicationLifecycleRollsBackStartedStages(t *testing.T) {
	t.Parallel()

	startErr := errors.New("listen failed")
	var calls []string
	lifecycle := newApplicationLifecycle(zerolog.Nop(), []lifecycleStage{
		{
			name: "provider",
			start: func(context.Context) error {
				calls = append(calls, "start provider")
				return nil
			},
			stop: func(context.Context) error {
				calls = append(calls, "stop provider")
				return nil
			},
		},
		{
			name: "ingress",
			start: func(context.Context) error {
				calls = append(calls, "start ingress")
				return startErr
			},
		},
	})

	err := lifecycle.Start(context.Background())
	if !errors.Is(err, startErr) {
		t.Fatalf("Start() error = %v, want %v", err, startErr)
	}
	want := []string{"start provider", "start ingress", "stop provider"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("lifecycle calls = %v, want %v", calls, want)
	}
}

func TestManagedLifecyclePreparesBeforeRecoveryAndSkipsSingletons(t *testing.T) {
	p, err := state.Open(t.Context(), state.DatabaseConfig{Type: "sqlite", SQLite: state.SQLiteConfig{Path: filepath.Join(t.TempDir(), "state.db")}})
	require.NoError(t, err)
	defer func() { _ = p.Close() }()
	m, err := integrationruntime.New(p.Integrations(), newTransportFactories(transportParams{}))
	require.NoError(t, err)
	stages := applicationLifecycleStages(applicationLifecycleParams{
		Managed: m, TransportStages: []appports.TransportLifecycleStage{{Name: "previous transport"}},
	}, nil)
	var names []string
	for _, stage := range stages {
		names = append(names, stage.name)
	}
	require.NotContains(t, names, "previous transport")
	require.NotContains(t, names, "telegram ingress")
	last := -1
	for _, name := range []string{"integration credential readiness", "integration routing", "command ingress outbox", "scheduled jobs", sharedHTTPIngressStage, "managed transports"} {
		i := slices.Index(names, name)
		require.Greater(t, i, last, name)
		last = i
	}
	ctx := t.Context()
	require.NoError(t, stages[slices.Index(names, "integration routing")].start(ctx))
	require.True(t, m.Managed())
	require.NoError(t, stages[last].start(ctx))
	require.NoError(t, stages[last].stop(ctx))
}
