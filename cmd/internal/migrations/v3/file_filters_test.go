package v3_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal"
	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

// The include and exclude filters say which files a migration changes, not which it reads:
// a step that learns what the project holds reads the files left out too. The tests of
// this file set the filters, which every step reads, so they do not run in parallel.

// A file of a package of Fiber is known by a sibling that imports Fiber, left out or not.
func Test_FileFilters_FiberPackages(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"bootstrap.go": `package main

import "github.com/gofiber/fiber/v3"

func newApp() *fiber.App { return fiber.New() }
`,
		"routes.go": `package main

func routes() {
	app := newApp()
	app.Mount("/api", newApp())
	app.Static("/", "./public")
	_, _ = newApp().Test(nil, 500)
}
`,
		"server/server.go": `package server

import "github.com/gofiber/fiber/v3"

func New() *fiber.App { return fiber.New() }
`,
		"tests/api_test.go": `package tests

import (
	"net/http/httptest"
	"testing"

	"example.com/app/server"
)

func TestAPI(t *testing.T) {
	app := server.New()
	_, _ = app.Test(httptest.NewRequest("GET", "/", nil), 500)
}
`,
	})
	// filepath.Match takes the separator of the system, as the relative paths have it
	internal.SetFileFilters([]string{"routes.go", filepath.Join("tests", "*")}, nil)
	defer internal.SetFileFilters(nil, nil)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateMount(newCmd(&buf), dir, nil, nil))
	require.NoError(t, v3.MigrateStaticRoutes(newCmd(&buf), dir, nil, nil))
	require.NoError(t, v3.MigrateAppTestConfig(newCmd(&buf), dir, nil, nil))

	cfg := "fiber.TestConfig{Timeout: time.Duration(500) * time.Millisecond, FailOnTimeout: true}"
	content := readFile(t, filepath.Join(dir, "routes.go"))
	assert.Contains(t, content, `app.Use("/api", newApp())`)
	assert.Contains(t, content, `app.Get("/*", static.New("./public"))`)
	assert.Contains(t, content, `newApp().Test(nil, `+cfg+`)`)
	assert.Contains(t, readFile(t, filepath.Join(dir, "tests", "api_test.go")), `app.Test(httptest.NewRequest("GET", "/", nil), `+cfg+`)`)
}

// The middlewares the project uses are known by the files that register them, left out
// or not.
func Test_FileFilters_MiddlewareLocals(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"main.go": `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/requestid"
)

func main() {
	app := fiber.New()
	app.Use(requestid.New())
}
`,
		"handlers.go": `package main

import "github.com/gofiber/fiber/v3"

func handler(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"rid": c.Locals("requestid")})
}
`,
	})
	internal.SetFileFilters([]string{"handlers.go"}, nil)
	defer internal.SetFileFilters(nil, nil)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateMiddlewareLocals(newCmd(&buf), dir, nil, nil))

	assert.Contains(t, readFile(t, filepath.Join(dir, "handlers.go")), `fiber.Map{"rid": requestid.FromContext(c)}`)
}

// A format of the logger is known by its tags in a project that imports the logger in a
// file left out.
func Test_FileFilters_LoggerTags(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"main.go": `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/logger"
)

func main() {
	app := fiber.New()
	app.Use(logger.New(logger.Config{Format: logFormat}))
}
`,
		"format.go": `package main

const logFormat = "${status} ${header:Accept}\n"
`,
	})
	internal.SetFileFilters([]string{"format.go"}, nil)
	defer internal.SetFileFilters(nil, nil)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateLoggerTags(newCmd(&buf), dir, nil, nil))

	assert.NotContains(t, readFile(t, filepath.Join(dir, "format.go")), "${header:")
}

// The listener settings of a config move to a Listen only in a file the migration changes:
// its first walk keeps to the files that the filters select, so a Listen in a file left out
// is not taken, and Prefork gets a note rather than leaving the config for a Listen that
// does not change.
func Test_FileFilters_ListenerFields(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"main.go": `package main

func main() {
	app := newApp()
	_ = app.Listen(":3000")
}
`,
		"config.go": `package main

import "github.com/gofiber/fiber/v3"

func newApp() *fiber.App {
	return fiber.New(fiber.Config{Prefork: true})
}
`,
	})
	internal.SetFileFilters([]string{"config.go"}, nil)
	defer internal.SetFileFilters(nil, nil)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	assert.Contains(t, readFile(t, filepath.Join(dir, "config.go")),
		"\t// TODO: migrate Prefork: true (EnablePrefork: true in the fiber.ListenConfig of this app's Listen)\n\treturn fiber.New(fiber.Config{})\n")
	assert.NotContains(t, readFile(t, filepath.Join(dir, "main.go")), "ListenConfig")
}

// The members of the types of the app are known by every file of their package, left out or
// not: a field Logger declared in a file left out still rules out the method Logger, and the
// logger gets its adapter.
func Test_FileFilters_LoggerMembers(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"types.go": `package main

import stdlog "log"

type myLogger struct {
	*stdlog.Logger
}
`,
		"main.go": `package main

import (
	"context"
	stdlog "log"

	"github.com/gofiber/fiber/v3/log"
)

func (l *myLogger) WithContext(ctx context.Context) log.CommonLogger { return nil }

func setup() {
	log.SetLogger(&myLogger{stdlog.Default()})
}
`,
	})
	internal.SetFileFilters([]string{"main.go"}, nil)
	defer internal.SetFileFilters(nil, nil)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateLoggerGenerics(newCmd(&buf), dir, nil, nil))

	content := readFile(t, filepath.Join(dir, "main.go"))
	assert.Contains(t, content, "type myLoggerV3 struct{ *myLogger }")
	assert.NotContains(t, content, "func (l *myLogger) Logger() any")
}
