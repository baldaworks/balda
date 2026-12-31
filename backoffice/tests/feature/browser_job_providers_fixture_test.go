//go:build e2e

package feature

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
)

func browserJobProviders(t *testing.T, core *http.ServeMux) {
	t.Helper()
	core.HandleFunc("GET /api/core/v1/job-providers", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.JobProviders{DefaultProviderID: coreapi.NewOptString("alpha"), Items: []coreapi.JobProvider{
			{ID: "alpha", Label: "Alpha"}, {ID: "beta", Label: "Beta"},
		}})
	})

	var mu sync.Mutex
	var daily coreapi.Schedule
	core.HandleFunc("GET /api/core/v1/schedules/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := r.PathValue("id")
		if id == "daily" {
			coreJSON(t, w, &daily)
			return
		}
		item := coreapi.Schedule{ID: id, Cron: "0 9 * * *", State: coreapi.ScheduleStateActive}
		d := coreapi.ScheduleDefinition{Source: "managed", Version: "1", Content: "Summary"}
		switch id {
		case "unavailable":
			d.ProviderID.SetTo("offline")
		case "deployed":
			d.Source = "config"
		}
		item.Definition.SetTo(d)
		coreJSON(t, w, &item)
	})
	core.HandleFunc("GET /api/core/v1/schedules/{id}/runs", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.ScheduleRunPage{Items: []coreapi.ScheduleRun{}})
	})
	core.HandleFunc("POST /api/core/v1/schedules", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var input coreapi.CreateScheduleRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ID != "daily" || !input.KeepSession || input.ReportTo != "alerts" {
			t.Errorf("invalid schedule creation: %+v, %v", input, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		daily = coreapi.Schedule{ID: input.ID, Cron: input.Cron, State: coreapi.ScheduleStateActive}
		daily.Definition.SetTo(coreapi.ScheduleDefinition{Source: "managed", Version: "1", Content: input.Content,
			ReportTo: input.ReportTo, KeepSession: input.KeepSession, ProviderID: input.ProviderID})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		coreJSON(t, w, &daily)
	})
	core.HandleFunc("PUT /api/core/v1/schedules/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var input coreapi.UpdateScheduleRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		d, _ := daily.Definition.Get()
		if r.PathValue("id") == "stale" || string(input.ExpectedVersion) != d.Version {
			w.WriteHeader(http.StatusConflict)
			return
		}
		reset := d.KeepSession && input.ProviderID != d.ProviderID
		if !input.ProviderID.IsSet() || input.ConfirmSessionReset.Or(false) != reset || input.ReportTo != "alerts" {
			t.Errorf("schedule provider or destination mismatch: %+v", input)
		}
		if input.Cron == "invalid" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		version, _ := strconv.Atoi(d.Version)
		d.Version = strconv.Itoa(version + 1)
		d.ProviderID, d.KeepSession = input.ProviderID, input.KeepSession
		daily.Definition.SetTo(d)
		coreJSON(t, w, &daily)
	})

	const prefix = "https://example.invalid/webhooks/"
	var orders coreapi.WebhookEditor
	core.HandleFunc("GET /api/core/v1/webhooks", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		rows := []coreapi.WebhookRow{}
		if orders.Name != "" {
			rows = append(rows, orders.Row)
		}
		coreJSON(t, w, &coreapi.WebhookPage{Items: rows, Total: len(rows), URLPrefix: prefix})
	})
	core.HandleFunc("GET /api/core/v1/webhooks/{name}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		item := orders
		item.Name = r.PathValue("name")
		item.Row.Name = item.Name
		item.Row.URL = prefix + item.Name
		switch item.Name {
		case "deployed":
			item.Row.Source, item.Row.ReadOnly = "config", true
		case "unavailable":
			item.ProviderID.SetTo("offline")
		}
		coreJSON(t, w, &item)
	})
	core.HandleFunc("GET /api/core/v1/webhooks/{name}/history", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.WebhookHistoryPage{Items: []coreapi.WebhookHistoryRow{}})
	})
	saveWebhook := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var input coreapi.WebhookForm
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || !input.ProviderID.IsSet() || input.ReportTo != "alerts" {
			t.Errorf("webhook provider or destination mismatch: %+v, %v", input, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if input.Name == "stale" || r.Method == http.MethodPut && input.ExpectedVersion != orders.Row.Version {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if input.PromptTemplate == "{{" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		version, _ := strconv.Atoi(string(input.ExpectedVersion))
		orders = coreapi.WebhookEditor{
			Name: input.Name, URLPrefix: prefix, PromptTemplate: input.PromptTemplate, ProviderID: input.ProviderID,
			ReportTo: input.ReportTo, DedupeSource: input.DedupeSource, AuthLabel: "Header",
			Row: coreapi.WebhookRow{Name: input.Name, URL: prefix + input.Name, Source: "managed", Enabled: true,
				ReportTo: input.ReportTo, Version: coreapi.WebhookVersion(strconv.Itoa(version + 1)), State: "Enabled"},
		}
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			coreJSON(t, w, &coreapi.WebhookSecret{Name: input.Name, URL: orders.Row.URL, Secret: "synthetic-secret"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
	core.HandleFunc("POST /api/core/v1/webhooks", saveWebhook)
	core.HandleFunc("PUT /api/core/v1/webhooks/{name}", saveWebhook)
}
