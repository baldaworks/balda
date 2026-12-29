package routes

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const schedulesPath = "/schedules"

type scheduleInput struct {
	ProviderID          validation.Sometimes[string] `json:"provider_id"`
	ConfirmSessionReset bool                         `json:"confirm_session_reset"`
	IntegrationID       string                       `json:"integration_id"`
	ID                  string                       `json:"id"`
	Cron                string                       `json:"cron"`
	ReportTo            string                       `json:"report_to"`
	Content             string                       `json:"content"`
	KeepSession         bool                         `json:"keep_session"`
	Version             coreapi.ScheduleVersion      `json:"expected_version"`
}

func (f *scheduleInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.ProviderID, rule.Max(128)),
		rule.Field(&f.ID, rule.Regex(`^[a-z0-9][a-z0-9_-]{0,63}$`)),
		rule.Field(&f.Cron, rule.Required, rule.Max(128)),
		rule.Field(&f.ReportTo, rule.Max(512)),
		rule.Field(&f.Content, rule.Required, rule.Max(16384)),
	)
}

func scheduleEditor(r *web.Request, client *coreapi.Client, props inertia.Props) *web.Response {
	if fail := jobProviderOptions(r, client, props); fail != nil {
		return fail
	}
	return destinationEditor(r, client, "ScheduleEditor", props)
}

func scheduleListPath(query url.Values) string {
	values := url.Values{}
	if lifecycle := query.Get("lifecycle"); lifecycle == "deleted" || lifecycle == "all" {
		values.Set("lifecycle", lifecycle)
	}
	if state := query.Get("state"); state == "active" || state == "disabled" {
		values.Set("state", state)
	}
	if query.Get("sort") == "desc" {
		values.Set("sort", "desc")
	}
	if page, err := strconv.Atoi(query.Get("page")); err == nil && page > 1 {
		values.Set("page", strconv.Itoa(page))
	}
	return (&url.URL{Path: schedulesPath, RawQuery: values.Encode()}).String()
}

func schedulePath(base, listPath string) string {
	_, query, hasQuery := strings.Cut(listPath, "?")
	if hasQuery {
		return base + "?" + query
	}
	return base
}

func scheduleMode(path, mode string) string {
	if strings.Contains(path, "?") {
		return path + "&" + mode + "=1"
	}
	return path + "?" + mode + "=1"
}

func scheduleDetailPage(r *web.Request, client *coreapi.Client, s *coreapi.Schedule) *web.Response {
	list := scheduleListPath(r.URL.Query())
	base := schedulesPath + "/" + url.PathEscape(s.ID)
	location := schedulePath(base, list)
	schedule := scheduleSummary(*s)
	d, hasDetails := s.Definition.Get()
	if hasDetails {
		schedule["definition"] = d
	}
	props := inertia.Props{"schedule": schedule, "list": list}
	editable := hasDetails && d.Source == "managed" && d.Version != "0" && !s.Archived.Or(false)
	edit := r.URL.Query().Get("edit") == "1"
	remove := r.URL.Query().Get("delete") == "1"
	switch {
	case edit || remove:
		if !editable {
			return web.Abort(http.StatusForbidden)
		}
		props["action"] = location
		props["cancel"] = location
		if edit {
			return scheduleEditor(r, client, props)
		}
		return inertia.Render("ScheduleDelete", props)
	case r.URL.Query().Get("selection") == "1":
		if !editable {
			return web.Abort(http.StatusForbidden)
		}
		return scheduleActionPage(props, location, "selection", "")
	case r.URL.Query().Get("run") == "1":
		if s.Archived.Or(false) {
			return web.Abort(http.StatusNotFound)
		}
		return scheduleRunPage(props, location)
	default:
		if editable {
			props["edit"] = scheduleMode(location, "edit")
			props["remove"] = scheduleMode(location, "delete")
			props["selection"] = scheduleMode(location, "selection")
		}
		if !s.Archived.Or(false) {
			props["runNow"] = scheduleMode(location, "run")
		}
		if fail := scheduleHistory(r, client, s.ID, location, props); fail != nil {
			return fail
		}
		return inertia.Render("Schedule", props)
	}
}

func (b backend) createSchedule(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	list := scheduleListPath(r.URL.Query())
	form := scheduleMode(list, "new")
	var input scheduleInput
	if err := r.ValidateInto(&input); err != nil {
		return invalidScheduleInput(form, err)
	}
	if input.ID == "" {
		return web.Redirect(form).WithError("id", "Enter a schedule ID.")
	}
	result, err := client.CreateSchedule(r, &coreapi.CreateScheduleRequest{
		ProviderID: jobProviderID(input.ProviderID),
		ID:         input.ID, Cron: input.Cron, ReportTo: input.ReportTo,
		Content: input.Content, KeepSession: input.KeepSession, IntegrationID: optionalText(input.IntegrationID),
	})
	return scheduleWriteResponse(r, result, err, list, form)
}

