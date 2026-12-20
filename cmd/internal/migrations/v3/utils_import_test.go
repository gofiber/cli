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

func Test_MigrateUtilsImport(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"sync/atomic"

	"github.com/gofiber/fiber/v3/utils"
)

var (
	b = []byte(" x ")
	_ = utils.TrimBytes(b, ' ')
	_ = utils.TrimRightBytes(b, ' ')
	_ = utils.TrimLeftBytes(b, ' ')
	_ = utils.EqualFoldBytes(b, []byte("X"))
	_ = utils.Trim(" x ", ' ')
	_ = utils.TrimRight("x ", ' ')
	_ = utils.TrimLeft(" x", ' ')
	_ = utils.EqualFold("A", "a")
	_ = utils.GetString(b)
	_ = utils.GetBytes("a")
	_ = utils.ImmutableString("b")
	_ = utils.AddTrailingSlash("/api")
	_ = len(utils.AddTrailingSlash("/api"))
	_ = atomic.LoadUint32(&utils.Timestamp)
	_ = utils.Timestamp
	_ = utils.UUIDv4()
)
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateUtilsImport(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"strings"

	"github.com/gofiber/utils/v2"
)

var (
	b = []byte(" x ")
	_ = utils.Trim(b, ' ')
	_ = utils.TrimRight(b, ' ')
	_ = utils.TrimLeft(b, ' ')
	_ = utils.EqualFold(b, []byte("X"))
	_ = utils.Trim(" x ", ' ')
	_ = utils.TrimRight("x ", ' ')
	_ = utils.TrimLeft(" x", ' ')
	_ = utils.EqualFold("A", "a")
	_ = utils.ToString(b)
	_ = []byte("a")
	_ = utils.CopyString("b")
	_ = strings.TrimSuffix("/api", "/") + "/"
	_ = len(strings.TrimSuffix("/api", "/") + "/")
	_ = utils.Timestamp()
	_ = utils.Timestamp()
	_ = utils.UUIDv4()
)
`, readFile(t, file))
	assert.Equal(t, "Migrating utils imports\n", buf.String())
}

// A package of the project that is also named utils is not Fiber's: its calls stay as
// they are, and those of Fiber's utils are found under the name the file gives them.
func Test_MigrateUtilsImport_OnlyFibersUtils(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	own := writeTempFile(t, dir, `package main

import "example.com/app/internal/utils"

func f(m map[string]string) string {
	if utils.EqualFold(utils.Trim(" a "), utils.GetString(m, "a")) {
		return utils.TrimLeft("xa", "x")
	}
	return string(utils.GetBytes("b"))
}
`)
	aliased := filepath.Join(dir, "aliased.go")
	require.NoError(t, os.WriteFile(aliased, []byte(`package main

import fu "github.com/gofiber/fiber/v3/utils"

func g(b []byte) []byte {
	return fu.TrimRightBytes(fu.GetBytes(fu.GetString(b)), '/')
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateUtilsImport(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "example.com/app/internal/utils"

func f(m map[string]string) string {
	if utils.EqualFold(utils.Trim(" a "), utils.GetString(m, "a")) {
		return utils.TrimLeft("xa", "x")
	}
	return string(utils.GetBytes("b"))
}
`, readFile(t, own))
	assert.Equal(t, `package main

import fu "github.com/gofiber/utils/v2"

func g(b []byte) []byte {
	return fu.TrimRight([]byte(fu.ToString(b)), '/')
}
`, readFile(t, aliased))
}

func Test_MigrateUtilsImport_RemovesUnusedUtilsImport(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mutils")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "testing"
    "github.com/gofiber/fiber/v3/utils"
)

func foo(t *testing.T) {
    utils.AssertEqual(t, 1, 1)
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateUtilsImport(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "github.com/gofiber/utils/v2\"")
	// v2's AssertEqual stopped the test with tb.Fatal, as require does; assert goes on.
	assert.Contains(t, content, "github.com/stretchr/testify/require")
	assert.Contains(t, content, "require.Equal(t, 1, 1)")
	assert.NotContains(t, content, "utils.")
}

// The argument of an AddTrailingSlash written over several lines keeps its trailing comma.
func Test_MigrateUtilsImport_AddTrailingSlashMultiline(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3/utils"

var _ = utils.AddTrailingSlash(
	"/api",
)
`)

	require.NoError(t, v3.MigrateUtilsImport(newCmd(&bytes.Buffer{}), dir, nil, nil))

	assert.Contains(t, readFile(t, file), "var _ = strings.TrimSuffix(\n\t\"/api\", \"/\",\n) + \"/\"\n")
}
