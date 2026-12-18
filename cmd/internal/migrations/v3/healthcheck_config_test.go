package v3_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateHealthcheckConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mhealth")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/healthcheck"
)
func main() {
    app := fiber.New()
    app.Use(healthcheck.New(healthcheck.Config{
        LivenessProbe: func(c fiber.Ctx) bool { return true },
        LivenessEndpoint: "/live",
        ReadinessProbe: func(c fiber.Ctx) bool { return true },
        ReadinessEndpoint: "/ready",
    }))
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateHealthcheckConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "app.Get(\"/live\", healthcheck.New(healthcheck.Config{")
	assert.Contains(t, content, "app.Get(\"/ready\", healthcheck.New(healthcheck.Config{")
	assert.NotContains(t, content, "app.Use(")
	assert.Equal(t, 2, strings.Count(content, "Probe: func(c fiber.Ctx) bool { return true }"))
	assert.NotContains(t, content, "LivenessProbe")
	assert.NotContains(t, content, "ReadinessProbe")
	assert.NotContains(t, content, "LivenessEndpoint")
	assert.NotContains(t, content, "ReadinessEndpoint")
	assert.Contains(t, buf.String(), "Migrating healthcheck middleware configs")
}

func Test_MigrateHealthcheckConfig_Default(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mhealthdef")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/healthcheck"
)
func main() {
    app := fiber.New()
    app.Use(healthcheck.New())
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateHealthcheckConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "app.Get(healthcheck.LivenessEndpoint, healthcheck.New())")
	assert.Contains(t, content, "app.Get(healthcheck.ReadinessEndpoint, healthcheck.New())")
	assert.NotContains(t, content, "app.Use(")
	assert.Contains(t, buf.String(), "Migrating healthcheck middleware configs")
}

func Test_MigrateHealthcheckConfig_LivenessOnly(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mhealthlive")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/healthcheck"
)
func main() {
    app := fiber.New()
    app.Use(healthcheck.New(healthcheck.Config{
        LivenessProbe: func(c fiber.Ctx) bool { return true },
        LivenessEndpoint: "/live",
    }))
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateHealthcheckConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "app.Get(\"/live\"")
	assert.Contains(t, content, "app.Get(healthcheck.ReadinessEndpoint, healthcheck.New(")
	assert.NotContains(t, content, "app.Use(")
	assert.NotContains(t, content, "LivenessProbe")
	assert.NotContains(t, content, "LivenessEndpoint")
	assert.Contains(t, buf.String(), "Migrating healthcheck middleware configs")
}

func Test_MigrateHealthcheckConfig_ReadinessOnly(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mhealthready")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/healthcheck"
)
func main() {
    app := fiber.New()
    app.Use(healthcheck.New(healthcheck.Config{
        ReadinessProbe: func(c fiber.Ctx) bool { return true },
        ReadinessEndpoint: "/ready",
    }))
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateHealthcheckConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "app.Get(healthcheck.LivenessEndpoint, healthcheck.New(")
	assert.Contains(t, content, "app.Get(\"/ready\"")
	assert.NotContains(t, content, "app.Use(")
	assert.NotContains(t, content, "ReadinessProbe")
	assert.NotContains(t, content, "ReadinessEndpoint")
	assert.Contains(t, buf.String(), "Migrating healthcheck middleware configs")
}

func Test_MigrateHealthcheckConfig_StandaloneConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mhealthcfg")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/healthcheck"
)
func check(a, b int) bool { return a > b }
var cfg = healthcheck.Config{
    LivenessProbe: func(c fiber.Ctx) bool {
        return true
    },
    ReadinessProbe: func(c fiber.Ctx) bool {
        return check(1, 2)
    },
    LivenessEndpoint: "/live",
    ReadinessEndpoint: "/ready",
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateHealthcheckConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "healthcheck.Config{")
	assert.Contains(t, content, "Probe: func(c fiber.Ctx) bool {")
	assert.NotContains(t, content, "ReadinessProbe")
	assert.NotContains(t, content, "LivenessEndpoint")
	assert.NotContains(t, content, "ReadinessEndpoint")
	assert.Contains(t, buf.String(), "Migrating healthcheck middleware configs")
}

