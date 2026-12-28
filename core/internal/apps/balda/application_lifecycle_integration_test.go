//go:build integration

package balda

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice"
	"github.com/baldaworks/balda/core/internal/apps/balda/appports"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestBackofficeReadinessAndSharedIngressRollback(t *testing.T) {
	provider, err := state.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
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

func TestManagedLifecyclePreparesBeforeRecoveryAndSkipsSingletons(t *testing.T) {
	path := statetest.TempSQLite(t)
	p, err := state.Open(t.Context(), state.DatabaseConfig{Type: "sqlite", SQLite: state.SQLiteConfig{Path: path}})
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
