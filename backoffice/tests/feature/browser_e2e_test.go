//go:build e2e

package feature

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/backoffice/bootstrap"
	laravel "go.laravel.com"
	"go.laravel.com/config"
)

func TestBackofficeListBrowser(t *testing.T) {
	for _, scenario := range []struct{ name, width, auth string }{
		{"desktop", "1280", "session"},
		{"mobile", "390", "session"},
		{"simple-desktop", "1280", "simple"},
		{"simple-mobile", "390", "simple"},
		{"service-account", "390", "bearer"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			coreHandler := browserCore(t)
			if scenario.auth == "simple" {
				t.Setenv("BALDA_QUICKSTART", "simple")
				coreHandler = withFirstRun(t, coreHandler)
			}
			serveCore(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if scenario.auth == "bearer" && r.Header.Get("Authorization") != "Bearer balda_sa_synthetic" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				coreHandler.ServeHTTP(w, r)
			}))

			server := httptest.NewUnstartedServer(nil)
			defer server.Close()
			origin := "http://" + server.Listener.Addr().String()
			var key [32]byte
			if _, err := rand.Read(key[:]); err != nil {
				t.Fatal(err)
			}
			options := bootstrap.Options()
			options.Env = config.NewEnv(map[string]string{
				"APP_ENV":          "testing",
				"APP_KEY":          "base64:" + base64.StdEncoding.EncodeToString(key[:]),
				"APP_URL":          origin,
				"SESSION_DRIVER":   "memory",
				"CACHE_STORE":      "memory",
				"QUEUE_CONNECTION": "sync",
			})
			app, err := laravel.New(options)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = app.Close() })
			server.Config.Handler = app
			server.Start()

			cmd := exec.CommandContext(t.Context(), "node", "tests/browser/list-parity.cjs", origin, scenario.width, scenario.auth)
			cmd.Dir = config.Root()
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("Playwright at %s px: %v\n%s", scenario.width, err, output)
			}
			t.Logf("Playwright at %s px passed: %s", scenario.width, output)
		})
	}
}

func withFirstRun(t *testing.T, next http.Handler) http.Handler {
	t.Helper()
	var claimed atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/core/v1/transport-capabilities", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, coreapi.TransportCapabilities{TelegramPolling: true})
	})
	mux.HandleFunc("GET /api/core/v1/setup/status", func(w http.ResponseWriter, _ *http.Request) {
		state := "pending"
		if claimed.Load() {
			state = "ready"
		}
		coreJSON(t, w, map[string]string{"state": state})
	})
	mux.HandleFunc("POST /api/core/v1/setup/claim", func(w http.ResponseWriter, r *http.Request) {
		var input coreapi.SetupClaim
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Code != "fresh-code" || input.Password != "synthetic password" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if claimed.Swap(true) {
			t.Error("replayed setup")
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusCreated)
	})
	mux.Handle("/", next)
	return mux
}

