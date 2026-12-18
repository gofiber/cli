package v3_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

// decoySource imports no package of Fiber, and has methods and fields named like those of
// Fiber: no migration may change it.
const decoySource = `package decoy

import "time"

type Ctx struct{}

func (c *Ctx) ParamsInt(key string, d ...int) (int, error)     { return 0, nil }
func (c *Ctx) QueryInt(key string, d ...int) int               { return 0 }
func (c *Ctx) QueryBool(key string, d ...bool) bool            { return false }
func (c *Ctx) QueryFloat(key string, d ...float64) float64     { return 0 }

type App struct{}

func (a *App) Static(prefix, root string) *App      { return a }
func (a *App) Mount(prefix string, b *App) *App     { return a }
func (a *App) Test(r any, ms ...int) (any, error)   { return nil, nil }

func Run(c *Ctx, app *App) (int, error) {
	n, err := c.ParamsInt("id")
	q := c.QueryInt("q", 1)
	_ = c.QueryBool("ok")
	_ = c.QueryFloat("f", 0.5)
	app.Static("/", "./public")
	app.Mount("/sub", &App{})
	_, _ = app.Test(nil, 1000)
	_ = time.Second
	return n + q, err
}
`

// Test_Migrations_LeaveOtherCode runs the migrations that match calls by their name on a
// file that imports no package of Fiber.
func Test_Migrations_LeaveOtherCode(t *testing.T) {
	t.Parallel()

	for name, migrate := range map[string]func(*cobra.Command, string, *semver.Version, *semver.Version) error{
		"GenericHelpers": v3.MigrateGenericHelpers,
		"StaticRoutes":   v3.MigrateStaticRoutes,
		"Mount":          v3.MigrateMount,
		"AppTestConfig":  v3.MigrateAppTestConfig,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			file := writeTempFile(t, dir, decoySource)

			var buf bytes.Buffer
			require.NoError(t, migrate(newCmd(&buf), dir, nil, nil))
			assert.Equal(t, decoySource, readFile(t, file))
			assert.Empty(t, buf.String())
		})
	}
}

// decoyConfigsSource uses packages of the app named like middlewares of Fiber, with configs of
// the same fields: no migration of a middleware's config may change them.
const decoyConfigsSource = `package use

import (
	"time"

	"example.com/app/cache"
	"example.com/app/csrf"
	"example.com/app/encryptcookie"
	"example.com/app/envvar"
	"example.com/app/keyauth"
	"example.com/app/limiter"
	"example.com/app/logger"
	"example.com/app/session"
	"example.com/app/timeout"
)

func Run() {
	_ = cache.New(cache.Config{
		Expiration:   2 * time.Hour,
		CacheControl: true,
		Store:        nil,
		Key:          nil,
	})
	_ = csrf.New(csrf.Config{
		KeyLookup:  "cookie:session_id",
		Expiration: 2 * time.Hour,
		SessionKey: "x",
		ContextKey: "requestid",
	})
	_ = envvar.New(envvar.Config{
		ExportVars:  map[string]string{"john": "doe"},
		ExcludeVars: map[string]string{"john": "doe"},
	})
	_ = keyauth.New(keyauth.Config{
		KeyLookup:  "cookie:session_id",
		AuthScheme: "x",
	})
	_ = limiter.New(limiter.Config{
		Duration: 2 * time.Hour,
		Store:    nil,
		Key:      nil,
	})
	_ = logger.New(logger.Config{
		Format: "${status} ${header:X-Id}\n",
	})
	store := session.New(session.Config{
		Expiration: 2 * time.Hour,
		KeyLookup:  "cookie:session_id",
	})
	_ = store
	_ = encryptcookie.New(encryptcookie.Config{
		Key:    "secret",
		Except: []string{"x"},
	})
	_ = timeout.New(nil, time.Second)
}
`

// Test_Migrations_LeaveOtherConfigs runs the migrations of the configs of middlewares on a
// file that uses packages of the app of the same names.
func Test_Migrations_LeaveOtherConfigs(t *testing.T) {
	t.Parallel()

	for name, migrate := range map[string]func(*cobra.Command, string, *semver.Version, *semver.Version) error{
		"CacheConfig":         v3.MigrateCacheConfig,
		"CSRFConfig":          v3.MigrateCSRFConfig,
		"EnvVarConfig":        v3.MigrateEnvVarConfig,
		"KeyAuthConfig":       v3.MigrateKeyAuthConfig,
		"LimiterConfig":       v3.MigrateLimiterConfig,
		"LoggerTags":          v3.MigrateLoggerTags,
		"LoggerConfig":        v3.MigrateLoggerConfig,
		"SessionConfig":       v3.MigrateSessionConfig,
		"SessionExtractor":    v3.MigrateSessionExtractor,
		"SessionStore":        v3.MigrateSessionStore,
		"EncryptcookieConfig": v3.MigrateEncryptcookieConfig,
		"TimeoutConfig":       v3.MigrateTimeoutConfig,
		"MiddlewareLocals":    v3.MigrateMiddlewareLocals,
		"DefaultNotes":        v3.MigrateDefaultNotes,
		"FaviconConfig":       v3.MigrateFaviconConfig,
		"ContribAPI":          v3.MigrateContribAPI,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			file := writeTempFile(t, dir, decoyConfigsSource)

			var buf bytes.Buffer
			require.NoError(t, migrate(newCmd(&buf), dir, nil, nil))
			assert.Equal(t, decoyConfigsSource, readFile(t, file))
			assert.Empty(t, buf.String())
		})
	}
}

// A file of a package that gets its app from a constructor names no Fiber, but another file
// of the package does: its calls are of the app of Fiber.
func Test_Migrations_FiberPackage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.go"), []byte(`package main

import "github.com/gofiber/fiber/v3"

func newApp() *fiber.App { return fiber.New() }
`), 0o600))
	main := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(main, []byte(`package main

func main() {
	app := newApp()
	app.Static("/", "./public")
	app.Mount("/sub", newApp())
	_, _ = app.Test(nil, 1000)
}
`), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateStaticRoutes(cmd, dir, nil, nil))
	require.NoError(t, v3.MigrateMount(cmd, dir, nil, nil))
	require.NoError(t, v3.MigrateAppTestConfig(cmd, dir, nil, nil))

	content := readFile(t, main)
	assert.Contains(t, content, `app.Get("/*", static.New("./public"))`)
	assert.Contains(t, content, `app.Use("/sub", newApp())`)
	assert.Contains(t, content, `app.Test(nil, fiber.TestConfig{`)
}
