//go:build integration

package feature

import (
	"net/http"
	"testing"
	"time"

	"github.com/baldaworks/balda/backoffice/bootstrap"
	"go.laravel.com/laraveltest"
)

func TestMCPDelegation(t *testing.T) {
	const invite = "https://balda.example/backoffice/mcp/oauth/callback?launch#one-time"
	const poll = "/mcp/oauth/attempts/attempt/status"
	core := http.NewServeMux()
	core.HandleFunc("POST /api/core/v1/mcp/oauth/attempts", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, map[string]any{"id": "attempt", "connection_id": "worker", "expires_at": time.Now().Add(time.Minute), "browser": map[string]string{"authorization_url": invite}})
	})
	core.HandleFunc("GET /api/core/v1/mcp/oauth/device/attempt", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, map[string]any{"id": "attempt", "connection_id": "worker", "expires_at": time.Now().Add(time.Minute), "status": "authorized"})
	})
	browser := newCoreClient(t, core)
	browser.PostJSON("/mcp/oauth/attempts", map[string]string{"connection_id": "worker", "flow": "browser", "client_auth_method": "none"}).
		AssertOK().AssertHeaderContains("Cache-Control", "no-store").AssertJSONPath("redirect", invite).AssertJSONPath("statusPath", poll).
		AssertJSONPath("connectionPath", "/mcp/connections/worker").AssertJSONPath("cancelPath", "/mcp/oauth/attempts/attempt/cancel")
	browser.Get(poll).AssertOK().AssertJSONPath("status", "authorized").AssertHeaderContains("Cache-Control", "no-store")
	guest := laraveltest.New(t, bootstrap.Options()).WithoutRedirects()
	guest.Get(poll).AssertRedirect("/login")
	guest.Get("/mcp/oauth/return?result=authorized_pending").AssertOK().AssertSee("You can close this tab").AssertHeaderContains("Cache-Control", "no-store")
}

func TestMCPDeviceUnsupported(t *testing.T) {
	core := http.NewServeMux()
	core.HandleFunc("POST /api/core/v1/mcp/oauth/attempts", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
	})
	newCoreClient(t, core).PostJSON("/mcp/oauth/attempts", map[string]string{"connection_id": "worker", "flow": "device", "client_auth_method": "none", "client_id": "registered"}).
		AssertStatus(422).AssertJSONPath("message", "The issuer or client does not allow device authorization. Check the client settings or use the browser link.")
}
