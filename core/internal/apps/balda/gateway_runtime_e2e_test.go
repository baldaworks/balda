//go:build e2e

package balda

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookmanagement"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutefx"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/stretchr/testify/require"
)

// Reuse the actor fixture's completed admission. A second HTTP submission
// through another process must resolve the same durable job.
func checkGatewayProcess(t *testing.T, db state.Provider, in *webhookapp.Ingress, jobID string) {
	t.Helper()
	d := t.TempDir()
	bin := filepath.Join(d, "gateway")
	build := exec.CommandContext(t.Context(), "go", "-C", "../../../../gateway", "build", "-o", bin, "./cmd/gateway")
	output, err := build.CombinedOutput()
	require.NoError(t, err, "%s", output)
	broker, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: d, MaxPayload: 4 << 20})
	require.NoError(t, err)
	go broker.Start()
	t.Cleanup(broker.Shutdown)
	require.True(t, broker.ReadyForConnections(5*time.Second))
	key := filepath.Join(d, "bridge.key")
	require.NoError(t, os.WriteFile(key, []byte(strings.Repeat("42", 32)), 0600))
	t.Setenv("BALDA_GATEWAY_KEY_FILE", key)
	t.Setenv("BALDA_GATEWAY_NATS_URL", broker.ClientURL())
	t.Setenv("BALDA_GATEWAY_NATS_CREDS", "")
	t.Setenv("BALDA_HTTP_BASE_PATH", "")
	t.Setenv("BALDA_GATEWAY_LISTEN_ADDR", freeTestAddress(t))
	addr := freeTestAddress(t)
	p := sharedHTTPWithProvider(t, addr, "", db)
	p.PublicCallbacks, err = httpfx.NewRegistry("")
	require.NoError(t, err)
	p.WebhookIngress = in
	routes := webhookmanagement.New(webhookroutefx.NewStore(db))
	require.NoError(t, routes.ReconcileConfig(t.Context(), []webhookroutecmd.ConfiguredRoute{{Name: "actor", PromptTemplate: "Actor: {{.RawBody}}", AuthType: "header", AuthHeader: "X-Actor-Secret", DedupeSource: "request_id", Enabled: true}}))
	require.NoError(t, p.Backoffice.ConfigureWebhooksOperations(webhookbackofficeapp.New(routes, in, db.WebhookAdmissions())))
	token, err := p.Backoffice.CreateServiceAccount(t.Context(), "gateway-test", usercmd.RoleAdministrator)
	require.NoError(t, err)
	private, err := startSharedHTTPIngress(t.Context(), p)
	require.NoError(t, err)
	t.Cleanup(func() { _ = private.Stop(context.Background()) })
	stage := gatewayStage(p)
	require.NoError(t, stage.start(t.Context()))
	stopCore := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stage.stop(ctx))
	}
	active := true
	t.Cleanup(func() {
		if active {
			stopCore()
		}
	})
	child := exec.CommandContext(t.Context(), bin)
	child.Stderr = os.Stderr
	require.NoError(t, child.Start())
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	base := "http://" + os.Getenv("BALDA_GATEWAY_LISTEN_ADDR")
	client := &http.Client{Timeout: 4 * time.Second}
	require.Eventually(t, func() bool {
		resp, err := client.Get(base + "/readyz")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusNoContent
	}, 10*time.Second, 100*time.Millisecond)
	requestID := "actor-request-1"
	check := func(method, url, auth, secret string, status int) []byte {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader("actor input"))
		require.NoError(t, err)
		r.Header.Set("X-Request-Id", requestID)
		if secret != "" {
			r.Header.Set("X-Actor-Secret", secret)
		}
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		resp, err := client.Do(r)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, status, resp.StatusCode, "%s %s: %s", method, url, data)
		return data
	}
	check("POST", "http://"+addr+"/webhooks/actor", "", "", 404)
	check("POST", "http://"+addr+"/gateway/slack/events", "", "", 404)
	check("POST", base+"/gateway/slack/events", "", "", 202)
	check("GET", base+"/api/core/v1/viewer", token, "", 404)
	check("POST", base+"/webhooks/actor", "", "wrong", 401)
	for _, path := range []string{"/webhooks/actor", "/api/v1/webhooks/actor"} {
		data := check("POST", base+path, "", "synthetic-actor-secret", 202)
		var receipt struct {
			JobID     string `json:"job_id"`
			Duplicate bool   `json:"duplicate"`
		}
		require.NoError(t, json.Unmarshal(data, &receipt))
		require.True(t, receipt.Duplicate)
		require.Equal(t, jobID, receipt.JobID)
	}
	requestID = "gateway-first-admission"
	var fresh struct {
		JobID     string `json:"job_id"`
		Duplicate bool   `json:"duplicate"`
	}
	require.NoError(t, json.Unmarshal(check("POST", base+"/api/v1/webhooks/actor", "", "synthetic-actor-secret", 202), &fresh))
	require.NotEmpty(t, fresh.JobID)
	require.NotEqual(t, jobID, fresh.JobID)
	require.False(t, fresh.Duplicate)
	require.Eventually(t, func() bool {
		item, found, err := db.WebhookAdmissions().GetHistory(t.Context(), "actor", fresh.JobID)
		return err == nil && found && item.JobStatus == state.JobStatusCompleted &&
			item.DeliveryStatus == state.DeliveryStatusSent && item.Output == "Processed: Actor: actor input"
	}, 5*time.Second, 25*time.Millisecond)
	url := base + "/api/v1/webhooks/actor/jobs/" + jobID
	check("GET", url, "", "", 401)
	check("GET", url, "balda_sa_invalid", "", 401)
	data := check("GET", url, token, "", 200)
	var result map[string]any
	require.NoError(t, json.Unmarshal(data, &result))
	require.Len(t, result, 4)
	require.Equal(t, jobID, result["job_id"])
	require.NoError(t, p.Backoffice.RevokeServiceAccount(t.Context(), "gateway-test"))
	check("GET", url, token, "", 401)
	stopCore()
	active = false
	check("GET", base+"/livez", "", "", 204)
	check("GET", base+"/readyz", "", "", 503)
	require.NoError(t, stage.start(t.Context()))
	active = true
	check("GET", base+"/readyz", "", "", 204)
	stopCore()
	active = false
	broker.Shutdown()
	check("GET", base+"/readyz", "", "", 503)
	check("POST", base+"/webhooks/actor", "", "synthetic-actor-secret", 503)
}
