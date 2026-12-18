package bootstrap

import (
	"context"
	"hash/maphash"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/baldaworks/backoffice-v2/database/migrations"
	"github.com/baldaworks/backoffice-v2/resources"
	"github.com/baldaworks/backoffice-v2/routes"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/middleware"
	"go.laravel.com/vite"
	"go.laravel.com/web"
)

func Options() laravel.Options {
	return laravel.Options{
		Drivers:    []db.Driver{sqlite.Driver, postgres.Driver},
		Migrations: migrations.All,
		Configure: func(cfg *config.Config, _ *config.Env) {
			// Browser sessions contain Core access and refresh credentials.
			if cfg.Session.Driver == "database" {
				cfg.Session.Encrypt = true
			}
		},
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
			for index, handler := range m.Global {
				if _, ok := handler.(middleware.TrimStrings); !ok {
					continue
				}
				trim := middleware.TrimStrings{Except: []string{"new_password", "temporary_password", "api_key", "environment", "prompt_template", "body"}}
				m.Global[index] = web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
					if r.Method == http.MethodPost && (strings.HasPrefix(r.URL.Path, "/v2/mcp/connections") || r.URL.Path == "/v2/mcp/oauth/attempts") {
						// MCP arguments and binding values are passed verbatim.
						return next(r)
					}
					return trim.Handle(r, next)
				})
				break
			}
			m.Replace(middleware.EncryptCookies{Except: []string{routes.MCPOAuthCallbackCookie}})
			serializeSessions(&m.Web)
			m.Web.Append(inertia.Middleware{ErrorPage: "Error", EncryptHistory: true})
		},
		Views: resources.Views,
	}
}

// Wrap StartSession after cookie decryption so concurrent requests with the
// same session ID cannot overwrite each other's rotated Core credentials.
func serializeSessions(stack *web.Stack) {
	var locks [128]sync.Mutex
	seed := maphash.MakeSeed()
	for index, handler := range *stack {
		if _, ok := handler.(middleware.StartSession); !ok {
			continue
		}
		lockSession := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
			cookie, err := r.Cookie(config.From(r).Session.Cookie)
			if err == nil && cookie.Value != "" {
				lock := &locks[maphash.String(seed, cookie.Value)%uint64(len(locks))]
				lock.Lock()
				defer lock.Unlock()
			}
			return next(r)
		})
		*stack = slices.Insert(*stack, index, web.Middleware(lockSession))
		return
	}
}
