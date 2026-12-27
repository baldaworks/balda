package routes

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

const webhooksPath = "/settings/webhooks"

func webhookPath(name string) string {
	return webhooksPath + "/" + url.PathEscape(name)
}

func (b backend) webhookRoutes(router *routing.Router) {
	router.Get(webhooksPath, b.webhookList)
	router.Post(webhooksPath, b.webhookReveal)
	router.Get(webhooksPath+"/{name}", b.webhookDetail)
	router.Post(webhooksPath+"/{name}", b.webhookUpdate)
	router.Post(webhooksPath+"/{name}/selection", b.webhookSelect)
	router.Post(webhooksPath+"/{name}/delete", b.webhookDelete)
	router.Post(webhooksPath+"/{name}/rotate", b.webhookReveal)
	router.Post(webhooksPath+"/{name}/test", b.webhookTest)
}

func (b backend) webhookList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := catalogQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	const pageSize = 10
	res, err := client.ListWebhooks(r, coreapi.ListWebhooksParams{
		Q: coreapi.NewOptString(f.Search), Sort: coreapi.NewOptListWebhooksSort(coreapi.ListWebhooksSort(f.Sort)),
		Lifecycle: coreapi.NewOptListWebhooksLifecycle(coreapi.ListWebhooksLifecycle(f.Lifecycle)),
		Page:      coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(pageSize),
	})
	if page, ok := res.(*coreapi.WebhookPage); ok && err == nil {
		if r.URL.Query().Get("new") == "1" {
			return webhookEditor(r, client, inertia.Props{
				"list": f.location(webhooksPath), "formPath": f.location(webhooksPath), "urlPrefix": page.URLPrefix,
				"missingPublicOrigin": page.MissingPublicOrigin, "csrf": r.Session().Token(),
			})
		}
		pager := pagination.New(page.Items, page.Total, pagination.Page{
			URL: &url.URL{Path: webhooksPath}, Number: f.Page, Size: pageSize,
		}).Appends(f.query())
		newQuery := f.pageQuery()
		newQuery.Set("new", "1")
		return inertia.Render("Webhooks", inertia.Props{
			"rows": page.Items, "total": page.Total, "filters": f, "query": f.pageQuery().Encode(),
			"newPath":             (&url.URL{Path: webhooksPath, RawQuery: newQuery.Encode()}).String(),
			"missingPublicOrigin": page.MissingPublicOrigin, "previous": pager.PreviousPageURL(), "next": pager.NextPageURL(),
		})
	}
	return webhookReadError(r, res, err)
}

func (b backend) webhookDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := catalogQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	name := r.PathValue("name")
	res, err := client.GetWebhook(r, coreapi.GetWebhookParams{Name: name})
	editor, ok := res.(*coreapi.WebhookEditor)
	if !ok || err != nil {
		return webhookReadError(r, res, err)
	}
	path := webhookPath(name)
	props := inertia.Props{"editor": editor, "list": f.location(webhooksPath), "csrf": r.Session().Token(),
		"formPath": f.location(path), "urlPrefix": editor.URLPrefix, "missingPublicOrigin": strings.HasPrefix(editor.URLPrefix, "/"),
		"selectPath": f.location(path + "/selection"), "deletePath": f.location(path + "/delete"),
		"rotatePath": f.location(path + "/rotate"), "testPath": f.location(path + "/test"),
	}
	if fail := webhookHistory(r, client, name, f, props); fail != nil {
		return fail
	}
	if editor.Row.ReadOnly || editor.Row.Deleted {
		return inertia.Render("Webhook", props)
	}
	return webhookEditor(r, client, props)
}

func webhookEditor(r *web.Request, client *coreapi.Client, props inertia.Props) *web.Response {
	if fail := jobProviderOptions(r, client, props); fail != nil {
		return fail
	}
	return inertia.Render("Webhook", props).WithHeader("Cache-Control", "no-store")
}

func webhookHistory(r *web.Request, client *coreapi.Client, name string, f catalogFilters, props inertia.Props) *web.Response {
	query := r.URL.Query()
	beforeAt, beforeJob := query.Get("before_at"), query.Get("before_job_id")
	params := coreapi.ListWebhookHistoryParams{Name: name}
	if beforeAt != "" || beforeJob != "" {
		at, err := time.Parse(time.RFC3339Nano, beforeAt)
		if err != nil || at.IsZero() || beforeJob == "" || len(beforeJob) > 256 {
			return web.Abort(http.StatusBadRequest)
		}
		params.BeforeAt.SetTo(at)
		params.BeforeJobID.SetTo(beforeJob)
	}
	res, err := client.ListWebhookHistory(r, params)
	page, ok := res.(*coreapi.WebhookHistoryPage)
	if !ok || err != nil {
		return webhookReadError(r, res, err)
	}
	props["history"] = page.Items
	current := f.pageQuery()
	if beforeAt != "" {
		current.Set("before_at", beforeAt)
		current.Set("before_job_id", beforeJob)
	}
	path := webhookPath(name)
	props["historyPath"] = (&url.URL{Path: path, RawQuery: current.Encode()}).String()
	if next, ok := page.Next.Get(); ok {
		current.Set("before_at", next.BeforeAt.Format(time.RFC3339Nano))
		current.Set("before_job_id", next.BeforeJobID)
		props["nextHistory"] = (&url.URL{Path: path, RawQuery: current.Encode()}).String()
	}
	if id := query.Get("job_id"); id != "" {
		if len(id) > 256 {
			return web.Abort(http.StatusBadRequest)
		}
		res, err := client.GetWebhookHistory(r, coreapi.GetWebhookHistoryParams{Name: name, JobID: id})
		if detail, ok := res.(*coreapi.WebhookHistoryDetail); ok && err == nil {
			props["historyDetail"] = detail
		} else {
			return webhookReadError(r, res, err)
		}
	}
	return nil
}

