package v3_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateContribPackages(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(module string) (string, error) {
		if module != "session" {
			return "", fmt.Errorf("unexpected module %s", module)
		}
		return "v1.1.0", nil
	})
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main
import (
    session "github.com/gofiber/contrib/session"
)

func main() {
    _ = session.NewStore
}`)

	modContent := `module example

go 1.22

require (
    github.com/gofiber/fiber/v2 v2.0.0
    github.com/gofiber/contrib/session v1.2.3
)`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modContent), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "github.com/gofiber/contrib/v3/session")
	assert.NotContains(t, content, "github.com/gofiber/contrib/session")

	mod := readFile(t, filepath.Join(dir, "go.mod"))
	assert.Contains(t, mod, "github.com/gofiber/contrib/v3/session v1.1.0")
	assert.NotContains(t, mod, "github.com/gofiber/contrib/session v1.2.3")

	assert.Contains(t, buf.String(), "Migrating contrib packages")
}

// opafiber is called opa in v3. Without the rename the version of "opafiber/v2" was looked up
// and the lookup failed, which stopped the rewrite of every contrib module of the go.mod.
func Test_MigrateContribPackages_Opafiber(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(module string) (string, error) {
		versions := map[string]string{"opa": "v1.0.0", "newrelic": "v1.2.0"}
		if v, ok := versions[module]; ok {
			return v, nil
		}
		return "", fmt.Errorf("unexpected module %s", module)
	})
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main
import (
    fibernewrelic "github.com/gofiber/contrib/fibernewrelic"
    opafiber "github.com/gofiber/contrib/opafiber/v2"
)

func main() {
    _, _ = fibernewrelic.New, opafiber.New
}`)

	modContent := `module example

go 1.22

require (
    github.com/gofiber/fiber/v2 v2.0.0
    github.com/gofiber/contrib/opafiber/v2 v2.0.6
    github.com/gofiber/contrib/fibernewrelic v1.0.0
)`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modContent), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `opafiber "github.com/gofiber/contrib/v3/opa"`)
	assert.Contains(t, content, `fibernewrelic "github.com/gofiber/contrib/v3/newrelic"`)
	assert.NotContains(t, content, "opafiber/v2")

	mod := readFile(t, filepath.Join(dir, "go.mod"))
	assert.Contains(t, mod, "github.com/gofiber/contrib/v3/opa v1.0.0")
	assert.Contains(t, mod, "github.com/gofiber/contrib/v3/newrelic v1.2.0")
	assert.NotContains(t, mod, "opafiber")
}

// The standalone jwt module of the v2 era (github.com/gofiber/jwt/v3, where the v3 is the major
// version of that module) was folded into contrib. Its import stayed, so the config the jwt
// migration wrote for v3 did not belong to the package.
func Test_MigrateContribPackages_LegacyJWT(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(module string) (string, error) {
		if module != "jwt" {
			return "", fmt.Errorf("unexpected module %s", module)
		}
		return "v1.0.0", nil
	})
	t.Cleanup(restore)

	named := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v2"
	jwt "github.com/gofiber/jwt/v3"
)

var _ = jwt.New(jwt.Config{})
var _ = fiber.New
`)
	sub := filepath.Join(dir, "sub")
	require.NoError(t, os.MkdirAll(sub, 0o750))
	unnamed := writeTempFile(t, sub, `package sub

import (
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/jwt/v2"
)

var _ = jwtware.New(jwtware.Config{})
var _ = fiber.New
`)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(`module example

go 1.22

require (
    github.com/gofiber/fiber/v2 v2.0.0
    github.com/gofiber/jwt/v3 v3.3.10
)

replace github.com/gofiber/jwt/v3 v3.3.10 => ../jwt

replace (
    github.com/gofiber/jwt/v3 => ../jwt
    github.com/gofiber/jwt/v3 v3.3.9 => ../jwt
)

