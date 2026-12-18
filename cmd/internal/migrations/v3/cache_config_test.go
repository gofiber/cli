package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateCacheConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcacheconfig")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/cache"
)

var cfg struct {
    EnableCache         bool
    DisableCacheHeaders bool
}

var _ = cache.New(cache.Config{
    CacheControl: true,
})

var _ = cache.New(cache.Config{
    CacheControl: false,
})

var _ = cache.New(cache.Config{
    CacheControl: cfg.EnableCache,
})

var _ = cache.New(cache.Config{
    CacheControl: !cfg.DisableCacheHeaders,
})

var _ = cache.New(cache.Config{
    CacheControl: true, // with comment
})

var _ = cache.New(cache.Config{ CacheControl: !cfg.DisableCacheHeaders }) // no comma

var _ = cache.New(cache.Config{
    CacheControl: cfg.EnableCache /* block comment */,
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCacheConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "DisableCacheControl: false,")
	assert.Contains(t, content, "DisableCacheControl: true,")
	assert.Contains(t, content, "DisableCacheControl: !(cfg.EnableCache),")
	assert.Contains(t, content, "DisableCacheControl: cfg.DisableCacheHeaders,")
	assert.Contains(t, content, "DisableCacheControl: false, // with comment")
	assert.Contains(t, content, "DisableCacheControl: cfg.DisableCacheHeaders}) // no comma")
	assert.Contains(t, content, "DisableCacheControl: !(cfg.EnableCache), /* block comment */")
	assert.Contains(t, buf.String(), "Migrating cache middleware configs")
}

func Test_MigrateCacheConfig_Idempotent(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcacheconfigidem")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/cache"
)

var _ = cache.New(cache.Config{
    CacheControl: true,
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCacheConfig(cmd, dir, nil, nil))
	first := readFile(t, file)

	require.NoError(t, v3.MigrateCacheConfig(cmd, dir, nil, nil))
	second := readFile(t, file)

	assert.Equal(t, first, second)
}

// A config with a function literal in it is a config too: the regular expression of the
// migration found only a config without nested braces.
func Test_MigrateCacheConfig_NestedConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cache"
)

func register(app *fiber.App, store fiber.Storage) {
	app.Use(cache.New(cache.Config{
		Next: func(c fiber.Ctx) bool {
			return c.Query("noCache") == "true"
		},
		Expiration:   30 * time.Minute,
		CacheControl: true,
		Store:        store,
		Key: func(c fiber.Ctx) string {
			return c.Path()
		},
	}))
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCacheConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t\tDisableCacheControl: false,\n")
	assert.Contains(t, content, "\t\tStorage:             store,\n")
	assert.Contains(t, content, "\t\tKeyGenerator: func(c fiber.Ctx) string {\n")
	assert.NotContains(t, content, "CacheControl: true")
}
