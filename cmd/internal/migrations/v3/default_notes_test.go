package v3_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

// A middleware whose config of v2 left a default that v3 changed gets a note: a config that
// sets the field keeps what it set, and a config the migration cannot see into is left alone.
func Test_MigrateDefaultNotes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cache"
	"github.com/gofiber/fiber/v3/middleware/csrf"
	"github.com/gofiber/fiber/v3/middleware/logger"
	"github.com/gofiber/fiber/v3/middleware/requestid"
	"github.com/gofiber/fiber/v3/middleware/session"
)

var store = session.NewStore()

var longStore = session.NewStore(session.Config{IdleTimeout: 24 * time.Hour})

func setup(app *fiber.App, cfg cache.Config) {
	app.Use(logger.New())
	app.Use(logger.New(logger.Config{Format: "${status}\n"}))
	app.Use(requestid.New())
	app.Use(csrf.New(csrf.Config{CookieName: "csrf"}))
	app.Use(cache.New(cache.Config{Expiration: time.Minute}))
	app.Use(cache.New(cfg))
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateDefaultNotes(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\n// TODO: v3 ends a session after 30 minutes without a request, where v2 kept it for 24 hours: set IdleTimeout to keep it longer\nvar store = session.NewStore()\n")
	assert.Contains(t, content, "\n\nvar longStore = session.NewStore(")
	assert.Contains(t, content, "\t// TODO: v3 logs \"[${time}] ${ip} ${status} - ${latency} ${method} ${path} ${error}\" by default, where v2 logged \"${time} | ${status} | ${latency} | ${ip} | ${method} | ${path} | ${error}\": set Format to keep it\n\tapp.Use(logger.New())\n\tapp.Use(logger.New(logger.Config{")
	assert.Contains(t, content, "\t// TODO: v3 makes a request ID with utils.SecureToken by default, where v2 made a UUID: set Generator to keep UUIDs\n\tapp.Use(requestid.New())\n")
	assert.Contains(t, content, "\t// TODO: v3 ends a CSRF token after 30 minutes without a request, where v2 kept it for 1 hour: set IdleTimeout to keep it longer\n\tapp.Use(csrf.New(")
	assert.Contains(t, content, "\t// TODO: v3 keys the cache by the path, the query and the Accept headers by default, where v2 keyed it by the path alone\n"+
		"\t// TODO: v3 sends a Cache-Control header with a cached response by default, where v2 sent none: set DisableCacheControl to keep it out\n"+
		"\tapp.Use(cache.New(cache.Config{Expiration: time.Minute}))\n\tapp.Use(cache.New(cfg))\n")
	assert.NotContains(t, content, "caches a response for 5 minutes")
	assert.Contains(t, buf.String(), "Noting the defaults that v3 changed")

	// a second run leaves the file as it is
	buf.Reset()
	require.NoError(t, v3.MigrateDefaultNotes(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
	assert.Empty(t, buf.String())
}

// A cache whose config sets neither the expiration nor the key gets both notes.
func Test_MigrateDefaultNotes_CacheBoth(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cache"
)

func setup(app *fiber.App) {
	app.Use(cache.New())
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateDefaultNotes(newCmd(&buf), dir, nil, nil))
	assert.Contains(t, readFile(t, file), "\t// TODO: v3 caches a response for 5 minutes by default, where v2 cached it for 1 minute: set Expiration to keep 1 minute\n"+
		"\t// TODO: v3 keys the cache by the path, the query and the Accept headers by default, where v2 keyed it by the path alone\n"+
		"\t// TODO: v3 sends a Cache-Control header with a cached response by default, where v2 sent none: set DisableCacheControl to keep it out\n"+
		"\tapp.Use(cache.New())\n")
}

// v2 exported every environment variable unless the config excluded it; v3 exports only
// the variables of ExportVars.
func Test_MigrateDefaultNotes_EnvVar(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/envvar"
)

func setup(app *fiber.App) {
	app.Use("/env", envvar.New())
	app.Use("/vars", envvar.New(envvar.Config{ExportVars: map[string]string{"PORT": ""}}))
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateDefaultNotes(newCmd(&buf), dir, nil, nil))
	assert.Contains(t, readFile(t, file), "\t// TODO: v3 exports only the variables of ExportVars, where v2 exported every variable: set ExportVars to keep them\n"+
		"\tapp.Use(\"/env\", envvar.New())\n"+
		"\tapp.Use(\"/vars\", envvar.New(")
}

// v3 binds an encrypted cookie to its name, so the cookies that v2 encrypted do not decrypt.
func Test_MigrateDefaultNotes_EncryptCookie(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/encryptcookie"
)

func setup(app *fiber.App, key string) {
	app.Use(encryptcookie.New(encryptcookie.Config{Key: key}))
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateDefaultNotes(newCmd(&buf), dir, nil, nil))
	assert.Contains(t, readFile(t, file), "\t// TODO: v3 binds an encrypted cookie to its name: the cookies that v2 encrypted do not decrypt\n"+
		"\tapp.Use(encryptcookie.New(encryptcookie.Config{Key: key}))\n")
}
