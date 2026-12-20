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

// A config written on one line that loses ETag keeps the edits made inside the fields that
// stay, as the removal of ETag from a config nested in its ErrorHandler.
func Test_MigrateAppConfigFields_NestedInline(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	app := fiber.New(fiber.Config{ETag: false, ErrorHandler: func(c fiber.Ctx, err error) error {
		_ = fiber.New(fiber.Config{ETag: false, AppName: "inner"})
		return err
	}})
	_ = app
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateAppConfigFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		_ = fiber.New(fiber.Config{AppName: "inner"})
		return err
	}})
	_ = app
}
`, readFile(t, file))
}

// A config with fields that share lines keeps its lines when ETag leaves it.
func Test_MigrateAppConfigFields_SharedLines(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	a := fiber.New(fiber.Config{
		AppName: "a", ETag: false,
		ServerHeader: "a",
	})
	b := fiber.New(fiber.Config{
		AppName: "b",
		ETag: false, ServerHeader: "b",
	})
	_, _ = a, b
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateAppConfigFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	a := fiber.New(fiber.Config{
		AppName:      "a",
		ServerHeader: "a",
	})
	b := fiber.New(fiber.Config{
		AppName:      "b",
		ServerHeader: "b",
	})
	_, _ = a, b
}
`, readFile(t, file))
}

// v3 panics when two codings share a suffix: a gzip suffix that is the default of another
// coding gets a note.
func Test_MigrateAppConfigFields_SuffixOfAnotherCoding(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v2"

func main() {
	app := fiber.New(fiber.Config{CompressedFileSuffix: ".fiber.br"})
	cfg := fiber.Config{}
	cfg.CompressedFileSuffix = ".fiber.zst"
	_, _ = app, cfg
}
`)

	require.NoError(t, v3.MigrateAppConfigFields(newCmd(&bytes.Buffer{}), dir, nil, nil))

	note := "// TODO: v3 names the br files .fiber.br and the zstd files .fiber.zst by default and panics " +
		"when two codings share a suffix: set the suffixes of the other codings too"
	content := readFile(t, file)
	assert.Contains(t, content, "\t"+note+"\n\tapp := fiber.New(fiber.Config{CompressedFileSuffixes: map[string]string{\"gzip\": \".fiber.br\"}})\n")
	assert.Contains(t, content, "\t"+note+"\n\tcfg.CompressedFileSuffixes = map[string]string{\"gzip\": \".fiber.zst\"}\n")
}
