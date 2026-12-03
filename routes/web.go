package routes

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

type schedule struct {
	ID    string `json:"id"`
	Cron  string `json:"cron"`
	State string `json:"state"`
}

type filters struct {
	State string `json:"state"`
	Sort  string `json:"sort"`
	Page  int    `json:"page"`
}

func (f *filters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.State, rule.In("all", "active", "disabled")), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

// Each preview process owns its sample data. No Balda credentials or live jobs are used.
func previewSchedules() []schedule {
	items := []schedule{{"daily-summary", "0 9 * * *", "active"}, {"weekly-review", "30 8 * * 1", "disabled"}}
	for hour := 0; hour < 24; hour++ {
		items = append(items, schedule{fmt.Sprintf("hourly-check-%02d", hour), fmt.Sprintf("0 %d * * *", hour), "active"})
	}
	return items
}

func Web(router *routing.Router, _ *config.Config) {
	items := previewSchedules()
	router.Get("/", func(*web.Request) *web.Response {
		return inertia.Render("Overview", inertia.Props{"total": len(items)})
	})
	router.Get("/schedules", func(r *web.Request) *web.Response {
		f := filters{State: "all", Sort: "asc", Page: 1}
		if err := r.QueryInto(&f); err != nil {
			return web.Fail(err)
		}
		rows := make([]schedule, 0, len(items))
		for _, item := range items {
			if f.State == "all" || item.State == f.State {
				rows = append(rows, item)
			}
		}
		slices.SortFunc(rows, func(a, b schedule) int {
			if f.Sort == "desc" {
				return strings.Compare(b.ID, a.ID)
			}
			return strings.Compare(a.ID, b.ID)
		})
		page := pagination.Page{Number: f.Page, Size: 10, URL: &url.URL{Path: "/schedules"}}
		total := len(rows)
		start := page.Offset()
		if start >= total && f.Page != 1 {
			return web.Abort(http.StatusNotFound)
		}
		paged := pagination.New(rows[start:min(start+10, total)], total, page).Appends(url.Values{"state": {f.State}, "sort": {f.Sort}})
		return inertia.Render("Schedules", inertia.Props{"rows": paged.Items(), "filters": f, "total": total, "previous": paged.PreviousPageURL(), "next": paged.NextPageURL()})
	})
	router.Get("/schedules/{id}", func(r *web.Request) *web.Response {
		for _, item := range items {
			if item.ID == r.PathValue("id") {
				return inertia.Render("Schedule", inertia.Props{"schedule": item})
			}
		}
		return web.Abort(http.StatusNotFound)
	})
}