func (b backend) updateSchedule(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	list := scheduleListPath(r.URL.Query())
	id := r.PathValue("id")
	form := scheduleMode(schedulePath(schedulesPath+"/"+url.PathEscape(id), list), "edit")
	var input scheduleInput
	if err := r.ValidateInto(&input); err != nil {
		return invalidScheduleInput(form, err)
	}
	result, err := client.UpdateSchedule(r, &coreapi.UpdateScheduleRequest{
		ProviderID: jobProviderID(input.ProviderID), ConfirmSessionReset: coreapi.NewOptBool(input.ConfirmSessionReset),
		ExpectedVersion: input.Version, Cron: input.Cron, ReportTo: input.ReportTo,
		Content: input.Content, KeepSession: input.KeepSession, IntegrationID: optionalText(input.IntegrationID),
	}, coreapi.UpdateScheduleParams{ID: id})
	return scheduleWriteResponse(r, result, err, list, form)
}

func (b backend) deleteSchedule(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	list := scheduleListPath(r.URL.Query())
	id := r.PathValue("id")
	form := scheduleMode(schedulePath(schedulesPath+"/"+url.PathEscape(id), list), "delete")
	var input struct {
		Version coreapi.ScheduleVersion `json:"expected_version"`
		Confirm bool                    `json:"confirm"`
	}
	if err := r.BindInto(&input); err != nil {
		return invalidScheduleInput(form, err)
	}
	if !input.Confirm {
		return web.Redirect(form).WithError("schedule", "Confirm deletion before continuing.")
	}
	result, err := client.DeleteSchedule(r, coreapi.DeleteScheduleParams{ID: id, ExpectedVersion: input.Version})
	if _, ok := result.(*coreapi.DeleteScheduleNoContent); ok && err == nil {
		query := r.URL.Query()
		query.Del("page")
		list = scheduleListPath(query)
	}
	return scheduleWriteResponse(r, result, err, list, form)
}

func invalidScheduleInput(form string, err error) *web.Response {
	if invalid, ok := err.(*web.InputError); ok {
		return web.Redirect(form).WithErrors(invalid)
	}
	return web.Abort(http.StatusBadRequest)
}

func scheduleWriteResponse(r *web.Request, result any, err error, list, form string) *web.Response {
	if err != nil {
		return web.Redirect(form).WithError("schedule", "The operation did not complete. Check the current schedule before retrying.")
	}
	switch result := result.(type) {
	case *coreapi.Schedule:
		location := schedulePath(schedulesPath+"/"+url.PathEscape(result.ID), list)
		return web.Redirect(location).WithStatus(http.StatusSeeOther)
	case *coreapi.DeleteScheduleNoContent:
		return web.Redirect(list).WithStatus(http.StatusSeeOther)
	case *coreapi.IntegrationProblem:
		return web.Redirect(form).WithError("integration_id", "Choose an integration for this locator.")
	case *coreapi.CreateScheduleBadRequest, *coreapi.UpdateScheduleBadRequest:
		return web.Redirect(form).WithError("schedule", "Check the schedule ID, five-field UTC cron, provider, destination and content.")
	case *coreapi.DeleteScheduleBadRequest:
		return web.Redirect(form).WithError("schedule", "The form is out of date. Review the current schedule before deleting.")
	case *coreapi.CreateScheduleConflict:
		return web.Redirect(form).WithError("id", "A schedule with this ID already exists.")
	case *coreapi.UpdateScheduleConflict, *coreapi.DeleteScheduleConflict:
		return web.Redirect(form).WithError("schedule", "The schedule changed. Review the current version before trying again.")
	case *coreapi.CreateScheduleUnauthorized, *coreapi.UpdateScheduleUnauthorized, *coreapi.DeleteScheduleUnauthorized:
		return unauthorized(r)
	case *coreapi.CreateScheduleForbidden, *coreapi.UpdateScheduleForbidden, *coreapi.DeleteScheduleForbidden:
		return web.Abort(http.StatusForbidden)
	case *coreapi.UpdateScheduleNotFound, *coreapi.DeleteScheduleNotFound:
		return web.Abort(http.StatusNotFound)
	default:
		return web.Redirect(form).WithError("schedule", "Schedule operations are unavailable. Try again when Core is available.")
	}
}
