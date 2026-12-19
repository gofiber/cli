package v3_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v3 "github.com/gofiber/cli/cmd/internal/migrations/v3"
)

const golangJWTNote = "// TODO: the jwt of contrib for v3 gives a token of golang-jwt v5: check the changes of v5 to this code"

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
}

// The standalone jwt module of the v2 era gave a token of golang-jwt v4, and the jwt of contrib
// for v3 that takes its place gives one of v5. The code that reads the token can be in any file
// of the module, so each import of golang-jwt v4 in the module moves to v5, with a note; another
// module, which other code can use too, stays.
func Test_MigrateGolangJWT(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod": "module example\n\ngo 1.25\n",
		"main.go": `package main

import (
	jwtware "github.com/gofiber/jwt/v3"
	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
)

func register(app *fiber.App) {
	app.Use(jwtware.New(jwtware.Config{SigningKey: []byte("secret")}))
}

var _ jwt.MapClaims
`,
		"auth/claims.go": `package auth

import (
	"github.com/gofiber/fiber/v2"
	jwt4 "github.com/golang-jwt/jwt/v4"
)

func Name(c *fiber.Ctx) string {
	token := c.Locals("user").(*jwt4.Token)
	return token.Claims.(jwt4.MapClaims)["name"].(string)
}
`,
		"auth/request.go": `package auth

import "github.com/golang-jwt/jwt/v4/request"

var _ = request.AuthorizationHeaderExtractor
`,
		"tools/go.mod": "module example/tools\n\ngo 1.25\n",
		"tools/sign.go": `package tools

import "github.com/golang-jwt/jwt/v4"

var _ jwt.MapClaims
`,
	})

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateGolangJWT(cmd, dir, nil, nil))

	main := readFile(t, filepath.Join(dir, "main.go"))
	assert.Contains(t, main, "\t"+golangJWTNote+"\n\t\"github.com/golang-jwt/jwt/v5\"\n")
	assert.Contains(t, main, "\tjwtware \"github.com/gofiber/jwt/v3\"\n")
	claims := readFile(t, filepath.Join(dir, "auth", "claims.go"))
	assert.Contains(t, claims, "\t"+golangJWTNote+"\n\tjwt4 \"github.com/golang-jwt/jwt/v5\"\n")
	request := readFile(t, filepath.Join(dir, "auth", "request.go"))
	assert.Contains(t, request, golangJWTNote+"\nimport \"github.com/golang-jwt/jwt/v5/request\"\n")
	sign := readFile(t, filepath.Join(dir, "tools", "sign.go"))
	assert.Contains(t, sign, "import \"github.com/golang-jwt/jwt/v4\"\n")
	assert.NotContains(t, sign, "TODO")
	assert.Contains(t, buf.String(), "Migrating golang-jwt v4 to v5")

	buf.Reset()
	require.NoError(t, v3.MigrateGolangJWT(cmd, dir, nil, nil))
	assert.Equal(t, main, readFile(t, filepath.Join(dir, "main.go")))
	assert.Equal(t, claims, readFile(t, filepath.Join(dir, "auth", "claims.go")))
	assert.Equal(t, request, readFile(t, filepath.Join(dir, "auth", "request.go")))
	assert.Empty(t, buf.String())
}

// The jwt of contrib for v2 gave a token of golang-jwt v5 already: an import of golang-jwt v4
// beside it serves other code, which keeps compiling as it is.
func Test_MigrateGolangJWT_ContribJWTOfV2(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := `package main

import (
	jwtware "github.com/gofiber/contrib/jwt"
	"github.com/gofiber/fiber/v2"
	jwt4 "github.com/golang-jwt/jwt/v4"
)

func register(app *fiber.App) {
	app.Use(jwtware.New(jwtware.Config{SigningKey: jwtware.SigningKey{Key: []byte("secret")}}))
}

var _ jwt4.StandardClaims
`
	writeFiles(t, dir, map[string]string{
		"go.mod":  "module example\n\ngo 1.25\n",
		"main.go": src,
	})

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateGolangJWT(cmd, dir, nil, nil))

	assert.Equal(t, src, readFile(t, filepath.Join(dir, "main.go")))
	assert.Empty(t, buf.String())
}
