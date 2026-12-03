package bootstrap

import (
	"context"
	"github.com/baldaworks/backoffice-v2/resources"
	"github.com/baldaworks/backoffice-v2/routes"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/vite"
	"go.laravel.com/web"
)

func Options() laravel.Options {
	return laravel.Options{
		Services: func(_ *config.Env, app *laravel.App) any {
			assets := vite.From(app.Context(context.Background()))
			assets.BuildDir = "v2/build"
			return assets
		},
		Routes: laravel.Routes{Web: routes.Web, Health: "/up"},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Global.Append(web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
				if r.Method == "GET" && r.URL.Path == "/v2/" {
					return web.Redirect("/v2")
				}
				return next(r)
			}))
			m.Web.Append(inertia.Middleware{ErrorPage: "Error"})
		},
		Views: resources.Views,
	}
}
