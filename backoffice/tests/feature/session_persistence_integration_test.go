//go:build integration

package feature

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/backoffice/bootstrap"
	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/vite"
)

// Reuse only the cookie jar, APP_KEY and database across application instances.
func TestSessionPersistence(t *testing.T) {
	dsn := "sqlite://" + filepath.Join(t.TempDir(), "backoffice.sqlite")
	if testURL := os.Getenv("BACKOFFICE_TEST_DATABASE_URL"); testURL != "" {
		dsn = testURL // The PostgreSQL task supplies a fresh, disposable database.
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	credentials := func(access string, expiry time.Time) *coreapi.SessionCredentials {
		return &coreapi.SessionCredentials{
			AccessToken: access, RefreshToken: "test-refresh-secret", CsrfToken: "test-csrf-secret",
			Assurance: "password", AccessExpiresAt: expiry, RefreshExpiresAt: time.Now().Add(time.Hour),
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/core/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		coreJSON(t, w, credentials("test-access-secret", time.Now().Add(time.Second)))
	})
	mux.HandleFunc("POST /api/core/v1/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		var input coreapi.RefreshRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.RefreshToken != "test-refresh-secret" || input.CsrfToken != "test-csrf-secret" {
			t.Error("lost refresh credentials")
			w.WriteHeader(401)
			return
		}
		coreJSON(t, w, credentials("renewed-access", time.Now().Add(time.Hour)))
	})
	mux.HandleFunc("POST /api/core/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	fallback := http.NewServeMux()
	registerOverview(t, fallback)
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer renewed-access" {
			t.Error("expected refreshed access token")
			w.WriteHeader(401)
			return
		}
		fallback.ServeHTTP(w, r)
	}))
	serveCore(t, mux)
	const origin = "https://test.example"
	env := map[string]string{
		"APP_ENV": "testing", "APP_URL": origin, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString(key[:]),
		"SESSION_DRIVER": "database", "SESSION_PATH": "/", "DATABASE_URL": dsn, "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync",
	}
	redisURL := os.Getenv("BACKOFFICE_TEST_REDIS_URL")
	if redisURL != "" {
		env["CACHE_STORE"] = "redis"
		env["CACHE_PREFIX"] = "backoffice_cache_"
		env["REDIS_URL"] = redisURL
		env["REDIS_CACHE_DB"] = "1"
	}
	options := bootstrap.Options()
	options.Env = config.NewEnv(env)
	start := func() *laravel.App {
		t.Helper()
		app, err := laravel.New(options)
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	jar, _ := cookiejar.New(nil)
	request := func(app *laravel.App, method, path, body string) *http.Response {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, origin+path, strings.NewReader(body))
		version, _ := vite.From(app.Context(t.Context())).ManifestHash()
		req.Header.Set("X-Inertia-Version", version)
		req.Header.Set("X-Inertia", "true")
		req.Header.Set("Content-Type", "application/json")
		for _, cookie := range jar.Cookies(req.URL) {
			req.AddCookie(cookie)
			if cookie.Name == "XSRF-TOKEN" {
				token, _ := url.QueryUnescape(cookie.Value)
				req.Header.Set("X-XSRF-TOKEN", token)
			}
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		resp := w.Result()
		jar.SetCookies(req.URL, resp.Cookies())
		if resp.StatusCode >= 400 {
			t.Fatalf("%s %s: %d", method, path, resp.StatusCode)
		}
		return resp
	}
	app := start()
	// Only the first boot starts with an empty database. Restarts must
	// reopen the existing sessions without repairing the schema.
	ctx := app.Context(t.Context())
	migrator := db.Migrator{DB: db.From(ctx), Migrations: options.Migrations}
	if _, err := migrator.Migrate(ctx); err != nil {
		_ = app.Close()
		t.Fatal(err)
	}
	request(app, "GET", "/login", "")
	login := request(app, "POST", "/login", `{"username":"tester","password":"example"}`)
	if login.Header.Get("Location") != "/" {
		t.Fatalf("login: %d %s", login.StatusCode, login.Header.Get("Location"))
	}
	if redisURL != "" {
		if err := cache.Put(ctx, "restart", "stored", time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	var payload string
	if err := db.From(ctx).QueryRowContext(ctx, "SELECT payload FROM sessions").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if payload == "" || !config.From(ctx).Session.Encrypt || strings.Contains(payload, "test-refresh-secret") || strings.Contains(payload, "test-access-secret") {
		t.Fatal("expected encrypted session payload")
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = start()
	if redisURL != "" {
		value, ok, err := cache.Get[string](app.Context(t.Context()), "restart")
		if err != nil || !ok || value != "stored" {
			t.Fatalf("cache read after restart: found=%v, err=%v", ok, err)
		}
	}
	if res := request(app, "GET", "/", ""); res.StatusCode != 200 {
		t.Fatalf("lost login after restart: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	u, _ := url.Parse(origin + "/")
	prior := jar.Cookies(u)
	request(app, "POST", "/logout", "{}")
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = start()
	defer app.Close()
	jar, _ = cookiejar.New(nil)
	jar.SetCookies(u, prior)
	if res := request(app, "GET", "/", ""); res.Header.Get("Location") != "/login" {
		t.Fatal("old cookie still valid after logout and restart")
	}
}
