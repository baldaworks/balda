//go:build integration

package feature

import (
	"net/http"
	"sync/atomic"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/backoffice/bootstrap"
	"go.laravel.com/laraveltest"
)

func TestServiceAccountRequestAuthorization(t *testing.T) {
	const token = "balda_sa_fixture"
	var active atomic.Bool
	active.Store(true)
	serveCore(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !active.Load() || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/core/v1/viewer":
			coreJSON(t, w, coreapi.Viewer{Username: "fixture", Role: "administrator", Navigation: []coreapi.NavGroup{}})
		case "/api/core/v1/overview":
			coreJSON(t, w, coreapi.Overview{Integrations: []coreapi.OverviewIntegration{}})
		default:
			t.Errorf("unexpected Core path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	client := laraveltest.New(t, bootstrap.Options()).WithoutRedirects()
	client = inertiaClient(client)
	client.Get("/").AssertRedirect("/login")

	service := client.WithToken(token)
	service.Get("/").AssertOK().AssertInertia("Overview").AssertProp("serviceAccount", true)
	service.Get("/account").AssertForbidden()

	active.Store(false)
	service.Get("/").AssertUnauthorized()
	client.Get("/").AssertRedirect("/login")
}
