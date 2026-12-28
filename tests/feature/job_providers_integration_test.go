//go:build integration

package feature

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
)

func TestJobProviderEditors(t *testing.T) {
	core := http.NewServeMux()
	var denied atomic.Bool
	core.HandleFunc("GET /api/core/v1/job-providers", func(w http.ResponseWriter, _ *http.Request) {
		if denied.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		coreJSON(t, w, &coreapi.JobProviders{Items: []coreapi.JobProvider{{ID: "remote", Label: "Remote"}}})
	})
	core.HandleFunc("GET /api/core/v1/integrations", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.IntegrationPage{Items: []coreapi.Integration{}, Page: 1, PerPage: 100})
	})
	core.HandleFunc("GET /api/core/v1/schedules/night", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.Schedule{
			ID: "night", Cron: "0 * * * *", State: coreapi.ScheduleStateActive,
			Definition: coreapi.NewOptScheduleDefinition(coreapi.ScheduleDefinition{
				Source: "managed", Version: "2", ProviderID: coreapi.NewOptString("offline"),
			}),
		})
	})
	core.HandleFunc("GET /api/core/v1/webhooks", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.WebhookPage{Items: []coreapi.WebhookRow{}})
	})
	core.HandleFunc("GET /api/core/v1/webhooks/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		coreJSON(t, w, &coreapi.WebhookEditor{
			Row:  coreapi.WebhookRow{Name: name, Version: "2", ReadOnly: name == "config", Deleted: name == "removed"},
			Name: name, ProviderID: coreapi.NewOptString("offline"), DedupeSource: coreapi.WebhookDedupeSourceRequestID,
		})
	})
	core.HandleFunc("GET /api/core/v1/webhooks/{name}/history", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.WebhookHistoryPage{Items: []coreapi.WebhookHistoryRow{}})
	})

	client := newCoreClient(t, core)
	client.Get("/schedules/night?edit=1&page=2").AssertOK().AssertInertia("ScheduleEditor").
		AssertProp("providers.0.id", "remote").AssertProp("providers.0.label", "Remote").
		AssertProp("schedule.definition.provider_id", "offline").AssertProp("action", "/schedules/night?page=2")
	client.Get("/settings/webhooks?new=1&q=order").AssertOK().AssertInertia("Webhook").
		AssertProp("providers.0.id", "remote").AssertProp("formPath", "/settings/webhooks?q=order")
	client.Get("/settings/webhooks/orders?q=order").AssertOK().AssertInertia("Webhook").
		AssertProp("providers.0.id", "remote").AssertProp("editor.provider_id", "offline").
		AssertProp("historyPath", "/settings/webhooks/orders?q=order").AssertPropMissing("secret")

	denied.Store(true)
	client.Get("/schedules/night?edit=1").AssertForbidden()
	client.Get("/settings/webhooks/orders").AssertForbidden()
	for _, name := range []string{"config", "removed"} {
		client.Get("/settings/webhooks/"+name).AssertOK().AssertInertia("Webhook").
			AssertPropMissing("providers").AssertProp("editor.provider_id", "offline")
	}
}

