package routes

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

const integrationsPath = "/integrations"

func (b backend) integrationRoutes(router *routing.Router) {
	router.Get("/integrations", b.integrationList)
	router.Get("/integrations/new", b.integrationEditor)
	router.Get("/integrations/{id}", b.integrationDetail)
	router.Get("/integrations/{id}/edit", b.integrationEditor)
	router.Post("/integrations", b.saveIntegration)
	router.Post("/integrations/{id}", b.saveIntegration)
	router.Post("/integrations/{id}/selection", b.selectIntegration)
	router.Post("/integrations/{id}/retry", b.retryIntegration)
	router.Post("/integrations/{id}/delete", b.deleteIntegration)
}

type integrationFilters struct {
	PerPage     int    `json:"per_page"`
	Search      string `json:"q"`
	ChannelType string `json:"channel_type"`
	Status      string `json:"status"`
	Sort        string `json:"sort"`
	Direction   string `json:"direction"`
	Page        int    `json:"page"`
}

func integrationQuery(r *web.Request) url.Values {
	values := url.Values{}
	for _, key := range []string{"q", "channel_type", "status", "sort", "direction", "page", "per_page"} {
		if value := r.URL.Query().Get(key); value != "" {
			values.Set(key, value)
		}
	}
	return values
}
func integrationPath(r *web.Request, suffix string) string {
	return (&url.URL{Path: integrationsPath + suffix, RawQuery: integrationQuery(r).Encode()}).String()
}

func (b backend) integrationList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f := integrationFilters{PerPage: 10, Sort: "display_name", Direction: "asc", Page: 1}
	if err := r.QueryInto(&f); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	res, err := client.ListIntegrations(r, coreapi.ListIntegrationsParams{
		Q: coreapi.NewOptString(f.Search), ChannelType: coreapi.NewOptString(f.ChannelType), Status: coreapi.NewOptString(f.Status),
		Sort: coreapi.NewOptString(f.Sort), Direction: coreapi.NewOptString(f.Direction), Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(f.PerPage),
	})
	page, ok := res.(*coreapi.IntegrationPage)
	if err != nil || !ok {
		return integrationFailure(r, "", res, err)
	}
	query := integrationQuery(r)
	if f.Page != page.Page {
		query.Set("page", strconv.Itoa(page.Page))
		return web.Redirect(integrationsPath + "?" + query.Encode())
	}
	query.Del("page")
	pager := pagination.New(page.Items, page.Total, pagination.Page{Number: page.Page, Size: page.PerPage, URL: &url.URL{Path: integrationsPath}}).Appends(query)
	return inertia.Render("Integrations", inertia.Props{"rows": page.Items, "total": page.Total, "filters": f,
		"previous": pager.PreviousPageURL(), "next": pager.NextPageURL(), "query": integrationQuery(r).Encode()})
}

func (b backend) integrationEditor(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	res, err := client.ListIntegrations(r, coreapi.ListIntegrationsParams{PerPage: coreapi.NewOptInt(1)})
	info, ok := res.(*coreapi.IntegrationPage)
	if err != nil || !ok {
		return integrationFailure(r, "", res, err)
	}
	props := inertia.Props{"webhookAvailable": info.WebhookAvailable, "list": integrationPath(r, ""), "action": integrationPath(r, "")}
	if fail := jobProviderOptions(r, client, props); fail != nil {
		return fail
	}
	if id := r.PathValue("id"); id != "" {
		res, err := client.GetIntegration(r, coreapi.GetIntegrationParams{ID: id})
		item, ok := res.(*coreapi.Integration)
		if err != nil || !ok {
			return integrationFailure(r, "", res, err)
		}
		props["item"] = item
		props["action"] = integrationPath(r, "/"+item.ID)
	}
	return inertia.Render("IntegrationEditor", props)
}
func (b backend) integrationDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	res, err := client.GetIntegration(r, coreapi.GetIntegrationParams{ID: r.PathValue("id")})
	item, ok := res.(*coreapi.Integration)
	if err != nil || !ok {
		return integrationFailure(r, "", res, err)
	}
	props := inertia.Props{"item": item, "list": integrationPath(r, ""), "query": integrationQuery(r).Encode()}
	if item.ChannelType == "telegram" && item.Status == "Connected" && item.Enabled && item.Settings.Direct.Or(true) && len(r.Header.Values("Authorization")) == 0 {
		props["binding"] = telegramBinding(r, client, item.ID)
	}
	return inertia.Render("Integration", props)
}

// Only project this account's channel. Invitation secrets stay in the one-time Access response.
func telegramBinding(r *web.Request, client *coreapi.Client, id string) inertia.Props {
	result, err := client.GetAccessUser(r, coreapi.GetAccessUserParams{UserID: "self"})
	user, ok := result.(*coreapi.AccessUserDetails)
	if err != nil || !ok || !user.Own {
		return nil
	}
	for _, binding := range user.User.Bindings {
		if binding.IntegrationID.Or("") == id && binding.Channel == "telegram" {
			return inertia.Props{"linked": true}
		}
	}
	for _, ch := range user.Channels {
		if ch.IntegrationID.Or("") == id {
			return inertia.Props{"channel": ch, "userID": user.User.ID, "version": user.User.Version, "csrf": r.Session().Token()}
		}
	}
	return nil
}

