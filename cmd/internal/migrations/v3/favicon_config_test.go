package v3_test

import (
	"bytes"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

// The FileSystem of the favicon config is an fs.FS in v3, where it was an http.FileSystem.
func Test_MigrateFaviconConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"embed"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/favicon"
)

//go:embed favicon.ico
var assets embed.FS

var custom http.FileSystem

func register(app *fiber.App) {
	app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: http.FS(assets)}))
	app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: http.Dir("./public")}))
	app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: custom}))
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateFaviconConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: assets}))`)
	assert.Contains(t, content, `app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: os.DirFS("./public")}))`)
	assert.Contains(t, content, "\t// TODO: v3 serves an fs.FS: migrate this http.FileSystem by hand\n\tapp.Use(favicon.New(favicon.Config{File: \"favicon.ico\", FileSystem: custom}))\n")
	assert.Contains(t, buf.String(), "Migrating favicon middleware configs")

	require.NoError(t, v3.MigrateFaviconConfig(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// The File of a favicon config that an http.FileSystem opened is a path of the fs.FS that
// takes its place: http.FS opened it without its leading slash, and http.Dir as the clean
// path from its root, where an fs.FS opens neither a path with a leading slash.
func Test_MigrateFaviconConfig_FilePath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"embed"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/favicon"
)

//go:embed favicon.ico
var assets embed.FS

func register(app *fiber.App, icon string) {
	app.Use(favicon.New(favicon.Config{File: "/favicon.ico", FileSystem: http.FS(assets)}))
	app.Use(favicon.New(favicon.Config{File: "/img/../favicon.ico", FileSystem: http.Dir("./public")}))
	app.Use(favicon.New(favicon.Config{File: "./favicon.ico", FileSystem: http.Dir("./public")}))
	app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: http.FS(assets)}))
	app.Use(favicon.New(favicon.Config{File: icon, FileSystem: http.FS(assets)}))
	app.Use(favicon.New(favicon.Config{File: icon, FileSystem: http.Dir("./public")}))
	app.Use(favicon.New(favicon.Config{File: "", FileSystem: http.FS(assets)}))
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateFaviconConfig(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"embed"
	"os"
	"path"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/favicon"
)

//go:embed favicon.ico
var assets embed.FS

func register(app *fiber.App, icon string) {
	app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: assets}))
	app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: os.DirFS("./public")}))
	app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: os.DirFS("./public")}))
	app.Use(favicon.New(favicon.Config{File: "favicon.ico", FileSystem: assets}))
	app.Use(favicon.New(favicon.Config{File: strings.TrimPrefix(icon, "/"), FileSystem: assets}))
	app.Use(favicon.New(favicon.Config{File: path.Clean("/" + icon)[1:], FileSystem: os.DirFS("./public")}))
	app.Use(favicon.New(favicon.Config{File: "", FileSystem: assets}))
}
`, readFile(t, file))
}

// A variable named path hides the package: the import gets a name of its own.
func Test_MigrateFaviconConfig_PathShadowed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/favicon"
)

const key = "path"

func register(app *fiber.App, path string) {
	app.Use(favicon.New(favicon.Config{File: path, FileSystem: http.Dir("./public")}))
}
`)

	require.NoError(t, v3.MigrateFaviconConfig(newCmd(&bytes.Buffer{}), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `File: pathpkg.Clean("/" + path)[1:]`)
	assert.Contains(t, content, "\tpathpkg \"path\"\n")
	_, err := parser.ParseFile(token.NewFileSet(), "", content, 0)
	require.NoError(t, err)
}

// An import of path that a variable hides gets a second import with a name of its own.
func Test_MigrateFaviconConfig_PathImportShadowed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"net/http"
	"path"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/favicon"
)

var root = path.Join("/", "public")

func register(app *fiber.App, path string) {
	app.Use(favicon.New(favicon.Config{File: path, FileSystem: http.Dir("./public")}))
}
`)

	require.NoError(t, v3.MigrateFaviconConfig(newCmd(&bytes.Buffer{}), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `File: pathpkg.Clean("/" + path)[1:]`)
	assert.Contains(t, content, "\tpathpkg \"path\"\n")
	assert.Contains(t, content, "var root = path.Join(\"/\", \"public\")\n")
}
