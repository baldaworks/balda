//go:build integration

package feature

import (
	"net/http"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/backoffice/bootstrap"
	"go.laravel.com/laraveltest"
	"go.laravel.com/vite"
)

func inertiaClient(client *laraveltest.Client) *laraveltest.Client {
	version, _ := vite.From(client.Context()).ManifestHash()
	return client.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", version)
}

func newCoreClient(t *testing.T, core *http.ServeMux) *laraveltest.Client {
	t.Helper()
	core.HandleFunc("GET /api/core/v1/viewer", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, coreapi.Viewer{Username: "administrator", Role: "administrator", Navigation: []coreapi.NavGroup{}})
	})
	serveCore(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("Core request is missing the test session bearer")
		}
		core.ServeHTTP(w, r)
	}))
	client := laraveltest.New(t, bootstrap.Options()).WithSession(map[string]any{
		"access":  "synthetic",
		"expires": time.Now().Add(time.Hour).Format(time.RFC3339Nano),
	})
	return inertiaClient(client)
}