func bindWebhookForm(r *web.Request) (*coreapi.WebhookForm, error) {
	var input struct {
		ProviderID      validation.Sometimes[string] `json:"provider_id"`
		Name            string                       `json:"name"`
		ExpectedVersion coreapi.WebhookVersion       `json:"expected_version"`
		PromptTemplate  string                       `json:"prompt_template"`
		ReportTo        string                       `json:"report_to"`
		AckOnDelivery   bool                         `json:"ack_on_delivery"`
		DedupeSource    coreapi.WebhookDedupeSource  `json:"dedupe_source"`
		DedupeHeader    string                       `json:"dedupe_header"`
	}
	if err := r.BindInto(&input); err != nil {
		return nil, err
	}
	form := &coreapi.WebhookForm{
		ProviderID: jobProviderID(input.ProviderID), Name: input.Name, ExpectedVersion: input.ExpectedVersion,
		PromptTemplate: input.PromptTemplate, ReportTo: input.ReportTo, AckOnDelivery: input.AckOnDelivery,
		DedupeSource: input.DedupeSource, DedupeHeader: input.DedupeHeader,
	}
	return form, form.Validate()
}

func (b backend) webhookReveal(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := catalogQuery(r)
	if err != nil {
		return web.JSON(inertia.Props{"message": "Review the list filters."}).WithStatus(http.StatusBadRequest)
	}
	name := r.PathValue("name")
	var res any
	if name == "" {
		input, bindErr := bindWebhookForm(r)
		if bindErr != nil {
			return web.JSON(inertia.Props{"message": webhookMessage(http.StatusBadRequest)}).WithStatus(http.StatusBadRequest)
		}
		res, err = client.CreateWebhook(r, input)
	} else {
		var input coreapi.WebhookChange
		if err := r.BindInto(&input); err != nil {
			return web.JSON(inertia.Props{"message": "Confirm rotating the secret."}).WithStatus(http.StatusBadRequest)
		}
		res, err = client.RotateWebhook(r, &input, coreapi.RotateWebhookParams{Name: name})
	}
	if result, ok := res.(*coreapi.WebhookSecret); ok && err == nil {
		return web.JSON(inertia.Props{"secret": result.Secret, "url": result.URL, "path": f.location(webhookPath(result.Name))}).
			WithStatus(http.StatusCreated).WithHeader("Cache-Control", "no-store")
	}
	status := webhookStatus(res, err)
	if status == http.StatusUnauthorized {
		return unauthorized(r)
	}
	return web.JSON(inertia.Props{"message": webhookMessage(status)}).WithStatus(status).WithHeader("Cache-Control", "no-store")
}

func (b backend) webhookUpdate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := catalogQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	name := r.PathValue("name")
	location := f.location(webhookPath(name))
	input, err := bindWebhookForm(r)
	if err != nil {
		return web.Redirect(location).WithError("webhook", webhookMessage(http.StatusBadRequest))
	}
	res, err := client.UpdateWebhook(r, input, coreapi.UpdateWebhookParams{Name: name})
	if _, ok := res.(*coreapi.UpdateWebhookNoContent); ok && err == nil {
		return web.Redirect(location)
	}
	return webhookWriteError(r, location, res, err)
}

func (b backend) webhookSelect(r *web.Request) *web.Response {
	return b.webhookChange(r, false)
}

func (b backend) webhookDelete(r *web.Request) *web.Response {
	return b.webhookChange(r, true)
}

func (b backend) webhookChange(r *web.Request, remove bool) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := catalogQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	name := r.PathValue("name")
	location := f.location(webhookPath(name))
	var input coreapi.WebhookChange
	if err := r.BindInto(&input); err != nil || !input.Confirm {
		return web.Redirect(location).WithError("webhook", "Confirm the webhook change.")
	}
	if remove {
		res, err := client.DeleteWebhook(r, &input, coreapi.DeleteWebhookParams{Name: name})
		if _, ok := res.(*coreapi.DeleteWebhookNoContent); ok && err == nil {
			return web.Redirect(f.location(webhooksPath))
		}
		return webhookWriteError(r, location, res, err)
	}
	res, err := client.SelectWebhook(r, &input, coreapi.SelectWebhookParams{Name: name})
	if _, ok := res.(*coreapi.SelectWebhookNoContent); ok && err == nil {
		return web.Redirect(location)
	}
	return webhookWriteError(r, location, res, err)
}