exclude (
    github.com/gofiber/jwt/v3 v3.3.8
)
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateContribPackages(newCmd(&buf), dir, nil, nil))

	assert.Contains(t, readFile(t, named), `jwt "github.com/gofiber/contrib/v3/jwt"`, "the name the file chose stays")
	assert.Contains(t, readFile(t, unnamed), `jwtware "github.com/gofiber/contrib/v3/jwt"`, "an import without a name gets the one of the package")
	assert.NotContains(t, readFile(t, named)+readFile(t, unnamed), "gofiber/jwt")

	mod := readFile(t, filepath.Join(dir, "go.mod"))
	assert.Contains(t, mod, "github.com/gofiber/contrib/v3/jwt v")
	assert.NotContains(t, mod, "require github.com/gofiber/jwt")
	assert.NotContains(t, mod, "gofiber/jwt/v3 v3.3.10\n)", "the requirement moved")
	// a replace of the old module points at a copy of the old module, which cannot stand in for the
	// new one: it stays as it was, whatever its shape, and so does every other directive but the
	// requirement
	note := "// TODO: the migration requires github.com/gofiber/contrib/v3/jwt in place of github.com/gofiber/jwt/v3, which this replace does not apply to"
	assert.Contains(t, mod, note+"\nreplace github.com/gofiber/jwt/v3 v3.3.10 => ../jwt")
	assert.Contains(t, mod, "replace (\n    "+note+"\n    github.com/gofiber/jwt/v3 => ../jwt\n    "+note+"\n    github.com/gofiber/jwt/v3 v3.3.9 => ../jwt\n)")
	assert.Contains(t, mod, "exclude (\n    github.com/gofiber/jwt/v3 v3.3.8\n)")
	assert.NotContains(t, mod, "replace github.com/gofiber/contrib")
	assert.Contains(t, buf.String(), "Migrating contrib packages")
}

// The requirement moves where it stands, with the comment it has, in a block and on a line of its own.
func Test_MigrateContribPackages_LegacyJWTRequirementShapes(t *testing.T) {
	tests := []struct {
		name string
		mod  string
		want string
	}{
		{
			name: "line of its own",
			mod:  "require github.com/gofiber/jwt/v3 v3.3.10 // indirect\n",
			want: "require github.com/gofiber/contrib/v3/jwt v1.0.0 // indirect\n",
		},
		{
			name: "block",
			mod:  "require (\n\tgithub.com/gofiber/fiber/v2 v2.0.0\n\tgithub.com/gofiber/jwt/v2 v2.1.0 // indirect\n)\n",
			want: "require (\n\tgithub.com/gofiber/fiber/v2 v2.0.0\n\tgithub.com/gofiber/contrib/v3/jwt v1.0.0 // indirect\n)\n",
		},
		{
			name: "windows line endings",
			mod:  "require (\r\n\tgithub.com/gofiber/jwt/v3 v3.3.10\r\n)\r\n",
			want: "require (\r\n\tgithub.com/gofiber/contrib/v3/jwt v1.0.0\r\n)\r\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()

			restore := v3.SetContribV3VersionFetcher(func(string) (string, error) { return "v1.0.0", nil })
			t.Cleanup(restore)

			goMod := filepath.Join(dir, "go.mod")
			require.NoError(t, os.WriteFile(goMod, []byte("module example\n\ngo 1.22\n\n"+tt.mod), 0o600))

			var buf bytes.Buffer
			require.NoError(t, v3.MigrateContribPackages(newCmd(&buf), dir, nil, nil))

			assert.Equal(t, "module example\n\ngo 1.22\n\n"+tt.want, readFile(t, goMod))
		})
	}
}

func Test_MigrateContribPackages_LegacyJWTIdempotent(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(module string) (string, error) {
		if module != "jwt" {
			return "", fmt.Errorf("unexpected module %s", module)
		}
		return "v1.0.0", nil
	})
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main

import jwtware "github.com/gofiber/jwt/v3"

