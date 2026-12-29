//go:build unit || (!integration && !e2e)

package scheduledjobs

import (
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/envelopetarget"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func TestScheduledJobSchedulerRejectsInvalidRecurringLocatorWithoutOwnerFallback(t *testing.T) {
	s := &ScheduledJobScheduler{owner: newOwnerStoreForTest(t, 101, 9001)}
	_, err := s.resolveScheduledJobTarget(t.Context(), baldastate.ScheduledJobRecord{
		JobID: "daily", Source: baldastate.ScheduledJobSourceManaged,
		ChannelType: "telegram", AddressKey: "", AddressJSON: `{}`, SessionID: "tg-9001-0",
	})
	if err == nil || !strings.Contains(err.Error(), "invalid locator") {
		t.Fatalf("invalid recurring locator resolved via owner: %v", err)
	}
}

func TestNextRunAtFromSpec_ParsesCronExpression(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.May, 14, 16, 3, 10, 0, time.UTC)
	nextRunAt, err := nextRunAtFromSpec("*/5 * * * *", now)
	if err != nil {
		t.Fatalf("nextRunAtFromSpec() error = %v", err)
	}
	want := time.Date(2026, time.May, 14, 16, 5, 0, 0, time.UTC)
	if !nextRunAt.Equal(want) {
		t.Fatalf("nextRunAt = %s, want %s", nextRunAt, want)
	}
}

func TestNormalizeScheduledJobSchedulerConfig_AllowsNoReportLocator(t *testing.T) {
	t.Parallel()

	got, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{
		Jobs: []ConfiguredScheduledJob{
			{
				ID:      "task-1",
				Cron:    "@every 1m",
				Content: "check",
			},
		},
	})
	if err != nil || len(got.Jobs) != 1 || got.Jobs[0].Target != "" || got.Jobs[0].Key != "" {
		t.Fatalf("normalizeScheduledJobSchedulerConfig() = %+v, %v", got, err)
	}
}

func TestNormalizeScheduledJobSchedulerConfig_TrimsEnvelope(t *testing.T) {
	t.Parallel()

	got, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{
		Jobs: []ConfiguredScheduledJob{
			{
				ID:          " task-1 ",
				Cron:        " @every 1m ",
				Target:      " locator ",
				Key:         " telegram:9001:0 ",
				Content:     " check ",
				KeepSession: true,
			},
		},
	})
	if err != nil {
		t.Fatalf("normalizeScheduledJobSchedulerConfig() error = %v", err)
	}
	if len(got.Jobs) != 1 {
		t.Fatalf("tasks = %d, want 1", len(got.Jobs))
	}
	task := got.Jobs[0]
	if task.ID != "task-1" || task.Target != envelopetarget.TargetLocator || task.Key != "telegram:9001:0" || task.Content != "check" || !task.KeepSession {
		t.Fatalf("task = %+v, want trimmed envelope", task)
	}
}

func TestNormalizeConfiguredScheduleAllowsManagedReportAliasBeforeItExists(t *testing.T) {
	got, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{
		Jobs: []ConfiguredScheduledJob{{
			ID: "daily", Cron: "0 9 * * *", Content: "review",
			ReportTo: &ConfiguredScheduledJobTarget{Target: envelopetarget.TargetManagedAlias, Key: testManagedScheduleAlias},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].ReportTo == nil ||
		got.Jobs[0].ReportTo.Target != envelopetarget.TargetManagedAlias ||
		got.Jobs[0].ReportTo.Key != testManagedScheduleAlias {
		t.Fatalf("normalized report alias = %+v", got.Jobs)
	}
}

func TestNormalizeConfiguredScheduleRejectsMalformedAliasName(t *testing.T) {
	_, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{
		Jobs: []ConfiguredScheduledJob{{ID: "daily", Cron: "0 9 * * *", Content: "review",
			ReportTo: &ConfiguredScheduledJobTarget{Target: envelopetarget.TargetManagedAlias, Key: "Owner@Telegram"}}},
	})
	if err == nil || !strings.Contains(err.Error(), "report_to.key") {
		t.Fatalf("malformed alias = %v, want key error", err)
	}
}

func TestNormalizeScheduledJobSchedulerConfigRejectsAmbiguousAddress(t *testing.T) {
	base := ConfiguredScheduledJob{ID: "daily", Cron: "0 9 * * *", Target: "locator",
		Key: "telegram:9001:0", Content: "review"}
	for _, tc := range []struct {
		name string
		job  ConfiguredScheduledJob
		want string
	}{
		{name: "alias", job: func() ConfiguredScheduledJob { j := base; j.Target = "alias"; return j }(), want: "envelope.target must be locator"},
		{name: "session", job: func() ConfiguredScheduledJob { j := base; j.Target = "session"; return j }(), want: "envelope.target must be locator"},
		{name: "invalid locator", job: func() ConfiguredScheduledJob { j := base; j.Key = "telegram:bad"; return j }(), want: "envelope.key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := normalizeScheduledJobSchedulerConfig(ScheduledJobSchedulerConfig{Jobs: []ConfiguredScheduledJob{tc.job}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("normalize = %v, want %q", err, tc.want)
			}
		})
	}
}
