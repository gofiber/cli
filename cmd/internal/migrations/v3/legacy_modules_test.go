package v3_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v3 "github.com/gofiber/cli/cmd/internal/migrations/v3"
)

// The standalone modules of the v2 era that became middlewares of Fiber move to them, and the
// Filter of their configs becomes the Next of v3. The websocket module, which moved to contrib,
// is left to the migration of contrib.
func Test_MigrateLegacyModules(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mw := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/adaptor/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/helmet/v2"
	"github.com/gofiber/keyauth/v2"
	"github.com/gofiber/redirect/v2"
	"github.com/gofiber/rewrite/v2"
)

func skip(c fiber.Ctx) bool { return false }

func middlewares(app *fiber.App) {
	app.Use(helmet.New(helmet.Config{Filter: skip}))
	app.Use(keyauth.New(keyauth.Config{Filter: skip}))
	app.Use(redirect.New(redirect.Config{Filter: skip, Rules: map[string]string{"/old": "/new"}}))
	app.Use(rewrite.New(rewrite.Config{Filter: skip, Rules: map[string]string{"/old": "/new"}}))
	_ = adaptor.HTTPHandlerFunc
}
`)
	wsContent := `package main

import "github.com/gofiber/websocket/v2"

var cfg = websocket.Config{Filter: nil}
`
	ws := filepath.Join(dir, "ws.go")
	require.NoError(t, os.WriteFile(ws, []byte(wsContent), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLegacyModules(cmd, dir, nil, nil))

	content := readFile(t, mw)
	for _, name := range []string{"adaptor", "helmet", "keyauth", "redirect", "rewrite"} {
		assert.Contains(t, content, "\t\"github.com/gofiber/fiber/v3/middleware/"+name+"\"\n")
	}
	assert.NotContains(t, content, "Filter")
	assert.Contains(t, content, "helmet.Config{Next: skip}")
	assert.Contains(t, content, "keyauth.Config{Next: skip}")
	assert.Contains(t, content, "redirect.Config{Next: skip, Rules")
	assert.Contains(t, content, "rewrite.Config{Next: skip, Rules")
	assert.Equal(t, wsContent, readFile(t, ws))
	assert.Contains(t, buf.String(), "Migrating standalone modules")

	// a second run leaves the files as they are
	require.NoError(t, v3.MigrateLegacyModules(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, mw))
}

// A file that imports a middleware of Fiber and the standalone module of the same middleware
// keeps one import: the code of the module takes the name of the import of Fiber, so that the
// migrations of its configs find them all.
func Test_MigrateLegacyModules_ImportedTwice(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/keyauth"
	legacy "github.com/gofiber/keyauth/v2"
)

func register(app *fiber.App) {
	app.Use(keyauth.New(keyauth.Config{KeyLookup: "query:key"}))
	app.Use(legacy.New(legacy.Config{KeyLookup: "header:X-API-Key"}))
	_ = legacy.ErrMissingOrMalformedAPIKey
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateLegacyModules(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "legacy")
	assert.Equal(t, 1, strings.Count(content, `"github.com/gofiber/fiber/v3/middleware/keyauth"`))
	assert.Contains(t, content, `app.Use(keyauth.New(keyauth.Config{KeyLookup: "header:X-API-Key"}))`)
	assert.Contains(t, content, "_ = keyauth.ErrMissingOrMalformedAPIKey")
}
