package bootstrap

import (
	"github.com/baldaworks/backoffice-v2/resources"
	"github.com/baldaworks/backoffice-v2/routes"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
)

func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{Web: routes.Web, Health: "/up"},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{ErrorPage: "Error"})
		},
		Views: resources.Views,
	}
}
