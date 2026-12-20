package migrations_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	semver "github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations"
)

func Test_MigrateGoPkgs(t *testing.T) {
	dir, err := os.MkdirTemp("", "mgpkgs")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	mainContent := `package main
import (
    fiber "github.com/gofiber/fiber/v3"
    "github.com/gofiber/fiber/v3/middleware/adaptor"
)
func main() {
    _, _ = fiber.New(), adaptor.New()
}`
	file := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(file, []byte(mainContent), 0o600))

	modContent := `module example

go 1.22

require github.com/gofiber/fiber/v2 v2.0.0`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modContent), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	target := semver.MustParse("3.0.0")
	require.NoError(t, migrations.MigrateGoPkgs(cmd, dir, nil, target))

	content := readFile(t, file)
	assert.Contains(t, content, "github.com/gofiber/fiber/v3")
	assert.NotContains(t, content, "github.com/gofiber/fiber/v2")

	mod := readFile(t, filepath.Join(dir, "go.mod"))
	assert.Contains(t, mod, "github.com/gofiber/fiber/v3 v3.0.0")
	assert.Contains(t, buf.String(), "Migrating Go packages")
}

func Test_MigrateGoPkgs_WithHash(t *testing.T) {
	dir, err := os.MkdirTemp("", "mgpkgs_hash")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(file, []byte("package main"), 0o600))

	modContent := `module example

go 1.22

require github.com/gofiber/fiber/v2 v2.0.0`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modContent), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	target := semver.MustParse("3.0.1-0.20200102030405-abcdef123456")
	require.NoError(t, migrations.MigrateGoPkgs(cmd, dir, nil, target))

	mod := readFile(t, filepath.Join(dir, "go.mod"))
	assert.Contains(t, mod, "github.com/gofiber/fiber/v3 v3.0.1-0.20200102030405-abcdef123456")
	assert.Contains(t, buf.String(), "Migrating Go packages")
}

// The requirement of Fiber is moved to the target in a go.mod written with CRLF line
// endings, in one that marks it indirect, and in a module nested in the project.
func Test_MigrateGoPkgs_GoModShapes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"),
		[]byte("module example\r\n\r\ngo 1.22\r\n\r\nrequire github.com/gofiber/fiber/v2 v2.52.16\r\n"), 0o600))
	sub := filepath.Join(dir, "tools")
	require.NoError(t, os.Mkdir(sub, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "go.mod"), []byte(`module example/tools

go 1.22

require (
	github.com/gofiber/fiber/v2 v2.52.16 // indirect
	github.com/valyala/fasthttp v1.51.0 // indirect
)
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, migrations.MigrateGoPkgs(newCmd(&buf), dir, nil, semver.MustParse("3.8.0")))

	assert.Equal(t, "module example\r\n\r\ngo 1.22\r\n\r\nrequire github.com/gofiber/fiber/v3 v3.8.0\r\n",
		readFile(t, filepath.Join(dir, "go.mod")))
	assert.Equal(t, `module example/tools

go 1.22

require (
	github.com/gofiber/fiber/v3 v3.8.0 // indirect
	github.com/valyala/fasthttp v1.51.0 // indirect
)
`, readFile(t, filepath.Join(sub, "go.mod")))
	assert.Equal(t, "Migrating Go packages\n", buf.String())
}

// Only the requirements of Fiber move to the target: an excluded release, commented or not,
// stays as it was.
func Test_MigrateGoPkgs_KeepsExclusions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	goMod := `module example

go 1.22

require github.com/gofiber/fiber/v2 v2.52.16

exclude (
	github.com/gofiber/fiber/v2 v2.52.15 // broken release
	github.com/gofiber/fiber/v2 v2.52.14
)

exclude github.com/gofiber/fiber/v2 v2.52.13
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o600))

	var buf bytes.Buffer
	require.NoError(t, migrations.MigrateGoPkgs(newCmd(&buf), dir, nil, semver.MustParse("3.8.0")))

	assert.Equal(t, `module example

go 1.22

require github.com/gofiber/fiber/v3 v3.8.0

exclude (
	github.com/gofiber/fiber/v2 v2.52.15 // broken release
	github.com/gofiber/fiber/v2 v2.52.14
)

exclude github.com/gofiber/fiber/v2 v2.52.13
`, readFile(t, filepath.Join(dir, "go.mod")))
}

// A block opens with its parenthesis written right behind the keyword too.
func Test_MigrateGoPkgs_BlockWithoutSpace(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(`module example

go 1.22

require(
	github.com/gofiber/fiber/v2 v2.52.16
)

exclude(
	github.com/gofiber/fiber/v2 v2.52.15
)
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, migrations.MigrateGoPkgs(newCmd(&buf), dir, nil, semver.MustParse("3.8.0")))

	assert.Equal(t, `module example

go 1.22

require(
	github.com/gofiber/fiber/v3 v3.8.0
)

exclude(
	github.com/gofiber/fiber/v2 v2.52.15
)
`, readFile(t, filepath.Join(dir, "go.mod")))
}
