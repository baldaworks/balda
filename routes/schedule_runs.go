package routes

import (
	"crypto/rand"
	"net/http"
	"net/url"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

func scheduleSummary(item coreapi.Schedule) inertia.Props {
	return inertia.Props{
		"integration_id": item.IntegrationID.Or(""), "id": item.ID, "cron": item.Cron, "state": item.State,
		"archived": item.Archived.Or(false), "source": item.Source.Or(""), "report_to": item.ReportTo.Or(""),
		"next_run_at": utcTime(item.NextRunAt), "last_run_at": utcTime(item.LastRunAt),
	}
}

func utcTime(value coreapi.OptDateTime) string {
	if t, ok := value.Get(); ok {
		return t.UTC().Format("2006-01-02 15:04:05 UTC")
	}
	return ""
}

func scheduleRunSummary(run coreapi.ScheduleRun) inertia.Props {
	return inertia.Props{
		"id": run.ID, "requested_at": run.RequestedAt.UTC().Format("2006-01-02 15:04:05 UTC"),
		"due_at": utcTime(run.DueAt), "completed_at": utcTime(run.CompletedAt),
		"trigger": run.Trigger, "state": run.State, "failure": run.Failure.Or(""),
	}
}

func scheduleActionPage(props inertia.Props, location, action, key string) *web.Response {
	path, query, _ := strings.Cut(location, "?")
	props["kind"] = action
	props["action"] = path + "/" + action
	if query != "" {
		props["action"] = path + "/" + action + "?" + query
	}
	props["cancel"] = location
	props["requestKey"] = key
	return inertia.Render("ScheduleAction", props)
}

func scheduleRunPage(props inertia.Props, location string) *web.Response {
	return scheduleActionPage(props, location, "runs", rand.Text())
}

func scheduleHistory(r *web.Request, client *coreapi.Client, id, location string, props inertia.Props) *web.Response {
	query := r.URL.Query()
	u, _ := url.Parse(location)
	cursors := u.Query()
	params := coreapi.ListScheduleRunsParams{ID: id}
	if value := query.Get("before_at"); value != "" {
		params.BeforeAt.SetTo(value)
		cursors.Set("before_at", value)
	}
	if value := query.Get("before_id"); value != "" {
		params.BeforeID.SetTo(value)
		cursors.Set("before_id", value)
	}
	result, err := client.ListScheduleRuns(r, params)
	if err != nil {
		props["historyError"] = "Run history is temporarily unavailable."
		return nil
	}
	switch result := result.(type) {
	case *coreapi.ScheduleRunPage:
		runs := make([]inertia.Props, 0, len(result.Items))
		for _, run := range result.Items {
			row := scheduleRunSummary(run)
			cursors.Set("run_id", run.ID)
			u.RawQuery = cursors.Encode()
			row["href"] = u.String()
			runs = append(runs, row)
		}
		props["runs"] = runs
		if next, ok := result.NextBeforeAt.Get(); ok {
			cursors.Del("run_id")
			cursors.Set("before_at", next)
			cursors.Set("before_id", result.NextBeforeID.Or(""))
			u.RawQuery = cursors.Encode()
			props["nextHistory"] = u.String()
		}
	case *coreapi.ListScheduleRunsBadRequest:
		return web.Abort(http.StatusBadRequest)
	case *coreapi.ListScheduleRunsUnauthorized:
		return unauthorized(r)
	case *coreapi.ListScheduleRunsForbidden:
		return web.Abort(http.StatusForbidden)
	default:
		props["historyError"] = "Run history is temporarily unavailable."
		return nil
	}
	if runID := query.Get("run_id"); runID != "" {
		return scheduleRunDetail(r, client, id, runID, props)
	}
	return nil
}

func scheduleRunDetail(r *web.Request, client *coreapi.Client, id, runID string, props inertia.Props) *web.Response {
	result, err := client.GetScheduleRun(r, coreapi.GetScheduleRunParams{ID: id, RunID: runID})
	if err != nil {
		props["runError"] = "Run details are temporarily unavailable."
		return nil
	}
	switch result := result.(type) {
	case *coreapi.ScheduleRunDetail:
		props["runDetail"] = inertia.Props{
			"run": scheduleRunSummary(result.Run), "input": result.Input, "output": result.Output, "report_to": result.ReportTo,
		}
	case *coreapi.GetScheduleRunNotFound:
		return web.Abort(http.StatusNotFound)
	case *coreapi.GetScheduleRunUnauthorized:
		return unauthorized(r)
	case *coreapi.GetScheduleRunForbidden:
		return web.Abort(http.StatusForbidden)
	default:
		props["runError"] = "Run details are temporarily unavailable."
	}
	return nil
}

func (b backend) selectSchedule(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := scheduleActionLocation(r)
	form := scheduleMode(location, "selection")
	var input struct {
		Confirm bool                    `json:"confirm"`
		Version coreapi.ScheduleVersion `json:"expected_version"`
		Enabled bool                    `json:"enabled"`
	}
	if err := r.BindInto(&input); err != nil {
		return invalidScheduleInput(form, err)
	}
	if !input.Confirm {
		return web.Redirect(form).WithError("schedule", "Confirm the change before continuing.")
	}
	res, err := client.SetScheduleEnabled(r, &coreapi.ScheduleSelection{
		ExpectedVersion: input.Version, Enabled: input.Enabled,
	}, coreapi.SetScheduleEnabledParams{ID: r.PathValue("id")})
	if err == nil {
		switch res.(type) {
		case *coreapi.Schedule:
			return web.Redirect(location)
		case *coreapi.SetScheduleEnabledUnauthorized:
			return unauthorized(r)
		case *coreapi.SetScheduleEnabledForbidden:
			return web.Abort(http.StatusForbidden)
		case *coreapi.SetScheduleEnabledNotFound:
			return web.Abort(http.StatusNotFound)
		case *coreapi.SetScheduleEnabledConflict:
			return web.Redirect(form).WithError("schedule", "The schedule changed. Review the current version before trying again.")
		}
	}
	return web.Redirect(form).WithError("schedule", "Schedule availability could not be changed. Review the current state before trying again.")
}

func (b backend) runSchedule(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := scheduleActionLocation(r)
	form := scheduleMode(location, "run")
	var input struct {
		Confirm         bool   `json:"confirm"`
		ConfirmDisabled bool   `json:"confirm_disabled"`
		RequestKey      string `json:"request_key"`
	}
	if err := r.BindInto(&input); err != nil {
		return invalidScheduleInput(form, err)
	}
	if !input.Confirm {
		return web.Redirect(form).WithError("schedule", "Confirm the run before continuing.")
	}
	res, err := client.RunSchedule(r, &coreapi.ScheduleRunRequest{
		RequestKey: input.RequestKey, ConfirmDisabled: input.ConfirmDisabled,
	}, coreapi.RunScheduleParams{ID: r.PathValue("id")})
	if err == nil {
		switch result := res.(type) {
		case *coreapi.ScheduleRun:
			u, _ := url.Parse(location)
			query := u.Query()
			query.Set("run_id", result.ID)
			u.RawQuery = query.Encode()
			return web.Redirect(u.String())
		case *coreapi.RunScheduleUnauthorized:
			return unauthorized(r)
		case *coreapi.RunScheduleForbidden:
			return web.Abort(http.StatusForbidden)
		case *coreapi.RunScheduleNotFound:
			return web.Abort(http.StatusNotFound)
		case *coreapi.RunScheduleConflict:
			return web.Redirect(form).WithError("schedule", "The schedule changed. Confirm its current state before trying again.")
		}
	}
	return web.Redirect(form).WithError("schedule", "The run could not be confirmed. Review run history and try again with this request.")
}

func scheduleActionLocation(r *web.Request) string {
	return schedulePath(schedulesPath+"/"+url.PathEscape(r.PathValue("id")), scheduleListPath(r.URL.Query()))
}