func TestJobProviderWrites(t *testing.T) {
	core := http.NewServeMux()
	requests := make(chan map[string]any, 1)
	record := func(r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests <- body
	}
	assertFields := func(want map[string]any) {
		t.Helper()
		select {
		case got := <-requests:
			for key, value := range want {
				if actual, ok := got[key]; actual != value || ok != (value != nil) {
					t.Errorf("Core received %s = %v (present %v), want %v", key, actual, ok, value)
				}
			}
		default:
			t.Fatal("Core did not receive the write")
		}
	}
	schedule := func(w http.ResponseWriter, r *http.Request) {
		record(r)
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
		}
		coreJSON(t, w, &coreapi.Schedule{ID: "night", Cron: "0 * * * *", State: coreapi.ScheduleStateActive})
	}
	core.HandleFunc("POST /api/core/v1/schedules", schedule)
	core.HandleFunc("PUT /api/core/v1/schedules/night", schedule)
	core.HandleFunc("POST /api/core/v1/webhooks", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		coreJSON(t, w, &coreapi.WebhookSecret{Name: "orders", URL: "/orders", Secret: "transient"})
	})
	core.HandleFunc("PUT /api/core/v1/webhooks/orders", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		w.WriteHeader(http.StatusNoContent)
	})

	client := newCoreClient(t, core).WithoutRedirects()
	const scheduleURL = "/schedules/night?page=2&sort=desc"
	job := map[string]any{
		"id": "night", "cron": "0 * * * *", "content": "run", "report_to": "alerts",
		"provider_id": "remote", "keep_session": true,
	}
	client.PostJSON("/schedules?page=2&sort=desc", job).AssertRedirect(scheduleURL)
	assertFields(map[string]any{"provider_id": "remote", "keep_session": true})
	job["expected_version"] = "2"
	job["confirm_session_reset"] = true
	job["provider_id"] = ""
	client.PutJSON(scheduleURL, job).AssertRedirect(scheduleURL)
	assertFields(map[string]any{"provider_id": "", "confirm_session_reset": true, "expected_version": "2"})
	delete(job, "provider_id")
	delete(job, "confirm_session_reset")
	client.PutJSON(scheduleURL, job).AssertRedirect(scheduleURL)
	assertFields(map[string]any{"provider_id": nil})

	const webhookURL = "/settings/webhooks/orders?q=order"
	hook := map[string]any{
		"name": "orders", "expected_version": "0", "report_to": "alerts", "provider_id": "remote",
		"prompt_template": "body", "ack_on_delivery": true, "dedupe_source": "request_id", "dedupe_header": "",
	}
	client.PostJSON("/settings/webhooks?q=order", hook).AssertCreated().AssertHeaderContains("Cache-Control", "no-store").
		AssertJSONPath("secret", "transient").AssertJSONPath("path", webhookURL)
	assertFields(map[string]any{"provider_id": "remote", "ack_on_delivery": true})
	hook["expected_version"] = "2"
	hook["provider_id"] = ""
	client.PostJSON(webhookURL, hook).AssertRedirect(webhookURL)
	assertFields(map[string]any{"provider_id": "", "expected_version": "2", "report_to": "alerts"})
	delete(hook, "provider_id")
	client.PostJSON(webhookURL, hook).AssertRedirect(webhookURL)
	assertFields(map[string]any{"provider_id": nil})
}

func TestJobProviderRejectsMalformedSelection(t *testing.T) {
	core := http.NewServeMux()
	var requests atomic.Int32
	reject := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if id := body["provider_id"]; id != "   " {
			t.Errorf("Core received provider_id = %q, want untrimmed spaces", id)
		}
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}
	core.HandleFunc("PUT /api/core/v1/schedules/night", reject)
	core.HandleFunc("PUT /api/core/v1/webhooks/orders", reject)
	client := newCoreClient(t, core).WithoutRedirects()
	job := map[string]any{
		"cron": "0 * * * *", "content": "run", "expected_version": "2", "provider_id": "   ",
	}
	hook := map[string]any{
		"name": "orders", "expected_version": "2", "prompt_template": "body",
		"dedupe_source": "request_id", "provider_id": "   ",
	}
	const hookURL = "/settings/webhooks/orders?q=order"
	const jobURL = "/schedules/night?page=2"
	client.PutJSON(jobURL, job).AssertRedirect(jobURL + "&edit=1").AssertInvalid("schedule")
	client.PostJSON(hookURL, hook).AssertRedirect(hookURL).AssertInvalid("webhook")
	job["provider_id"] = nil
	hook["provider_id"] = nil
	client.PutJSON(jobURL, job).AssertRedirect(jobURL + "&edit=1").AssertInvalid("provider_id")
	client.PostJSON(hookURL, hook).AssertRedirect(hookURL).AssertInvalid("webhook")
	if got := requests.Load(); got != 2 {
		t.Errorf("Core received %d requests, want 2 unchanged whitespace inputs and no nulls", got)
	}
}