var _ = jwtware.New
`)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example\n\ngo 1.22\n\nrequire github.com/gofiber/jwt/v3 v3.3.10\n"), 0o600))

	var first bytes.Buffer
	require.NoError(t, v3.MigrateContribPackages(newCmd(&first), dir, nil, nil))
	migrated := readFile(t, file)
	mod := readFile(t, filepath.Join(dir, "go.mod"))

	var second bytes.Buffer
	require.NoError(t, v3.MigrateContribPackages(newCmd(&second), dir, nil, nil))
	assert.Equal(t, migrated, readFile(t, file))
	assert.Equal(t, mod, readFile(t, filepath.Join(dir, "go.mod")))
	assert.Empty(t, second.String())
}

func Test_MigrateContribPackages_Replace(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(module string) (string, error) {
		if module != "websocket" {
			return "", fmt.Errorf("unexpected module %s", module)
		}
		return "v1.0.0", nil
	})
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main
import (
    websocket "github.com/gofiber/contrib/websocket"
)

var _ = websocket.New`) // keep import

	modContent := `module example

go 1.22

require github.com/gofiber/contrib/websocket v1.0.0

replace github.com/gofiber/contrib/websocket => ../local`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modContent), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "github.com/gofiber/contrib/v3/websocket")

	mod := readFile(t, filepath.Join(dir, "go.mod"))
	assert.Contains(t, mod, "github.com/gofiber/contrib/v3/websocket v1.0.0")
	assert.Contains(t, mod, "// TODO: the migration requires github.com/gofiber/contrib/v3/websocket in place of github.com/gofiber/contrib/websocket, which this replace does not apply to\nreplace github.com/gofiber/contrib/websocket => ../local")

	assert.Contains(t, buf.String(), "Migrating contrib packages")
}

func Test_MigrateContribPackages_Rename(t *testing.T) {
	tests := []struct {
		name         string
		oldPath      string
		newModule    string
		newVersion   string
		importAlias  string
		importSymbol string
		oldVersion   string
	}{
		{
			name:         "otel",
			oldPath:      "github.com/gofiber/contrib/otelfiber/v2",
			newModule:    "otel",
			newVersion:   "v1.2.0",
			importAlias:  "otel",
			importSymbol: "Middleware",
			oldVersion:   "v2.0.0",
		},
		{
			name:         "newrelic",
			oldPath:      "github.com/gofiber/contrib/fibernewrelic",
			newModule:    "newrelic",
			newVersion:   "v1.0.0",
			importAlias:  "newrelic",
			importSymbol: "New",
			oldVersion:   "v1.3.1",
		},
		{
			name:         "i18n",
			oldPath:      "github.com/gofiber/contrib/fiberi18n",
			newModule:    "i18n",
			newVersion:   "v1.0.0",
			importAlias:  "i18n",
			importSymbol: "New",
			oldVersion:   "v1.0.0",
		},
		{
			name:         "sentry",
			oldPath:      "github.com/gofiber/contrib/fibersentry",
			newModule:    "sentry",
			newVersion:   "v1.0.8",
			importAlias:  "sentry",
			importSymbol: "New",
			oldVersion:   "v1.0.8",
		},
		{
			name:         "zap",
			oldPath:      "github.com/gofiber/contrib/fiberzap",
			newModule:    "zap",
			newVersion:   "v1.0.0",
			importAlias:  "zap",
			importSymbol: "New",
			oldVersion:   "v1.0.2",
		},
		{
			name:         "zerolog",
			oldPath:      "github.com/gofiber/contrib/fiberzerolog",
			newModule:    "zerolog",
			newVersion:   "v1.0.0",
			importAlias:  "zerolog",
			importSymbol: "NewLogger",
			oldVersion:   "v1.0.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()

			restore := v3.SetContribV3VersionFetcher(func(module string) (string, error) {
				if module != tt.newModule {
					return "", fmt.Errorf("unexpected module %s", module)
				}
				return tt.newVersion, nil
			})
			t.Cleanup(restore)

			file := writeTempFile(t, dir, fmt.Sprintf(`package main
import (
    %s %q
)

var _ = %s.%s`, tt.importAlias, tt.oldPath, tt.importAlias, tt.importSymbol))

			modContent := fmt.Sprintf(`module example

go 1.22

require %s %s

replace %s => ../local`, tt.oldPath, tt.oldVersion, tt.oldPath)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modContent), 0o600))

			var buf bytes.Buffer
			cmd := newCmd(&buf)
			require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

			content := readFile(t, file)
			assert.Contains(t, content, "github.com/gofiber/contrib/v3/"+tt.newModule)
			assert.NotContains(t, content, tt.oldPath)

			mod := readFile(t, filepath.Join(dir, "go.mod"))
			assert.Contains(t, mod, "github.com/gofiber/contrib/v3/"+tt.newModule+" "+tt.newVersion)
			assert.Contains(t, mod, "// TODO: the migration requires github.com/gofiber/contrib/v3/"+tt.newModule+" in place of "+tt.oldPath+
				", which this replace does not apply to\nreplace "+tt.oldPath+" => ../local")
			assert.NotContains(t, mod, "require "+tt.oldPath)

			assert.Contains(t, buf.String(), "Migrating contrib packages")
		})
	}
}

