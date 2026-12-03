package routes

import (
	"net/http"
	"net/url"
	"strconv"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const auditPath = "/v2/audit"

type auditQuery struct {
	Action  string `json:"action"`
	Outcome string `json:"outcome"`
	Target  string `json:"target"`
	Actor   string `json:"actor"`
	From    string `json:"from"`
	Through string `json:"to"`
	After   string `json:"after"`
	Limit   int    `json:"limit"`
}

func (q *auditQuery) Rules() validation.Rules {
	return validation.For(q, rule.Field(&q.Action, rule.Max(128)), rule.Field(&q.Outcome, rule.Max(20)),
		rule.Field(&q.Target, rule.Max(128)), rule.Field(&q.Actor, rule.Max(128)), rule.Field(&q.From, rule.Max(10)),
		rule.Field(&q.Through, rule.Max(10)), rule.Field(&q.After, rule.Max(256)), rule.Field(&q.Limit, rule.Min(0), rule.Max(100)))
}

func (q auditQuery) location(next string) string {
	values := url.Values{}
	for key, value := range map[string]string{"action": q.Action, "outcome": q.Outcome, "target": q.Target,
		"actor": q.Actor, "from": q.From, "to": q.Through, "after": next} {
		if value != "" {
			values.Set(key, value)
		}
	}
	if q.Limit > 0 {
		values.Set("limit", strconv.Itoa(q.Limit))
	}
	location := url.URL{Path: auditPath, RawQuery: values.Encode()}
	return location.String()
}

func (b backend) audit(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var q auditQuery
	bindErr := r.QueryInto(&q)
	limit := q.Limit
	if bindErr != nil {
		q = auditQuery{}
		limit = -1
	}
	res, err := client.ListAuditEvents(r, coreapi.ListAuditEventsParams{
		Action: coreapi.NewOptString(q.Action), Outcome: coreapi.NewOptString(q.Outcome), Target: coreapi.NewOptString(q.Target),
		Actor: coreapi.NewOptString(q.Actor), From: coreapi.NewOptString(q.From), To: coreapi.NewOptString(q.Through),
		After: coreapi.NewOptString(q.After), Limit: coreapi.NewOptInt(limit),
	})
	props := inertia.Props{"filters": q, "events": []coreapi.AuditEventView{}}
	status := http.StatusServiceUnavailable
	if err == nil {
		switch result := res.(type) {
		case *coreapi.AuditEventPage:
			status = http.StatusOK
			props["events"], props["options"] = result.Events, result.Options
			if result.NextAfterID != "" {
				props["next"] = q.location(result.NextAfterID)
			}
			if q.After != "" {
				props["latest"] = q.location("")
			}
		case *coreapi.AuditFilterOptions:
			status = http.StatusBadRequest
			props["options"] = result
			props["error"] = "One or more filters are invalid. Review the filters and try again."
		case *coreapi.ListAuditEventsUnauthorized:
			return unauthorized(r)
		case *coreapi.ListAuditEventsForbidden:
			return web.Abort(http.StatusForbidden)
		}
	}
	if status == http.StatusServiceUnavailable {
		props["error"] = "Audit events are temporarily unavailable. Reopen Audit to retry."
	}
	return inertia.Render("Audit", props).WithStatus(status).WithHeader("Cache-Control", "no-store")
}
