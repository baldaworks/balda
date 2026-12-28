//go:build integration

package feature

import (
	"net/http"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
)

func TestScheduleInventoryShowsReportDestinationAndLastRun(t *testing.T) {
	core := http.NewServeMux()
	lastRun := time.Date(2026, time.December, 3, 14, 0, 0, 0, time.FixedZone("UTC+6", 6*60*60))
	core.HandleFunc("GET /api/core/v1/schedules", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.ListSchedulesOK{Total: 2, Items: []coreapi.Schedule{
			{
				ID: "configured", Cron: "0 9 * * *", State: coreapi.ScheduleStateActive,
				Source: coreapi.NewOptString("config"), ReportTo: coreapi.NewOptString("daily-alerts"),
				LastRunAt: coreapi.NewOptDateTime(lastRun),
			},
			{ID: "without-destination", Cron: "0 9 * * *", State: coreapi.ScheduleStateActive},
		}})
	})
	client := newCoreClient(t, core)
	client.Get("/schedules").AssertOK().AssertInertia("Schedules").
		AssertProp("rows.0.report_to", "daily-alerts").
		AssertProp("rows.0.last_run_at", "2026-12-03 08:00:00 UTC").
		AssertProp("rows.1.report_to", "").
		AssertProp("rows.1.last_run_at", "")
}