func Test_MigrateContribPackages_RenameSubpackage(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(module string) (string, error) {
		if module != "otel" {
			return "", fmt.Errorf("unexpected module %s", module)
		}
		return "v1.2.0", nil
	})
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main
import (
    middleware "github.com/gofiber/contrib/otelfiber/v2/middleware"
)

var _ = middleware.Middleware`)

	modContent := `module example

go 1.22

require github.com/gofiber/contrib/otelfiber/v2 v2.0.0

replace github.com/gofiber/contrib/otelfiber/v2 => ../local`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modContent), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "github.com/gofiber/contrib/v3/otel/middleware")
	assert.NotContains(t, content, "github.com/gofiber/contrib/otelfiber/v2/middleware")

	mod := readFile(t, filepath.Join(dir, "go.mod"))
	assert.Contains(t, mod, "github.com/gofiber/contrib/v3/otel v1.2.0")
	assert.Contains(t, mod, "// TODO: the migration requires github.com/gofiber/contrib/v3/otel in place of github.com/gofiber/contrib/otelfiber/v2, which this replace does not apply to\nreplace github.com/gofiber/contrib/otelfiber/v2 => ../local")
	assert.NotContains(t, mod, "require github.com/gofiber/contrib/otelfiber/v2")

	assert.Contains(t, buf.String(), "Migrating contrib packages")
}

func Test_MigrateContribPackages_Idempotent(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(module string) (string, error) {
		return "v1.3.3", nil
	})
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/contrib/v3/session"
)

func main() {
    _ = session.NewStore
}`)

	modContent := `module example

go 1.22

require github.com/gofiber/contrib/v3/session v1.2.3`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modContent), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))
	first := readFile(t, file)
	firstMod := readFile(t, filepath.Join(dir, "go.mod"))

	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))
	second := readFile(t, file)
	secondMod := readFile(t, filepath.Join(dir, "go.mod"))

	assert.Equal(t, first, second)
	assert.Equal(t, firstMod, secondMod)
	assert.Empty(t, buf.String())
}

// A renamed module of contrib has a new package name in v3: fiberzap is zap, otelfiber is otel.
// An import without a name keeps the name of the package of v2, so the code that names it still
// compiles, and goimports does not take the import of v3 away and put the module of v2 back.
func Test_MigrateContribPackages_RenameKeepsPackageName(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(string) (string, error) {
		return "v1.0.0", nil
	})
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/contrib/fiberzap/v2"
	"github.com/gofiber/contrib/otelfiber"
	"github.com/gofiber/contrib/otelfiber/example"
	sentry "github.com/gofiber/contrib/fibersentry"
	_ "github.com/gofiber/contrib/fiberzerolog"
	"github.com/gofiber/contrib/websocket"
	"go.uber.org/zap"
)

