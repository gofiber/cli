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

func Test_MigrateRedirectMethods(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mrtest")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func handler(c fiber.Ctx) error {
    c.Redirect("/foo")
    c.Redirect("/bar", fiber.StatusPermanentRedirect)
    c.RedirectBack()
    c.RedirectBack("/fallback", 301)
    c.RedirectToRoute("home")
    c.RedirectToRoute("home-redirect", nil, 301)
    c.RedirectToRoute("dashboard", fiber.Map{}, 308)
    return nil
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateRedirectMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "c.Redirect().To(\"/foo\")")
	assert.Contains(t, content, "c.Redirect().Status(fiber.StatusPermanentRedirect).To(\"/bar\")")
	assert.Contains(t, content, "c.Redirect().Back()")
	assert.Contains(t, content, "c.Redirect().Status(301).Back(\"/fallback\")")
	assert.Contains(t, content, "c.Redirect().Route(\"home\")")
	assert.Contains(t, content, "c.Redirect().Status(301).Route(\"home-redirect\")")
	assert.Contains(t, content, "c.Redirect().Status(308).Route(\"dashboard\", fiber.RedirectConfig{Params: fiber.Map{}})")
	assert.Contains(t, buf.String(), "Migrating redirect methods")
}

func Test_MigrateRedirectMethodsTwice(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mrtest")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func handler(c fiber.Ctx) error {
    c.Redirect("/foo", 302)
    return nil
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateRedirectMethods(cmd, dir, nil, nil))

	cmd = newCmd(&buf)
	require.NoError(t, v3.MigrateRedirectMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Equal(t, 1, strings.Count(content, "c.Redirect().Status(302).To(\"/foo\")"))
}

// v3 redirects with 303 See Other where v2 redirected with 302 Found, so a redirect without
// a status gets a note. RedirectToRoute took the params of the route in a map, and the query
// in its "queries" key; v3 takes both in a RedirectConfig.
func Test_MigrateRedirectMethods_RouteConfigAndStatus(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func handler(c fiber.Ctx) error {
	params := fiber.Map{"id": 1}
	_ = c.RedirectToRoute("user", fiber.Map{"id": 1, "queries": map[string]string{"tab": "info"}}, 301)
	_ = c.RedirectToRoute("user", params)
	if err := c.RedirectBack("/"); err != nil {
		return err
	}
	return c.Redirect("/login")
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateRedirectMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t_ = c.Redirect().Status(301).Route(\"user\", fiber.RedirectConfig{Params: fiber.Map{\"id\": 1}, Queries: map[string]string{\"tab\": \"info\"}})\n")
	assert.Contains(t, content, "\t// TODO: v3 takes the query of a route from RedirectConfig.Queries, where v2 took it from the \"queries\" key of the map\n"+
		"\t// TODO: v3 redirects with 303 See Other by default, where v2 used 302 Found\n"+
		"\t_ = c.Redirect().Route(\"user\", fiber.RedirectConfig{Params: params})\n")
	assert.Contains(t, content, "\t// TODO: v3 redirects with 303 See Other by default, where v2 used 302 Found\n\tif err := c.Redirect().Back(\"/\"); err != nil {\n")
	assert.Contains(t, content, "\t// TODO: v3 redirects with 303 See Other by default, where v2 used 302 Found\n\treturn c.Redirect().To(\"/login\")\n")

	// a second run leaves the file as it is
	require.NoError(t, v3.MigrateRedirectMethods(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// A file that imports Fiber under another name has its Ctx, and its RedirectConfig, under that
// name.
func Test_MigrateRedirectMethods_ImportName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import f "github.com/gofiber/fiber/v3"

func handler(ctx f.Ctx) error {
	_ = ctx.RedirectToRoute("user", f.Map{"id": 1}, f.StatusMovedPermanently)
	return ctx.Redirect("/login", f.StatusFound)
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateRedirectMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `_ = ctx.Redirect().Status(f.StatusMovedPermanently).Route("user", f.RedirectConfig{Params: f.Map{"id": 1}})`)
	assert.Contains(t, content, `return ctx.Redirect().Status(f.StatusFound).To("/login")`)
	assert.NotContains(t, content, "fiber.")
	assert.Equal(t, 1, strings.Count(content, "github.com/gofiber/fiber/v3"))
}

// The status of v2 was the last argument whatever it was; a variable goes to Status too.
func Test_MigrateRedirectMethods_StatusVariable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func handler(c fiber.Ctx, code int) error {
	_ = c.RedirectBack("/", code)
	return c.RedirectToRoute("user", fiber.Map{}, code)
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateRedirectMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t_ = c.Redirect().Status(code).Back(\"/\")\n")
	assert.Contains(t, content, "\treturn c.Redirect().Status(code).Route(\"user\", fiber.RedirectConfig{Params: fiber.Map{}})\n")
}

// The second argument of RedirectToRoute is the Map of params in v2, whatever its name
// reads like, and the third the status.
func Test_MigrateRedirectMethods_RouteArgsByPosition(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v2"

type routes struct{ StatusMap fiber.Map }

func handler(c *fiber.Ctx, cfg routes) error {
	_ = c.RedirectToRoute("user", cfg.StatusMap)
	return c.RedirectToRoute("home", nil, fiber.StatusMovedPermanently)
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateRedirectMethods(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t_ = c.Redirect().Route(\"user\", fiber.RedirectConfig{Params: cfg.StatusMap})\n")
	assert.Contains(t, content, "\treturn c.Redirect().Status(fiber.StatusMovedPermanently).Route(\"home\")\n")
}
