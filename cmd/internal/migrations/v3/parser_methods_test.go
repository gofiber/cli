package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateParserMethods(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mptest")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func handler(c fiber.Ctx) error {
    var v any
    c.BodyParser(&v)
    c.CookieParser(&v)
    c.ParamsParser(&v)
    c.QueryParser(&v)
    c.AllParams(&p)
    return nil
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateParserMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, ".Bind().Body(&v)")
	assert.Contains(t, content, ".Bind().Cookie(&v)")
	assert.Contains(t, content, ".Bind().URI(&v)")
	assert.Contains(t, content, ".Bind().Query(&v)")
	assert.Contains(t, content, ".Bind().URI(&p)")
	assert.Contains(t, buf.String(), "Migrating parser methods")
}

func Test_MigrateParserMethods_DoesNotRewriteParamsTagToURI(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mptagrewrite")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"

type params struct {
    ID string `+"`params:\"id\" json:\"id\"`"+`
}

func handler(c fiber.Ctx) error {
    var p params
    if err := c.ParamsParser(&p); err != nil {
        return err
    }
    return nil
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateParserMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, ".Bind().URI(&p)")
	assert.Contains(t, content, "`params:\"id\" json:\"id\"`")
	assert.NotContains(t, content, "`uri:\"id\" json:\"id\"`")
}

func Test_MigrateParserMethods_SkipNonFiber(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mptestskip")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
type ctx struct{}
func (ctx) BodyParser(any) {}
func (ctx) CookieParser(any) {}
func (ctx) ParamsParser(any) {}
func (ctx) QueryParser(any) {}
func handler(c ctx) {
    var v any
    c.BodyParser(&v)
    c.CookieParser(&v)
    c.ParamsParser(&v)
    c.QueryParser(&v)
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateParserMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "c.BodyParser(&v)")
	assert.Contains(t, content, "c.CookieParser(&v)")
	assert.Contains(t, content, "c.ParamsParser(&v)")
	assert.Contains(t, content, "c.QueryParser(&v)")
	assert.NotContains(t, buf.String(), "Migrating parser methods")
}

// AllParams of v2 returned the params of the route in a map, which v3 has no method for: the
// map is built from the names of the params of the route.
func Test_MigrateParserMethods_AllParamsMap(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func handler(c fiber.Ctx) error {
	all := c.AllParams()
	return c.JSON(all)
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateParserMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `	all := func() map[string]string {
		params := make(map[string]string, len(c.Route().Params))
		for _, name := range c.Route().Params {
			params[name] = c.Params(name)
		}
		return params
	}()
	return c.JSON(all)`)
	assert.Contains(t, buf.String(), "Migrating parser methods")

	require.NoError(t, v3.MigrateParserMethods(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}
