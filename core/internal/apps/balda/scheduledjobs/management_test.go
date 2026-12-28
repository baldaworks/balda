//go:build unit || (!integration && !e2e)

package scheduledjobs

import (
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func TestManagementProjectsPrepublicationCompletionTime(t *testing.T) {
	completed := time.Date(2026, 10, 8, 9, 5, 0, 0, time.UTC)
	m := &Management{}
	for _, stateName := range []string{state.ScheduleRunFailed, state.ScheduleRunCanceled} {
		t.Run(stateName, func(t *testing.T) {
			item, err := m.projectRun(t.Context(), state.ScheduleRunRecord{
				RunID: "run", Trigger: state.ScheduleRunTriggerCron,
				DispatchState: stateName, UpdatedAt: completed,
			})
			if err != nil || item.State != stateName || !item.CompletedAt.Equal(completed) {
				t.Fatalf("terminal run = %+v, %v", item, err)
			}
		})
	}
}

func TestManagementRunProjectionShowsFrozenReportLocator(t *testing.T) {
	manager := &Management{}
	item, err := manager.projectRun(t.Context(), state.ScheduleRunRecord{
		RunID: "run-1", Trigger: state.ScheduleRunTriggerManual,
		DispatchState: state.ScheduleRunPending, ReportLocatorRef: testTelegramReportLocator,
	})
	if err != nil || item.ReportLocatorRef != testTelegramReportLocator {
		t.Fatalf("projected run = %+v, err=%v", item, err)
	}
}
