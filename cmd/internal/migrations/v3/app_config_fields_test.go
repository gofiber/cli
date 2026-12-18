package v3_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

// Config.ETag of v2 is the etag middleware of v3, registered on the app right after it is
// made; CompressedFileSuffix is the gzip entry of CompressedFileSuffixes.
func Test_MigrateAppConfigFields(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

var weak bool

func main() {
	app := fiber.New(fiber.Config{
		ETag:                 true,
		CompressedFileSuffix: ".gz",
		AppName:              "x",
	})
	other := fiber.New(fiber.Config{ETag: weak})
	off := fiber.New(fiber.Config{ETag: false})
	_, _, _ = app, other, off
}

func build() *fiber.App {
	return fiber.New(fiber.Config{ETag: true})
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateAppConfigFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/etag"
)

var weak bool

func main() {
	app := fiber.New(fiber.Config{
		CompressedFileSuffixes: map[string]string{"gzip": ".gz"},
		AppName:                "x",
	})
	app.Use(etag.New())
	other := fiber.New(fiber.Config{})
	if weak {
		other.Use(etag.New())
	}
	off := fiber.New(fiber.Config{})
	_, _, _ = app, other, off
}

func build() *fiber.App {
	// TODO: migrate ETag: true (register the etag middleware on the app: app.Use(etag.New()))
	return fiber.New(fiber.Config{})
}
`, readFile(t, file))
	assert.Equal(t, "Migrating removed app config fields\n", buf.String())

	// A second run leaves the file as it is.
	buf.Reset()
	require.NoError(t, v3.MigrateAppConfigFields(newCmd(&buf), dir, nil, nil))
	assert.Empty(t, buf.String())
}
