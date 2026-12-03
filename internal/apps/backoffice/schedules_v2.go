package backoffice

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/baldaworks/balda/internal/apps/backoffice/internal/webui"
	"github.com/baldaworks/balda/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/internal/apps/balda/schedulecmd"
	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

type scheduleListQuery struct {
	Lifecycle string `json:"lifecycle"`
	Sort      string `json:"sort"`
	Page      int    `json:"page"`
}

func (q *scheduleListQuery) Rules() validation.Rules {
	return validation.For(q,
		rule.Field(&q.Lifecycle, rule.In(lifecycleActive, lifecycleDeleted, lifecycleAll)),
		rule.Field(&q.Sort, rule.In("asc", "desc")),
		rule.Field(&q.Page, rule.Min(1)),
	)
}

func readScheduleListQuery(r *http.Request) (scheduleListQuery, error) {
	q := scheduleListQuery{Lifecycle: lifecycleActive, Sort: "asc", Page: 1}
	err := web.NewRequest(r).QueryInto(&q)
	return q, err
}

func (a *httpApp) schedulesV2(w http.ResponseWriter, r *http.Request) {
	principal, _ := security.PrincipalFromContext(r.Context())
	page := a.scheduleBasePage(r, principal)
	query, err := readScheduleListQuery(r)
	if err != nil {
		a.scheduleError(w, r, page, schedulecmd.ErrInvalid)
		return
	}
	if a.schedules == nil {
		a.scheduleError(w, r, page, schedulecmd.ErrUnavailable)
		return
	}
	page.Schedules, err = a.scheduleInventory(r, principal, query.Lifecycle)
	if err != nil {
		a.scheduleError(w, r, page, err)
		return
	}
	if err := paginateSchedules(r.URL, page.Schedules, query); err != nil {
		a.scheduleError(w, r, page, err)
		return
	}
	a.render(w, r, http.StatusOK, webui.TemplateSchedules, page)
}

func paginateSchedules(u *url.URL, view *webui.SchedulesView, query scheduleListQuery) error {
	const pageSize = 20
	order, number := query.Sort, query.Page
	if number < 1 || number > max(1, (len(view.Rows)+pageSize-1)/pageSize) {
		return schedulecmd.ErrInvalid
	}
	slices.SortFunc(view.Rows, func(a, b webui.ScheduleRow) int {
		if order == "desc" {
			return strings.Compare(b.ID, a.ID)
		}
		return strings.Compare(a.ID, b.ID)
	})
	page := pagination.Page{Number: number, Size: pageSize, URL: &url.URL{Path: u.Path}}
	total := len(view.Rows)
	offset := page.Offset()
	view.Rows = view.Rows[offset:min(offset+pageSize, total)]
	links := pagination.New(view.Rows, total, page).Appends(url.Values{"sort": {order}, "lifecycle": {view.Lifecycle.Selected}})
	view.Controls = &webui.ScheduleListControls{Sort: order, Total: total, Previous: links.PreviousPageURL(), Next: links.NextPageURL()}
	return nil
}
