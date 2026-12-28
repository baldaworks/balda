package bootstrap

import (
	"hash/maphash"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/baldaworks/balda/backoffice/database/migrations"
	"github.com/baldaworks/balda/backoffice/resources"
	"github.com/baldaworks/balda/backoffice/routes"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/middleware"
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
		Routes: laravel.Routes{Web: routes.Web, Health: "/up"},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			for index, handler := range m.Global {
				if _, ok := handler.(middleware.TrimStrings); !ok {
					continue
				}
				trim := middleware.TrimStrings{Except: []string{"new_password", "temporary_password", "api_key", "private_key", "environment", "prompt_template", "body", "provider_id"}}
				m.Global[index] = web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
					if r.Method == http.MethodPost && (strings.HasPrefix(r.URL.Path, "/mcp/connections") || r.URL.Path == "/mcp/oauth/attempts") {
						// MCP arguments and binding values are passed verbatim.
						return next(r)
					}
					return trim.Handle(r, next)
				})
				break
			}
			// Only the literal empty provider ID selects automatic execution.
			m.Replace(middleware.ConvertEmptyStrings{Except: []string{"provider_id"}})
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
