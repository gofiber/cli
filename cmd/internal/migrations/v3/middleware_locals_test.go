package v3_test

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateMiddlewareLocals(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mlocals")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func handler(c fiber.Ctx) error {
    id := c.Locals("requestid").(string)
    csrfToken, ok := c.Locals("csrf").(string)
    token := c.Locals("token").(string)
    _ = id
    _ = csrfToken
    _ = token
    _ = ok
    return nil
}`)
	writeMiddlewareSetup(t, dir)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `id := requestid.FromContext(c)`)
	// v2's ok said whether the middleware had set the value; FromContext returns "" then.
	assert.Contains(t, content, `csrfToken, ok := csrf.TokenFromContext(c), csrf.TokenFromContext(c) != ""`)
	assert.Contains(t, content, `token := keyauth.TokenFromContext(c)`)
	assert.Contains(t, buf.String(), "Migrating middleware locals")
}

func Test_MigrateMiddlewareLocals_Idempotent(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mlocals-idem")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func handler(c fiber.Ctx) error {
    csrfToken, ok := c.Locals("csrf").(string)
    _ = csrfToken
    _ = ok
    return nil
}`)
	writeMiddlewareSetup(t, dir)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	contentAfterFirstRun := readFile(t, file)
	assert.Contains(t, contentAfterFirstRun, `csrfToken, ok := csrf.TokenFromContext(c), csrf.TokenFromContext(c) != ""`)
	assert.Contains(t, buf.String(), "Migrating middleware locals")

	buf.Reset()
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	contentAfterSecondRun := readFile(t, file)
	assert.Equal(t, contentAfterFirstRun, contentAfterSecondRun)
	assert.Empty(t, buf.String())
}

func Test_MigrateMiddlewareLocals_ContextKey(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mctxkey")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/keyauth"
    "github.com/gofiber/fiber/v2/middleware/csrf"
    "github.com/gofiber/fiber/v2/middleware/session"
)

func main() {
    _ = keyauth.New(keyauth.Config{ContextKey: "token"})
    _ = csrf.New(csrf.Config{ContextKey: "csrf"})
    _ = session.New(session.Config{ContextKey: "session"})
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "ContextKey")
}

func Test_MigrateMiddlewareLocals_ContextKeyWithComment(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mctxkeyc")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/keyauth"
)

func main() {
    _ = keyauth.New(keyauth.Config{ContextKey: "token", // key comment
    })
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "ContextKey")
	assert.NotContains(t, content, "key comment")
}

func Test_MigrateMiddlewareLocals_CustomContextKey(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcustomctx")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/csrf"
)

var _ = csrf.New(csrf.Config{ContextKey: "token"})

func handler(c fiber.Ctx) error {
    token := c.Locals("token").(string)
    _ = token
    return nil
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `token := csrf.TokenFromContext(c)`)
	assert.NotContains(t, content, "ContextKey")
}

func Test_MigrateMiddlewareLocals_ContextKeyFormatting(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mctxfmt")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import ka "github.com/gofiber/fiber/v2/middleware/keyauth"
func main() {
    _ = ka.New(ka.Config{
        Next:        nil,
        ContextKey:  "token",
        SuccessHandler: nil,
    })
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "ContextKey")
	assert.Contains(t, content, "Next:           nil,\n\t\tSuccessHandler: nil")
}

func Test_MigrateMiddlewareLocals_NonFiberConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mnonfiber")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"

var ConfigDefault = Config{
    Next:           nil,
    SuccessHandler: nil,
    ErrorHandler:   nil,
    Validate:       nil,
    SymmetricKey:   nil,
    ContextKey:     DefaultContextKey,
    TokenLookup:    [2]string{LookupHeader, fiber.HeaderAuthorization},
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "ContextKey:     DefaultContextKey")
}

