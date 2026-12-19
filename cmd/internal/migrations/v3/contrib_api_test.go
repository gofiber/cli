package v3_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

// The i18n of contrib for v3 makes a translator, no middleware, and the zerolog of contrib
// skips a request by its Next, where v2 took the paths in SkipURIs.
func Test_MigrateContribAPI(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	fiberi18n "github.com/gofiber/contrib/v3/i18n"
	fiberzerolog "github.com/gofiber/contrib/v3/zerolog"
	"github.com/gofiber/fiber/v3"
)

func register(app *fiber.App) {
	app.Use(fiberi18n.New(&fiberi18n.Config{}))
	app.Use(fiberzerolog.New(fiberzerolog.Config{SkipURIs: []string{"/health"}}))
	app.Use(fiberzerolog.New(fiberzerolog.Config{
		Next:     func(c fiber.Ctx) bool { return false },
		SkipURIs: []string{"/health"},
	}))
	app.Get("/", func(c fiber.Ctx) error {
		msg, err := fiberi18n.Localize(c, "welcome")
		if err != nil {
			return err
		}
		return c.SendString(msg)
	})
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribAPI(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "// translator localizes messages, as the i18n middleware did in v2.\nvar translator *fiberi18n.I18n\n\nfunc register(app *fiber.App) {\n\ttranslator = fiberi18n.New(&fiberi18n.Config{})\n")
	assert.Contains(t, content, "\t\tmsg, err := translator.Localize(c, \"welcome\")\n")
	assert.NotContains(t, content, "TODO: the i18n")
	assert.Contains(t, content, "app.Use(fiberzerolog.New(fiberzerolog.Config{Next: func(c fiber.Ctx) bool { return slices.Contains([]string{\"/health\"}, c.Path()) }}))")
	assert.Contains(t, content, "\t\t// TODO: the zerolog of contrib for v3 has no SkipURIs: skip these paths in Next\n\t\tSkipURIs: []string{\"/health\"},\n")
	assert.Contains(t, buf.String(), "Migrating the APIs of contrib that v3 changed")

	require.NoError(t, v3.MigrateContribAPI(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// The sentry of contrib for v3 needs a sentry-go without Scope.SetExtra.
func Test_MigrateContribAPI_SentryExtra(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	fibersentry "github.com/gofiber/contrib/v3/sentry"
	"github.com/getsentry/sentry-go"
	"github.com/gofiber/fiber/v3"
)

func handler(c fiber.Ctx) error {
	if hub := fibersentry.GetHubFromContext(c); hub != nil {
		hub.WithScope(func(scope *sentry.Scope) {
			scope.SetExtra("path", c.Path())
		})
	}
	return nil
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateContribAPI(newCmd(&buf), dir, nil, nil))
	assert.Contains(t, readFile(t, file), "\t\t\t// TODO: sentry-go has no SetExtra: the value is a context of its own, which Sentry shows under Contexts, not Additional Data\n"+
		"\t\t\tscope.SetContext(\"path\", sentry.Context{\"value\": c.Path()})\n")
}

// The translator of a package replaces its i18n middleware: the config loses the Next it
// has no more, the middleware goes from a Use with other handlers, and the calls in the other
// files of the package become methods of the translator. Another package keeps its note.
func Test_MigrateContribAPI_I18nPackage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod": "module example\n\ngo 1.25\n",
		"app.go": `package main

import (
	fiberi18n "github.com/gofiber/contrib/v3/i18n"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/logger"
)

// New returns the app.
func New() *fiber.App {
	app := fiber.New()
	app.Use(logger.New(), fiberi18n.New(&fiberi18n.Config{
		Next:     func(c fiber.Ctx) bool { return false },
		RootPath: "./localize",
	}))
	app.Get("/", hello)
	return app
}
`,
		"handlers.go": `package main

import (
	fiberi18n "github.com/gofiber/contrib/v3/i18n"
	"github.com/gofiber/fiber/v3"
)

func hello(c fiber.Ctx) error {
	return c.SendString(fiberi18n.MustLocalize(c, "welcome"))
}
`,
		"other/other.go": `package other

import (
	fiberi18n "github.com/gofiber/contrib/v3/i18n"
	"github.com/gofiber/fiber/v3"
)

func Hello(c fiber.Ctx) error {
	return c.SendString(fiberi18n.MustLocalize(c, "welcome"))
}
`,
	})

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribAPI(cmd, dir, nil, nil))

	app := readFile(t, filepath.Join(dir, "app.go"))
	assert.Contains(t, app, `// translator localizes messages, as the i18n middleware did in v2.
var translator *fiberi18n.I18n

// New returns the app.
func New() *fiber.App {
	app := fiber.New()
	translator = fiberi18n.New(&fiberi18n.Config{
		// TODO: the translator of v3 has no Next: it localizes the messages of every request
		RootPath: "./localize",
	})
	app.Use(logger.New())
	app.Get("/", hello)
`)
	handlers := readFile(t, filepath.Join(dir, "handlers.go"))
	assert.Contains(t, handlers, "\treturn c.SendString(translator.MustLocalize(c, \"welcome\"))\n")
	other := readFile(t, filepath.Join(dir, "other", "other.go"))
	assert.Contains(t, other, "\t// TODO: the i18n of contrib for v3 is no middleware: New makes a translator, which Localize and MustLocalize are methods of\n\treturn c.SendString(fiberi18n.MustLocalize(c, \"welcome\"))\n")

	require.NoError(t, v3.MigrateContribAPI(cmd, dir, nil, nil))
	assert.Equal(t, app, readFile(t, filepath.Join(dir, "app.go")))
	assert.Equal(t, handlers, readFile(t, filepath.Join(dir, "handlers.go")))
	assert.Equal(t, other, readFile(t, filepath.Join(dir, "other", "other.go")))
}

