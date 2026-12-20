package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateBasicauthAuthorizer(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mbauthorizer")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/basicauth"
)
var _ = basicauth.New(basicauth.Config{
    Authorizer: func(u, p string) bool { return true },
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateBasicauthAuthorizer(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `Authorizer: func(u, p string, _ fiber.Ctx) bool`)
	assert.Contains(t, buf.String(), "Migrating basicauth authorizer")
}

// An Authorizer given as a function name is wrapped, one already migrated is left alone, so
// a second run changes nothing, and an Authorizer of the project's own type stays.
func Test_MigrateBasicauthAuthorizer_Shapes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3/middleware/basicauth"
)

type opts struct{ Authorizer func(string, string) bool }

func check(user, pass string) bool { return user == pass }

var (
	_ = opts{Authorizer: func(u, p string) bool { return true }}
	_ = basicauth.New(basicauth.Config{Authorizer: check})
	_ = basicauth.New(basicauth.Config{Authorizer: func(u, p string) bool { return u == p }})
)
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateBasicauthAuthorizer(newCmd(&buf), dir, nil, nil))

	want := `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/basicauth"
)

type opts struct{ Authorizer func(string, string) bool }

func check(user, pass string) bool { return user == pass }

var (
	_ = opts{Authorizer: func(u, p string) bool { return true }}
	_ = basicauth.New(basicauth.Config{Authorizer: func(user, pass string, _ fiber.Ctx) bool { return check(user, pass) }})
	_ = basicauth.New(basicauth.Config{Authorizer: func(u, p string, _ fiber.Ctx) bool { return u == p }})
)
`
	assert.Equal(t, want, readFile(t, file))

	buf.Reset()
	require.NoError(t, v3.MigrateBasicauthAuthorizer(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, want, readFile(t, file))
	assert.Empty(t, buf.String())
}

// An Authorizer that is not a function of the file is evaluated once, when the config is
// made, as v2 did: a method value of a call is made once, and a variable assigned anew
// later does not change the Authorizer.
func Test_MigrateBasicauthAuthorizer_EvaluatedOnce(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3/middleware/basicauth"

type checker struct{}

func (checker) Check(user, pass string) bool { return user == pass }

func newChecker() checker { return checker{} }

var authorize = func(user, pass string) bool { return false }

var (
	_ = basicauth.New(basicauth.Config{Authorizer: newChecker().Check})
	_ = basicauth.New(basicauth.Config{Authorizer: authorize})
	_ = basicauth.New(basicauth.Config{Authorizer: nil})
)
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateBasicauthAuthorizer(newCmd(&buf), dir, nil, nil))

	// A nil Authorizer stays nil, so that the middleware checks the Users, as v2 did.
	content := readFile(t, file)
	assert.Contains(t, content, `basicauth.Config{Authorizer: func(authorize func(string, string) bool) func(string, string, fiber.Ctx) bool {
		if authorize == nil {
			return nil
		}
		return func(user, pass string, _ fiber.Ctx) bool { return authorize(user, pass) }
	}(newChecker().Check)})`)
	assert.Contains(t, content, `basicauth.Config{Authorizer: func(authorize2 func(string, string) bool) func(string, string, fiber.Ctx) bool {
		if authorize2 == nil {
			return nil
		}
		return func(user, pass string, _ fiber.Ctx) bool { return authorize2(user, pass) }
	}(authorize)})`)
	assert.Contains(t, content, `basicauth.Config{Authorizer: nil}`)
}