var _ = fiberzap.New
var _ = otelfiber.Middleware
var _ = example.Run
var _ = sentry.New
var _ = websocket.New
var _ = zap.NewNop
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `fiberzap "github.com/gofiber/contrib/v3/zap"`)
	assert.Contains(t, content, `otelfiber "github.com/gofiber/contrib/v3/otel"`)
	assert.Contains(t, content, "\t\"github.com/gofiber/contrib/v3/otel/example\"\n")
	assert.Contains(t, content, `sentry "github.com/gofiber/contrib/v3/sentry"`)
	assert.Contains(t, content, `_ "github.com/gofiber/contrib/v3/zerolog"`)
	assert.Contains(t, content, "\t\"github.com/gofiber/contrib/v3/websocket\"\n")
	assert.Contains(t, content, "\t\"go.uber.org/zap\"\n")
	assert.Contains(t, buf.String(), "Migrating contrib packages")

	// once the import has its name, a second run leaves the file as it is
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// The standalone modules of the v2 era moved in v3: websocket into contrib, the others into the
// middlewares of Fiber. Their configs said Filter where v3 says Next; the Filter of websocket
// upgraded the request when it returned true, where Next skips the middleware.
func Test_MigrateContribPackages_LegacyModules(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(module string) (string, error) {
		if module != "websocket" {
			return "", fmt.Errorf("unexpected module %s", module)
		}
		return "v1.3.4", nil
	})
	t.Cleanup(restore)

	ws := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/websocket/v2"
)

func allow(c fiber.Ctx) bool { return true }

func routes(app *fiber.App) {
	app.Get("/a", websocket.New(func(c *websocket.Conn) {}, websocket.Config{
		Filter: func(c fiber.Ctx) bool {
			if c.Get("X-Skip") != "" {
				return false
			}
			return websocket.IsWebSocketUpgrade(c)
		},
	}))
	app.Get("/b", websocket.New(func(c *websocket.Conn) {}, websocket.Config{Filter: allow}))
	app.Get("/c", websocket.New(func(c *websocket.Conn) {}, websocket.Config{Filter: nil}))
}
`)
	mw := filepath.Join(dir, "mw.go")
	require.NoError(t, os.WriteFile(mw, []byte(`package main

import (
	"github.com/gofiber/adaptor/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/helmet/v2"
	"github.com/gofiber/keyauth/v2"
	"github.com/gofiber/redirect/v2"
	"github.com/gofiber/rewrite/v2"
)

func skip(c fiber.Ctx) bool { return false }

func middlewares(app *fiber.App) {
	app.Use(helmet.New(helmet.Config{Filter: skip}))
	app.Use(keyauth.New(keyauth.Config{Filter: skip}))
	app.Use(redirect.New(redirect.Config{Filter: skip, Rules: map[string]string{"/old": "/new"}}))
	app.Use(rewrite.New(rewrite.Config{Filter: skip, Rules: map[string]string{"/old": "/new"}}))
	_ = adaptor.HTTPHandlerFunc
}
`), 0o600))

	modContent := `module example

go 1.25

require (
	github.com/gofiber/adaptor/v2 v2.2.1
	github.com/gofiber/fiber/v3 v3.8.0
	github.com/gofiber/websocket/v2 v2.2.1
)
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modContent), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

	content := readFile(t, ws)
	assert.Contains(t, content, "\t\"github.com/gofiber/contrib/v3/websocket\"\n")
	assert.NotContains(t, content, "Filter")
	assert.Contains(t, content, `		Next: func(c fiber.Ctx) bool {
			if c.Get("X-Skip") != "" {
				return true
			}
			return !websocket.IsWebSocketUpgrade(c)
		},`)
	assert.Contains(t, content, "websocket.Config{Next: func(c fiber.Ctx) bool { return !allow(c) }}")
	assert.Contains(t, content, "websocket.Config{Next: nil}")

	content = readFile(t, mw)
	for _, name := range []string{"adaptor", "helmet", "keyauth", "redirect", "rewrite"} {
		assert.Contains(t, content, "\t\"github.com/gofiber/fiber/v3/middleware/"+name+"\"\n")
	}
	assert.NotContains(t, content, "Filter")
	assert.Contains(t, content, "helmet.Config{Next: skip}")
	assert.Contains(t, content, "keyauth.Config{Next: skip}")
	assert.Contains(t, content, "redirect.Config{Next: skip, Rules")
	assert.Contains(t, content, "rewrite.Config{Next: skip, Rules")

	mod := readFile(t, filepath.Join(dir, "go.mod"))
	assert.Contains(t, mod, "\tgithub.com/gofiber/contrib/v3/websocket v1.3.4\n")
	assert.NotContains(t, mod, "github.com/gofiber/websocket/v2")
	assert.Contains(t, buf.String(), "Migrating contrib packages")

	// a second run leaves the files as they are
	firstWS, firstMod := readFile(t, ws), mod
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))
	assert.Equal(t, firstWS, readFile(t, ws))
	assert.Equal(t, firstMod, readFile(t, filepath.Join(dir, "go.mod")))
}

