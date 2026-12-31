package backoffice

import (
	"context"
	"fmt"
	"strconv"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
)

type IntegrationOperations interface {
	Inventory(ctx context.Context) ([]integrationcmd.Item, error)
	List(ctx context.Context, q integrationcmd.Query) (integrationcmd.Page, error)
	Get(ctx context.Context, id integrationcmd.ID) (integrationcmd.Item, error)
	Check(ctx context.Context, actor integrationcmd.Authority, in integrationcmd.Input) error
	Save(ctx context.Context, actor integrationcmd.Authority, in integrationcmd.Input) (integrationcmd.Item, error)
	SetEnabled(ctx context.Context, actor integrationcmd.Authority, change integrationcmd.SetEnabled) (integrationcmd.Item, error)
	Delete(ctx context.Context, actor integrationcmd.Authority, rev integrationcmd.Revision) error
	Retry(ctx context.Context, actor integrationcmd.Authority, rev integrationcmd.Revision) (integrationcmd.Item, error)
}

func (r *Runtime) ConfigureIntegrations(port IntegrationOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || port == nil {
		return fmt.Errorf("integration operations must be configured before Backoffice start")
	}
	r.integrations = port
	return nil
}

type integrationPrincipalKey struct{}

func (a *coreApplication) integrationAuthority(ctx context.Context) (integrationcmd.Authority, error) {
	p, ok := ctx.Value(integrationPrincipalKey{}).(security.Principal)
	if !ok {
		return integrationcmd.Authority{}, security.ErrForbidden
	}
	if a.integrations == nil {
		return integrationcmd.Authority{}, integrationcmd.ErrUnavailable
	}
	return integrationcmd.Authority{ServiceAccountDigest: p.ServiceAccountDigest, UserID: p.User.ID, UserVersion: p.User.Version,
		CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion, SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}, nil
}

func integrationVersion(id, raw string) (integrationcmd.Revision, error) {
	if id == "" && raw == "" {
		return integrationcmd.Revision{}, nil
	}
	version, err := strconv.ParseUint(raw, 10, 63)
	if id == "" || err != nil || version == 0 || strconv.FormatUint(version, 10) != raw {
		return integrationcmd.Revision{}, integrationcmd.FieldError{Field: "expected_version", Code: "invalid"}
	}
	return integrationcmd.Revision{ID: integrationcmd.ID(id), Version: version}, nil
}

func inputFlag(v coreapi.OptBool) *bool {
	if !v.Set {
		return nil
	}
	return &v.Value
}
func optionalFlag(v *bool) coreapi.OptBool {
	if v == nil {
		return coreapi.OptBool{}
	}
	return coreapi.NewOptBool(*v)
}
func integrationString(v string) coreapi.OptString {
	if v == "" {
		return coreapi.OptString{}
	}
	return coreapi.NewOptString(v)
}

func integrationInput(id string, r *coreapi.IntegrationInput) (integrationcmd.Input, error) {
	rev, err := integrationVersion(id, r.ExpectedVersion.Or(""))
	if err != nil {
		return integrationcmd.Input{}, err
	}
	o := r.Settings
	var provider *string
	if id, ok := r.ProviderID.Get(); ok {
		provider = &id
	}
	return integrationcmd.Input{Expected: rev, ProviderID: provider, ChannelType: r.ChannelType, DisplayName: r.DisplayName, Enabled: r.Enabled,
		Options: integrationcmd.Options{
			Mode: o.Mode.Or(""), Formatting: o.Formatting.Or(""), ServerURL: o.ServerURL.Or(""), BotUserID: o.BotUserID.Or(""), BotUsername: o.BotUsername.Or(""), BotEmail: o.BotEmail.Or(""),
			Direct: inputFlag(o.Direct), Groups: inputFlag(o.Groups), PlanUpdates: inputFlag(o.PlanUpdates), IncludePrivateChannels: inputFlag(o.IncludePrivateChannels),
			EnableStreaming: inputFlag(o.EnableStreaming), SuggestedPrompts: inputFlag(o.SuggestedPrompts), CommandsEnabled: inputFlag(o.CommandsEnabled),
		}, Secrets: map[string]string{"token": r.Token.Or(""), "auth_token": r.AuthToken.Or(""), "bot_token": r.BotToken.Or(""), "signing_secret": r.SigningSecret.Or(""),
			"commands_token": r.CommandsToken.Or(""), "api_key": r.APIKey.Or(""), "webhook_token": r.WebhookToken.Or("")}}, nil
}

