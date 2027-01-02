package v3_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateAppTestConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mtestcfg")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "net/http/httptest"
)
func main() {
    app := fiber.New()
    req := httptest.NewRequest(fiber.MethodGet, "/", nil)
    _ = app.Test(req, 2000)
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateAppTestConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	// v2 failed a test that ran past its timeout; a TestConfig only does with FailOnTimeout.
	assert.Contains(t, content, "app.Test(req, fiber.TestConfig{Timeout: time.Duration(2000) * time.Millisecond, FailOnTimeout: true})")
	assert.Contains(t, content, "\"time\"")
	assert.Contains(t, buf.String(), "Migrating app.Test usages")
}

func Test_MigrateAppTestConfig_DisableTimeout(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mtestcfg")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "net/http/httptest"
)
func main() {
    app := fiber.New()
    req := httptest.NewRequest(fiber.MethodGet, "/", nil)
    _ = app.Test(req, -1)
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateAppTestConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})`)
	assert.Contains(t, buf.String(), "Migrating app.Test usages")
}

func Test_MigrateAppTestConfig_NoSecondArg(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mtestcfgsingle")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "net/http/httptest"
)
func main() {
    app := fiber.New()
    _, _ = app.Test(httptest.NewRequest("GET", "/", nil))
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateAppTestConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `app.Test(httptest.NewRequest("GET", "/", nil))`)
	assert.NotContains(t, content, "fiber.TestConfig")
	assert.NotContains(t, buf.String(), "Migrating app.Test usages")
}

func Test_MigrateAppTestConfig_Idempotent(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mtestcfgid")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "net/http/httptest"
)
func main() {
    app := fiber.New()
    req := httptest.NewRequest(fiber.MethodGet, "/", nil)
    timeoutMS := 2000
    _ = app.Test(req, timeoutMS)
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateAppTestConfig(cmd, dir, nil, nil))
	first := readFile(t, file)
	require.NoError(t, v3.MigrateAppTestConfig(cmd, dir, nil, nil))
	second := readFile(t, file)
	assert.Equal(t, first, second)
}

func Test_MigrateAppTestConfig_VariableTimeout(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mtestcfgvar")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "net/http/httptest"
)
func main() {
    app := fiber.New()
    req := httptest.NewRequest(fiber.MethodGet, "/", nil)
    timeoutMS := 250
    _ = app.Test(req, timeoutMS)
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateAppTestConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "app.Test(req, fiber.TestConfig{Timeout: time.Duration(timeoutMS) * time.Millisecond, FailOnTimeout: true})")
}

// The test file may import neither Fiber nor time, and may give Fiber another name: the
// config is written with the name the file uses, and the imports it needs are added.
func Test_MigrateAppTestConfig_Imports(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	plain := writeTempFile(t, dir, `package main

import (
	"net/http/httptest"
	"testing"
)

func TestApp(t *testing.T) {
	app := newApp()
	_, _ = app.Test(httptest.NewRequest("GET", "/", nil), 500)
}
`)
	aliased := filepath.Join(dir, "aliased_test.go")
	require.NoError(t, os.WriteFile(aliased, []byte(`package main

import (
	"net/http/httptest"
	"testing"
	"time"

	f "github.com/gofiber/fiber/v3"
)

func TestOther(t *testing.T) {
	app := f.New()
	_ = time.Second
	_, _ = app.Test(httptest.NewRequest("GET", "/", nil), -1)
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateAppTestConfig(newCmd(&buf), dir, nil, nil))

	content := readFile(t, plain)
	assert.Contains(t, content, "\t_, _ = app.Test(httptest.NewRequest(\"GET\", \"/\", nil), fiber.TestConfig{Timeout: time.Duration(500) * time.Millisecond, FailOnTimeout: true})\n")
	assert.Contains(t, content, "\t\"time\"\n")
	assert.Contains(t, content, "\t\"github.com/gofiber/fiber/v3\"\n")

	content = readFile(t, aliased)
	assert.Contains(t, content, "\t_, _ = app.Test(httptest.NewRequest(\"GET\", \"/\", nil), f.TestConfig{Timeout: 0, FailOnTimeout: false})\n")
	assert.NotContains(t, content, "\t\"github.com/gofiber/fiber/v3\"\n")
}

// In a package that does not import Fiber, only a Test of an app that the project's
// packages of Fiber give, by a function, a method, a variable or a field, takes a
// TestConfig: another type may have a method Test of its own.
func Test_MigrateAppTestConfig_OtherPackage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"server/server.go": `package server

import "github.com/gofiber/fiber/v3"

type Server struct {
	App *fiber.App
}

var Default = fiber.New()

func New() *fiber.App { return fiber.New() }

func NewWithErr() (*fiber.App, error) { return fiber.New(), nil }

func NewServer() *Server { return &Server{App: fiber.New()} }
`,
		"tests/api_test.go": `package tests

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/app/server"
)

type runner struct{}

func (runner) Test(*http.Request, int) (int, error) { return 0, nil }

func newRunner() runner { return runner{} }

func TestAPI(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	app := server.New()
	_, _ = app.Test(req, 500)
	other, _ := server.NewWithErr()
	_, _ = other.Test(req, 500)
	_, _ = server.New().Test(req, 500)
	srv := server.NewServer()
	_, _ = srv.App.Test(req, 500)
	_, _ = server.Default.Test(req, 500)
	run := newRunner()
	_, _ = run.Test(req, 500)
}
`,
	})

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateAppTestConfig(newCmd(&buf), dir, nil, nil))

	cfg := "fiber.TestConfig{Timeout: time.Duration(500) * time.Millisecond, FailOnTimeout: true}"
	assert.Equal(t, `package tests

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"example.com/app/server"

	"github.com/gofiber/fiber/v3"
)

type runner struct{}

func (runner) Test(*http.Request, int) (int, error) { return 0, nil }

func newRunner() runner { return runner{} }

func TestAPI(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	app := server.New()
	_, _ = app.Test(req, `+cfg+`)
	other, _ := server.NewWithErr()
	_, _ = other.Test(req, `+cfg+`)
	_, _ = server.New().Test(req, `+cfg+`)
	srv := server.NewServer()
	_, _ = srv.App.Test(req, `+cfg+`)
	_, _ = server.Default.Test(req, `+cfg+`)
	run := newRunner()
	_, _ = run.Test(req, 500)
}
`, readFile(t, filepath.Join(dir, "tests", "api_test.go")))
}