func Test_MigrateHealthcheckConfig_WithComments(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mhealthc")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/healthcheck"
)
func main() {
    app := fiber.New()
    app.Use(healthcheck.New(healthcheck.Config{
        LivenessEndpoint: "/live", // live comment
        ReadinessEndpoint: "/ready", // ready comment
    }))
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateHealthcheckConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `app.Get("/live"`)
	assert.Contains(t, content, `app.Get("/ready"`)
	assert.NotContains(t, content, "live comment")
	assert.NotContains(t, content, "ready comment")
}

// Each app.Use of the healthcheck becomes its routes, and the code around it stays as it
// was: in v3 a healthcheck mounted with Use would answer every request with its probe.
func Test_MigrateHealthcheckConfig_ManyUses(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/healthcheck"
)

func main() {
	app := fiber.New()
	app.Use(healthcheck.New())
	app.Use(healthcheck.New(healthcheck.Config{
		LivenessProbe: func(c fiber.Ctx) bool {
			return true
		},
		LivenessEndpoint: "/live",
		ReadinessProbe: func(c fiber.Ctx) bool {
			return false
		},
		ReadinessEndpoint: "/ready",
	}))
	api := app.Group("/api")
	api.Use("/health", healthcheck.New())
	app.Use(cors.New())
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateHealthcheckConfig(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/healthcheck"
)

func main() {
	app := fiber.New()
	app.Get(healthcheck.LivenessEndpoint, healthcheck.New())
	app.Get(healthcheck.ReadinessEndpoint, healthcheck.New())
	app.Get("/live", healthcheck.New(healthcheck.Config{
		Probe: func(c fiber.Ctx) bool {
			return true
		},
	}))
	app.Get("/ready", healthcheck.New(healthcheck.Config{
		Probe: func(c fiber.Ctx) bool {
			return false
		},
	}))
	api := app.Group("/api")
	api.Get("/health"+healthcheck.LivenessEndpoint, healthcheck.New())
	api.Get("/health"+healthcheck.ReadinessEndpoint, healthcheck.New())
	app.Use(cors.New())
}
`, readFile(t, file))
	assert.Equal(t, "Migrating healthcheck middleware configs\n", buf.String())
}

// A config the migration cannot split into its two probes is left with a note, and the
// healthcheck is not left mounted on every path without one.
func Test_MigrateHealthcheckConfig_ConfigVariable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/healthcheck"
)

func setup(app *fiber.App, cfg healthcheck.Config) {
	app.Use(healthcheck.New(cfg))
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateHealthcheckConfig(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/healthcheck"
)

func setup(app *fiber.App, cfg healthcheck.Config) {
	// TODO: v3 serves one probe per route: this keeps the liveness probe of cfg; register the readiness probe with app.Get(healthcheck.ReadinessEndpoint, healthcheck.New(...))
	app.Get(healthcheck.LivenessEndpoint, healthcheck.New(cfg))
}
`, readFile(t, file))
}

// A middleware passed to the same Use runs in front of the probes as it did, and a config
// that is not a literal still leaves no healthcheck mounted on every path: it serves the
// liveness endpoint, with a note.
func Test_MigrateHealthcheckConfig_UseShapes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/basicauth"
	"github.com/gofiber/fiber/v3/middleware/healthcheck"
)

func setup(app *fiber.App, cfg healthcheck.Config) {
	app.Use(basicauth.New(), healthcheck.New())
	app.Use("/ops", healthcheck.New(cfg))
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateHealthcheckConfig(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/basicauth"
	"github.com/gofiber/fiber/v3/middleware/healthcheck"
)

func setup(app *fiber.App, cfg healthcheck.Config) {
	app.Use(basicauth.New())
	app.Get(healthcheck.LivenessEndpoint, healthcheck.New())
	app.Get(healthcheck.ReadinessEndpoint, healthcheck.New())
	// TODO: v3 serves one probe per route: this keeps the liveness probe of cfg; register the readiness probe with app.Get(healthcheck.ReadinessEndpoint, healthcheck.New(...))
	app.Get("/ops"+healthcheck.LivenessEndpoint, healthcheck.New(cfg))
}
`, readFile(t, file))
}
