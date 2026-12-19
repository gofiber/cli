package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateCSRFConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcsrf")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/csrf"
    "time"
)
var _ = csrf.New(csrf.Config{
    Expiration: 10 * time.Minute,
    SessionKey: "csrf",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "IdleTimeout:")
	assert.NotContains(t, content, "Expiration:")
	assert.NotContains(t, content, "SessionKey")
	assert.Contains(t, buf.String(), "Migrating CSRF middleware configs")
}

func Test_MigrateCSRFConfig_SessionKeyWithComment(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcsrfskc")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/csrf"
)
var _ = csrf.New(csrf.Config{
    SessionKey: "csrf", // session comment
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "SessionKey")
	assert.NotContains(t, content, "session comment")
	assert.Contains(t, buf.String(), "Migrating CSRF middleware configs")
}

func Test_MigrateCSRFConfig_KeyLookup(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcsrfkl")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/csrf"
)
var _ = csrf.New(csrf.Config{
    KeyLookup: "header:X-CSRF-Token",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "KeyLookup")
	assert.Contains(t, content, `Extractor: extractors.FromHeader("X-CSRF-Token")`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating CSRF middleware configs")
}

// A KeyLookup named at the end of a comment line is no field: the field on the next line is
// migrated.
//
//nolint:dupword // the comment ends with the name of the field below it, which the test is about
func Test_MigrateCSRFConfig_KeyLookupAfterComment(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/csrf"
)
var _ = csrf.New(csrf.Config{
    // the old KeyLookup:
    KeyLookup: "header:X-CSRF-Token",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t// the old KeyLookup:\n")
	assert.Contains(t, content, `Extractor: extractors.FromHeader("X-CSRF-Token")`)
	assert.NotContains(t, content, `KeyLookup: "header`)
}

func Test_MigrateCSRFConfig_KeyLookup_Form(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcsrfkl_form")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/csrf"
)
var _ = csrf.New(csrf.Config{
    KeyLookup: "form:csrf",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "KeyLookup")
	assert.Contains(t, content, `Extractor: extractors.FromForm("csrf")`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating CSRF middleware configs")
}

func Test_MigrateCSRFConfig_KeyLookup_Func(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcsrfkl_func")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/csrf"
    "strings"
)
var _ = csrf.New(csrf.Config{
    KeyLookup: strings.Join([]string{"header", "X-CSRF-Token"}, ":"),
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "// TODO: migrate KeyLookup: strings.Join([]string{\"header\", \"X-CSRF-Token\"}, \":\")")
	assert.NotContains(t, content, "Extractor")
	assert.Contains(t, buf.String(), "Migrating CSRF middleware configs")

	// a second run leaves the config to the note
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

func Test_MigrateCSRFConfig_IgnoresOtherConfigs(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcsrf_ignore")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/keyauth"
)
var _ = keyauth.New(keyauth.Config{
    KeyLookup: "header:Authorization",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `KeyLookup: "header:Authorization"`)
	assert.NotContains(t, content, "Extractor")
	assert.NotContains(t, buf.String(), "Migrating CSRF middleware configs")
}

func Test_MigrateCSRFConfig_IgnoresSessionConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcsrf_ignore_session")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2/middleware/session"
var _ = session.New(session.Config{
    KeyLookup: "cookie:__Host-session",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `KeyLookup: "cookie:__Host-session"`)
	assert.NotContains(t, buf.String(), "Migrating CSRF middleware configs")
}

func Test_MigrateCSRFConfig_IgnoresPaseto(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mcsrfpaseto")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/o1egl/paseto"
func main() {
    payload := &paseto.JSONToken{
        Audience: pasetoTokenAudience,
        Jti: tokenID.String(),
        Subject: pasetoTokenSubject,
        IssuedAt: timeNow,
        Expiration: timeNow.Add(duration),
        NotBefore: timeNow,
    }
    _ = payload
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "Expiration:")
	assert.NotContains(t, content, "IdleTimeout:")
}

// The extractors of the csrf middleware of v2 are those of the extractors package in v3, and
// v3 reports a missing token as ErrTokenNotFound, where v2 passed the error of its extractor,
// and spells the errors of the referer otherwise.
func Test_MigrateCSRFConfig_ExtractorsAndErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/csrf"
)

func register(app *fiber.App) {
	app.Use(csrf.New(csrf.Config{
		Extractor: csrf.CsrfFromHeader("X-Csrf-Token"),
		ErrorHandler: func(c fiber.Ctx, err error) error {
			if errors.Is(err, csrf.ErrMissingHeader) || errors.Is(err, csrf.ErrNoReferer) {
				return c.SendStatus(fiber.StatusForbidden)
			}
			if errors.Is(err, csrf.ErrBadReferer) {
				return c.SendStatus(fiber.StatusBadRequest)
			}
			return err
		},
	}))
	app.Use(csrf.New(csrf.Config{Extractor: csrf.CsrfFromQuery("_csrf")}))
	app.Use(csrf.New(csrf.Config{Extractor: csrf.CsrfFromCookie("token")}))
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t\tExtractor: extractors.FromHeader(\"X-Csrf-Token\"),\n")
	assert.Contains(t, content, "if errors.Is(err, csrf.ErrTokenNotFound) || errors.Is(err, csrf.ErrRefererNotFound) {")
	assert.Contains(t, content, "\t\t\t// TODO: v3 reports a referer it cannot parse as ErrRefererInvalid and one of another host as ErrRefererNoMatch, where v2 reported both as ErrBadReferer\n"+
		"\t\t\tif errors.Is(err, csrf.ErrRefererNoMatch) {\n")
	assert.Contains(t, content, `app.Use(csrf.New(csrf.Config{Extractor: extractors.FromQuery("_csrf")}))`)
	assert.Contains(t, content, "\t// TODO: v3 refuses an Extractor that reads the cookie of the CSRF token itself\n"+
		"\tapp.Use(csrf.New(csrf.Config{Extractor: extractors.FromCookie(\"token\")}))\n")
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)

	require.NoError(t, v3.MigrateCSRFConfig(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}
