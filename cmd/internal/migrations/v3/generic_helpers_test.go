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

func Test_MigrateGenericHelpers(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mghtest")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func handler(c fiber.Ctx) error {
    targetedUserID, err := c.ParamsInt("userID")
    targetedAge, err2 := c.QueryInt("age")
    _ = c.ParamsInt("id", 0)
    _ = c.QueryInt("level", 0)
    _ = c.QueryFloat("score", 0.5)
    _ = c.QueryBool("ok", true)
    _ = targetedUserID
    _ = targetedAge
    _ = err
    _ = err2
    return nil
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateGenericHelpers(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "targetedUserID, err := strconv.Atoi(c.Params(\"userID\"))")
	assert.Contains(t, content, "targetedAge, err2 := fiber.Query[int](c, \"age\"), error(nil)")
	assert.Contains(t, content, "fiber.Params[int](c, \"id\"")
	assert.Contains(t, content, "fiber.Query[int](c, \"level\"")
	assert.Contains(t, content, "fiber.Query[float64](c, \"score\"")
	assert.Contains(t, content, "fiber.Query[bool](c, \"ok\"")
	assert.Contains(t, buf.String(), "Migrating generic helpers")
}

// v2 returned an error for a parameter that is no integer and the code answered it, with a
// 400 for /users/abc. The call became fiber.Params[int](c, "id"), error(nil), which never
// fails: the handler went on with 0 and answered 200.
func Test_MigrateGenericHelpers_ParamsIntKeepsItsError(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v2"

func handler(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	if err != nil {
		return fiber.ErrBadRequest
	}
	if page, err := c.ParamsInt("page"); err != nil || page < 1 {
		return fiber.ErrBadRequest
	}
	other, _ := c.Status(200).ParamsInt("other")
	var a, b = c.ParamsInt("a")
	withDefault, err := c.ParamsInt("id", 7)
	_, _, _, _, _ = id, other, a, b, withDefault
	return err
}

func idOf(c *fiber.Ctx) (int, error) {
	return c.ParamsInt("id")
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateGenericHelpers(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `id, err := strconv.Atoi(c.Params("id"))`)
	assert.Contains(t, content, `if page, err := strconv.Atoi(c.Params("page")); err != nil || page < 1 {`)
	assert.Contains(t, content, `other, _ := strconv.Atoi(c.Status(200).Params("other"))`)
	assert.Contains(t, content, `var a, b = strconv.Atoi(c.Params("a"))`)
	assert.Contains(t, content, `return strconv.Atoi(c.Params("id"))`)
	assert.Contains(t, content, `withDefault, err := fiber.Params[int](c, "id", 7), error(nil)`, "a call with a default never returned an error")
	assert.Contains(t, content, `"strconv"`, "the import is added")
	assert.NotContains(t, content, ".ParamsInt(")
}

func Test_MigrateGenericHelpers_ParamsIntUsesTheNameOfStrconv(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	sc "strconv"

	"github.com/gofiber/fiber/v2"
)

var _ = sc.Itoa

func handler(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	_ = id
	return err
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateGenericHelpers(newCmd(&buf), dir, nil, nil))

	assert.Contains(t, readFile(t, file), `id, err := sc.Atoi(c.Params("id"))`)
}

func Test_MigrateGenericHelpers_ParamsIntIdempotent(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v2"

func handler(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	_ = id
	return err
}
`)

	var first bytes.Buffer
	require.NoError(t, v3.MigrateGenericHelpers(newCmd(&first), dir, nil, nil))
	migrated := readFile(t, file)
	assert.NotEmpty(t, first.String())

	var second bytes.Buffer
	require.NoError(t, v3.MigrateGenericHelpers(newCmd(&second), dir, nil, nil))
	assert.Equal(t, migrated, readFile(t, file))
	assert.Empty(t, second.String())
}

// The helpers of v3 are functions of Fiber, named by the name the file gives Fiber.
func Test_MigrateGenericHelpers_ImportName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package handlers

import f "github.com/gofiber/fiber/v3"

func handler(req f.Ctx) error {
	q := req.QueryInt("q", 1)
	ok := req.QueryBool("ok")
	n, err := req.ParamsInt("n", 2)
	_, _, _, _ = q, ok, n, err
	return nil
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateGenericHelpers(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `q := f.Query[int](req, "q", 1)`)
	assert.Contains(t, content, `ok := f.Query[bool](req, "ok")`)
	assert.Contains(t, content, `n, err := f.Params[int](req, "n", 2), error(nil)`)
	assert.NotContains(t, content, "fiber.")
	assert.Equal(t, 1, strings.Count(content, "github.com/gofiber/fiber/v3"), "a second import of Fiber")
}

// A variable that holds the Ctx under another name has the helpers of the Ctx too. A variable of
// the same name that holds something else, in another function, keeps its methods.
func Test_MigrateGenericHelpers_CtxAlias(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v2"

type query struct{}

func (query) QueryInt(string, ...int) int { return 0 }

func (query) ParamsInt(string) (int, error) { return 0, nil }

func handler(c *fiber.Ctx) error {
	ctx := c
	var again = ctx
	page := ctx.QueryInt("page", 1)
	score := again.QueryFloat("score")
	ok := ctx.QueryBool("ok")
	size := ctx.ParamsInt("size", 7)
	id, err := ctx.ParamsInt("id")
	func() { _ = ctx.QueryInt("inner") }()
	_, _, _, _, _ = page, score, ok, size, id
	return err
}

func other(q query) error {
	ctx := q
	_ = ctx.QueryInt("page")
	_, err := ctx.ParamsInt("id")
	return err
}

func shadowed(c *fiber.Ctx) error {
	ctx := c
	{
		ctx := query{}
		_ = ctx.QueryInt("page")
	}
	return ctx.Next()
}
`)

	require.NoError(t, v3.MigrateGenericHelpers(newCmd(&bytes.Buffer{}), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `	page := fiber.Query[int](ctx, "page", 1)
	score := fiber.Query[float64](again, "score")
	ok := fiber.Query[bool](ctx, "ok")
	size := fiber.Params[int](ctx, "size", 7)
	id, err := strconv.Atoi(ctx.Params("id"))
	func() { _ = fiber.Query[int](ctx, "inner") }()
`)
	assert.Contains(t, content, `	ctx := q
	_ = ctx.QueryInt("page")
	_, err := ctx.ParamsInt("id")
`)
	assert.Contains(t, content, `		ctx := query{}
		_ = ctx.QueryInt("page")
`)

	require.NoError(t, v3.MigrateGenericHelpers(newCmd(&bytes.Buffer{}), dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}