func Test_MigrateMiddlewareLocals_CustomContextKeyAcrossFiles(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcustomctxfiles")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	// config in separate file
	cfg := `package main
import "github.com/gofiber/fiber/v2/middleware/csrf"

var _ = csrf.New(csrf.Config{ContextKey: "token"})`
	cfgPath := filepath.Join(dir, "config.go")
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfg), 0o600))

	handler := `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/csrf"
)

func handler(c fiber.Ctx) error {
    token := c.Locals("token").(string)
    _ = token
    return nil
}`
	file := writeTempFile(t, dir, handler)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `token := csrf.TokenFromContext(c)`)
	cfgContent := readFile(t, cfgPath)
	assert.NotContains(t, cfgContent, "ContextKey")
}

func Test_MigrateMiddlewareLocals_CustomContextKeyWithFunc(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcustomctxfunc")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	cfg := `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/csrf"
)

var _ = csrf.New(csrf.Config{
    Next: func(c *fiber.Ctx) bool { return csrfActivated },
    ContextKey: "token",
})`
	cfgPath := filepath.Join(dir, "config.go")
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfg), 0o600))

	handler := `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/keyauth"
)

func handler(c fiber.Ctx) error {
    _ = keyauth.New(keyauth.Config{})
    token := c.Locals("token").(string)
    _ = token
    return nil
}`
	handlerPath := filepath.Join(dir, "handler.go")
	require.NoError(t, os.WriteFile(handlerPath, []byte(handler), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, handlerPath)
	assert.Contains(t, content, `token := csrf.TokenFromContext(c)`)
	assert.NotContains(t, content, `keyauth.TokenFromContext`)
	cfgContent := readFile(t, cfgPath)
	assert.NotContains(t, cfgContent, "ContextKey")
}

func Test_MigrateMiddlewareLocals_SameContextKeyDifferentPackages(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mctxdup")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	kaCfg := `package main
import "github.com/gofiber/fiber/v2/middleware/keyauth"

var _ = keyauth.New(keyauth.Config{ContextKey: "token"})`
	kaCfgPath := filepath.Join(dir, "keyauth.go")
	require.NoError(t, os.WriteFile(kaCfgPath, []byte(kaCfg), 0o600))

	csrfCfg := `package main
import "github.com/gofiber/fiber/v2/middleware/csrf"

var _ = csrf.New(csrf.Config{ContextKey: "token"})`
	csrfCfgPath := filepath.Join(dir, "csrf.go")
	require.NoError(t, os.WriteFile(csrfCfgPath, []byte(csrfCfg), 0o600))

	kaHandler := `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/keyauth"
)

func handlerKA(c fiber.Ctx) error {
    token := c.Locals("token").(string)
    _ = token
    return nil
}`
	kaHandlerPath := filepath.Join(dir, "ka_handler.go")
	require.NoError(t, os.WriteFile(kaHandlerPath, []byte(kaHandler), 0o600))

	csrfHandler := `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/csrf"
)