// An app is known by the name its package declares, from a variable a function of its package
// made, and through parentheses.
func Test_MigrateAppTestConfig_PackageNameAndMadeVar(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.25\n",
		"internal/httpserver/server.go": `package server

import "github.com/gofiber/fiber/v3"

func New() *fiber.App { return fiber.New() }
`,
		"internal/httpserver/default.go": `package server

var Default = New()
`,
		"tests/api_test.go": `package tests

import (
	"net/http/httptest"
	"testing"

	"example.com/app/internal/httpserver"
)

func TestAPI(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	_, _ = server.New().Test(req, 500)
	_, _ = server.Default.Test(req, 500)
	_, _ = (server.New)().Test(req, 500)
}
`,
	})

	require.NoError(t, v3.MigrateAppTestConfig(newCmd(&bytes.Buffer{}), dir, nil, nil))

	cfg := "fiber.TestConfig{Timeout: time.Duration(500) * time.Millisecond, FailOnTimeout: true}"
	content := readFile(t, filepath.Join(dir, "tests", "api_test.go"))
	assert.Contains(t, content, "\t_, _ = server.New().Test(req, "+cfg+")\n")
	assert.Contains(t, content, "\t_, _ = server.Default.Test(req, "+cfg+")\n")
	assert.Contains(t, content, "\t_, _ = (server.New)().Test(req, "+cfg+")\n")
}

// A timeout of 0 timed out at once in v2, where a TestConfig without a Timeout waits: the call
// gets a note instead of a guess.
func Test_MigrateAppTestConfig_ZeroTimeout(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"net/http/httptest"

	"github.com/gofiber/fiber/v2"
)

func main() {
	app := fiber.New()
	req := httptest.NewRequest(fiber.MethodGet, "/", nil)
	_, _ = app.Test(req, 0)
}
`)

	for range 2 {
		require.NoError(t, v3.MigrateAppTestConfig(newCmd(&bytes.Buffer{}), dir, nil, nil))
	}

	note := "// TODO: v2 timed out at once for a timeout of 0, where v3 waits without one for a TestConfig " +
		"with Timeout 0: give this Test the fiber.TestConfig it needs"
	content := readFile(t, file)
	assert.Equal(t, 1, strings.Count(content, note))
	assert.Contains(t, content, "\t"+note+"\n\t_, _ = app.Test(req, 0)\n")
}

// A forced rerun finds calls that have the TestConfig of v3 already: a conversion to it, and a
// variable, a parameter or a field of that type, stay as they are.
func Test_MigrateAppTestConfig_KeepsTestConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	calls := `func checks(app *f.App, req *http.Request, param f.TestConfig, s suite) {
	_, _ = app.Test(req, f.TestConfig(settings{Timeout: time.Second}))
	_, _ = app.Test(req, (f.TestConfig(settings{Timeout: time.Second})))
	made := f.TestConfig{Timeout: time.Second}
	_, _ = app.Test(req, made)
	converted := f.TestConfig(settings{Timeout: time.Second})
	_, _ = app.Test(req, converted)
	var declared f.TestConfig
	_, _ = app.Test(req, declared)
	_, _ = app.Test(req, param)
	_, _ = app.Test(req, s.cfg)
`
	file := writeTempFile(t, dir, `package main

import (
	"net/http"
	"time"

	f "github.com/gofiber/fiber/v3"
)

type settings struct {
	Timeout       time.Duration
	FailOnTimeout bool
}

type suite struct {
	cfg     f.TestConfig
	timeout int
}

`+calls+`	_, _ = app.Test(req, s.timeout)
	_, _ = app.Test(req, int(time.Second/time.Millisecond))
}
`)

	require.NoError(t, v3.MigrateAppTestConfig(newCmd(&bytes.Buffer{}), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, calls)
	// A timeout of v2 still moves, a conversion to another type included.
	assert.Contains(t, content, "app.Test(req, f.TestConfig{Timeout: time.Duration(s.timeout) * time.Millisecond, FailOnTimeout: true})")
	assert.Contains(t, content, "app.Test(req, f.TestConfig{Timeout: time.Duration(int(time.Second/time.Millisecond)) * time.Millisecond, FailOnTimeout: true})")

	require.NoError(t, v3.MigrateAppTestConfig(newCmd(&bytes.Buffer{}), dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}
