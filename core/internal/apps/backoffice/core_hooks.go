package backoffice

import (
	"context"
	"slices"
	"strconv"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

type hookPrincipalKey struct{}

func (a *coreApplication) hookActor(ctx context.Context) (hookcmd.Authority, error) {
	p, ok := ctx.Value(hookPrincipalKey{}).(security.Principal)
	if !ok {
		return hookcmd.Authority{}, security.ErrForbidden
	}
	if a.hooks == nil {
		return hookcmd.Authority{}, hookcmd.ErrUnavailable
	}
	return hookAuthority(p), nil
}

func (a *coreApplication) hookMetadata(version int64, events []hookcmd.EventName) coreapi.HookMetadata {
	out := coreapi.HookMetadata{Version: coreapi.HookVersion(strconv.FormatInt(version, 10)), Events: make([]coreapi.HookEvent, 0, len(events))}
	for _, event := range events {
		out.Events = append(out.Events, coreapi.HookEvent(event))
	}
	if capabilities, ok := a.hooks.(interface{ CapabilityDescription() string }); ok {
		out.Capabilities = capabilities.CapabilityDescription()
	}
	return out
}

func (a *coreApplication) ListHooks(ctx context.Context, params coreapi.ListHooksParams) (coreapi.ListHooksRes, error) {
	actor, err := a.hookActor(ctx)
	if err != nil {
		return nil, err
	}
	record, err := a.hooks.Inventory(ctx, actor)
	if err != nil {
		return nil, err
	}
	view := projection.ProjectHooks(record)
	search := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	state := params.State.Or(coreapi.ListHooksStateAll)
	rows := make([]coreapi.HookRow, 0, len(view.Rows))
	for _, row := range view.Rows {
		if (state == coreapi.ListHooksStateEnabled && !row.Enabled) || (state == coreapi.ListHooksStateDisabled && row.Enabled) {
			continue
		}
		if strings.Contains(strings.ToLower(row.Name+" "+string(row.Event)+" "+row.Provider), search) {
			rows = append(rows, coreapi.HookRow{Name: row.Name, Event: coreapi.HookEvent(row.Event), Provider: row.Provider, Enabled: row.Enabled})
		}
	}
	slices.SortFunc(rows, func(first, second coreapi.HookRow) int { return strings.Compare(first.Name, second.Name) })
	if params.Sort.Or(coreapi.ListHooksSortAsc) == coreapi.ListHooksSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	return &coreapi.HookPage{Items: rows[start : start+min(size, total-start)], Total: total,
		Metadata: a.hookMetadata(record.Version, view.Events)}, nil
}

func (a *coreApplication) GetHook(ctx context.Context, params coreapi.GetHookParams) (coreapi.GetHookRes, error) {
	actor, err := a.hookActor(ctx)
	if err != nil {
		return nil, err
	}
	record, err := a.hooks.Inventory(ctx, actor)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(record.Definitions, func(d hookcmd.Definition) bool { return d.Name == params.Name })
	if index < 0 {
		return nil, hookcmd.ErrNotFound
	}
	definition := record.Definitions[index]
	metadata := a.hookMetadata(record.Version, hookcmd.Events())
	return &coreapi.HookEditor{
		Definition: coreapi.HookForm{Name: definition.Name, Event: coreapi.HookEvent(definition.Event),
			Command: definition.Command, Args: append([]string{}, definition.Args...), Provider: definition.Provider,
			Enabled: definition.Enabled, Matcher: definition.Matcher, TimeoutSeconds: definition.TimeoutSeconds,
			ExpectedVersion: metadata.Version},
		Metadata: metadata,
	}, nil
}

func (a *coreApplication) writeHook(ctx context.Context, req *coreapi.HookForm, create bool) error {
	actor, err := a.hookActor(ctx)
	if err != nil {
		return err
	}
	version, err := strconv.ParseInt(string(req.ExpectedVersion), 10, 64)
	definition := hookcmd.Definition{Name: req.Name, Event: hookcmd.EventName(req.Event), Command: req.Command,
		Args: req.Args, Provider: req.Provider, Enabled: req.Enabled, Matcher: req.Matcher, TimeoutSeconds: req.TimeoutSeconds}
	if err != nil || version < 0 || definition.Validate() != nil {
		return hookcmd.ErrInvalid
	}
	return a.hooks.Save(ctx, hookcmd.Save{Definition: definition, Create: create, ExpectedVersion: version, Authority: actor})
}

func (a *coreApplication) CreateHook(ctx context.Context, req *coreapi.HookForm) (coreapi.CreateHookRes, error) {
	if err := a.writeHook(ctx, req, true); err != nil {
		return nil, err
	}
	return &coreapi.CreateHookCreated{}, nil
}

func (a *coreApplication) UpdateHook(ctx context.Context, req *coreapi.HookForm, params coreapi.UpdateHookParams) (coreapi.UpdateHookRes, error) {
	if params.Name != req.Name {
		return nil, hookcmd.ErrInvalid
	}
	if err := a.writeHook(ctx, req, false); err != nil {
		return nil, err
	}
	return &coreapi.UpdateHookNoContent{}, nil
}

func (a *coreApplication) DeleteHook(ctx context.Context, req *coreapi.HookDeleteRequest, params coreapi.DeleteHookParams) (coreapi.DeleteHookRes, error) {
	actor, err := a.hookActor(ctx)
	if err != nil {
		return nil, err
	}
	version, err := strconv.ParseInt(string(req.ExpectedVersion), 10, 64)
	if err != nil || version < 0 || !req.Confirm || !hookcmd.ValidName(params.Name) {
		return nil, hookcmd.ErrInvalid
	}
	if err := a.hooks.Delete(ctx, hookcmd.Delete{Name: params.Name, ExpectedVersion: version, Authority: actor}); err != nil {
		return nil, err
	}
	return &coreapi.DeleteHookNoContent{}, nil
}
