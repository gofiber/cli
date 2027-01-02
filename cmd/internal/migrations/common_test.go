package migrations_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	semver "github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal"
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

func Test_MigrateGoPkgs_RawStringImport(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(file, []byte("package main\n\nimport (\n\tfiber `github.com/gofiber/fiber/v2`\n\t`github.com/gofiber/fiber/v2/middleware/session`\n)\n\nconst hint = \"see `github.com/gofiber/fiber/v2`\"\n\nvar _, _ = fiber.New(), session.New()\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example\n\ngo 1.22\n\nrequire github.com/gofiber/fiber/v2 v2.0.0\n"), 0o600))

	var buf bytes.Buffer
	require.NoError(t, migrations.MigrateGoPkgs(newCmd(&buf), dir, nil, semver.MustParse("3.8.0")))

	content := readFile(t, file)
	assert.Contains(t, content, `fiber "github.com/gofiber/fiber/v3"`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/middleware/session"`)
	assert.Contains(t, content, "\"see `github.com/gofiber/fiber/v2`\"")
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

// A nested module moves only with Go files of it that the filters let change, and the modules
// in testdata and in directories starting with a dot stay.
func Test_MigrateGoPkgs_NestedModulesLeftOut(t *testing.T) {
	dir := t.TempDir()
	v2Mod := func(name string) string {
		return "module " + name + "\n\ngo 1.22\n\nrequire github.com/gofiber/fiber/v2 v2.52.16\n"
	}
	src := "package main\n\nimport _ \"github.com/gofiber/fiber/v2\"\n"
	files := map[string]string{
		"go.mod":               v2Mod("example"),
		"main.go":              src,
		"tools/go.mod":         v2Mod("example/tools"),
		"tools/main.go":        src,
		"testdata/mod/go.mod":  v2Mod("fixture"),
		"testdata/mod/main.go": src,
		".cache/mod/go.mod":    v2Mod("cached"),
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}

	internal.SetFileFilters(nil, []string{filepath.Join("tools", "*")})
	defer internal.SetFileFilters(nil, nil)
	require.NoError(t, migrations.MigrateGoPkgs(newCmd(&bytes.Buffer{}), dir, nil, semver.MustParse("3.8.0")))

	assert.Contains(t, readFile(t, filepath.Join(dir, "go.mod")), "github.com/gofiber/fiber/v3 v3.8.0")
	for _, name := range []string{"tools/go.mod", "testdata/mod/go.mod", ".cache/mod/go.mod"} {
		assert.Equal(t, files[name], readFile(t, filepath.Join(dir, filepath.FromSlash(name))), name)
	}
	assert.Equal(t, src, readFile(t, filepath.Join(dir, "testdata", "mod", "main.go")))
}

// Every step skips the same directories: testdata and those starting with a dot stay as they
// are, and a directory starting with _ migrates like any other.
func Test_Migrate_StepsAgreeOnSkippedDirs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	v2Mod := func(name string) string {
		return "module " + name + "\n\ngo 1.22\n\nrequire github.com/gofiber/fiber/v2 v2.52.16\n"
	}
	src := "package main\n\nimport _ \"github.com/gofiber/fiber/v2\"\n"
	files := map[string]string{
		"go.mod":                  v2Mod("example"),
		"main.go":                 src,
		"_examples/hello/go.mod":  v2Mod("hello"),
		"_examples/hello/main.go": src,
		"testdata/mod/go.mod":     v2Mod("fixture"),
		"testdata/mod/main.go":    src,
		".cache/mod/go.mod":       v2Mod("cached"),
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}

	target := semver.MustParse("3.8.0")
	require.NoError(t, migrations.MigrateGoPkgs(newCmd(&bytes.Buffer{}), dir, nil, target))
	require.NoError(t, migrations.MigrateGoVersion("1.26.0")(newCmd(&bytes.Buffer{}), dir, nil, target))

	for _, name := range []string{"go.mod", "_examples/hello/go.mod"} {
		content := readFile(t, filepath.Join(dir, filepath.FromSlash(name)))
		assert.Contains(t, content, "go 1.26.0\n", name)
		assert.Contains(t, content, "github.com/gofiber/fiber/v3 v3.8.0", name)
	}
	assert.Contains(t, readFile(t, filepath.Join(dir, "_examples", "hello", "main.go")), "github.com/gofiber/fiber/v3")
	for _, name := range []string{"testdata/mod/go.mod", "testdata/mod/main.go", ".cache/mod/go.mod"} {
		assert.Equal(t, files[name], readFile(t, filepath.Join(dir, filepath.FromSlash(name))), name)
	}
}