func browserCore(t *testing.T) http.Handler {
	t.Helper()
	core := http.NewServeMux()
	browserProviders(t, core)
	browserJobProviders(t, core)
	core.HandleFunc("GET /api/core/v1/providers/live", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.ProviderEditor{
			DefaultProviderID:  coreapi.NewOptString("retired"),
			DefaultUnavailable: coreapi.NewOptBool(true),
			Row:                coreapi.ProviderRow{ID: "live", Type: "opencode", Revision: "current", ReadOnly: true, Enabled: true, Version: "1"},
			Capabilities:       coreapi.ProviderCapabilities{Status: "ready", Models: []string{"dynamic-model"}, FastForward: true},
			EnvironmentNames:   []string{},
		})
	})
	core.HandleFunc("GET /api/core/v1/chat-sessions", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.ChatArchivePage{Rows: []coreapi.ChatSessionSummary{{
			Label: "Sample", Channel: "telegram", Locator: strings.Repeat("1", 60), Status: "Active",
			MessageCount: 4, DetailPath: "/chat-sessions/demo", Activity: "2026-12-03 08:00 UTC",
		}}})
	})
	core.HandleFunc("GET /api/core/v1/plugins", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.InstalledPluginPage{
			Items: []coreapi.InstalledPlugin{{Name: "demo", Version: "1.0", Enabled: true, DetailPath: "/plugins/installed/demo"}},
			Total: 1,
		})
	})
	var version atomic.Int64
	core.HandleFunc("GET /api/core/v1/plugins/installed/demo", func(w http.ResponseWriter, _ *http.Request) {
		v := version.Load()
		event := "PreToolUse"
		if v > 0 {
			event = ""
		}
		coreJSON(t, w, &coreapi.InstalledPluginDetail{
			Row:           coreapi.InstalledPlugin{Name: "demo", Revision: "rev", DetailPath: "/plugins/installed/demo", Enabled: true},
			ExpectedState: "state", Revisions: []coreapi.PluginRevision{}, Contributions: []coreapi.PluginContributionTable{}, Diagnostics: []string{},
			Hooks: []coreapi.PackageHook{{
				Name: "guard", Event: event, Digest: strings.Repeat("a", 64), Enabled: v == 1, Version: v,
				Recent:            []coreapi.HookOutcome{{StartedAt: "2026-10-01T10:00:00Z", Source: "adk", Outcome: "allow", Duration: "lt1s"}},
				ManifestProviders: []string{"codex"}, ManifestTimeout: 0, Providers: []string{},
			}},
		})
	})
	core.HandleFunc("POST /api/core/v1/plugins/actions", func(w http.ResponseWriter, r *http.Request) {
		var input coreapi.PluginAction
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		h, ok := input.Hook.Get()
		v := version.Load()
		if !ok || !input.Confirm || h.Version != v || v >= 3 || string(h.Action) != []string{"approve", "disable", "revoke"}[v] {
			t.Error("invalid approval sequence")
			w.WriteHeader(http.StatusConflict)
			return
		}
		version.Store((v + 1) % 3)
		coreJSON(t, w, &coreapi.PluginActionOutcome{Name: "demo"})
	})
	core.HandleFunc("GET /api/core/v1/integrations", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.IntegrationPage{Items: []coreapi.Integration{}, Page: 1, PerPage: 100})
	})
	core.HandleFunc("POST /api/core/v1/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.SessionCredentials{
			AccessToken: "synthetic", RefreshToken: "synthetic-refresh", CsrfToken: "synthetic-csrf",
			AccessExpiresAt: time.Now().Add(time.Hour), RefreshExpiresAt: time.Now().Add(2 * time.Hour),
			Assurance: "password",
		})
	})
	registerOverview(t, core)

	var disabled atomic.Bool
	const cron = "0 9 * * *"
	core.HandleFunc("GET /api/core/v1/schedules", func(w http.ResponseWriter, r *http.Request) {
		rows := make([]coreapi.Schedule, 0, 11)
		for i := 1; i <= 11; i++ {
			state := coreapi.ScheduleStateActive
			if i == 1 && disabled.Load() {
				state = coreapi.ScheduleStateDisabled
			}
			if filter := r.URL.Query().Get("state"); filter != "all" && filter != string(state) {
				continue
			}
			item := coreapi.Schedule{ID: fmt.Sprintf("job-%02d", i), Cron: cron, State: state}
			if i == 10 {
				item.ID += "-" + strings.Repeat("a", 56)
			}
			if i == 11 {
				item.ReportTo.SetTo("daily-alerts")
				item.LastRunAt.SetTo(time.Date(2026, time.December, 3, 8, 0, 0, 0, time.UTC))
			}
			rows = append(rows, item)
		}
		if r.URL.Query().Get("sort") == "desc" {
			slices.Reverse(rows)
		}
		coreJSON(t, w, &coreapi.ListSchedulesOK{Items: fixturePage(r, rows), Total: len(rows)})
	})
	core.HandleFunc("GET /api/core/v1/schedules/job-01", func(w http.ResponseWriter, _ *http.Request) {
		item := coreapi.Schedule{ID: "job-01", Cron: cron, State: coreapi.ScheduleStateActive}
		version := "1"
		if disabled.Load() {
			item.State = coreapi.ScheduleStateDisabled
			version = "2"
		}
		item.Definition.SetTo(coreapi.ScheduleDefinition{Source: "managed", Version: version, Content: "Synthetic schedule"})
		coreJSON(t, w, &item)
	})
	core.HandleFunc("GET /api/core/v1/schedules/job-01/runs", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.ScheduleRunPage{Items: []coreapi.ScheduleRun{}})
	})
	core.HandleFunc("PUT /api/core/v1/schedules/job-01/selection", func(w http.ResponseWriter, _ *http.Request) {
		disabled.Store(true)
		coreJSON(t, w, &coreapi.Schedule{ID: "job-01", Cron: cron, State: coreapi.ScheduleStateDisabled})
	})

	var deleted atomic.Bool
	fact := func(id int) coreapi.MemoryFact {
		return coreapi.MemoryFact{ID: strconv.Itoa(id), Fact: fmt.Sprintf("Sample fact %02d", id), CreatedAt: "2026-12-03T08:00:00Z"}
	}
	core.HandleFunc("GET /api/core/v1/memory/facts", func(w http.ResponseWriter, r *http.Request) {
		rows := make([]coreapi.MemoryFact, 0, 11)
		for i := 1; i <= 11; i++ {
			if i == 1 && deleted.Load() {
				continue
			}
			rows = append(rows, fact(i))
		}
		if r.URL.Query().Get("sort") == "desc" {
			slices.Reverse(rows)
		}
		coreJSON(t, w, &coreapi.MemoryFactPage{
			Items: fixturePage(r, rows), Total: len(rows), TotalFacts: len(rows), Enabled: true,
		})
	})
	core.HandleFunc("GET /api/core/v1/memory/facts/1", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.MemoryFactEditor{Row: fact(1), ExpectedVersion: "1"})
	})
	core.HandleFunc("DELETE /api/core/v1/memory/facts/1", func(w http.ResponseWriter, _ *http.Request) {
		deleted.Store(true)
		w.WriteHeader(http.StatusNoContent)
	})
	return core
}

func fixturePage[T any](r *http.Request, rows []T) []T {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	const size = 10
	index := max(page, 1) - 1
	if index > len(rows)/size {
		return rows[len(rows):]
	}
	start := index * size
	return rows[start:min(start+size, len(rows))]
}
