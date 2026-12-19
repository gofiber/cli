package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateJWTExtractor(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v3"
    jwtware "github.com/gofiber/contrib/jwt"
)
var _ = jwtware.New(jwtware.Config{
    TokenLookup: "header:Authorization, cookie:jwt",
    AuthScheme: "Token",
    Filter: func(c fiber.Ctx) bool { return false },
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.NotContains(t, content, "AuthScheme")
	assert.Regexp(t, `Extractor:\s*extractors.Chain\(extractors.FromAuthHeader\("Token"\),\s*extractors.FromCookie\("jwt"\)\)`, content)
	assert.Contains(t, content, "Next:")
	assert.Contains(t, content, "func(c fiber.Ctx) bool { return false },")
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")
}

func Test_MigrateJWTExtractor_TokenLookupExpr(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt_expr")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    jwtware "github.com/gofiber/contrib/jwt"
    "strings"
)
var _ = jwtware.New(jwtware.Config{
    TokenLookup: strings.Join([]string{"header:Authorization"}, ","),
    AuthScheme: "Bearer",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "// TODO: migrate TokenLookup: strings.Join([]string{\"header:Authorization\"}, \",\")")
	assert.NotContains(t, content, "AuthScheme")
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")

	// a second run leaves the config to the note
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

func Test_MigrateJWTExtractor_CustomAlias(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt_alias")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import authjwt "github.com/gofiber/contrib/jwt/v3"
var _ = authjwt.New(authjwt.Config{
    TokenLookup: "cookie:session",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Regexp(t, `Extractor:\s*extractors.FromCookie\("session"\)`, content)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")
}

func Test_MigrateJWTExtractor_ContribV3Import(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt_v3import")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import jwtware "github.com/gofiber/contrib/v3/jwt"
var _ = jwtware.New(jwtware.Config{
    TokenLookup: "cookie:jwt",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Regexp(t, `Extractor:\s*extractors.FromCookie\("jwt"\)`, content)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")
}

func Test_MigrateJWTExtractor_InlineConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt_inline")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import jwtware "github.com/gofiber/contrib/jwt"

var _ = jwtware.New(jwtware.Config{TokenLookup: "cookie:jwt"})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Regexp(t, `Extractor:\s*extractors.FromCookie\("jwt"\)`, content)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")
}

func Test_MigrateJWTExtractor_ImportWithComment(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt_comment")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    jwtware "github.com/gofiber/contrib/jwt" // jwt middleware
    "github.com/gofiber/fiber/v2"
)

func JWTMiddleware() fiber.Handler {
    return jwtware.New(jwtware.Config{
        TokenLookup: "cookie:jwt",
    })
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Regexp(t, `Extractor:\s*extractors.FromCookie\("jwt"\)`, content)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")
}

func Test_MigrateJWTExtractor_FiberV2Middleware(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt_fiber_v2")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package auth

import (
    "os"
    "strconv"

    jwtware "github.com/gofiber/contrib/jwt"
    "github.com/gofiber/fiber/v2"
    "github.com/golang-jwt/jwt/v5"
)

// JWT error message.
func jwtError(c *fiber.Ctx, err error) error {
    if err.Error() == "Missing or malformed JWT" {
        return c.Status(fiber.StatusBadRequest).JSON(&fiber.Map{
            "status":  "error",
            "message": "Missing or malformed JWT!",
        })
    }

    return c.Status(fiber.StatusUnauthorized).JSON(&fiber.Map{
        "status":  "error",
        "message": "Invalid or expired JWT!",
    })
}

// Guards a specific endpoint in the API.
func JWTMiddleware() fiber.Handler {
    return jwtware.New(jwtware.Config{
        ErrorHandler: jwtError,
        SigningKey:   jwtware.SigningKey{Key: []byte(os.Getenv("JWT_SECRET"))},
        TokenLookup:  "cookie:jwt",
    })
}

// Gets user data (their ID) from the JWT middleware. Should be executed after calling 'JWTMiddleware()'.
func GetDataFromJWT(c *fiber.Ctx) error {
    jwtData := c.Locals("user").(*jwt.Token)
    claims := jwtData.Claims.(jwt.MapClaims)
    parsedUserID := claims["uid"].(string)
    userID, err := strconv.Atoi(parsedUserID)
    if err != nil {
        return c.Status(fiber.StatusInternalServerError).JSON(&fiber.Map{
            "status":  "fail",
            "message": err.Error(),
        })
    }

    c.Locals("currentUser", userID)
    return c.Next()
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Regexp(t, `Extractor:\s*extractors.FromCookie\("jwt"\)`, content)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")
}

func Test_MigrateJWTExtractor_LegacyImportPath(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt_legacy")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    jwtware "github.com/gofiber/jwt/v2"
    "github.com/gofiber/fiber/v2"
)

func JWTMiddleware() fiber.Handler {
    return jwtware.New(jwtware.Config{
        ErrorHandler: jwtError,
        SigningKey:   jwtware.SigningKey{Key: []byte(os.Getenv("JWT_SECRET"))},
        TokenLookup:  "cookie:jwt",
    })
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Regexp(t, `Extractor:\s*extractors.FromCookie\("jwt"\)`, content)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")
}

func Test_MigrateJWTExtractor_PointerConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt_pointer")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    jwtware "github.com/gofiber/contrib/jwt"
    "github.com/gofiber/fiber/v2"
)

func JWTMiddleware() fiber.Handler {
    return jwtware.New(&jwtware.Config{
        TokenLookup: "cookie:jwt",
    })
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Regexp(t, `Extractor:\s*extractors.FromCookie\("jwt"\)`, content)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")
}

func Test_MigrateJWTExtractor_SkipUnrelatedPackage(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mjwt_skip")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	original := `package main
import jwtware "example.com/jwtware"
var _ = jwtware.Config{
    TokenLookup: "header:Authorization",
}`
	file := writeTempFile(t, dir, original)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Equal(t, original, content)
	assert.Empty(t, buf.String())
}

// The lookup of v2 cut the AuthScheme from the header only when the config set one, or set no
// TokenLookup, where the scheme was Bearer; v3 reads a Bearer token unless told otherwise. So a
// TokenLookup of its own reads the whole header, and an AuthScheme alone reads that scheme.
func Test_MigrateJWTExtractor_Semantics(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	jwtware "github.com/gofiber/contrib/jwt"
	"github.com/gofiber/fiber/v3"
)

var key = jwtware.SigningKey{Key: []byte("secret")}

var raw = jwtware.New(jwtware.Config{
	SigningKey:  key,
	TokenLookup: "header:Authorization",
})

var scheme = jwtware.New(jwtware.Config{
	SigningKey: key,
	AuthScheme: "Token",
})

var custom = jwtware.New(jwtware.Config{
	SigningKey:  key,
	TokenLookup: "header:X-Token",
})

var customScheme = jwtware.New(jwtware.Config{
	SigningKey:  key,
	TokenLookup: "header:X-Token",
	AuthScheme:  "Bearer",
})

var nested = jwtware.New(jwtware.Config{
	SigningKey:  jwtware.SigningKey{JWTAlg: jwtware.HS256, Key: []byte("secret")},
	TokenLookup: "query:token",
	ErrorHandler: func(c fiber.Ctx, err error) error {
		if err == jwtware.ErrJWTMissingOrMalformed {
			return fiber.ErrBadRequest
		}
		return fiber.ErrUnauthorized
	},
})

var inline = jwtware.New(jwtware.Config{SigningKey: key, AuthScheme: "Token"})
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "AuthScheme:")
	assert.Contains(t, content, `var raw = jwtware.New(jwtware.Config{
	SigningKey: key,
	Extractor:  extractors.FromAuthHeader(""),
})`)
	assert.Contains(t, content, `var scheme = jwtware.New(jwtware.Config{
	SigningKey: key,
	Extractor:  extractors.FromAuthHeader("Token"),
})`)
	assert.Contains(t, content, `var custom = jwtware.New(jwtware.Config{
	SigningKey: key,
	Extractor:  extractors.FromHeader("X-Token"),
})`)
	assert.Contains(t, content, `var customScheme = jwtware.New(jwtware.Config{
	SigningKey: key,
	// TODO: migrate TokenLookup: "header:X-Token" with AuthScheme "Bearer": v2 cut the scheme from the header, which extractors.FromHeader does not
})`)
	assert.Contains(t, content, "\tExtractor:  extractors.FromQuery(\"token\"),\n")
	assert.Contains(t, content, "if err == extractors.ErrNotFound {")
	assert.Contains(t, content, `var inline = jwtware.New(jwtware.Config{SigningKey: key, Extractor: extractors.FromAuthHeader("Token")})`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating jwt middleware configs")

	// a second run leaves the file as it is
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// v3 passes the error of the Extractor to the ErrorHandler when the request has no token, and
// never ErrMissingToken, which v2 called ErrJWTMissingOrMalformed and passed. A comparison with
// it now compares with extractors.ErrNotFound; its message, which the default ErrorHandler
// of v3 sends, comes from ErrMissingToken. A custom ErrorHandler gets a note.
func Test_MigrateJWTExtractor_MissingTokenError(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"errors"

	jwtware "github.com/gofiber/contrib/v3/jwt"
	"github.com/gofiber/fiber/v3"
)

var mw = jwtware.New(jwtware.Config{
	SigningKey: jwtware.SigningKey{Key: []byte("secret")},
	ErrorHandler: func(c fiber.Ctx, err error) error {
		if err.Error() == jwtware.ErrJWTMissingOrMalformed.Error() {
			return fiber.ErrBadRequest
		}
		if errors.Is(err, jwtware.ErrJWTMissingOrMalformed) || err != jwtware.ErrJWTMissingOrMalformed {
			return fiber.ErrUnauthorized
		}
		switch err {
		case jwtware.ErrJWTMissingOrMalformed:
			return fiber.ErrBadRequest
		}
		return nil
	},
})

func message() string { return jwtware.ErrJWTMissingOrMalformed.Error() }
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t// TODO: v3 passes extractors.ErrNotFound to the ErrorHandler when the request has no token, where v2 passed jwtware.ErrJWTMissingOrMalformed\n\tErrorHandler: func(c fiber.Ctx, err error) error {\n")
	assert.Contains(t, content, "if err.Error() == extractors.ErrNotFound.Error() {")
	assert.Contains(t, content, "if errors.Is(err, extractors.ErrNotFound) || err != extractors.ErrNotFound {")
	assert.Contains(t, content, "\tcase extractors.ErrNotFound:\n")
	assert.Contains(t, content, "func message() string { return jwtware.ErrMissingToken.Error() }")
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)

	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// The standalone jwt module of the v2 era took the key itself and its method apart, where the
// jwt of contrib takes a SigningKey that holds both. Its golang-jwt v4 moved to v5 before, in
// MigrateGolangJWT.
func Test_MigrateJWTExtractor_LegacyConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	jwtware "github.com/gofiber/contrib/v3/jwt"
	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
)

const secret = "secret"

func register(app *fiber.App) {
	app.Use(jwtware.New(jwtware.Config{
		SigningKey:    []byte(secret),
		SigningMethod: "HS256",
	}))
	app.Use(jwtware.New(jwtware.Config{SigningKey: []byte(secret)}))
	app.Use(jwtware.New(jwtware.Config{KeySetURL: "https://example.com/.well-known/jwks.json"}))
	app.Use(jwtware.New(jwtware.Config{SigningKey: jwtware.SigningKey{Key: []byte(secret)}}))
}

var _ jwt.MapClaims
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t\tSigningKey: jwtware.SigningKey{JWTAlg: \"HS256\", Key: []byte(secret)},\n")
	assert.NotContains(t, content, "SigningMethod")
	assert.Contains(t, content, "\tapp.Use(jwtware.New(jwtware.Config{SigningKey: jwtware.SigningKey{Key: []byte(secret)}}))\n\tapp.Use(jwtware.New(jwtware.Config{JWKSetURLs: []string{\"https://example.com/.well-known/jwks.json\"}}))\n")

	require.NoError(t, v3.MigrateJWTExtractor(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}
