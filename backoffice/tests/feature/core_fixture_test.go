//go:build integration || e2e

package feature

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
)

func serveCore(t *testing.T, handler http.Handler) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv("BALDA_CORE_URL", server.URL+"/api/core/v1")
}

func coreJSON(t *testing.T, w http.ResponseWriter, body any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		t.Error(err)
	}
}

func registerOverview(t *testing.T, core *http.ServeMux) {
	t.Helper()
	core.HandleFunc("GET /api/core/v1/viewer", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.Viewer{Username: "administrator", Role: "administrator", Navigation: []coreapi.NavGroup{}})
	})
	core.HandleFunc("GET /api/core/v1/overview", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.Overview{Integrations: []coreapi.OverviewIntegration{}})
	})
}
