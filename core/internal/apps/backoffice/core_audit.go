package backoffice

import (
	"context"
	"errors"
	"strings"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/audit"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

type auditPrincipalKey struct{}

func coreAuditOptions() coreapi.AuditFilterOptions {
	convert := func(options []projection.AuditFilterOption) []coreapi.AuditFilterOption {
		items := make([]coreapi.AuditFilterOption, 0, len(options))
		for _, option := range options {
			items = append(items, coreapi.AuditFilterOption{Value: option.Value, Label: option.Label})
		}
		return items
	}
	return coreapi.AuditFilterOptions{Actions: convert(projection.AuditActionOptions()), Targets: convert(projection.AuditTargetOptions())}
}

func (a *coreApplication) ListAuditEvents(ctx context.Context, params coreapi.ListAuditEventsParams) (coreapi.ListAuditEventsRes, error) {
	principal, ok := ctx.Value(auditPrincipalKey{}).(security.Principal)
	if !ok {
		return nil, security.ErrForbidden
	}
	options := coreAuditOptions()
	query := audit.Request{AfterID: params.After.Or(""), Action: usercmd.AuditAction(params.Action.Or("")),
		Outcome: usercmd.AuditOutcome(params.Outcome.Or("")), TargetType: usercmd.AuditTargetType(params.Target.Or("")),
		ActorUserID: params.Actor.Or(""), Limit: params.Limit.Or(0)}
	if from := strings.TrimSpace(params.From.Or("")); from != "" {
		date, err := time.Parse(time.DateOnly, from)
		if err != nil {
			return &options, nil
		}
		query.From = date
	}
	if through := strings.TrimSpace(params.To.Or("")); through != "" {
		date, err := time.Parse(time.DateOnly, through)
		if err != nil {
			return &options, nil
		}
		query.Before = date.AddDate(0, 0, 1)
	}
	page, err := a.auditLog.List(ctx, principal.User, query)
	if errors.Is(err, usercmd.ErrInvalid) {
		return &options, nil
	}
	if err != nil {
		return nil, err
	}
	views, err := projectAuditEvents(ctx, a.access, principal, page.Events)
	if err != nil {
		return nil, err
	}
	events := make([]coreapi.AuditEventView, 0, len(views))
	for _, view := range views {
		events = append(events, coreapi.AuditEventView{ID: view.ID, Action: view.Action, ActionLabel: view.ActionLabel, Outcome: view.Outcome,
			ActorName: view.ActorName, ActorUserID: view.ActorUserID, ActorSessionID: view.ActorSessionID, ActorServiceAccount: view.ActorServiceAccount,
			TargetType: view.TargetType, TargetID: view.TargetID, TargetName: view.TargetName, OccurredAt: view.OccurredAt.UTC()})
	}
	return &coreapi.AuditEventPage{Events: events, NextAfterID: page.NextAfterID, Options: options}, nil
}
