package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateKeyAuthConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mkeyauth")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2/middleware/keyauth"
var _ = keyauth.New(keyauth.Config{
    KeyLookup: "header:Authorization, query:api",
    AuthScheme: "Bearer",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateKeyAuthConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "KeyLookup")
	assert.NotContains(t, content, "AuthScheme")
	assert.Contains(t, content, `Extractor: extractors.Chain(extractors.FromAuthHeader("Bearer"), extractors.FromQuery("api"))`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating keyauth middleware configs")
}

func Test_MigrateKeyAuthConfig_KeyLookupCookieForm(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mkeyauth_cf")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2/middleware/keyauth"
var _ = keyauth.New(keyauth.Config{
    KeyLookup: "cookie:__Host-session, form:csrf",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateKeyAuthConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "KeyLookup")
	assert.Contains(t, content, `Extractor: extractors.Chain(extractors.FromCookie("__Host-session"), extractors.FromForm("csrf"))`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating keyauth middleware configs")
}

func Test_MigrateKeyAuthConfig_KeyLookupFunc(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mkeyauth_func")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/keyauth"
    "strings"
)
var _ = keyauth.New(keyauth.Config{
    ErrorHandler: errHandler,
    KeyLookup: strings.Join([]string{"header:Authorization", "query:api"}, ":"),
    Validator: validator,
    ContextKey: authKey,
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateKeyAuthConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "// TODO: migrate KeyLookup: strings.Join([]string{\"header:Authorization\", \"query:api\"}, \":\")")
	assert.NotContains(t, content, "AuthScheme")
	assert.Contains(t, content, "ErrorHandler: errHandler,\n")
	assert.NotContains(t, content, "ErrorHandler: errHandler, Validator")
	assert.Contains(t, content, "Validator:  validator,")
	assert.Contains(t, content, "ContextKey: authKey,")
	assert.Contains(t, buf.String(), "Migrating keyauth middleware configs")

	// a second run leaves the config to the note
	require.NoError(t, v3.MigrateKeyAuthConfig(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// The lookup of v2 cut the AuthScheme from the header only when the config set one, or set
// no KeyLookup, where the scheme was Bearer; v3 reads a Bearer key unless told otherwise. A
// config with a function literal in it is found too.
func Test_MigrateKeyAuthConfig_Semantics(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/keyauth"
)

var raw = keyauth.New(keyauth.Config{
	KeyLookup: "header:Authorization",
	Validator: func(c fiber.Ctx, key string) (bool, error) {
		if key == "secret" {
			return true, nil
		}
		return false, keyauth.ErrMissingOrMalformedAPIKey
	},
})

var scheme = keyauth.New(keyauth.Config{AuthScheme: "Token"})

var custom = keyauth.New(keyauth.Config{
	KeyLookup:  "header:X-API-Key",
	AuthScheme: "Bearer",
})
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateKeyAuthConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "var raw = keyauth.New(keyauth.Config{\n\tExtractor: extractors.FromAuthHeader(\"\"),\n\tValidator: func(c fiber.Ctx, key string) (bool, error) {\n")
	assert.Contains(t, content, `var scheme = keyauth.New(keyauth.Config{Extractor: extractors.FromAuthHeader("Token")})`)
	assert.Contains(t, content, `var custom = keyauth.New(keyauth.Config{
	// TODO: migrate KeyLookup: "header:X-API-Key" with AuthScheme "Bearer": v2 cut the scheme from the header, which extractors.FromHeader does not
})`)
	assert.Contains(t, buf.String(), "Migrating keyauth middleware configs")

	require.NoError(t, v3.MigrateKeyAuthConfig(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// With the default lookup, v2 took Bearer for a scheme that is empty when the app runs; with
// a lookup of its own, the scheme stays as it is.
func Test_MigrateKeyAuthConfig_RuntimeScheme(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"os"

	"github.com/gofiber/fiber/v3/middleware/keyauth"
)

var fromEnv = keyauth.New(keyauth.Config{AuthScheme: os.Getenv("AUTH_SCHEME")})

var explicit = keyauth.New(keyauth.Config{KeyLookup: "header:Authorization", AuthScheme: os.Getenv("AUTH_SCHEME")})
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateKeyAuthConfig(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `var fromEnv = keyauth.New(keyauth.Config{Extractor: extractors.FromAuthHeader(cmp.Or(os.Getenv("AUTH_SCHEME"), "Bearer"))})`)
	assert.Contains(t, content, `var explicit = keyauth.New(keyauth.Config{Extractor: extractors.FromAuthHeader(os.Getenv("AUTH_SCHEME"))})`)
	assert.Contains(t, content, "\t\"cmp\"\n")
}
