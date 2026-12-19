package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateHandlerSignatures(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mhstest")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func handler(c *fiber.Ctx) error { return nil }
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateHandlerSignatures(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "*fiber.Ctx")
	assert.Contains(t, content, "fiber.Ctx")
	assert.Contains(t, buf.String(), "Migrating handler signatures")
}

// A file that imports Fiber under another name has its Ctx under that name: *f.Ctx is the
// pointer of v2 too. A local variable of that name is not the package.
func Test_MigrateHandlerSignatures_ImportName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package handlers

import (
	f "github.com/gofiber/fiber/v3"
)

type Controller struct {
	Handler func(*f.Ctx) error
	Hooks   []func(ctx *f.Ctx) error
}

func (ctl *Controller) List(ctx *f.Ctx) error { return nil }

func ErrorHandler(c *f.Ctx, err error) error { return nil }

var h f.Handler = func(c *f.Ctx) error { return c.Next() }

type holder struct{ Ctx *int }

func deref() int {
	f := holder{Ctx: new(int)}
	return *f.Ctx
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateHandlerSignatures(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\tHandler func(f.Ctx) error\n")
	assert.Contains(t, content, "\tHooks   []func(ctx f.Ctx) error\n")
	assert.Contains(t, content, "func (ctl *Controller) List(ctx f.Ctx) error")
	assert.Contains(t, content, "func ErrorHandler(c f.Ctx, err error) error")
	assert.Contains(t, content, "var h f.Handler = func(c f.Ctx) error { return c.Next() }")
	assert.Contains(t, content, "\treturn *f.Ctx\n")
	assert.Contains(t, buf.String(), "Migrating handler signatures")
}
