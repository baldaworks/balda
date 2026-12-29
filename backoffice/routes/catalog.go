package routes

import (
	"net/url"
	"strconv"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

type catalogFilters struct {
	Lifecycle string `json:"lifecycle"`
	Search    string `json:"q"`
	Sort      string `json:"sort"`
	Page      int    `json:"page"`
}

func (f *catalogFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Lifecycle, rule.In("active", "deleted", "all")),
		rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

func (f catalogFilters) query() url.Values {
	query := url.Values{}
	if f.Lifecycle != "active" {
		query.Set("lifecycle", f.Lifecycle)
	}
	if f.Search != "" {
		query.Set("q", f.Search)
	}
	if f.Sort == "desc" {
		query.Set("sort", f.Sort)
	}
	return query
}

func catalogQuery(r *web.Request) (catalogFilters, error) {
	f := catalogFilters{Lifecycle: "active", Sort: "asc", Page: 1}
	err := r.QueryInto(&f)
	return f, err
}

func (f catalogFilters) pageQuery() url.Values {
	query := f.query()
	if f.Page > 1 {
		query.Set("page", strconv.Itoa(f.Page))
	}
	return query
}

func (f catalogFilters) location(path string) string {
	return (&url.URL{Path: path, RawQuery: f.pageQuery().Encode()}).String()
}
