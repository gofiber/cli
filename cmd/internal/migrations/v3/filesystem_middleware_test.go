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

func Test_MigrateFilesystemMiddleware(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mfs")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/filesystem"
    "net/http"
)
func main() {
    _ = filesystem.New(filesystem.Config{
        Root: http.Dir("./assets"),
        Index: "index.html",
    })
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateFilesystemMiddleware(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `static.New("", static.Config{`)
	assert.Contains(t, content, "FS:         os.DirFS(\"./assets\")")
	assert.Contains(t, content, `IndexNames: []string{"index.html"}`)
	assert.Contains(t, buf.String(), "Migrating filesystem middleware")
}

func Test_MigrateFilesystemMiddleware_WithNotFoundFile(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mfs-notfound")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/filesystem"
    "net/http"
)
func main() {
    app.All("/*", filesystem.New(filesystem.Config{
        Root:         http.Dir("./dist"),
        NotFoundFile: "index.html",
        Index:        "index.html",
    }))
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateFilesystemMiddleware(cmd, dir, nil, nil))

	content := readFile(t, file)
	// Check that NotFoundFile is commented out
	assert.Contains(t, content, "// NotFoundFile: \"index.html\"")
	// Check that TODO comment is added
	assert.Contains(t, content, "// TODO: Migrate to NotFoundHandler (fiber.Handler) - NotFoundFile is deprecated")
	// Check that static migration happened
	assert.Contains(t, content, `static.New("", static.Config{`)
	assert.Contains(t, content, `FS: os.DirFS("./dist")`)
	assert.Contains(t, content, `IndexNames: []string{"index.html"}`)
}

func Test_MigrateFilesystemMiddleware_NotFoundFileIdempotent(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mfs-idempotent")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/filesystem"
    "net/http"
)
func main() {
    app.All("/*", filesystem.New(filesystem.Config{
        Root:         http.Dir("./dist"),
        NotFoundFile: "index.html",
        Index:        "index.html",
    }))
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)

	// First migration
	require.NoError(t, v3.MigrateFilesystemMiddleware(cmd, dir, nil, nil))
	firstContent := readFile(t, file)

	// Second migration - should be idempotent
	buf.Reset()
	require.NoError(t, v3.MigrateFilesystemMiddleware(cmd, dir, nil, nil))
	secondContent := readFile(t, file)

	// Content should be exactly the same after second migration
	assert.Equal(t, firstContent, secondContent, "Migration should be idempotent")

	// Verify the TODO comment is only present once
	assert.Equal(t, 1, strings.Count(secondContent, "TODO: Migrate to NotFoundHandler"))
	// Verify the NotFoundFile comment is only present once
	assert.Equal(t, 1, strings.Count(secondContent, "// NotFoundFile:"))
}

// Test_MigrateFilesystemMiddleware_WithHTTPFS tests migration of http.FS() usage.
// Bug fix: http.FS(embedFS) should produce FS: embedFS, not FS: os.DirFS(http.FS(embedFS))
// See: https://github.com/gofiber/cli/issues/267
func Test_MigrateFilesystemMiddleware_WithHTTPFS(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mfs-httpfs")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main

import (
	"embed"
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
)

//go:embed static/*
var embedFS embed.FS

func main() {
	app := fiber.New()
	app.Use("/static", filesystem.New(filesystem.Config{
		Root:   http.FS(embedFS),
		MaxAge: 24 * 60 * 60,
	}))
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateFilesystemMiddleware(cmd, dir, nil, nil))

	content := readFile(t, file)
	// Should use embedFS directly, not wrap with os.DirFS
	assert.Contains(t, content, "FS:     embedFS")
	assert.NotContains(t, content, "os.DirFS(http.FS(embedFS))")
	assert.NotContains(t, content, "os.DirFS(embedFS)")
	// Check static middleware migration happened
	assert.Contains(t, content, `static.New("", static.Config{`)
	assert.Contains(t, buf.String(), "Migrating filesystem middleware")
}

