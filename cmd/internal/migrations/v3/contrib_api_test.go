package v3_test

import (
	"bytes"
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
	assert.Contains(t, content, "\t// TODO: the i18n of contrib for v3 is no middleware: New makes a translator, which Localize and MustLocalize are methods of\n\tapp.Use(fiberi18n.New(")
	assert.Contains(t, content, "\t\t// TODO: the i18n of contrib for v3 is no middleware: New makes a translator, which Localize and MustLocalize are methods of\n\t\tmsg, err := fiberi18n.Localize(c, \"welcome\")\n")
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
	assert.Contains(t, readFile(t, file), "\t\t\t// TODO: the sentry of contrib for v3 needs sentry-go v0.46 or later, which has no Scope.SetExtra: use SetAttributes\n"+
		"\t\t\tscope.SetExtra(\"path\", c.Path())\n")
}
