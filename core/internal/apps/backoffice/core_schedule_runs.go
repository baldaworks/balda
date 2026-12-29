package backoffice

import (
	"context"
	"net/url"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
)

func (a *coreApplication) SetScheduleEnabled(ctx context.Context, request *coreapi.ScheduleSelection, params coreapi.SetScheduleEnabledParams) (coreapi.SetScheduleEnabledRes, error) {
	authority, err := a.scheduleMutationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	version, err := apiScheduleVersion(request.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	item, err := a.schedules.SetEnabled(ctx, schedulecmd.ChangeSelection{
		ID: params.ID, ExpectedVersion: version, Enabled: request.Enabled, Authority: authority,
	})
	if err != nil {
		return nil, err
	}
	result := projectScheduleDetail(item)
	return &result, nil
}

func (a *coreApplication) RunSchedule(ctx context.Context, request *coreapi.ScheduleRunRequest, params coreapi.RunScheduleParams) (coreapi.RunScheduleRes, error) {
	authority, err := a.scheduleMutationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	item, err := a.schedules.RunNow(ctx, schedulecmd.RunNow{
		ID: params.ID, RequestKey: request.RequestKey, ConfirmDisabled: request.ConfirmDisabled, Authority: authority,
	})
	if err != nil {
		return nil, err
	}
	run := projectCoreScheduleRun(item)
	return &run, nil
}

func (a *coreApplication) ListScheduleRuns(ctx context.Context, params coreapi.ListScheduleRunsParams) (coreapi.ListScheduleRunsRes, error) {
	authority, err := a.scheduleMutationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	cursorAt, cursorID, err := scheduleHistoryCursor(url.Values{
		"before_at": {params.BeforeAt.Or("")}, "before_id": {params.BeforeID.Or("")},
	})
	if err != nil {
		return nil, err
	}
	limit := params.PerPage.Or(scheduleHistoryPageSize)
	items, err := a.schedules.History(ctx, params.ID, cursorAt, cursorID, limit+1, authority)
	if err != nil {
		return nil, err
	}
	result := &coreapi.ScheduleRunPage{}
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		result.NextBeforeAt.SetTo(last.RequestedAt.UTC().Format(time.RFC3339Nano))
		result.NextBeforeID.SetTo(last.ID)
	}
	result.Items = make([]coreapi.ScheduleRun, 0, len(items))
	for _, item := range items {
		result.Items = append(result.Items, projectCoreScheduleRun(item))
	}
	return result, nil
}

func (a *coreApplication) GetScheduleRun(ctx context.Context, params coreapi.GetScheduleRunParams) (coreapi.GetScheduleRunRes, error) {
	authority, err := a.scheduleMutationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	item, err := a.schedules.RunDetail(ctx, params.ID, params.RunID, authority)
	if err != nil {
		return nil, err
	}
	return &coreapi.ScheduleRunDetail{
		Run: projectCoreScheduleRun(item.Run), Input: item.Input, Output: item.Output,
		ReportTo: item.Run.ReportLocatorRef,
	}, nil
}

func projectCoreScheduleRun(item schedulecmd.RunItem) coreapi.ScheduleRun {
	run := coreapi.ScheduleRun{
		ID: item.ID, RequestedAt: item.RequestedAt, Trigger: item.Trigger, State: item.State,
	}
	if !item.DueAt.IsZero() {
		run.DueAt.SetTo(item.DueAt)
	}
	if !item.CompletedAt.IsZero() {
		run.CompletedAt.SetTo(item.CompletedAt)
	}
	if item.SafeFailureCode != "" {
		run.Failure.SetTo(item.SafeFailureCode)
	}
	return run
}
