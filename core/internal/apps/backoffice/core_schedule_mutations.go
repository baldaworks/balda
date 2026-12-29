package backoffice

import (
	"context"
	"math"
	"strconv"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
)

func projectScheduleDetail(item schedulecmd.Item) coreapi.Schedule {
	result := projectSchedule(item)
	reportTo := item.Definition.Locator
	if item.Definition.Alias != "" {
		reportTo = item.Definition.Alias
	}
	result.Definition.SetTo(coreapi.ScheduleDefinition{
		IntegrationID: integrationString(item.Definition.IntegrationID),
		ProviderID:    integrationString(item.Definition.ProviderID),
		Source:        item.Source, Version: strconv.FormatUint(item.Version, 10),
		ReportTo: reportTo, Content: item.Definition.Content, KeepSession: item.Definition.KeepSession,
	})
	return result
}

func (a *coreApplication) scheduleMutationAuthority(ctx context.Context) (schedulecmd.Authority, error) {
	authority, ok := ctx.Value(authorityKey{}).(schedulecmd.Authority)
	if !ok {
		return schedulecmd.Authority{}, security.ErrUnauthenticated
	}
	if a.schedules == nil {
		return schedulecmd.Authority{}, schedulecmd.ErrUnavailable
	}
	return authority, nil
}

func apiScheduleDefinition(id, cron, reportTo, content string, keepSession bool, integrationID, providerID string) schedulecmd.Definition {
	definition := schedulecmd.Definition{
		IntegrationID: integrationID, ProviderID: providerID,
		ID: strings.TrimSpace(id), Cron: cron, Content: content, KeepSession: keepSession,
	}
	reportTo = strings.TrimSpace(reportTo)
	if strings.Contains(reportTo, ":") {
		definition.Locator = reportTo
	} else {
		definition.Alias = reportTo
	}
	return definition
}

func (a *coreApplication) CreateSchedule(ctx context.Context, request *coreapi.CreateScheduleRequest) (coreapi.CreateScheduleRes, error) {
	authority, err := a.scheduleMutationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.validateJobProvider(ctx, request.ProviderID.Or("")); err != nil {
		return nil, err
	}
	item, err := a.schedules.Create(ctx, schedulecmd.Create{
		Definition: apiScheduleDefinition(request.ID, request.Cron, request.ReportTo, request.Content, request.KeepSession, request.IntegrationID.Or(""), request.ProviderID.Or("")),
		Authority:  authority,
	})
	if err != nil {
		return nil, err
	}
	result := projectScheduleDetail(item)
	return &result, nil
}

func (a *coreApplication) UpdateSchedule(ctx context.Context, request *coreapi.UpdateScheduleRequest, params coreapi.UpdateScheduleParams) (coreapi.UpdateScheduleRes, error) {
	authority, err := a.scheduleMutationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	version, err := apiScheduleVersion(request.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	if err := a.validateJobProvider(ctx, request.ProviderID.Or("")); err != nil {
		return nil, err
	}
	item, err := a.schedules.Update(ctx, schedulecmd.Update{
		ProviderSpecified: request.ProviderID.IsSet(), ConfirmSessionReset: request.ConfirmSessionReset.Or(false),
		ID: params.ID, ExpectedVersion: version, Authority: authority,
		Definition: apiScheduleDefinition(params.ID, request.Cron, request.ReportTo, request.Content, request.KeepSession, request.IntegrationID.Or(""), request.ProviderID.Or("")),
	})
	if err != nil {
		return nil, err
	}
	result := projectScheduleDetail(item)
	return &result, nil
}

func (a *coreApplication) DeleteSchedule(ctx context.Context, params coreapi.DeleteScheduleParams) (coreapi.DeleteScheduleRes, error) {
	authority, err := a.scheduleMutationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	version, err := apiScheduleVersion(params.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	if _, err := a.schedules.Delete(ctx, schedulecmd.Delete{
		ID: params.ID, ExpectedVersion: version, Authority: authority,
	}); err != nil {
		return nil, err
	}
	return &coreapi.DeleteScheduleNoContent{}, nil
}

func apiScheduleVersion(raw coreapi.ScheduleVersion) (uint64, error) {
	v, err := strconv.ParseUint(string(raw), 10, 63)
	if err != nil || v == 0 || v >= math.MaxInt64 {
		return 0, schedulecmd.ErrInvalid
	}
	return v, nil
}