// Test_MigrateFilesystemMiddleware_WithStaticPackageConflict tests migration when
// the user has their own package named "static".
// Bug fix: Should alias the middleware import to avoid conflict.
// See: https://github.com/gofiber/cli/issues/267
func Test_MigrateFilesystemMiddleware_WithStaticPackageConflict(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mfs-conflict")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main

import (
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
	"myproject/internal/web/static"
)

func main() {
	app := fiber.New()
	app.Use("/static", filesystem.New(filesystem.Config{
		Root:   http.FS(static.Static),
		MaxAge: 24 * 60 * 60,
	}))
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateFilesystemMiddleware(cmd, dir, nil, nil))

	content := readFile(t, file)
	// Should use staticmw alias for the middleware to avoid conflict
	assert.Contains(t, content, `staticmw "github.com/gofiber/fiber/v3/middleware/static"`)
	assert.Contains(t, content, `staticmw.New("", staticmw.Config{`)
	// User's static import should remain unchanged
	assert.Contains(t, content, `"myproject/internal/web/static"`)
	// Should use static.Static directly (from user's package)
	assert.Contains(t, content, "FS:     static.Static")
	assert.Contains(t, buf.String(), "Migrating filesystem middleware")
}

// Test_MigrateFilesystemMiddleware_WithAliasedStaticImport tests migration when
// the user has already aliased their static package import.
func Test_MigrateFilesystemMiddleware_WithAliasedStaticImport(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mfs-aliased")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main

import (
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
	webstatic "myproject/internal/web/static"
)

func main() {
	app := fiber.New()
	app.Use("/static", filesystem.New(filesystem.Config{
		Root:   http.FS(webstatic.Assets),
		MaxAge: 24 * 60 * 60,
	}))
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateFilesystemMiddleware(cmd, dir, nil, nil))

	content := readFile(t, file)
	// When user's import is already aliased, we can use "static" for middleware
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/middleware/static"`)
	assert.Contains(t, content, `static.New("", static.Config{`)
	// User's aliased import should remain
	assert.Contains(t, content, `webstatic "myproject/internal/web/static"`)
	// Should use webstatic.Assets directly
	assert.Contains(t, content, "FS:     webstatic.Assets")
}

// Test_MigrateFilesystemMiddleware_FiberStaticNotConflict ensures that Fiber's own
// static middleware is not incorrectly flagged as a conflict.
func Test_MigrateFilesystemMiddleware_FiberStaticNotConflict(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mfs-fiber-static")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	// Code that already has Fiber's static middleware (v3) imported
	// Should not incorrectly alias the import
	file := writeTempFile(t, dir, `package main

import (
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
)

func main() {
	app := fiber.New()
	app.Use("/static", filesystem.New(filesystem.Config{
		Root:   http.Dir("./public"),
		MaxAge: 24 * 60 * 60,
	}))
	app.Listen(":3000")
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateFilesystemMiddleware(cmd, dir, nil, nil))

	content := readFile(t, file)

	// Should NOT have aliased import - no conflict with user packages
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/middleware/static"`)
	assert.NotContains(t, content, `staticmw "github.com/gofiber/fiber/v3/middleware/static"`)

	// Should use unaliased static.New and static.Config
	assert.Contains(t, content, `static.New("", static.Config{`)
}

