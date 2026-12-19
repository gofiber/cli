package v3_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateSessionStore(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "msessionstore")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/session"
)

var (
    store        = session.New()
    sessionStore = session.New(session.Config{})
)

func main() {
    app := fiber.New()
    custom := session.New()
    anotherStore := session.New(session.Config{})
    if temp := session.New(); temp != nil {
        _ = temp
    }
    _ = store
    _ = sessionStore
    _ = custom
    _ = anotherStore
    app.Use(session.New())
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateSessionStore(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Regexp(t, `store\s*=\s*session.NewStore\(\)`, content)
	assert.Regexp(t, `sessionStore\s*=\s*session.NewStore\(session.Config\{\}\)`, content)
	assert.Contains(t, content, "custom := session.NewStore()")
	assert.Contains(t, content, "anotherStore := session.NewStore(session.Config{})")
	assert.Contains(t, content, "temp := session.NewStore()")
	assert.Contains(t, content, "app.Use(session.New())")
	assert.Contains(t, buf.String(), "Migrating session store")
}

// The Store of v3 takes a context in Delete and Reset, and the Session of v3 calls SetExpiry
// SetIdleTimeout. A handler passes the context of its request, which carries the deadline a
// timeout middleware set; other code passes context.Background().
func Test_MigrateSessionStore_ContextArgs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
)

var store = session.New()

func register(app *fiber.App) {
	app.Get("/", func(c fiber.Ctx) error {
		sess, err := store.Get(c)
		if err != nil {
			return err
		}
		sess.SetExpiry(time.Hour)
		return store.Delete(c.Query("id"))
	})
}

func resetAll(s *session.Store) error {
	return s.Reset()
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateSessionStore(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "var store = session.NewStore()")
	assert.Contains(t, content, "\t\tsess.SetIdleTimeout(time.Hour)\n")
	assert.Contains(t, content, "\t\treturn store.Delete(c.Context(), c.Query(\"id\"))\n")
	assert.Contains(t, content, "\treturn s.Reset(context.Background())\n")
	assert.Contains(t, content, "\t\"context\"\n")
	assert.Contains(t, buf.String(), "Migrating session store")

	require.NoError(t, v3.MigrateSessionStore(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// The context of the request that Delete and Reset get is the Context of v3: a migration run
// again with --force must not take it for the Context of v2, the *fasthttp.RequestCtx.
func Test_MigrateSessionStore_ContextArgsStayOnRerun(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
)

var store = session.New()

func register(app *fiber.App) {
	app.Get("/", func(c fiber.Ctx) error {
		return store.Delete(c.Query("id"))
	})
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContextMethods(cmd, dir, nil, nil))
	require.NoError(t, v3.MigrateSessionStore(cmd, dir, nil, nil))
	migrated := readFile(t, file)
	assert.Contains(t, migrated, "\t\treturn store.Delete(c.Context(), c.Query(\"id\"))\n")

	require.NoError(t, v3.MigrateContextMethods(cmd, dir, nil, nil))
	require.NoError(t, v3.MigrateSessionStore(cmd, dir, nil, nil))
	assert.Equal(t, migrated, readFile(t, file))
}

// A store that another file of the package declares is a store too: Delete and Reset get the
// context of the request, and the sessions of its Get are released.
func Test_MigrateSessionStore_StoreOfAnotherFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "store.go"), []byte(`package main

import "github.com/gofiber/fiber/v3/middleware/session"

var store = session.New()
`), 0o600))
	handlers := filepath.Join(dir, "handlers.go")
	require.NoError(t, os.WriteFile(handlers, []byte(`package main

import "github.com/gofiber/fiber/v3"

func logout(c fiber.Ctx) error {
	sess, err := store.Get(c)
	if err != nil {
		return err
	}
	_ = sess
	return store.Delete(c.Query("id"))
}

func resetAll() error {
	return store.Reset()
}
`), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateSessionStore(cmd, dir, nil, nil))
	require.NoError(t, v3.MigrateSessionRelease(cmd, dir, nil, nil))

	assert.Contains(t, readFile(t, filepath.Join(dir, "store.go")), "var store = session.NewStore()")
	content := readFile(t, handlers)
	assert.Contains(t, content, "\treturn store.Delete(c.Context(), c.Query(\"id\"))\n")
	assert.Contains(t, content, "\treturn store.Reset(context.Background())\n")
	assert.Contains(t, content, "\tdefer sess.Release() // Important: Manual cleanup required\n")
}

// The stores of an external test package, in the directory of the package it tests, are
// not the package's: a store of the package's own type keeps its calls as they are.
func Test_MigrateSessionStore_StoreOfTestPackage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"app_test.go": `package app_test

import "github.com/gofiber/fiber/v3/middleware/session"

var store = session.New()
`,
		"stores.go": `package app

import "github.com/gofiber/fiber/v3"

type memStore struct{}

func (memStore) Get(fiber.Ctx) (string, error) { return "", nil }
func (memStore) Delete(string) error           { return nil }
func (memStore) Reset() error                  { return nil }

var store = memStore{}
`,
		"handlers.go": `package app

import "github.com/gofiber/fiber/v3"

func logout(c fiber.Ctx) error {
	sess, err := store.Get(c)
	if err != nil {
		return err
	}
	_ = sess
	if err := store.Reset(); err != nil {
		return err
	}
	return store.Delete(c.Query("id"))
}
`,
	})
	want := readFile(t, filepath.Join(dir, "handlers.go"))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateSessionStore(cmd, dir, nil, nil))
	require.NoError(t, v3.MigrateSessionRelease(cmd, dir, nil, nil))

	assert.Equal(t, want, readFile(t, filepath.Join(dir, "handlers.go")))
}
