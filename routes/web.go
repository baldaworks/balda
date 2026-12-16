package routes

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

type filters struct {
	Lifecycle string `json:"lifecycle"`
	State     string `json:"state"`
	Sort      string `json:"sort"`
	Page      int    `json:"page"`
}

func (f *filters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Lifecycle, rule.In("active", "deleted", "all")), rule.Field(&f.State, rule.In("all", "active", "disabled")), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

type credential string

func (c credential) Bearer(context.Context, coreapi.OperationName) (coreapi.Bearer, error) {
	return coreapi.Bearer{Token: string(c)}, nil
}

type backend struct {
	endpoint string
	http     *http.Client
}

func (b backend) client(token string) (*coreapi.Client, error) {
	return coreapi.NewClient(b.endpoint, credential(token), coreapi.WithClient(b.http))
}
func sessionString(r *web.Request, key string) string {
	s, _ := r.Session().Get(key).(string)
	return s
}
func saveCredentials(r *web.Request, c *coreapi.SessionCredentials) {
	s := r.Session()
	s.Put("assurance", c.Assurance)
	s.Put("access", c.AccessToken)
	s.Put("refresh", c.RefreshToken)
	s.Put("coreCSRF", c.CsrfToken)
	s.Put("expires", c.AccessExpiresAt.UTC().Format(time.RFC3339Nano))
}
func unauthorized(r *web.Request) *web.Response {
	if len(r.Header.Values("Authorization")) != 0 {
		return web.Abort(http.StatusUnauthorized)
	}
	r.Session().Invalidate()
	inertia.ClearHistory(r)
	return web.Redirect("/v2/login")
}

func (b backend) authenticated(r *web.Request) (*coreapi.Client, *web.Response) {
	return b.authenticatedFor(r, 10*time.Second)
}

func (b backend) authenticatedWithTimeout(r *web.Request, timeout time.Duration) (*coreapi.Client, *web.Response) {
	client := *b.http
	client.Timeout = timeout
	b.http = &client
	return b.authenticatedFor(r, timeout)
}

func (b backend) authenticatedFor(r *web.Request, freshFor time.Duration) (*coreapi.Client, *web.Response) {
	if values := r.Header.Values("Authorization"); len(values) != 0 {
		token := r.BearerToken()
		if len(values) != 1 || !strings.HasPrefix(token, "balda_sa_") || strings.ContainsAny(token, ", 	") {
			return nil, unauthorized(r)
		}
		client, err := b.client(token)
		if err != nil {
			return nil, web.Abort(http.StatusServiceUnavailable)
		}
		return shareViewer(r, client)
	}
	client, fail := b.sessionClientFor(r, freshFor)
	if fail != nil {
		return nil, fail
	}
	if restrictedSession(r) {
		return nil, web.Redirect(passwordPath)
	}
	return shareViewer(r, client)
}

func (b backend) sessionClient(r *web.Request) (*coreapi.Client, *web.Response) {
	return b.sessionClientFor(r, 10*time.Second)
}

