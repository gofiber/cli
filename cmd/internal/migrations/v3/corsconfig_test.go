package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateCORSConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcors")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2/middleware/cors"
var _ = cors.New(cors.Config{
    AllowOrigins: "https://a.com,https://b.com",
    AllowMethods: "GET,POST",
    AllowHeaders: "Content-Type",
    ExposeHeaders: "Content-Length",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCORSConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "AllowOrigins:  []string{\"https://a.com\", \"https://b.com\"}")
	assert.Contains(t, content, "AllowMethods:  []string{\"GET\", \"POST\"}")
	assert.Contains(t, content, "AllowHeaders:  []string{\"Content-Type\"}")
	assert.Contains(t, content, `ExposeHeaders: []string{"Content-Length"}`)
	assert.Contains(t, buf.String(), "Migrating CORS middleware configs")
}

// v2 took a list as one string, split it at its commas and dropped the spaces, and an empty
// one was the default. v3 takes a slice: a literal is split now, strings.Join is its slice, a
// constant of Fiber is the slice of it, and another value is split when the app runs, with
// an empty one an empty slice, which v3 takes for the default; []string{""} is a list of one
// empty entry, which allows no header.
func Test_MigrateCORSConfig_Values(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"os"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
)

func register(app *fiber.App) {
	app.Use(cors.New(cors.Config{
		AllowOrigins:  "https://gofiber.io, https://gofiber.net",
		AllowMethods:  strings.Join([]string{fiber.MethodGet, fiber.MethodPost}, ","),
		AllowHeaders:  "",
		ExposeHeaders: "Content-Length",
	}))
	origins := os.Getenv("ORIGINS")
	app.Use(cors.New(cors.Config{
		AllowOrigins: origins,
		AllowHeaders: fiber.HeaderAuthorization,
	}))
	cfg := cors.ConfigDefault
	cfg.AllowOrigins = "*"
	cfg.ExposeHeaders = os.Getenv("EXPOSE")
	app.Use(cors.New(cfg))
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCORSConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `		AllowOrigins:  []string{"https://gofiber.io", "https://gofiber.net"},
		AllowMethods:  []string{fiber.MethodGet, fiber.MethodPost},
		AllowHeaders:  nil,
		ExposeHeaders: []string{"Content-Length"},
`)
	assert.Contains(t, content, "\t\tAllowOrigins: strings.FieldsFunc(origins, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }),\n")
	assert.Contains(t, content, "\t\tAllowHeaders: []string{fiber.HeaderAuthorization},\n")
	assert.Contains(t, content, "\tcfg.AllowOrigins = []string{\"*\"}\n")
	assert.Contains(t, content, "\tcfg.ExposeHeaders = strings.FieldsFunc(os.Getenv(\"EXPOSE\"), func(r rune) bool { return r == ',' || unicode.IsSpace(r) })\n")
	assert.Contains(t, content, "\t\"unicode\"\n")
	assert.Contains(t, buf.String(), "Migrating CORS middleware configs")

	require.NoError(t, v3.MigrateCORSConfig(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// A value the file declares as a slice is a list of v3 already.
func Test_MigrateCORSConfig_SliceValue(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	source := `package main

import (
	"strings"

	"github.com/gofiber/fiber/v3/middleware/cors"
)

func config(env string) cors.Config {
	origins := []string{"https://gofiber.io"}
	headers := strings.Split(env, ",")
	return cors.Config{AllowOrigins: origins, AllowHeaders: headers}
}
`
	file := writeTempFile(t, dir, source)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateCORSConfig(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, source, readFile(t, file))
	assert.Empty(t, buf.String())
}