// The websocket module of contrib of the v2 era had the Filter of the standalone module too.
func Test_MigrateContribPackages_WebsocketFilter(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(string) (string, error) {
		return "v1.3.4", nil
	})
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/contrib/websocket"
	"github.com/gofiber/fiber/v3"
)

func routes(app *fiber.App, c string) {
	app.Get("/ws", websocket.New(func(*websocket.Conn) {}, websocket.Config{
		Filter: filterFor(c),
	}))
}

func filterFor(string) func(fiber.Ctx) bool { return nil }
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t\tNext: func(ctx fiber.Ctx) bool { return !filterFor(c)(ctx) },\n")
}

// The jwt middleware of contrib said Filter where v3 says Next, with the same meaning, and its
// package is jwtware whatever its import path says.
func Test_MigrateContribPackages_JWTFilter(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(string) (string, error) {
		return "v1.2.15", nil
	})
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/contrib/jwt"
	"github.com/gofiber/fiber/v3"
)

func skip(c fiber.Ctx) bool { return c.Path() == "/login" }

var _ = jwtware.New(jwtware.Config{
	Filter:     skip,
	SigningKey: jwtware.SigningKey{Key: []byte("secret")},
})
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\tNext:       skip,\n")
	assert.NotContains(t, content, "Filter")
}

// A file that imports a middleware of Fiber and the standalone module of the same middleware
// keeps one import: the code of the module takes the name of the import of Fiber, so that the
// migrations of its configs find them all.
func Test_MigrateContribPackages_LegacyModuleImportedTwice(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(string) (string, error) { return "v1.0.0", nil })
	t.Cleanup(restore)

	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/keyauth"
	legacy "github.com/gofiber/keyauth/v2"
)

func register(app *fiber.App) {
	app.Use(keyauth.New(keyauth.Config{KeyLookup: "query:key"}))
	app.Use(legacy.New(legacy.Config{KeyLookup: "header:X-API-Key"}))
	_ = legacy.ErrMissingOrMalformedAPIKey
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateContribPackages(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "legacy")
	assert.Equal(t, 1, strings.Count(content, `"github.com/gofiber/fiber/v3/middleware/keyauth"`))
	assert.Contains(t, content, `app.Use(keyauth.New(keyauth.Config{KeyLookup: "header:X-API-Key"}))`)
	assert.Contains(t, content, "_ = keyauth.ErrMissingOrMalformedAPIKey")
}

// A replace stays as it was, in a block or on a line of its own: it points at a copy or a fork of
// the module of v2, which cannot stand in for the one of v3. A note above it says which module
// the project requires now. The requirement of the module moves by the parser, which leaves the
// lines of a replace block alone, though they read like requirements.
func Test_MigrateContribPackages_ReplaceStays(t *testing.T) {
	dir := t.TempDir()

	restore := v3.SetContribV3VersionFetcher(func(string) (string, error) { return "v1.3.4", nil })
	t.Cleanup(restore)

	writeTempFile(t, dir, `package main

import "github.com/gofiber/contrib/websocket"

var _ = websocket.New
`)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(`module example

go 1.22

require github.com/gofiber/contrib/websocket v1.0.0

replace (
	github.com/gofiber/contrib/websocket v1.0.0 => ../local
)
`), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))

	mod := readFile(t, filepath.Join(dir, "go.mod"))
	assert.Equal(t, `module example

go 1.22

require github.com/gofiber/contrib/v3/websocket v1.3.4

replace (
	// TODO: the migration requires github.com/gofiber/contrib/v3/websocket in place of github.com/gofiber/contrib/websocket, which this replace does not apply to
	github.com/gofiber/contrib/websocket v1.0.0 => ../local
)
`, mod)

	// a second run leaves it as it is
	require.NoError(t, v3.MigrateContribPackages(cmd, dir, nil, nil))
	assert.Equal(t, mod, readFile(t, filepath.Join(dir, "go.mod")))
}