// Test_MigrateFilesystemMiddleware_IssueExample tests the exact scenario from issue #267.
// This is the complete example combining both bugs: http.FS() with a package named static.
// See: https://github.com/gofiber/cli/issues/267
func Test_MigrateFilesystemMiddleware_IssueExample(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mfs-issue267")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	// This is the exact v2 code from issue #267
	file := writeTempFile(t, dir, `package main

import (
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
	"myproject/internal/web/static"
)

func main() {
	app := fiber.New()
	app.Use("/static", filesystem.New(filesystem.Config{
		Root:   http.FS(static.Static),
		MaxAge: 24 * 60 * 60,
	}))
	app.Listen(":3000")
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateFilesystemMiddleware(cmd, dir, nil, nil))

	content := readFile(t, file)

	// Bug #1 fixed: http.FS(static.Static) should become FS: static.Static (not os.DirFS(...))
	assert.Contains(t, content, "FS:     static.Static")
	assert.NotContains(t, content, "os.DirFS(http.FS(static.Static))")
	assert.NotContains(t, content, "os.DirFS(static.Static)")

	// Bug #2 fixed: middleware import should be aliased to avoid conflict
	assert.Contains(t, content, `staticmw "github.com/gofiber/fiber/v3/middleware/static"`)
	assert.Contains(t, content, `staticmw.New("", staticmw.Config{`)

	// User's import should remain unchanged
	assert.Contains(t, content, `"myproject/internal/web/static"`)
}

// The migration changes the configs of the filesystem middleware only: a struct of the app
// with a field named Index or Root is no config of it.
func Test_MigrateFilesystemMiddleware_OtherStructs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	source := `package search

type Query struct {
	Index string
	Root  string
}

var q = Query{
	Index: "logs",
	Root:  "/data",
}
`
	file := writeTempFile(t, dir, source)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateFilesystemMiddleware(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, source, readFile(t, file))
	assert.Empty(t, buf.String())
}

// The PathPrefix of v2, the directory inside Root, is the root that static.New takes with an
// FS. filesystem.SendFile is the SendFile of the Ctx with an FS.
func Test_MigrateFilesystemMiddleware_PathPrefixAndSendFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"embed"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
)

//go:embed static
var embedDirStatic embed.FS

var custom http.FileSystem

func register(app *fiber.App) {
	app.Use("/static", filesystem.New(filesystem.Config{
		Root:       http.FS(embedDirStatic),
		PathPrefix: "static",
		Browse:     true,
	}))
	app.Use("/custom", filesystem.New(filesystem.Config{
		Root: custom,
	}))
	app.Get("/file", func(c fiber.Ctx) error {
		return filesystem.SendFile(c, http.Dir("./assets"), "index.html")
	})
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateFilesystemMiddleware(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `	app.Use("/static", static.New("static", static.Config{
		FS:     embedDirStatic,
		Browse: true,
	}))`)
	assert.Contains(t, content, `	app.Use("/custom", static.New("", static.Config{
		// TODO: v3 serves an fs.FS: migrate this http.FileSystem by hand
		Root: custom,
	}))`)
	assert.Contains(t, content, `		return c.SendFile("index.html", fiber.SendFile{FS: os.DirFS("./assets")})`)
	assert.NotContains(t, content, "filesystem")
	assert.Contains(t, buf.String(), "Migrating filesystem middleware")
}

// A PathPrefix moves to the root of static.New only from a config that New takes as it is
// written; the PathPrefix of a config kept in a variable stays where it is, with a note, as
// v3 has no such field: dropping it would serve the whole file system.
func Test_MigrateFilesystemMiddleware_PathPrefixInVariable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"embed"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
)

//go:embed dist
var assets embed.FS

func register(app *fiber.App) {
	cfg := filesystem.Config{
		Root:       http.FS(assets),
		PathPrefix: "dist",
	}
	app.Use("/", filesystem.New(cfg))
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateFilesystemMiddleware(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `	cfg := static.Config{
		FS:         assets,
		PathPrefix: "dist",
	}`)
	assert.Contains(t, content, "\t// TODO: v3 takes the PathPrefix of the file system as the root of static.New\n\tapp.Use(\"/\", static.New(\"\", cfg))\n")
}

// http.Dir("") served the working directory, but os.DirFS("") fails on every open: an empty
// root is ".", and a root known only at run time is "." when it is empty, evaluated once.
func Test_MigrateFilesystemMiddleware_EmptyDirRoot(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
)

func register(app *fiber.App, root string) {
	app.Use("/cwd", filesystem.New(filesystem.Config{Root: http.Dir("")}))
	app.Use("/root", filesystem.New(filesystem.Config{Root: http.Dir(root)}))
	app.Get("/file", func(c fiber.Ctx) error {
		return filesystem.SendFile(c, http.Dir(""), "index.html")
	})
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateFilesystemMiddleware(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `app.Use("/cwd", static.New("", static.Config{FS: os.DirFS(".")}))`)
	assert.Contains(t, content, `app.Use("/root", static.New("", static.Config{FS: os.DirFS(cmp.Or(root, "."))}))`)
	assert.Contains(t, content, `return c.SendFile("index.html", fiber.SendFile{FS: os.DirFS(".")})`)
	assert.Contains(t, content, "\t\"cmp\"\n")
}
