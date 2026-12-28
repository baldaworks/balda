package backoffice

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
	"github.com/google/uuid"
)

type webhookPrincipalKey struct{}

func (a *coreApplication) webhookActor(ctx context.Context) (webhookroutecmd.Authority, error) {
	p, ok := ctx.Value(webhookPrincipalKey{}).(security.Principal)
	if !ok {
		return webhookroutecmd.Authority{}, security.ErrForbidden
	}
	if a.webhooks == nil {
		return webhookroutecmd.Authority{}, webhookroutecmd.ErrUnavailable
	}
	return webhookAuthority(p), nil
}

func (a *coreApplication) webhookRow(item webhookroutecmd.Item) coreapi.WebhookRow {
	row := projection.ProjectWebhookRow(item)
	return coreapi.WebhookRow{Name: row.Name, URL: a.webhookURLPrefix + row.Name, Source: row.Source,
		ReportTo: row.ReportTo, State: row.State, Enabled: row.Enabled, ReadOnly: row.ReadOnly, Deleted: row.Deleted,
		Version: coreapi.WebhookVersion(strconv.FormatUint(row.Version, 10))}
}

func (a *coreApplication) ListWebhooks(ctx context.Context, params coreapi.ListWebhooksParams) (coreapi.ListWebhooksRes, error) {
	actor, err := a.webhookActor(ctx)
	if err != nil {
		return nil, err
	}
	items, err := a.webhooks.InventoryByFilter(ctx, actor, webhookroutecmd.InventoryFilter(params.Lifecycle.Or(coreapi.ListWebhooksLifecycleActive)))
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	rows := make([]coreapi.WebhookRow, 0, len(items))
	for _, item := range items {
		row := a.webhookRow(item)
		if strings.Contains(strings.ToLower(row.Name+" "+row.ReportTo), search) {
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(first, second coreapi.WebhookRow) int { return strings.Compare(first.Name, second.Name) })
	if params.Sort.Or(coreapi.ListWebhooksSortAsc) == coreapi.ListWebhooksSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	return &coreapi.WebhookPage{Items: rows[start : start+min(size, total-start)], Total: total,
		URLPrefix: a.webhookURLPrefix, MissingPublicOrigin: a.missingWebhookOrigin}, nil
}

func (a *coreApplication) GetWebhook(ctx context.Context, params coreapi.GetWebhookParams) (coreapi.GetWebhookRes, error) {
	actor, err := a.webhookActor(ctx)
	if err != nil {
		return nil, err
	}
	item, err := a.webhooks.Get(ctx, params.Name, actor)
	if err != nil {
		return nil, err
	}
	editor := projection.ProjectWebhookEditor(item, false)
	source := editor.DedupeSource
	if source == "" {
		source = webhookroutecmd.DedupeSourceRequestID
	}
	return &coreapi.WebhookEditor{Row: a.webhookRow(item), Name: editor.Name, URLPrefix: a.webhookURLPrefix,
		ProviderID:     integrationString(item.Definition.ProviderID),
		PromptTemplate: editor.PromptTemplate, ReportTo: editor.ReportTo, AckOnDelivery: editor.AckOnDelivery,
		DedupeSource: coreapi.WebhookDedupeSource(source), DedupeHeader: editor.DedupeHeader,
		AuthLabel: editor.AuthLabel, TestKey: uuid.NewString()}, nil
}

func coreWebhookDefinition(req *coreapi.WebhookForm) webhookroutecmd.Definition {
	return webhookroutecmd.Definition{Name: req.Name, ProviderID: req.ProviderID.Or(""), PromptTemplate: req.PromptTemplate, ReportTo: req.ReportTo,
		AckOnDelivery: req.AckOnDelivery, DedupeSource: string(req.DedupeSource), DedupeHeader: req.DedupeHeader}
}

func (a *coreApplication) webhookSecret(result webhookroutecmd.SecretResult) *coreapi.WebhookSecret {
	name := result.Item.Definition.Name
	return &coreapi.WebhookSecret{Name: name, URL: a.webhookURLPrefix + name, Secret: result.Secret}
}

func (a *coreApplication) CreateWebhook(ctx context.Context, req *coreapi.WebhookForm) (coreapi.CreateWebhookRes, error) {
	actor, err := a.webhookActor(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.validateJobProvider(ctx, req.ProviderID.Or("")); err != nil {
		return nil, err
	}
	result, err := a.webhooks.Create(ctx, webhookroutecmd.Create{Definition: coreWebhookDefinition(req), Authority: actor})
	if err != nil {
		return nil, err
	}
	return a.webhookSecret(result), nil
}

func (a *coreApplication) editableWebhook(ctx context.Context, name string, version coreapi.WebhookVersion,
	actor webhookroutecmd.Authority) (uint64, error) {
	item, err := a.webhooks.Get(ctx, name, actor)
	if err != nil {
		return 0, err
	}
	if item.Deleted || item.Source != webhookroutecmd.SourceManaged {
		return 0, webhookroutecmd.ErrForbidden
	}
	return webhookVersion(url.Values{"expected_version": {string(version)}})
}

func (a *coreApplication) UpdateWebhook(ctx context.Context, req *coreapi.WebhookForm, params coreapi.UpdateWebhookParams) (coreapi.UpdateWebhookRes, error) {
	actor, err := a.webhookActor(ctx)
	if err != nil {
		return nil, err
	}
	version, err := a.editableWebhook(ctx, params.Name, req.ExpectedVersion, actor)
	if err != nil {
		return nil, err
	}
	if req.Name != params.Name {
		return nil, webhookroutecmd.ErrInvalid
	}
	if err := a.validateJobProvider(ctx, req.ProviderID.Or("")); err != nil {
		return nil, err
	}
	if _, err := a.webhooks.Update(ctx, webhookroutecmd.Update{Name: params.Name, ExpectedVersion: version,
		ProviderSpecified: req.ProviderID.IsSet(), Definition: coreWebhookDefinition(req), Authority: actor}); err != nil {
		return nil, err
	}
	return &coreapi.UpdateWebhookNoContent{}, nil
}

func (a *coreApplication) confirmedWebhook(ctx context.Context, name string, req *coreapi.WebhookChange) (webhookroutecmd.Authority, uint64, error) {
	actor, err := a.webhookActor(ctx)
	if err != nil {
		return actor, 0, err
	}
	if !req.Confirm {
		return actor, 0, webhookroutecmd.ErrInvalid
	}
	version, err := a.editableWebhook(ctx, name, req.ExpectedVersion, actor)
	return actor, version, err
}

func (a *coreApplication) SelectWebhook(ctx context.Context, req *coreapi.WebhookChange, params coreapi.SelectWebhookParams) (coreapi.SelectWebhookRes, error) {
	actor, version, err := a.confirmedWebhook(ctx, params.Name, req)
	if err != nil {
		return nil, err
	}
	if _, err := a.webhooks.SetEnabled(ctx, webhookroutecmd.ChangeSelection{Name: params.Name, ExpectedVersion: version,
		Enabled: req.Enabled, Authority: actor}); err != nil {
		return nil, err
	}
	return &coreapi.SelectWebhookNoContent{}, nil
}

func (a *coreApplication) DeleteWebhook(ctx context.Context, req *coreapi.WebhookChange, params coreapi.DeleteWebhookParams) (coreapi.DeleteWebhookRes, error) {
	actor, version, err := a.confirmedWebhook(ctx, params.Name, req)
	if err != nil {
		return nil, err
	}
	if _, err := a.webhooks.Delete(ctx, webhookroutecmd.Delete{Name: params.Name, ExpectedVersion: version, Authority: actor}); err != nil {
		return nil, err
	}
	return &coreapi.DeleteWebhookNoContent{}, nil
}

func (a *coreApplication) RotateWebhook(ctx context.Context, req *coreapi.WebhookChange, params coreapi.RotateWebhookParams) (coreapi.RotateWebhookRes, error) {
	actor, version, err := a.confirmedWebhook(ctx, params.Name, req)
	if err != nil {
		return nil, err
	}
	result, err := a.webhooks.Rotate(ctx, webhookroutecmd.Rotate{Name: params.Name, ExpectedVersion: version, Authority: actor})
	if err != nil {
		return nil, err
	}
	return a.webhookSecret(result), nil
}

func (a *coreApplication) TestWebhook(ctx context.Context, req *coreapi.WebhookTest, params coreapi.TestWebhookParams) (coreapi.TestWebhookRes, error) {
	actor, err := a.webhookActor(ctx)
	if err != nil {
		return nil, err
	}
	version, err := webhookVersion(url.Values{"expected_version": {string(req.ExpectedVersion)}})
	if err != nil || !req.Confirm || len(req.Body) > webhookcmd.MaxBodyBytes {
		return nil, webhookroutecmd.ErrInvalid
	}
	result, err := a.webhooks.TestPost(ctx, webhookroutecmd.TestPost{Name: params.Name, Body: req.Body,
		RequestKey: req.RequestKey, ExpectedVersion: version, ConfirmDisabled: req.ConfirmDisabled, Authority: actor})
	if err != nil {
		return nil, err
	}
	return &coreapi.WebhookTestResult{JobID: result.JobID, Duplicate: result.Duplicate}, nil
}

func (a *coreApplication) ListWebhookHistory(ctx context.Context, params coreapi.ListWebhookHistoryParams) (coreapi.ListWebhookHistoryRes, error) {
	actor, err := a.webhookActor(ctx)
	if err != nil {
		return nil, err
	}
	before, hasBefore := params.BeforeAt.Get()
	job, hasJob := params.BeforeJobID.Get()
	if hasBefore != hasJob || hasBefore && before.IsZero() {
		return nil, webhookroutecmd.ErrInvalid
	}
	history, err := a.webhooks.History(ctx, params.Name, before.UTC(), job, webhookHistoryPageSize+1, actor)
	if err != nil {
		return nil, err
	}
	page := &coreapi.WebhookHistoryPage{Items: make([]coreapi.WebhookHistoryRow, 0, min(webhookHistoryPageSize, len(history)))}
	if len(history) > webhookHistoryPageSize {
		last := history[webhookHistoryPageSize-1]
		page.Next.SetTo(coreapi.WebhookHistoryCursor{BeforeAt: last.CreatedAt, BeforeJobID: last.JobID})
		history = history[:webhookHistoryPageSize]
	}
	for _, record := range history {
		row := projection.ProjectWebhookHistoryRow(record, "")
		page.Items = append(page.Items, coreapi.WebhookHistoryRow{JobID: record.JobID, Requested: record.CreatedAt,
			Source: row.Source, State: row.State, DeliveryState: row.DeliveryState})
	}
	return page, nil
}

func (a *coreApplication) GetWebhookHistory(ctx context.Context, params coreapi.GetWebhookHistoryParams) (coreapi.GetWebhookHistoryRes, error) {
	actor, err := a.webhookActor(ctx)
	if err != nil {
		return nil, err
	}
	record, err := a.webhooks.HistoryDetail(ctx, params.Name, params.JobID, actor)
	if err != nil {
		return nil, err
	}
	row := projection.ProjectWebhookHistoryRow(record, "")
	detail := projection.ProjectWebhookHistoryDetail(record)
	return &coreapi.WebhookHistoryDetail{JobID: record.JobID, Source: row.Source, State: row.State,
		Requested: record.CreatedAt, Input: detail.Input, InputAvailable: detail.InputAvailable, Output: detail.Output,
		HasReportTo: detail.HasReportTo, ReportTo: detail.ReportTo, DeliveryState: row.DeliveryState,
		DeliveryPayload: detail.DeliveryPayload}, nil
}