// A Go file belongs to the module nearest to it, not to the ones around that module.
func Test_MigrateGoPkgs_NearestModule(t *testing.T) {
	dir := t.TempDir()
	v2Mod := func(name string) string {
		return "module " + name + "\n\ngo 1.22\n\nrequire github.com/gofiber/fiber/v2 v2.52.16\n"
	}
	src := "package main\n\nimport _ \"github.com/gofiber/fiber/v2\"\n"
	files := map[string]string{
		"go.mod":      v2Mod("example"),
		"a/go.mod":    v2Mod("example/a"),
		"a/main.go":   src,
		"a/b/go.mod":  v2Mod("example/a/b"),
		"a/b/main.go": src,
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}

	internal.SetFileFilters(nil, []string{filepath.Join("a", "main.go")})
	defer internal.SetFileFilters(nil, nil)
	require.NoError(t, migrations.MigrateGoPkgs(newCmd(&bytes.Buffer{}), dir, nil, semver.MustParse("3.8.0")))

	assert.Equal(t, files["a/go.mod"], readFile(t, filepath.Join(dir, "a", "go.mod")))
	assert.Contains(t, readFile(t, filepath.Join(dir, "a", "b", "go.mod")), "github.com/gofiber/fiber/v3 v3.8.0")
}

// A replaced Fiber, such as a local fork, is no longer used once the requirement moves to
// another major version: the directive stays, and the migration names it.
func Test_MigrateGoPkgs_UnusedReplace(t *testing.T) {
	t.Parallel()

	const (
		requireV2 = "module example\n\ngo 1.22\n\nrequire github.com/gofiber/fiber/v2 v2.52.16\n\n"
		requireV3 = "module example\n\ngo 1.22\n\nrequire github.com/gofiber/fiber/v3 v3.0.0\n\n"
		advice    = ", which is no longer used now that it requires github.com/gofiber/fiber/v3. " +
			"Replace github.com/gofiber/fiber/v3 once the replacement is on v3, or remove the directive\n"
	)
	for name, tc := range map[string]struct{ goMod, replace, note string }{
		"local fork": {
			requireV2, "replace github.com/gofiber/fiber/v2 => ../fiber\n",
			"replaces github.com/gofiber/fiber/v2 with ../fiber" + advice,
		},
		"release of a fork in a block": {
			requireV2, "replace (\n\tgithub.com/gofiber/fiber/v2 v2.52.16 => example.com/fork/v2 v2.0.1 // ours\n)\n",
			"replaces github.com/gofiber/fiber/v2 with example.com/fork/v2 v2.0.1" + advice,
		},
		"target":        {requireV2, "replace github.com/gofiber/fiber/v3 => ../fiber\n", ""},
		"other module":  {requireV2, "replace github.com/gofiber/storage/redis/v2 => ../redis\n", ""},
		"commented out": {requireV2, "// replace github.com/gofiber/fiber/v2 => ../fiber\n", ""},
		"unused before": {requireV3, "replace github.com/gofiber/fiber/v2 => ../fiber\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			sub := filepath.Join(dir, "tools")
			require.NoError(t, os.Mkdir(sub, 0o750))
			nested := filepath.Join("tools", "go.mod")
			for _, rel := range []string{"go.mod", nested} {
				require.NoError(t, os.WriteFile(filepath.Join(dir, rel), []byte(tc.goMod+tc.replace), 0o600))
			}
			want := "Migrating Go packages\n"
			if tc.note != "" {
				want += "Not migrated: go.mod " + tc.note + "Not migrated: " + nested + " " + tc.note
			}

			var buf bytes.Buffer
			target := semver.MustParse("3.8.0")
			require.NoError(t, migrations.MigrateGoPkgs(newCmd(&buf), dir, nil, target))
			assert.Equal(t, want, buf.String())
			goMod := readFile(t, filepath.Join(dir, "go.mod"))
			assert.Contains(t, goMod, "require github.com/gofiber/fiber/v3 v3.8.0\n")
			assert.Contains(t, goMod, tc.replace)

			buf.Reset()
			require.NoError(t, migrations.MigrateGoPkgs(newCmd(&buf), dir, nil, target))
			assert.Empty(t, buf.String())
			assert.Equal(t, goMod, readFile(t, filepath.Join(dir, "go.mod")))
		})
	}
}
