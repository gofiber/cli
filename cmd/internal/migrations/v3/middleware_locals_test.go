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

// The jwt middleware of contrib v3 keeps the token out of Locals: the c.Locals("user").(*jwt.Token)
// of v2's README reads nil, and its assertion panics. A read asserted to the token of golang-jwt
// becomes jwtware.FromContext, which returns the token already; a read of another type under the
// same key is the app's own value, and a read without an assertion gets a note.
func Test_MigrateMiddlewareLocals_ContribJWT(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	setupFile := writeTempFile(t, dir, `package main

import (
	jwtware "github.com/gofiber/contrib/v3/jwt"
	"github.com/gofiber/fiber/v3"
)

func setup(app *fiber.App) {
	app.Use(jwtware.New(jwtware.Config{
		SigningKey: jwtware.SigningKey{Key: []byte("secret")},
		ContextKey: "token",
	}))
}
`)
	handlers := filepath.Join(dir, "handlers.go")
	require.NoError(t, os.WriteFile(handlers, []byte(`package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
)

type User struct{ Name string }

func restricted(c fiber.Ctx) error {
	user := c.Locals("token").(*jwt.Token)
	token, ok := c.Locals("token").(*jwt.Token)
	other, isUser := c.Locals("token").(*User)
	raw := c.Locals("token")
	_, _, _, _, _, _ = user, token, ok, other, isUser, raw
	return nil
}
`), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	assert.NotContains(t, readFile(t, setupFile), "ContextKey")
	content := readFile(t, handlers)
	assert.Contains(t, content, "\tuser := jwtware.FromContext(c)\n")
	assert.Contains(t, content, "\ttoken, ok := jwtware.FromContext(c), jwtware.FromContext(c) != nil\n")
	assert.Contains(t, content, "\tother, isUser := c.Locals(\"token\").(*User)\n")
	assert.Contains(t, content, "\t// TODO: v3's jwt middleware keeps the token out of Locals: read it with jwtware.FromContext(c)\n\traw := c.Locals(\"token\")\n")
	assert.Contains(t, content, `jwtware "github.com/gofiber/contrib/v3/jwt"`)
	assert.Contains(t, buf.String(), "Migrating middleware locals")

	// a second run leaves the files as they are
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, handlers))
}

// The paseto middleware of contrib v3 keeps the payload out of Locals, and has no
// DefaultContextKey. pasetoware.FromContext returns the payload as an any, as Locals did, so the
// assertion of a read stays.
func Test_MigrateMiddlewareLocals_ContribPaseto(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/contrib/v3/paseto"
	"github.com/gofiber/fiber/v3"
)

func setup(app *fiber.App) {
	app.Use(pasetoware.New(pasetoware.Config{
		SymmetricKey: []byte("symmetric-key-of-32-bytes-length"),
		ContextKey:   pasetoware.DefaultContextKey,
	}))
}

func restricted(c fiber.Ctx) error {
	payload := c.Locals(pasetoware.DefaultContextKey).(string)
	data, ok := c.Locals("auth-token").(string)
	_, _, _ = payload, data, ok
	return nil
}

func fake(c fiber.Ctx) {
	c.Locals(pasetoware.DefaultContextKey, "payload")
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\tpayload := pasetoware.FromContext(c).(string)\n")
	assert.Contains(t, content, "\tdata, ok := pasetoware.FromContext(c).(string)\n")
	assert.NotContains(t, content, "ContextKey:")
	assert.Contains(t, content, "\t// TODO: v3's paseto middleware has no DefaultContextKey and keeps the payload out of Locals: read it with pasetoware.FromContext\n\tc.Locals(pasetoware.DefaultContextKey, \"payload\")\n")
	assert.Contains(t, buf.String(), "Migrating middleware locals")

	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// The jwt middlewares of the v2 era asserted to the token of form3tech-oss/jwt-go, whose package
// is jwt: that read is the middleware's token too.
func Test_MigrateMiddlewareLocals_ContribJWTLegacyLibrary(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/form3tech-oss/jwt-go"
	jwtware "github.com/gofiber/contrib/v3/jwt"
	"github.com/gofiber/fiber/v3"
)

var _ = jwtware.New

func restricted(c fiber.Ctx) error {
	user := c.Locals("user").(*jwt.Token)
	_ = user
	return nil
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateMiddlewareLocals(cmd, dir, nil, nil))
	assert.Contains(t, readFile(t, file), "\tuser := jwtware.FromContext(c)\n")
}