type integrationForm struct {
	ProviderID      validation.Sometimes[string] `json:"provider_id"`
	ChannelType     string                       `json:"channel_type"`
	DisplayName     string                       `json:"display_name"`
	ExpectedVersion string                       `json:"expected_version"`
	Token           string                       `json:"token"`
	BotToken        string                       `json:"bot_token"`
	AuthToken       string                       `json:"auth_token"`
	SigningSecret   string                       `json:"signing_secret"`
	APIKey          string                       `json:"api_key"`
	WebhookToken    string                       `json:"webhook_token"`
	CommandsToken   string                       `json:"commands_token"`
	Enabled         bool                         `json:"enabled"`
	Settings        struct {
		ServerURL              string `json:"server_url"`
		Mode                   string `json:"mode"`
		Formatting             string `json:"formatting"`
		BotUsername            string `json:"bot_username"`
		BotUserID              string `json:"bot_user_id"`
		BotEmail               string `json:"bot_email"`
		Direct                 *bool  `json:"direct"`
		Groups                 *bool  `json:"groups"`
		PlanUpdates            *bool  `json:"plan_updates"`
		IncludePrivateChannels *bool  `json:"include_private_channels"`
		EnableStreaming        *bool  `json:"enable_streaming"`
		SuggestedPrompts       *bool  `json:"suggested_prompts"`
		CommandsEnabled        *bool  `json:"commands_enabled"`
	} `json:"settings"`
}

func optionalText(value string) coreapi.OptString {
	if value == "" {
		return coreapi.OptString{}
	}
	return coreapi.NewOptString(value)
}

func optionalSwitch(value *bool) coreapi.OptBool {
	if value == nil {
		return coreapi.OptBool{}
	}
	return coreapi.NewOptBool(*value)
}

func (f integrationForm) request() coreapi.IntegrationInput {
	o := f.Settings
	return coreapi.IntegrationInput{
		ProviderID: jobProviderID(f.ProviderID), DisplayName: f.DisplayName, ChannelType: f.ChannelType, Enabled: f.Enabled,
		ExpectedVersion: optionalText(f.ExpectedVersion),
		Token:           optionalText(f.Token), AuthToken: optionalText(f.AuthToken), BotToken: optionalText(f.BotToken),
		SigningSecret: optionalText(f.SigningSecret), APIKey: optionalText(f.APIKey),
		WebhookToken: optionalText(f.WebhookToken), CommandsToken: optionalText(f.CommandsToken),
		Settings: coreapi.IntegrationSettings{
			Mode: optionalText(o.Mode), Formatting: optionalText(o.Formatting), ServerURL: optionalText(o.ServerURL),
			BotUsername: optionalText(o.BotUsername), BotUserID: optionalText(o.BotUserID), BotEmail: optionalText(o.BotEmail),
			Direct: optionalSwitch(o.Direct), Groups: optionalSwitch(o.Groups), PlanUpdates: optionalSwitch(o.PlanUpdates),
			IncludePrivateChannels: optionalSwitch(o.IncludePrivateChannels), EnableStreaming: optionalSwitch(o.EnableStreaming),
			SuggestedPrompts: optionalSwitch(o.SuggestedPrompts), CommandsEnabled: optionalSwitch(o.CommandsEnabled),
		},
	}
}

func (b backend) saveIntegration(r *web.Request) *web.Response {
	client, fail := b.authenticatedWithTimeout(r, 20*time.Second)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	back := integrationPath(r, "/new")
	if id != "" {
		back = integrationPath(r, "/"+id+"/edit")
	}
	var form integrationForm
	if err := r.BindInto(&form); err != nil {
		return web.Redirect(back).WithError("integration", "Review all required fields.")
	}
	input := form.request()
	if r.URL.Query().Get("check") == "1" {
		var params coreapi.CheckIntegrationParams
		if id != "" {
			params.ID.SetTo(id)
		}
		res, err := client.CheckIntegration(r, &input, params)
		if _, ok := res.(*coreapi.CheckIntegrationNoContent); ok && err == nil {
			inertia.Flash(r, "checked", true)
			return web.Redirect(back)
		}
		return integrationFailure(r, back, res, err)
	}
	var res any
	var err error
	if id == "" {
		res, err = client.CreateIntegration(r, &input)
	} else {
		res, err = client.UpdateIntegration(r, &input, coreapi.UpdateIntegrationParams{ID: id})
	}
	if item, ok := res.(*coreapi.Integration); ok && err == nil {
		return web.Redirect(integrationPath(r, "/"+item.ID))
	}
	return integrationFailure(r, back, res, err)
}