// An i18n middleware that the migration cannot follow to a Use of its own keeps a note: v3's
// New makes a translator, no handler. A translator of v3, which the migration wrote or the code
// reads, gets none.
func Test_MigrateContribAPI_I18nOtherShapes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	fiberi18n "github.com/gofiber/contrib/v3/i18n"
	"github.com/gofiber/fiber/v3"
)

func I18n() fiber.Handler {
	return fiberi18n.New(&fiberi18n.Config{})
}

func setup(app *fiber.App) {
	mw := fiberi18n.New(&fiberi18n.Config{})
	app.Use(mw)
	app.Group("/api", fiberi18n.New(&fiberi18n.Config{}))
}

func v3style(c fiber.Ctx) error {
	t := fiberi18n.New(&fiberi18n.Config{})
	msg, err := t.Localize(c, "welcome")
	if err != nil {
		return err
	}
	return c.SendString(msg)
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribAPI(cmd, dir, nil, nil))

	content := readFile(t, file)
	note := "// TODO: the i18n of contrib for v3 is no middleware: New makes a translator, which Localize and MustLocalize are methods of\n"
	assert.Contains(t, content, "\t"+note+"\treturn fiberi18n.New(&fiberi18n.Config{})\n")
	assert.Contains(t, content, "\t"+note+"\tmw := fiberi18n.New(&fiberi18n.Config{})\n")
	assert.Contains(t, content, "\t"+note+"\tapp.Group(\"/api\", fiberi18n.New(&fiberi18n.Config{}))\n")
	assert.Contains(t, content, "\tt := fiberi18n.New(&fiberi18n.Config{})\n\tmsg, err := t.Localize(c, \"welcome\")\n")
	assert.Equal(t, 3, strings.Count(content, "TODO"))

	require.NoError(t, v3.MigrateContribAPI(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// The sentry of contrib for v3 brings a sentry-go without the extras of a scope to the whole
// module: each file of the module that sets them moves to contexts. A module without the
// sentry of contrib keeps its sentry-go, and its extras.
func Test_MigrateContribAPI_SentryModule(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	report := `package reports

import "github.com/getsentry/sentry-go"

func Report(scope *sentry.Scope, extras map[string]any) {
	scope.SetExtra("job", "nightly")
	scope.SetExtras(extras)
	scope.RemoveExtra("job")
}
`
	writeFiles(t, dir, map[string]string{
		"go.mod": "module example\n\ngo 1.25\n",
		"main.go": `package main

import (
	fibersentry "github.com/gofiber/contrib/v3/sentry"
	"github.com/gofiber/fiber/v3"
)

func main() {
	app := fiber.New()
	app.Use(fibersentry.New(fibersentry.Config{}))
}
`,
		"reports/reports.go": report,
		"tools/go.mod":       "module example/tools\n\ngo 1.25\n",
		"tools/report.go":    report,
	})

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribAPI(cmd, dir, nil, nil))

	content := readFile(t, filepath.Join(dir, "reports", "reports.go"))
	assert.Contains(t, content, `	// TODO: sentry-go has no SetExtra: the value is a context of its own, which Sentry shows under Contexts, not Additional Data
	scope.SetContext("job", sentry.Context{"value": "nightly"})
	// TODO: sentry-go has no SetExtra: the value is a context of its own, which Sentry shows under Contexts, not Additional Data
	for k, v := range extras {
		scope.SetContext(k, sentry.Context{"value": v})
	}
	scope.RemoveContext("job")
`)
	assert.Equal(t, report, readFile(t, filepath.Join(dir, "tools", "report.go")))

	require.NoError(t, v3.MigrateContribAPI(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, filepath.Join(dir, "reports", "reports.go")))
}
