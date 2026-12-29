//go:build integration

package webhookfx

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
	"github.com/rs/zerolog"
)

func TestHTTPContributionDerivesPathAcrossProviderRestart(t *testing.T) {
	path := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "webhooks.db"))
	provider, err := state.NewSQLiteProvider(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.Close(); err != nil {
		t.Fatal(err)
	}
	fixture, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	secret := "legacy-secret"
	sum := sha256.Sum256([]byte(secret))
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = fixture.ExecContext(t.Context(), `INSERT INTO balda_webhook_routes
		(name, source, prompt_template, auth_type, auth_header, secret_verifier, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, "later", state.WebhookRouteSourceManaged,
		"{{.RawBody}}", webhookroutecmd.AuthTypeHeader, webhookroutecmd.ManagedSecretHeader,
		hex.EncodeToString(sum[:]), 1, now, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.Close(); err != nil {
		t.Fatal(err)
	}
	for restart := range 2 {
		provider, err = state.NewSQLiteProvider(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		store := provider.WebhookRoutes()
		ingress, err := webhookapp.NewIngress("/balda", nil, routeLookup{store: store}, &contributionAcceptor{})
		if err != nil {
			t.Fatal(err)
		}
		receiver, err := webhook.NewReceiver(webhook.Config{}, ingress, zerolog.Nop())
		if err != nil {
			t.Fatal(err)
		}
		registry, err := httpfx.NewRegistry("/balda")
		if err != nil {
			t.Fatal(err)
		}
		if err := NewHTTPContribution(receiver, ingress)(t.Context(), registry); err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/balda/webhooks/later", strings.NewReader("order 42"))
		request.Header.Set(webhookroutecmd.ManagedSecretHeader, secret)
		response := httptest.NewRecorder()
		registry.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusAccepted {
			t.Errorf("restart %d: status = %d, want 202", restart, response.Code)
		}
		record, found, err := store.Get(t.Context(), "later")
		if err != nil || !found || record.Name != "later" {
			t.Errorf("restart %d: record = %+v, found = %t, err = %v", restart, record, found, err)
		}
		if err := provider.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