func coreIntegration(i integrationcmd.Item) *coreapi.Integration {
	o := i.Options
	result := &coreapi.Integration{ID: string(i.ID), Version: strconv.FormatUint(i.Version, 10), ChannelType: i.ChannelType, DisplayName: i.DisplayName, ProviderID: coreapi.NewOptString(i.ProviderID),
		Enabled: i.Enabled, Status: string(i.Phase), FailureCode: i.FailureCode, Endpoints: make([]coreapi.IntegrationEndpoint, 0, len(i.Endpoints)),
		Settings: coreapi.IntegrationSettings{
			Mode: integrationString(o.Mode), Formatting: integrationString(o.Formatting), ServerURL: integrationString(o.ServerURL), BotUserID: integrationString(o.BotUserID),
			BotUsername: integrationString(o.BotUsername), BotEmail: integrationString(o.BotEmail), Direct: optionalFlag(o.Direct), Groups: optionalFlag(o.Groups),
			PlanUpdates: optionalFlag(o.PlanUpdates), IncludePrivateChannels: optionalFlag(o.IncludePrivateChannels), EnableStreaming: optionalFlag(o.EnableStreaming),
			SuggestedPrompts: optionalFlag(o.SuggestedPrompts), CommandsEnabled: optionalFlag(o.CommandsEnabled),
		}}
	for _, e := range i.Endpoints {
		result.Endpoints = append(result.Endpoints, coreapi.IntegrationEndpoint{Name: e.Name, URL: e.URL})
	}
	return result
}

func (a *coreApplication) ListIntegrations(ctx context.Context, p coreapi.ListIntegrationsParams) (coreapi.ListIntegrationsRes, error) {
	if _, err := a.integrationAuthority(ctx); err != nil {
		return nil, err
	}
	page, err := a.integrations.List(ctx, integrationcmd.Query{Search: p.Q.Or(""), ChannelType: p.ChannelType.Or(""), Status: p.Status.Or(""),
		Sort: p.Sort.Or(""), Direction: p.Direction.Or(""), Page: p.Page.Or(1), PerPage: p.PerPage.Or(10)})
	if err != nil {
		return nil, err
	}
	out := &coreapi.IntegrationPage{Items: make([]coreapi.Integration, 0, len(page.Items)), Total: page.Total, Page: page.Page, PerPage: page.PerPage, WebhookAvailable: page.WebhookAvailable}
	for _, item := range page.Items {
		out.Items = append(out.Items, *coreIntegration(item))
	}
	return out, nil
}

func (a *coreApplication) GetIntegration(ctx context.Context, p coreapi.GetIntegrationParams) (coreapi.GetIntegrationRes, error) {
	if _, err := a.integrationAuthority(ctx); err != nil {
		return nil, err
	}
	item, err := a.integrations.Get(ctx, integrationcmd.ID(p.ID))
	if err != nil {
		return nil, err
	}
	return coreIntegration(item), nil
}

func (a *coreApplication) CheckIntegration(ctx context.Context, r *coreapi.IntegrationInput, p coreapi.CheckIntegrationParams) (coreapi.CheckIntegrationRes, error) {
	actor, err := a.integrationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	input, err := integrationInput(p.ID.Or(""), r)
	if err != nil {
		return nil, err
	}
	if err := a.integrations.Check(ctx, actor, input); err != nil {
		return nil, err
	}
	return &coreapi.CheckIntegrationNoContent{}, nil
}

func (a *coreApplication) saveIntegration(ctx context.Context, id string, r *coreapi.IntegrationInput) (*coreapi.Integration, error) {
	actor, err := a.integrationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	input, err := integrationInput(id, r)
	if err != nil {
		return nil, err
	}
	item, err := a.integrations.Save(ctx, actor, input)
	if err != nil {
		return nil, err
	}
	return coreIntegration(item), nil
}
func (a *coreApplication) CreateIntegration(ctx context.Context, r *coreapi.IntegrationInput) (coreapi.CreateIntegrationRes, error) {
	return a.saveIntegration(ctx, "", r)
}
func (a *coreApplication) UpdateIntegration(ctx context.Context, r *coreapi.IntegrationInput, p coreapi.UpdateIntegrationParams) (coreapi.UpdateIntegrationRes, error) {
	return a.saveIntegration(ctx, p.ID, r)
}
func (a *coreApplication) SetIntegrationEnabled(ctx context.Context, r *coreapi.IntegrationSelection, p coreapi.SetIntegrationEnabledParams) (coreapi.SetIntegrationEnabledRes, error) {
	actor, err := a.integrationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	rev, err := integrationVersion(p.ID, r.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	item, err := a.integrations.SetEnabled(ctx, actor, integrationcmd.SetEnabled{Expected: rev, Enabled: r.Enabled})
	if err != nil {
		return nil, err
	}
	return coreIntegration(item), nil
}
func (a *coreApplication) RetryIntegration(ctx context.Context, r *coreapi.IntegrationRetry, p coreapi.RetryIntegrationParams) (coreapi.RetryIntegrationRes, error) {
	actor, err := a.integrationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	rev, err := integrationVersion(p.ID, r.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	item, err := a.integrations.Retry(ctx, actor, rev)
	if err != nil {
		return nil, err
	}
	return coreIntegration(item), nil
}
func (a *coreApplication) DeleteIntegration(ctx context.Context, r *coreapi.IntegrationDelete, p coreapi.DeleteIntegrationParams) (coreapi.DeleteIntegrationRes, error) {
	actor, err := a.integrationAuthority(ctx)
	if err != nil {
		return nil, err
	}
	rev, err := integrationVersion(p.ID, r.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	if !r.Confirm {
		return nil, integrationcmd.FieldError{Field: "confirm", Code: "required"}
	}
	if err := a.integrations.Delete(ctx, actor, rev); err != nil {
		return nil, err
	}
	return &coreapi.DeleteIntegrationNoContent{}, nil
}