func handlerCSRF(c fiber.Ctx) error {
    token := c.Locals("token").(string)
    _ = token
    return nil
}`
	csrfHandlerPath := filepath.Join(dir, "csrf_handler.go")
	require.NoError(t, os.WriteFile(csrfHandlerPath, []byte(csrfHandler), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	kaContent := readFile(t, kaHandlerPath)
	assert.Contains(t, kaContent, `token := keyauth.TokenFromContext(c)`)

	csrfContent := readFile(t, csrfHandlerPath)
	assert.Contains(t, csrfContent, `token := csrf.TokenFromContext(c)`)

	assert.NotContains(t, readFile(t, kaCfgPath), "ContextKey")
	assert.NotContains(t, readFile(t, csrfCfgPath), "ContextKey")
}

func Test_MigrateMiddlewareLocals_HandlerContextKey(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mlocalshck")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/csrf"
)
var _ = csrf.New(csrf.Config{
    HandlerContextKey: "csrf",
    KeyLookup:         "form:csrf_token",
    ContextKey:        "csrf_token",
})
func handler(c fiber.Ctx) error {
    h, ok := c.Locals("csrf").(*csrf.CSRFHandler)
    _, _ = h, ok
    token := c.Locals("csrf_token").(string)
    _ = token
    return nil
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	// HandlerContextKey must not be mistaken for the deprecated ContextKey,
	// and it is removed because Fiber v3 dropped the field.
	assert.Contains(t, content, "csrf.Config{\n\tKeyLookup: \"form:csrf_token\",\n})")
	assert.NotContains(t, content, "HandlerContextKey")
	assert.NotContains(t, content, "ContextKey")
	assert.Contains(t, content, "h, ok := csrf.HandlerFromContext(c), csrf.HandlerFromContext(c) != nil")
	assert.Contains(t, content, "token := csrf.TokenFromContext(c)")
	_, err = parser.ParseFile(token.NewFileSet(), file, content, parser.AllErrors)
	require.NoError(t, err)

	// a second run must not stack another ok expression
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

func Test_MigrateMiddlewareLocals_HandlerContextKeyInline(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mlocalshckinline")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/csrf"
)
var _ = csrf.New(csrf.Config{CookieName: "x", HandlerContextKey: "csrf", CookiePath: "/"})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	assert.Contains(t, readFile(t, file), `csrf.Config{CookieName: "x", CookiePath: "/"}`)
}

func Test_MigrateMiddlewareLocals_HandlerContextKeyLastFields(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mlocalshcklast")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/csrf"
)
var _ = csrf.New(csrf.Config{
    HandlerContextKey: "csrf",
    ContextKey:        "csrf_token",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "Handler")
	assert.NotContains(t, content, `"csrf_token"`)
	_, err = parser.ParseFile(token.NewFileSet(), file, content, parser.AllErrors)
	require.NoError(t, err)
}

// writeMiddlewareSetup adds to dir a file that makes the requestid, keyauth and basicauth
// middlewares with their default keys, and csrf with the ContextKey "csrf".
func writeMiddlewareSetup(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "setup.go"), []byte(`package main

import (
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/basicauth"
	"github.com/gofiber/fiber/v2/middleware/csrf"
	"github.com/gofiber/fiber/v2/middleware/keyauth"
	"github.com/gofiber/fiber/v2/middleware/requestid"
)

func setup(app *fiber.App) {
	app.Use(requestid.New())
	app.Use(keyauth.New())
	app.Use(basicauth.New(basicauth.Config{}))
	app.Use(csrf.New(csrf.Config{ContextKey: "csrf"}))
}
`), 0o600))
}

// The keys of v2's middlewares are only taken for theirs in a project that uses the
// middleware: a key the app sets itself stays a key of Locals. A value v3 does not expose,
// the basicauth password, is left with a note, and the imports the new calls need are added.
func Test_MigrateMiddlewareLocals_OnlyUsedMiddlewares(t *testing.T) {
	t.Parallel()

	own := t.TempDir()
	ownFile := writeTempFile(t, own, `package main

import "github.com/gofiber/fiber/v3"

func handler(c fiber.Ctx) error {
	tok, _ := c.Locals("token").(string)
	return c.JSON(fiber.Map{"t": tok, "u": c.Locals("username"), "s": c.Locals("session")})
}
`)
	var buf bytes.Buffer
	require.NoError(t, v3.MigrateMiddlewareLocals(newCmd(&buf), own, nil, nil))
	assert.Contains(t, readFile(t, ownFile), "\ttok, _ := c.Locals(\"token\").(string)\n")
	assert.Contains(t, readFile(t, ownFile), `fiber.Map{"t": tok, "u": c.Locals("username"), "s": c.Locals("session")}`)

	used := t.TempDir()
	writeMiddlewareSetup(t, used)
	require.NoError(t, os.WriteFile(filepath.Join(used, "rid.go"), []byte(`package main

import "github.com/gofiber/fiber/v2/middleware/requestid"

var _ = requestid.New(requestid.Config{ContextKey: "rid"})
`), 0o600))
	file := writeTempFile(t, used, `package main

import "github.com/gofiber/fiber/v3"

