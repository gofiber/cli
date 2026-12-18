package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateLimiterConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mlimiter")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/limiter"
    "time"
)
var _ = limiter.New(limiter.Config{
    Duration: time.Minute,
    Store: nil,
    Key: func(c fiber.Ctx) string { return "a" },
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLimiterConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "Expiration:")
	assert.Contains(t, content, "Storage:")
	assert.Contains(t, content, "KeyGenerator:")
	assert.Contains(t, buf.String(), "Migrating limiter middleware configs")
}

// A config with a function literal before the fields is found too: the regular expression of
// the migration ended the config at the first inner brace.
func Test_MigrateLimiterConfig_NestedConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
)

func register(app *fiber.App, store fiber.Storage) {
	app.Use(limiter.New(limiter.Config{
		Next: func(c fiber.Ctx) bool {
			return c.IP() == "127.0.0.1"
		},
		Max:      20,
		Duration: 30 * time.Second,
		Store:    store,
		Key: func(c fiber.Ctx) string {
			return c.Get("x-forwarded-for")
		},
	}))
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateLimiterConfig(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t\tExpiration: 30 * time.Second,\n")
	assert.Contains(t, content, "\t\tStorage:    store,\n")
	assert.Contains(t, content, "\t\tKeyGenerator: func(c fiber.Ctx) string {\n")
	assert.NotContains(t, content, "Duration:")
}