func (b backend) sessionClientFor(r *web.Request, freshFor time.Duration) (*coreapi.Client, *web.Response) {
	token := sessionString(r, "access")
	if token == "" {
		return nil, web.Redirect("/v2/login")
	}
	client, err := b.client(token)
	if err != nil {
		return nil, web.Abort(503)
	}
	expiry, err := time.Parse(time.RFC3339Nano, sessionString(r, "expires"))
	if err != nil {
		return nil, unauthorized(r)
	}
	if time.Now().Add(freshFor).Before(expiry) {
		return client, nil
	}
	refreshed, err := client.RefreshSession(r, &coreapi.RefreshRequest{RefreshToken: sessionString(r, "refresh"), CsrfToken: sessionString(r, "coreCSRF")})
	if err != nil {
		return nil, refreshPage(r, http.StatusServiceUnavailable, "Session restoration is temporarily unavailable. Try again or sign in.")
	}
	switch res := refreshed.(type) {
	case *coreapi.SessionCredentials:
		saveCredentials(r, res)
		client, err = b.client(res.AccessToken)
		if err != nil {
			return nil, refreshPage(r, http.StatusServiceUnavailable, "Session restoration is temporarily unavailable. Try again or sign in.")
		}
		return client, nil
	case *coreapi.RefreshSessionUnauthorized, *coreapi.RefreshSessionForbidden:
		return nil, unauthorized(r)
	case *coreapi.RefreshSessionConflict:
		return nil, refreshPage(r, http.StatusConflict, "Another request is restoring this session. Try again.")
	default:
		return nil, refreshPage(r, http.StatusServiceUnavailable, "Session restoration is temporarily unavailable. Try again or sign in.")
	}
}
func Web(router *routing.Router, _ *config.Config) {
	endpoint := os.Getenv("BALDA_CORE_URL")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8095/api/core/v1"
	}
	b := backend{endpoint: endpoint, http: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	router = router.Prefix("/v2")
	b.authRoutes(router)
	b.accountRoutes(router)
	b.accessRoutes(router)
	b.providerRoutes(router)
	b.integrationRoutes(router)
	b.aliasRoutes(router)
	b.hookRoutes(router)
	b.mcpRoutes(router)
	b.webhookRoutes(router)
	b.skillRoutes(router)
	b.marketplaceRoutes(router)
	b.pluginRoutes(router)
	b.memoryRoutes(router)
	b.archiveRoutes(router)
	router.Get("/audit", b.audit)
	router.Get("/", b.overview)
	router.Get("/overview", func(_ *web.Request) *web.Response { return web.Redirect("/v2") })
	router.Get("/agent", b.agent)
	router.Get("/schedules", b.list)
	router.Get("/schedules/{id}", b.detail)
	router.Post("/schedules", b.createSchedule)
	router.Put("/schedules/{id}", b.updateSchedule)
	router.Post("/schedules/{id}/selection", b.selectSchedule)
	router.Post("/schedules/{id}/runs", b.runSchedule)
	router.Delete("/schedules/{id}", b.deleteSchedule)
}
func (b backend) list(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f := filters{Lifecycle: "active", State: "all", Sort: "asc", Page: 1}
	if err := r.QueryInto(&f); err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := client.ListSchedules(r, coreapi.ListSchedulesParams{Lifecycle: coreapi.NewOptListSchedulesLifecycle(coreapi.ListSchedulesLifecycle(f.Lifecycle)), State: coreapi.NewOptListSchedulesState(coreapi.ListSchedulesState(f.State)), Sort: coreapi.NewOptListSchedulesSort(coreapi.ListSchedulesSort(f.Sort)), Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(size)})
	if err != nil {
		return web.Abort(503)
	}
	switch result := res.(type) {
	case *coreapi.ListSchedulesOK:
		if r.URL.Query().Get("new") == "1" {
			location := scheduleListPath(r.URL.Query())
			return destinationEditor(r, client, "ScheduleEditor", inertia.Props{
				"action": schedulePath("/v2/schedules", location), "cancel": location,
			})
		}
		page := pagination.Page{Number: f.Page, Size: size, URL: &url.URL{Path: schedulesPath}}
		paged := pagination.New(result.Items, result.Total, page).Appends(url.Values{"lifecycle": {f.Lifecycle}, "state": {f.State}, "sort": {f.Sort}})
		if f.Page > paged.LastPage() {
			return web.Redirect(paged.URL(paged.LastPage()))
		}
		rows := make([]inertia.Props, 0, len(result.Items))
		for _, item := range result.Items {
			rows = append(rows, scheduleSummary(item))
		}
		return inertia.Render("Schedules", inertia.Props{"rows": rows, "filters": f, "total": result.Total, "previous": paged.PreviousPageURL(), "next": paged.NextPageURL()})
	case *coreapi.ListSchedulesUnauthorized:
		return unauthorized(r)
	case *coreapi.ListSchedulesForbidden:
		return web.Abort(403)
	case *coreapi.ListSchedulesBadRequest:
		return web.Abort(400)
	default:
		return web.Abort(503)
	}
}
func (b backend) detail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	res, err := client.GetSchedule(r, coreapi.GetScheduleParams{ID: r.PathValue("id"), IncludeDeleted: coreapi.NewOptBool(true)})
	if err != nil {
		return web.Abort(503)
	}
	switch result := res.(type) {
	case *coreapi.Schedule:
		return scheduleDetailPage(r, client, result)
	case *coreapi.GetScheduleNotFound:
		return web.Abort(404)
	case *coreapi.GetScheduleUnauthorized:
		return unauthorized(r)
	case *coreapi.GetScheduleForbidden:
		return web.Abort(403)
	default:
		return web.Abort(503)
	}
}