func handler(c fiber.Ctx) error {
	rid, ok := c.Locals("rid").(string)
	pass := c.Locals("password")
	c.Locals("requestid", "set by the app")
	return c.JSON(fiber.Map{"rid": rid, "ok": ok, "pass": pass, "user": c.Locals("username")})
}
`)
	require.NoError(t, v3.MigrateMiddlewareLocals(newCmd(&buf), used, nil, nil))
	content := readFile(t, file)
	assert.Contains(t, content, "\trid, ok := requestid.FromContext(c), requestid.FromContext(c) != \"\"\n")
	assert.Contains(t, content, "\t// TODO: v3's basicauth middleware does not expose the password\n\tpass := c.Locals(\"password\")\n")
	assert.Contains(t, content, "\tc.Locals(\"requestid\", \"set by the app\")\n")
	assert.Contains(t, content, `"user": basicauth.UsernameFromContext(c)`)
	assert.Contains(t, content, "\t\"github.com/gofiber/fiber/v3/middleware/basicauth\"\n")
	assert.Contains(t, content, "\t\"github.com/gofiber/fiber/v3/middleware/requestid\"\n")
	assert.NotContains(t, readFile(t, filepath.Join(used, "rid.go")), "ContextKey")
}

// A key that a config sets with a constant of its package is resolved, in its file or in
// another one; a key the migration cannot resolve keeps its field, with a note, rather than
// losing the reads of it.
func Test_MigrateMiddlewareLocals_ConstantKey(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"keys.go": `package main

const shared = "rid-shared"
`,
		"main.go": `package main

import (
	"os"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v2/middleware/requestid"
)

const key = "req-id"

func setup(app *fiber.App) {
	app.Use(requestid.New(requestid.Config{ContextKey: key}))
	app.Use(requestid.New(requestid.Config{ContextKey: shared, Header: "X-Shared-ID"}))
	app.Use(requestid.New(requestid.Config{ContextKey: os.Getenv("RID_KEY")}))
}

func handler(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"a": c.Locals("req-id"), "b": c.Locals(shared), "c": c.Locals(key)})
}
`,
	})

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateMiddlewareLocals(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"os"

	"github.com/gofiber/fiber/v2/middleware/requestid"
	"github.com/gofiber/fiber/v3"
)

const key = "req-id"

func setup(app *fiber.App) {
	app.Use(requestid.New(requestid.Config{}))
	app.Use(requestid.New(requestid.Config{Header: "X-Shared-ID"}))
	// TODO: v3 keeps the value of the requestid middleware out of Locals: read it with requestid.FromContext(c) where the app reads c.Locals(os.Getenv("RID_KEY")), and remove ContextKey
	app.Use(requestid.New(requestid.Config{ContextKey: os.Getenv("RID_KEY")}))
}

func handler(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"a": requestid.FromContext(c), "b": requestid.FromContext(c), "c": requestid.FromContext(c)})
}
`, readFile(t, filepath.Join(dir, "main.go")))
}

// A key of Locals that the app writes itself is not taken for a middleware's: its reads
// stay, with a note, as the app may read the value it wrote.
func Test_MigrateMiddlewareLocals_AppWrites(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"auth.go": `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v2/middleware/keyauth"
)

func protect(app *fiber.App) {
	app.Use("/admin", keyauth.New(keyauth.Config{}))
}
`,
		"handlers.go": `package main

import "github.com/gofiber/fiber/v3"

func login(c fiber.Ctx) error {
	c.Locals("token", "issued by the app")
	return c.Next()
}

func whoami(c fiber.Ctx) error {
	tok, _ := c.Locals("token").(string)
	return c.SendString(tok)
}
`,
	})

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateMiddlewareLocals(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3"

func login(c fiber.Ctx) error {
	c.Locals("token", "issued by the app")
	return c.Next()
}

func whoami(c fiber.Ctx) error {
	// TODO: the app sets this key of Locals itself, and the keyauth middleware of v2 kept its value under it: if this read is the middleware's, use keyauth.TokenFromContext(c)
	tok, _ := c.Locals("token").(string)
	return c.SendString(tok)
}
`, readFile(t, filepath.Join(dir, "handlers.go")))
}

// The constants of an external test package, in the directory of the package it tests, are
// not the package's: a key is resolved with the constants of its own package.
func Test_MigrateMiddlewareLocals_ConstantOfTestPackage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"keys.go": `package app

const key = "app-key"
`,
		"keys_test.go": `package app_test

const key = "test-key"
`,
		"main.go": `package app

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v2/middleware/requestid"
)