func (b backend) webhookTest(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := catalogQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	name := r.PathValue("name")
	location := f.location(webhookPath(name))
	var input coreapi.WebhookTest
	if err := r.BindInto(&input); err != nil || !input.Confirm || len(input.Body) > 1<<20 {
		return web.Redirect(location).WithError("test", "Confirm Test POST and use a request body of at most 1 MiB.")
	}
	res, err := client.TestWebhook(r, &input, coreapi.TestWebhookParams{Name: name})
	if result, ok := res.(*coreapi.WebhookTestResult); ok && err == nil {
		query := f.pageQuery()
		query.Set("job_id", result.JobID)
		return web.Redirect((&url.URL{Path: webhookPath(name), RawQuery: query.Encode()}).String())
	}
	if status := webhookStatus(res, err); status == http.StatusServiceUnavailable {
		return web.Redirect(location).WithError("test", "The request may have been admitted. Retry with the same request key or check request history.")
	} else if status == http.StatusBadRequest {
		return web.Redirect(location).WithError("test", "Review the Test POST fields and confirm testing the disabled route if applicable.")
	}
	return webhookWriteError(r, location, res, err)
}

func webhookStatus(result any, err error) int {
	if err != nil {
		return http.StatusServiceUnavailable
	}
	switch result.(type) {
	case *coreapi.ListWebhooksUnauthorized, *coreapi.GetWebhookUnauthorized, *coreapi.CreateWebhookUnauthorized,
		*coreapi.UpdateWebhookUnauthorized, *coreapi.SelectWebhookUnauthorized, *coreapi.DeleteWebhookUnauthorized,
		*coreapi.RotateWebhookUnauthorized, *coreapi.TestWebhookUnauthorized, *coreapi.ListWebhookHistoryUnauthorized, *coreapi.GetWebhookHistoryUnauthorized:
		return http.StatusUnauthorized
	case *coreapi.ListWebhooksForbidden, *coreapi.GetWebhookForbidden, *coreapi.CreateWebhookForbidden,
		*coreapi.UpdateWebhookForbidden, *coreapi.SelectWebhookForbidden, *coreapi.DeleteWebhookForbidden,
		*coreapi.RotateWebhookForbidden, *coreapi.TestWebhookForbidden, *coreapi.ListWebhookHistoryForbidden, *coreapi.GetWebhookHistoryForbidden:
		return http.StatusForbidden
	case *coreapi.GetWebhookNotFound, *coreapi.UpdateWebhookNotFound, *coreapi.SelectWebhookNotFound,
		*coreapi.DeleteWebhookNotFound, *coreapi.RotateWebhookNotFound, *coreapi.TestWebhookNotFound,
		*coreapi.ListWebhookHistoryNotFound, *coreapi.GetWebhookHistoryNotFound:
		return http.StatusNotFound
	case *coreapi.CreateWebhookConflict, *coreapi.UpdateWebhookConflict, *coreapi.SelectWebhookConflict, *coreapi.DeleteWebhookConflict,
		*coreapi.RotateWebhookConflict, *coreapi.TestWebhookConflict:
		return http.StatusConflict
	case *coreapi.ListWebhooksBadRequest, *coreapi.GetWebhookBadRequest, *coreapi.CreateWebhookBadRequest,
		*coreapi.UpdateWebhookBadRequest, *coreapi.SelectWebhookBadRequest, *coreapi.DeleteWebhookBadRequest,
		*coreapi.RotateWebhookBadRequest, *coreapi.TestWebhookBadRequest, *coreapi.ListWebhookHistoryBadRequest, *coreapi.GetWebhookHistoryBadRequest:
		return http.StatusBadRequest
	default:
		return http.StatusServiceUnavailable
	}
}

func webhookMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "Review the route name, provider, prompt template, report destination and deduplication fields."
	case http.StatusForbidden:
		return "This route is read-only or your administrator authority changed."
	case http.StatusNotFound:
		return "This webhook route is no longer available."
	case http.StatusConflict:
		return "The route name is in use or this route changed. Reopen Webhooks before trying again."
	default:
		return "The operation could not be completed. Check the current state before retrying."
	}
}

func webhookReadError(r *web.Request, result any, err error) *web.Response {
	status := webhookStatus(result, err)
	if status == http.StatusUnauthorized {
		return unauthorized(r)
	}
	return web.Abort(status)
}

func webhookWriteError(r *web.Request, location string, result any, err error) *web.Response {
	status := webhookStatus(result, err)
	switch status {
	case http.StatusUnauthorized:
		return unauthorized(r)
	case http.StatusForbidden, http.StatusNotFound:
		return web.Abort(status)
	case http.StatusConflict:
		return web.Redirect(location).WithError("conflict", webhookMessage(status))
	default:
		return web.Redirect(location).WithError("webhook", webhookMessage(status))
	}
}