func (b backend) selectIntegration(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var input coreapi.IntegrationSelection
	if err := r.BindInto(&input); err != nil {
		return web.Abort(400)
	}
	res, err := client.SetIntegrationEnabled(r, &input, coreapi.SetIntegrationEnabledParams{ID: r.PathValue("id")})
	return integrationResult(r, res, err)
}
func (b backend) retryIntegration(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var input coreapi.IntegrationRetry
	if err := r.BindInto(&input); err != nil {
		return web.Abort(400)
	}
	res, err := client.RetryIntegration(r, &input, coreapi.RetryIntegrationParams{ID: r.PathValue("id")})
	return integrationResult(r, res, err)
}
func (b backend) deleteIntegration(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var input coreapi.IntegrationDelete
	if err := r.BindInto(&input); err != nil {
		return web.Abort(400)
	}
	res, err := client.DeleteIntegration(r, &input, coreapi.DeleteIntegrationParams{ID: r.PathValue("id")})
	if _, ok := res.(*coreapi.DeleteIntegrationNoContent); ok && err == nil {
		return web.Redirect(integrationPath(r, ""))
	}
	return integrationResult(r, res, err)
}
func integrationResult(r *web.Request, result any, err error) *web.Response {
	back := integrationPath(r, "")
	if r.URL.Query().Get("detail") == "1" {
		back = integrationPath(r, "/"+r.PathValue("id"))
	}
	if _, ok := result.(*coreapi.Integration); ok && err == nil {
		return web.Redirect(back)
	}
	return integrationFailure(r, back, result, err)
}

func integrationFailure(r *web.Request, back string, result any, err error) *web.Response {
	if err != nil && back == "" {
		return web.Abort(503)
	}
	var problem coreapi.IntegrationProblem
	switch v := result.(type) {
	case *coreapi.ListIntegrationsUnauthorized, *coreapi.GetIntegrationUnauthorized, *coreapi.CheckIntegrationUnauthorized, *coreapi.CreateIntegrationUnauthorized, *coreapi.UpdateIntegrationUnauthorized, *coreapi.DeleteIntegrationUnauthorized, *coreapi.SetIntegrationEnabledUnauthorized, *coreapi.RetryIntegrationUnauthorized:
		return unauthorized(r)
	case *coreapi.ListIntegrationsForbidden, *coreapi.GetIntegrationForbidden, *coreapi.CheckIntegrationForbidden, *coreapi.CreateIntegrationForbidden, *coreapi.UpdateIntegrationForbidden, *coreapi.DeleteIntegrationForbidden, *coreapi.SetIntegrationEnabledForbidden, *coreapi.RetryIntegrationForbidden:
		return web.Abort(403)
	case *coreapi.ListIntegrationsNotFound, *coreapi.GetIntegrationNotFound, *coreapi.CheckIntegrationNotFound, *coreapi.CreateIntegrationNotFound, *coreapi.UpdateIntegrationNotFound, *coreapi.DeleteIntegrationNotFound, *coreapi.SetIntegrationEnabledNotFound, *coreapi.RetryIntegrationNotFound:
		return web.Abort(404)
	case *coreapi.ListIntegrationsBadRequest, *coreapi.GetIntegrationBadRequest, *coreapi.CheckIntegrationBadRequest, *coreapi.CreateIntegrationBadRequest, *coreapi.UpdateIntegrationBadRequest, *coreapi.DeleteIntegrationBadRequest, *coreapi.SetIntegrationEnabledBadRequest, *coreapi.RetryIntegrationBadRequest:
		return web.Abort(400)
	case *coreapi.CheckIntegrationConflict:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.CreateIntegrationConflict:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.UpdateIntegrationConflict:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.DeleteIntegrationConflict:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.SetIntegrationEnabledConflict:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.RetryIntegrationConflict:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.CheckIntegrationUnprocessableEntity:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.CreateIntegrationUnprocessableEntity:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.UpdateIntegrationUnprocessableEntity:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.DeleteIntegrationUnprocessableEntity:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.SetIntegrationEnabledUnprocessableEntity:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.RetryIntegrationUnprocessableEntity:
		problem = coreapi.IntegrationProblem(*v)
	case *coreapi.ListIntegrationsUnprocessableEntity:
		return web.Abort(400)
	}
	if back == "" {
		return web.Abort(503)
	}
	message := "Could not reach Core. Check the saved state before trying again."
	switch problem.Code {
	case "callbacks_disabled":
		return web.Redirect(back).WithError("integration", "Incoming callbacks are disabled. Use Telegram polling or Mattermost without slash commands.")
	case "default_required":
		message = "Choose a default provider before adding an integration."
	case "identity":
		message = "Could not verify the bot. Check its credentials and try again."
	case "different_account":
		message = "These credentials belong to another bot. Add it as a new integration."
	case "duplicate_account":
		message = "This bot already has an integration."
	case "version_conflict":
		message = "This integration changed. Reload before trying again."
	case "https_required":
		message = "Webhook mode requires a public HTTPS URL. Use polling or configure HTTPS."
	case "immutable":
		message = "Add a new integration to change the server or transport."
	case "required":
		message = "This field is required."
	case "invalid", "inapplicable":
		message = "Check this value and try again."
	}
	key := problem.Field
	if key == "" {
		key = "integration"
	}
	return web.Redirect(back).WithError(key, message)
}