func setup(app *fiber.App) {
	app.Use(requestid.New(requestid.Config{ContextKey: key}))
}

func handler(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"rid": c.Locals("app-key")})
}
`,
	})

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateMiddlewareLocals(newCmd(&buf), dir, nil, nil))

	assert.Contains(t, readFile(t, filepath.Join(dir, "main.go")), `fiber.Map{"rid": requestid.FromContext(c)}`)
}

// A read in parentheses is still the asserted one, and a read kept in a variable stays an any,
// which the app may assert later.
func Test_MigrateMiddlewareLocals_ParensAndVariable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v2"

func handler(c fiber.Ctx) error {
	id := (c.Locals("requestid")).(string)
	rid := c.Locals("requestid")
	_ = rid.(string)
	h := c.Locals("fiber.csrf.handler")
	_, _ = id, h
	if got := c.Locals("requestid"); got != nil {
		return nil
	}
	again := c.Locals("requestid")
	again = c.Locals("other")
	_ = again
	return nil
}
`)
	writeMiddlewareSetup(t, dir)

	require.NoError(t, v3.MigrateMiddlewareLocals(newCmd(&bytes.Buffer{}), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\tid := requestid.FromContext(c)\n")
	assert.Contains(t, content, "\trid := any(requestid.FromContext(c))\n")
	// A nil pointer in an any is not nil: a pointer stays as the function returns it.
	assert.Contains(t, content, "\th := csrf.HandlerFromContext(c)\n")
	// Only a variable the function asserts stays an any: a nil check fails to compile instead.
	assert.Contains(t, content, "\tif got := requestid.FromContext(c); got != nil {\n")
	assert.Contains(t, content, "\tagain := any(requestid.FromContext(c))\n")
}

// Locals gave nil for a missing value, where the functions of v3 that return a string give "":
// a read compared with nil is compared with "" instead.
func Test_MigrateMiddlewareLocals_ComparedWithNil(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func handler(c fiber.Ctx) error {
	if c.Locals("requestid") != nil && nil != c.Locals("username") {
		return nil
	}
	if (c.Locals("requestid")) == nil || c.Locals("csrf") == nil {
		return nil
	}
	if c.Locals("fiber.csrf.handler") != nil || c.Locals("own") != nil {
		return nil
	}
	if c.Locals("requestid") == "abc" {
		return nil
	}
	return c.JSON(c.Locals("password") != nil)
}

func shadowed(c fiber.Ctx, nil string) bool {
	return c.Locals("requestid") == nil
}
`)
	writeMiddlewareSetup(t, dir)

	require.NoError(t, v3.MigrateMiddlewareLocals(newCmd(&bytes.Buffer{}), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\tif requestid.FromContext(c) != \"\" && \"\" != basicauth.UsernameFromContext(c) {\n")
	assert.Contains(t, content, "\tif (requestid.FromContext(c)) == \"\" || csrf.TokenFromContext(c) == \"\" {\n")
	// The handler is a pointer, and the other keys stay in Locals: nil is right for them.
	assert.Contains(t, content, "\tif csrf.HandlerFromContext(c) != nil || c.Locals(\"own\") != nil {\n")
	assert.Contains(t, content, "\tif requestid.FromContext(c) == \"abc\" {\n")
	assert.Contains(t, content, "\treturn c.JSON(c.Locals(\"password\") != nil)\n")
	assert.Contains(t, content, "\treturn requestid.FromContext(c) == nil\n", "nil is a parameter there")

	require.NoError(t, v3.MigrateMiddlewareLocals(newCmd(&bytes.Buffer{}), dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}
