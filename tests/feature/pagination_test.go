package feature

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/backoffice/bootstrap"
	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/laraveltest"
	"go.laravel.com/vite"
)

func coreJSON(t *testing.T, w http.ResponseWriter, body any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		t.Error(err)
	}
}

func newCoreClient(t *testing.T, core *http.ServeMux) *laraveltest.Client {
	t.Helper()
	core.HandleFunc("GET /api/core/v1/viewer", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, coreapi.Viewer{Username: "administrator", Role: "administrator", Navigation: []coreapi.NavGroup{}})
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("Core request is missing the test session bearer")
		}
		core.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("BALDA_CORE_URL", server.URL+"/api/core/v1")
	client := laraveltest.New(t, bootstrap.Options()).WithSession(map[string]any{
		"access":  "synthetic",
		"expires": time.Now().Add(time.Hour).Format(time.RFC3339Nano),
	})
	version, _ := vite.From(client.Context()).ManifestHash()
	return client.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", version)
}

func TestScheduleListRecoversAfterDisablingLastMatchOnSecondPage(t *testing.T) {
	var count atomic.Int32
	count.Store(11)
	core := http.NewServeMux()
	core.HandleFunc("GET /api/core/v1/job-providers", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.JobProviders{Items: []coreapi.JobProvider{{ID: "remote", Label: "Remote"}}})
	})
	core.HandleFunc("GET /api/core/v1/integrations", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.IntegrationPage{Items: []coreapi.Integration{}, Page: 1, PerPage: 100})
	})
	core.HandleFunc("GET /api/core/v1/schedules", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		remaining := int(count.Load())
		if query.Get("lifecycle") != "all" || query.Get("state") != "active" || query.Get("sort") != "desc" {
			t.Errorf("Core received the wrong schedule filters: %s", r.URL.RawQuery)
		}
		items := []coreapi.Schedule{}
		if query.Get("page") == "1" {
			for i := range min(remaining, 10) {
				items = append(items, coreapi.Schedule{ID: fmt.Sprintf("job-%02d", i), Cron: "0 9 * * *", State: coreapi.ScheduleStateActive})
			}
		} else if query.Get("page") == "2" && remaining == 11 {
			items = append(items, coreapi.Schedule{ID: "job-10", Cron: "0 9 * * *", State: coreapi.ScheduleStateActive})
		}
		coreJSON(t, w, coreapi.ListSchedulesOK{Items: items, Total: remaining})
	})
	core.HandleFunc("PUT /api/core/v1/schedules/job-10/selection", func(w http.ResponseWriter, _ *http.Request) {
		count.Add(-1)
		coreJSON(t, w, &coreapi.Schedule{ID: "job-10", Cron: "0 9 * * *", State: coreapi.ScheduleStateDisabled})
	})
	client := newCoreClient(t, core)
	const filters = "lifecycle=all&sort=desc&state=active"
	const list = "/schedules?" + filters
	const second = list + "&page=2"

	client.Get(second).AssertOK().AssertInertia("Schedules").AssertProp("filters.page", 2)
	client.Get(second+"&new=1").AssertOK().AssertInertia("ScheduleEditor").AssertProp("providers.0.id", "remote")

	client.WithoutRedirects().
		PostJSON("/schedules/job-10/selection?"+filters+"&page=2", map[string]any{
			"confirm": true, "enabled": false, "expected_version": "1",
		}).AssertRedirect("/schedules/job-10?lifecycle=all&page=2&sort=desc&state=active")
	client.Get(second).AssertRedirect(list+"&page=1").AssertOK().AssertInertia("Schedules").
		AssertProp("filters.page", 1).AssertProp("total", 10)

	count.Store(0)
	client.Get(second).AssertRedirect(list+"&page=1").AssertOK().AssertInertia("Schedules").AssertProp("total", 0)
}

func TestFactListRecoversAfterDeletingLastMatchOnSecondPage(t *testing.T) {
	var count atomic.Int32
	count.Store(11)
	core := http.NewServeMux()
	core.HandleFunc("GET /api/core/v1/memory/facts", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		remaining := int(count.Load())
		if query.Get("q") != "sample fact" || query.Get("sort") != "desc" {
			t.Errorf("Core received the wrong fact filters: %s", r.URL.RawQuery)
		}
		items := []coreapi.MemoryFact{}
		if query.Get("page") == "1" {
			for i := range min(remaining, 10) {
				items = append(items, coreapi.MemoryFact{ID: fmt.Sprint(i + 1), Fact: "sample fact"})
			}
		} else if query.Get("page") == "2" && remaining == 11 {
			items = append(items, coreapi.MemoryFact{ID: "11", Fact: "sample fact"})
		}
		coreJSON(t, w, coreapi.MemoryFactPage{Items: items, Total: remaining, TotalFacts: remaining, Enabled: true})
	})
	core.HandleFunc("DELETE /api/core/v1/memory/facts/11", func(w http.ResponseWriter, _ *http.Request) {
		count.Add(-1)
		w.WriteHeader(http.StatusNoContent)
	})
	client := newCoreClient(t, core)
	const filters = "q=sample+fact&sort=desc"
	const list = "/memory?" + filters
	const second = list + "&page=2"

	client.Get(second).AssertOK().AssertInertia("Memory").AssertProp("filters.page", 2)
	client.Get("/memory/new?" + filters + "&page=2").AssertOK().AssertInertia("MemoryFact")
	client.WithoutRedirects().
		PostJSON("/memory/11/delete?"+filters+"&page=2", map[string]any{
			"confirm": true, "expected_version": "1",
		}).AssertRedirect("/memory?page=2&" + filters)
	client.Get(second).AssertRedirect(list+"&page=1").AssertOK().AssertInertia("Memory").
		AssertProp("filters.page", 1).AssertProp("page.total", 10)

	count.Store(0)
	client.Get(second).AssertRedirect(list+"&page=1").AssertOK().AssertInertia("Memory").AssertProp("page.total", 0)
}

func TestListFailuresAreNotRedirectedToFirstPage(t *testing.T) {
	core := http.NewServeMux()
	core.HandleFunc("GET /api/core/v1/schedules", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	core.HandleFunc("GET /api/core/v1/memory/facts", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	client := newCoreClient(t, core)
	client.Get("/schedules?page=4").AssertStatus(http.StatusForbidden)
	client.Get("/memory?page=4").AssertStatus(http.StatusServiceUnavailable)
}

func TestServiceAccountRequestAuthorization(t *testing.T) {
	const token = "balda_sa_fixture"
	var active atomic.Bool
	active.Store(true)
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	t.Cleanup(core.Close)
	t.Setenv("BALDA_CORE_URL", core.URL+"/api/core/v1")
	client := laraveltest.New(t, bootstrap.Options()).WithoutRedirects()
	version, _ := vite.From(client.Context()).ManifestHash()
	client = client.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", version)
	client.Get("/").AssertRedirect("/login")

	service := client.WithToken(token)
	service.Get("/").AssertOK().AssertInertia("Overview").AssertProp("serviceAccount", true)
	service.Get("/account").AssertForbidden()

	active.Store(false)
	service.Get("/").AssertUnauthorized()
	client.Get("/").AssertRedirect("/login")
}
