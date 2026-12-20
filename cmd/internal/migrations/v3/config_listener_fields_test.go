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

func Test_MigrateConfigListenerFields(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mconf")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file1 := filepath.Join(dir, "app.go")
	require.NoError(t, os.WriteFile(file1, []byte(`package main
import "github.com/gofiber/fiber/v2"
func newApp() *fiber.App {
    return fiber.New(fiber.Config{
        Prefork: true,
        Network: "tcp",
        DisableStartupMessage: true,
        EnablePrintRoutes: true,
    })
}`), 0o600))

	file2 := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(file2, []byte(`package main
func main() {
    app := newApp()
    app.Listen(":3000")
}`), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))

	content := readFile(t, file1)
	assert.NotContains(t, content, "Prefork")
	assert.NotContains(t, content, "Network")
	assert.NotContains(t, content, "DisableStartupMessage")
	assert.NotContains(t, content, "EnablePrintRoutes")
	content2 := readFile(t, file2)
	assert.Contains(t, content2, "fiber.ListenConfig{")
	assert.Contains(t, content2, "EnablePrefork: true")
	assert.Contains(t, content2, "ListenerNetwork: \"tcp\"")
	assert.Contains(t, content2, "DisableStartupMessage: true")
	assert.Contains(t, content2, "EnablePrintRoutes: true")
	assert.Contains(t, buf.String(), "Migrating listener related config fields")
}

func Test_MigrateConfigListenerFields_PreserveFormatting(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mconf_format")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func newApp() *fiber.App {
    var engine any
    return fiber.New(fiber.Config{
        Views:       engine,
        ViewsLayout: "layouts/main",
        Prefork:     true,
    })
}
func main() {
    _ = newApp().Listen(":3000")
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\tViews:       engine,\n\t\tViewsLayout: \"layouts/main\",\n\t})")
	assert.Contains(t, buf.String(), "Migrating listener related config fields")
}

func Test_MigrateConfigListenerFields_ExistingListenConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mconf2")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file1 := filepath.Join(dir, "app.go")
	require.NoError(t, os.WriteFile(file1, []byte(`package main
import "github.com/gofiber/fiber/v2"
func newApp() *fiber.App {
    return fiber.New(fiber.Config{
        Prefork: true,
        Network: "tcp",
        DisableStartupMessage: true,
        EnablePrintRoutes: true,
    })
}`), 0o600))

	file2 := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(file2, []byte(`package main
import "github.com/gofiber/fiber/v2"
func main() {
    app := newApp()
    app.Listen(":3000", fiber.ListenConfig{EnablePrefork: true})
}`), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))

	content1 := readFile(t, file1)
	assert.NotContains(t, content1, "Prefork")
	assert.NotContains(t, content1, "Network")
	assert.NotContains(t, content1, "DisableStartupMessage")
	assert.NotContains(t, content1, "EnablePrintRoutes")

	content2 := readFile(t, file2)
	assert.Contains(t, content2, "EnablePrefork: true")
	assert.Contains(t, content2, "ListenerNetwork: \"tcp\"")
	assert.Contains(t, content2, "DisableStartupMessage: true")
	assert.Contains(t, content2, "EnablePrintRoutes: true")
	assert.Contains(t, buf.String(), "Migrating listener related config fields")
}

func Test_MigrateConfigListenerFields_NestedAddr(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mconf3")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file1 := filepath.Join(dir, "app.go")
	require.NoError(t, os.WriteFile(file1, []byte(`package main
import "github.com/gofiber/fiber/v2"
func newApp() *fiber.App {
    return fiber.New(fiber.Config{
        DisableStartupMessage: true,
    })
}`), 0o600))

	file2 := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(file2, []byte(`package main
import (
    "github.com/gofiber/fiber/v2"
    "net"
)
func main() {
    app := newApp()
    app.Listen(net.JoinHostPort("localhost", "3000"))
}`), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))

	content := readFile(t, file1)
	assert.NotContains(t, content, "DisableStartupMessage")
	content2 := readFile(t, file2)
	assert.Contains(t, content2, `app.Listen(net.JoinHostPort("localhost", "3000"), fiber.ListenConfig{DisableStartupMessage: true})`)
	assert.Contains(t, buf.String(), "Migrating listener related config fields")
}

func Test_MigrateConfigListenerFields_Idempotent(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mconfidem")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file1 := filepath.Join(dir, "app.go")
	require.NoError(t, os.WriteFile(file1, []byte(`package main
import "github.com/gofiber/fiber/v2"
func newApp() *fiber.App {
    return fiber.New(fiber.Config{
        Prefork: true,
        Network: "tcp",
        DisableStartupMessage: true,
        EnablePrintRoutes: true,
    })
}`), 0o600))

	file2 := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(file2, []byte(`package main
func main() {
    app := newApp()
    app.Listen(":3000")
}`), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))
	first1 := readFile(t, file1)
	first2 := readFile(t, file2)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))
	second1 := readFile(t, file1)
	second2 := readFile(t, file2)
	assert.Equal(t, first1, second1)
	assert.Equal(t, first2, second2)
}

func Test_MigrateConfigListenerFields_SingleFile(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mconf_single")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func main() {
    app := fiber.New(fiber.Config{
        Prefork: true,
        Network: "tcp",
        DisableStartupMessage: true,
        EnablePrintRoutes: true,
    })
    app.Listen(":3000")
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "fiber.ListenConfig{EnablePrefork: true, ListenerNetwork: \"tcp\", DisableStartupMessage: true, EnablePrintRoutes: true}")
	assert.Contains(t, buf.String(), "Migrating listener related config fields")
}

func Test_MigrateConfigListenerFields_InlineConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mconf_inline")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func main() {
    app := fiber.New(fiber.Config{DisableStartupMessage: true})
    go app.Listen(":3000")
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "fiber.New(fiber.Config{})")
	assert.Contains(t, content, `go app.Listen(":3000", fiber.ListenConfig{DisableStartupMessage: true})`)
	assert.Contains(t, buf.String(), "Migrating listener related config fields")
}

func Test_MigrateConfigListenerFields_WithComment(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mconf_comment")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
var prod bool
func main() {
    app := fiber.New(fiber.Config{
        Prefork: prod, // comment
    })
    app.Listen(":3000")
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "fiber.New(fiber.Config{})")
	assert.NotContains(t, content, "// comment")
	assert.Contains(t, content, `app.Listen(":3000", fiber.ListenConfig{EnablePrefork: prod})`)
	assert.Contains(t, buf.String(), "Migrating listener related config fields")
}

func Test_MigrateConfigListenerFields_WithErrorHandler(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mconf_errhandler")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file1 := filepath.Join(dir, "app.go")
	require.NoError(t, os.WriteFile(file1, []byte(`package main
import (
    "github.com/gofiber/fiber/v2"
    "net/http"
)
func newApp() *fiber.App {
    var timesHandlingError int
    return fiber.New(fiber.Config{
        ErrorHandler: func(ctx *fiber.Ctx, err error) error {
            timesHandlingError++
            if err != nil {
                return fiber.NewError(http.StatusInternalServerError, err.Error())
            }
            return nil
        },
        Prefork: true,
    })
}`), 0o600))

	file2 := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(file2, []byte(`package main
func main() {
    app := newApp()
    app.Listen(":3000")
}`), 0o600))

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateConfigListenerFields(cmd, dir, nil, nil))

	content1 := readFile(t, file1)
	assert.Contains(t, content1, "ErrorHandler: func(ctx *fiber.Ctx, err error) error {")
	assert.NotContains(t, content1, "Prefork:")

	content2 := readFile(t, file2)
	assert.Contains(t, content2, `app.Listen(":3000", fiber.ListenConfig{EnablePrefork: true})`)
	assert.Contains(t, buf.String(), "Migrating listener related config fields")
}

// Each app keeps its own listener settings: those of one app never reach the Listen of
// another, and a Network is not dropped.
func Test_MigrateConfigListenerFields_TwoApps(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"net"

	"github.com/gofiber/fiber/v3"
)

func api() error {
	app := fiber.New(fiber.Config{Prefork: true, AppName: "api"})
	return app.Listen(":3000")
}

func admin(ln net.Listener) error {
	app := fiber.New(fiber.Config{
		Network:               "unix",
		DisableStartupMessage: true,
	})
	_ = app.Listener(ln)
	return app.Listen("admin.sock")
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"net"

	"github.com/gofiber/fiber/v3"
)

func api() error {
	app := fiber.New(fiber.Config{AppName: "api"})
	return app.Listen(":3000", fiber.ListenConfig{EnablePrefork: true})
}

func admin(ln net.Listener) error {
	app := fiber.New(fiber.Config{})
	_ = app.Listener(ln, fiber.ListenConfig{ListenerNetwork: "unix", DisableStartupMessage: true})
	return app.Listen("admin.sock", fiber.ListenConfig{ListenerNetwork: "unix", DisableStartupMessage: true})
}
`, readFile(t, file))
	assert.Equal(t, "Migrating listener related config fields\n", buf.String())
}

// A config held in a variable reaches the Listen of the app made from it.
func Test_MigrateConfigListenerFields_ConfigVariable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	cfg := fiber.Config{DisableStartupMessage: true}
	app := fiber.New(cfg)
	_ = app.Listen(":3000")
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	cfg := fiber.Config{}
	app := fiber.New(cfg)
	_ = app.Listen(":3000", fiber.ListenConfig{DisableStartupMessage: true})
}
`, readFile(t, file))
}

// The config of an app made in a test, which never listens, does not reach the Listen of
// the app of the program; its fields are only dropped.
func Test_MigrateConfigListenerFields_TestConfigStays(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	main := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(main, []byte(`package main

import "github.com/gofiber/fiber/v3"

func main() {
	app := fiber.New()
	_ = app.Listen(":3000")
}
`), 0o600))
	test := filepath.Join(dir, "main_test.go")
	require.NoError(t, os.WriteFile(test, []byte(`package main

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
)

func TestApp(t *testing.T) {
	app := fiber.New(fiber.Config{DisableStartupMessage: true, AppName: "test"})
	_, _ = app.Test(httptest.NewRequest("GET", "/", nil))
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	assert.Contains(t, readFile(t, main), "\t_ = app.Listen(\":3000\")\n")
	assert.Contains(t, readFile(t, test), "\tapp := fiber.New(fiber.Config{AppName: \"test\"})\n")
}

// When the configs of apps that are listened elsewhere disagree, nothing says which Listen
// is whose: the settings are left as notes and the Listen calls as they were.
func Test_MigrateConfigListenerFields_Ambiguous(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	apps := filepath.Join(dir, "apps.go")
	require.NoError(t, os.WriteFile(apps, []byte(`package main

import "github.com/gofiber/fiber/v3"

func newAPI() *fiber.App {
	return fiber.New(fiber.Config{
		Prefork: true,
	})
}

func newAdmin() *fiber.App {
	return fiber.New(fiber.Config{
		DisableStartupMessage: true,
	})
}
`), 0o600))
	main := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(main, []byte(`package main

func main() {
	go newAdmin().Listen(":9000")
	_ = newAPI().Listen(":3000")
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3"

func newAPI() *fiber.App {
	return fiber.New(fiber.Config{
		// TODO: migrate Prefork: true (EnablePrefork: true in the fiber.ListenConfig of this app's Listen)
	})
}

func newAdmin() *fiber.App {
	return fiber.New(fiber.Config{
		// TODO: migrate DisableStartupMessage: true (DisableStartupMessage: true in the fiber.ListenConfig of this app's Listen)
	})
}
`, readFile(t, apps))
	assert.Equal(t, `package main

func main() {
	go newAdmin().Listen(":9000")
	_ = newAPI().Listen(":3000")
}
`, readFile(t, main))
}

// A Listen in a file that does not import Fiber gets the import with the config.
func Test_MigrateConfigListenerFields_AddsImport(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.go"), []byte(`package main

import "github.com/gofiber/fiber/v3"

func newApp() *fiber.App {
	return fiber.New(fiber.Config{Prefork: true})
}
`), 0o600))
	main := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(main, []byte(`package main

import "log"

func main() {
	app := newApp()
	log.Fatal(app.Listen(":3000"))
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	content := readFile(t, main)
	assert.Contains(t, content, "\tlog.Fatal(app.Listen(\":3000\", fiber.ListenConfig{EnablePrefork: true}))\n")
	assert.Contains(t, content, "\t\"github.com/gofiber/fiber/v3\"\n")
}

// Settings reach a Listen in another function only when their values mean the same there:
// a literal or a constant of Fiber, written with the name that file gives Fiber. A value
// such as a field of a parameter is left as a note.
func Test_MigrateConfigListenerFields_PortableValues(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	apps := filepath.Join(dir, "apps.go")
	require.NoError(t, os.WriteFile(apps, []byte(`package main

import "github.com/gofiber/fiber/v3"

type settings struct{ Prefork bool }

func newAPI() *fiber.App {
	return fiber.New(fiber.Config{Network: fiber.NetworkTCP4, DisableStartupMessage: true})
}
`), 0o600))
	main := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(main, []byte(`package main

import f "github.com/gofiber/fiber/v3"

var _ f.Map

func main() {
	_ = newAPI().Listen(":3000")
}
`), 0o600))

	other := t.TempDir()
	adminApps := filepath.Join(other, "apps.go")
	require.NoError(t, os.WriteFile(adminApps, []byte(`package main

import "github.com/gofiber/fiber/v3"

type settings struct{ Prefork bool }

func newAdmin(cfg settings) *fiber.App {
	return fiber.New(fiber.Config{
		Prefork: cfg.Prefork,
	})
}
`), 0o600))
	adminMain := filepath.Join(other, "main.go")
	require.NoError(t, os.WriteFile(adminMain, []byte(`package main

func main() {
	_ = newAdmin(settings{Prefork: true}).Listen(":9000")
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), other, nil, nil))

	assert.Contains(t, readFile(t, apps), "\treturn fiber.New(fiber.Config{})\n")
	assert.Contains(t, readFile(t, main), "\t_ = newAPI().Listen(\":3000\", f.ListenConfig{ListenerNetwork: f.NetworkTCP4, DisableStartupMessage: true})\n")
	assert.Contains(t, readFile(t, adminApps),
		"\t\t// TODO: migrate Prefork: cfg.Prefork (EnablePrefork: cfg.Prefork in the fiber.ListenConfig of this app's Listen)\n")
	assert.Contains(t, readFile(t, adminMain), "\t_ = newAdmin(settings{Prefork: true}).Listen(\":9000\")\n")
}

// The settings of an app listened in another file reach a Listen of the same package only: a
// Listen of another package, which may be one of anything, gets nothing, and the settings are
// left as a note.
func Test_MigrateConfigListenerFields_OtherPackage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	app := filepath.Join(dir, "app", "app.go")
	require.NoError(t, os.MkdirAll(filepath.Dir(app), 0o750))
	require.NoError(t, os.WriteFile(app, []byte(`package app

import "github.com/gofiber/fiber/v3"

func New() *fiber.App {
	return fiber.New(fiber.Config{Prefork: true})
}
`), 0o600))
	worker := filepath.Join(dir, "worker", "worker.go")
	require.NoError(t, os.MkdirAll(filepath.Dir(worker), 0o750))
	workerContent := `package worker

type Queue struct{}

func (Queue) Listen(name string) error { return nil }

func Run(w Queue) error {
	return w.Listen("jobs")
}
`
	require.NoError(t, os.WriteFile(worker, []byte(workerContent), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, workerContent, readFile(t, worker))
	assert.Contains(t, readFile(t, app), "// TODO: migrate Prefork: true (EnablePrefork: true in the fiber.ListenConfig of this app's Listen)")
}

// A setting moves from the config to the Listen of its app only when it means the same there:
// a constant, or a variable that the function does not set again. Another value is read where
// the config is made, so it is left as a note.
func Test_MigrateConfigListenerFields_ValueSetAgain(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func run() {
	prefork := true
	app := fiber.New(fiber.Config{Prefork: prefork})
	prefork = false
	app.Listen(":3000")
}

func param(prefork bool) {
	app := fiber.New(fiber.Config{Prefork: prefork})
	app.Listen(":3001")
}

func call() {
	app := fiber.New(fiber.Config{Prefork: decide()})
	app.Listen(":3002")
}

func decide() bool { return true }
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	// The note is the only read left of prefork: a blank read keeps the function compiling.
	assert.Contains(t, content, "\t// TODO: migrate Prefork: prefork (EnablePrefork: prefork in the fiber.ListenConfig of this app's Listen)\n"+
		"\t_ = prefork\n\tapp := fiber.New(fiber.Config{})\n\tprefork = false\n")
	assert.Contains(t, content, "\tapp.Listen(\":3000\")\n")
	assert.Contains(t, content, "\tapp.Listen(\":3001\", fiber.ListenConfig{EnablePrefork: prefork})\n")
	assert.Contains(t, content, "\t// TODO: migrate Prefork: decide() (EnablePrefork: decide() in the fiber.ListenConfig of this app's Listen)\n")
	assert.Contains(t, content, "\tapp.Listen(\":3002\")\n")
}

// Configs that disagree about one Listen leave notes; configs that agree reach it once.
func Test_MigrateConfigListenerFields_SeveralConfigsOneListen(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func run(prod bool) {
	var app *fiber.App
	if prod {
		app = fiber.New(fiber.Config{Prefork: true})
	} else {
		app = fiber.New(fiber.Config{Prefork: false})
	}
	app.Listen(":3000")
}

func dev(prod bool) {
	var app *fiber.App
	if prod {
		app = fiber.New(fiber.Config{Prefork: true})
	} else {
		app = fiber.New()
	}
	app.Listen(":3002")
}

func again() {
	app := fiber.New(fiber.Config{Prefork: true})
	app = fiber.New(fiber.Config{Prefork: true})
	app.Listen(":3001", fiber.ListenConfig{})
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "// TODO: migrate Prefork: true (EnablePrefork: true in the fiber.ListenConfig of this app's Listen)")
	assert.Contains(t, content, "// TODO: migrate Prefork: false (EnablePrefork: false in the fiber.ListenConfig of this app's Listen)")
	assert.Contains(t, content, "\tapp.Listen(\":3000\")\n")
	assert.Contains(t, content, "\tapp.Listen(\":3001\", fiber.ListenConfig{EnablePrefork: true})\n")
	assert.Contains(t, content, "\tapp.Listen(\":3002\")\n")
}

// An app listened in its own function may be listened in another one too: its config keeps a note.
func Test_MigrateConfigListenerFields_BoundAppListenedElsewhere(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	app := fiber.New(fiber.Config{Prefork: true})
	go startTLS(app)
	app.Listen(":3000")
}

func startTLS(app *fiber.App) {
	app.Listen(":443", fiber.ListenConfig{CertFile: "cert.pem", CertKeyFile: "key.pem"})
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t// TODO: migrate Prefork: true (EnablePrefork: true in the fiber.ListenConfig of this app's Listen)\n\tapp := fiber.New(fiber.Config{})\n")
	assert.Contains(t, content, "\tapp.Listen(\":3000\", fiber.ListenConfig{EnablePrefork: true})\n")
	assert.Contains(t, content, "\tapp.Listen(\":443\", fiber.ListenConfig{CertFile: \"cert.pem\", CertKeyFile: \"key.pem\"})\n")
}

// Two Listen calls on receivers of one name are two targets: the settings stay a note.
func Test_MigrateConfigListenerFields_SameReceiverNameTwice(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	apps := filepath.Join(dir, "apps.go")
	require.NoError(t, os.WriteFile(apps, []byte(`package main

import "github.com/gofiber/fiber/v3"

func newPublic() *fiber.App {
	return fiber.New(fiber.Config{Prefork: true})
}

func newAdmin() *fiber.App {
	return fiber.New()
}
`), 0o600))
	main := filepath.Join(dir, "main.go")
	mainContent := `package main

import "github.com/gofiber/fiber/v3"

func runPublic(app *fiber.App) { _ = app.Listen(":3000") }

func runAdmin(app *fiber.App) { _ = app.Listen(":9000") }

func main() {
	go runAdmin(newAdmin())
	runPublic(newPublic())
}
`
	require.NoError(t, os.WriteFile(main, []byte(mainContent), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, mainContent, readFile(t, main))
	assert.Contains(t, readFile(t, apps), "// TODO: migrate Prefork: true (EnablePrefork: true in the fiber.ListenConfig of this app's Listen)")
}

// A _test.go file is a test whether or not it imports testing.
func Test_MigrateConfigListenerFields_TestHelperFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	main := filepath.Join(dir, "main.go")
	mainContent := `package main

import "github.com/gofiber/fiber/v3"

func run(app *fiber.App) { _ = app.Listen(":3000") }

func main() { run(fiber.New()) }
`
	require.NoError(t, os.WriteFile(main, []byte(mainContent), 0o600))
	helper := filepath.Join(dir, "helper_test.go")
	require.NoError(t, os.WriteFile(helper, []byte(`package main

import "github.com/gofiber/fiber/v3"

func newTestApp() *fiber.App {
	return fiber.New(fiber.Config{Prefork: true})
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, mainContent, readFile(t, main))
	assert.Contains(t, readFile(t, helper), "\treturn fiber.New(fiber.Config{})\n")
}

// A setting dropped without a note keeps the read of its local variable too.
func Test_MigrateConfigListenerFields_DroppedLocal(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "helper_test.go")
	require.NoError(t, os.WriteFile(file, []byte(`package main

import "github.com/gofiber/fiber/v3"

func newTestApp() *fiber.App {
	quiet := true
	return fiber.New(fiber.Config{DisableStartupMessage: quiet})
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	assert.Contains(t, readFile(t, file), "\t_ = quiet\n\treturn fiber.New(fiber.Config{})\n")
}

// Every variable the dropped value reads stays read, from a closure of its function too.
func Test_MigrateConfigListenerFields_DroppedLocalShapes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "helper_test.go")
	require.NoError(t, os.WriteFile(file, []byte(`package main

import "github.com/gofiber/fiber/v3"

func newTestApp() *fiber.App {
	quiet := true
	return func() *fiber.App {
		return fiber.New(fiber.Config{DisableStartupMessage: quiet})
	}()
}

func newPointerApp() *fiber.App {
	prefork := new(bool)
	return fiber.New(fiber.Config{Prefork: *prefork})
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t\t_ = quiet\n\t\treturn fiber.New(fiber.Config{})\n")
	assert.Contains(t, content, "\t_ = prefork\n\treturn fiber.New(fiber.Config{})\n")
}

// A Listen of an app the file makes without listener settings is accounted for: it leaves the
// config of another app without a note.
func Test_MigrateConfigListenerFields_OtherAppMadeHere(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	app := fiber.New(fiber.Config{Prefork: true})
	go startMetrics()
	_ = app.Listen(":3000")
}

func startMetrics() {
	m := fiber.New()
	_ = m.Listen(":9090")
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TODO")
	assert.Contains(t, content, "\t_ = app.Listen(\":3000\", fiber.ListenConfig{EnablePrefork: true})\n")
	assert.Contains(t, content, "\t_ = m.Listen(\":9090\")\n")
}

// A config of the package that an app is made from reaches its Listen, in its file or another.
func Test_MigrateConfigListenerFields_PackageConfigVar(t *testing.T) {
	t.Parallel()

	same := t.TempDir()
	sameFile := writeTempFile(t, same, `package main

import "github.com/gofiber/fiber/v3"

var cfg = fiber.Config{Prefork: true}

func main() {
	app := fiber.New(cfg)
	app.Listen(":3000")
}
`)
	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, "config.go"), []byte(`package main

import "github.com/gofiber/fiber/v3"

var Cfg = fiber.Config{Prefork: true}
`), 0o600))
	otherMain := filepath.Join(other, "main.go")
	require.NoError(t, os.WriteFile(otherMain, []byte(`package main

import "github.com/gofiber/fiber/v3"

func main() {
	app := fiber.New(Cfg)
	app.Listen(":3000")
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), same, nil, nil))
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), other, nil, nil))

	for _, file := range []string{sameFile, otherMain} {
		content := readFile(t, file)
		assert.Contains(t, content, "\tapp.Listen(\":3000\", fiber.ListenConfig{EnablePrefork: true})\n", file)
		assert.NotContains(t, content, "TODO", file)
	}
}

// A variable that the dropped value declares itself is not read in front of it.
func Test_MigrateConfigListenerFields_DroppedValueDeclares(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "helper_test.go")
	require.NoError(t, os.WriteFile(file, []byte(`package main

import (
	"os"

	"github.com/gofiber/fiber/v3"
)

func newTestApp() *fiber.App {
	return fiber.New(fiber.Config{Prefork: func() bool { v := os.Getenv("PREFORK"); return v == "1" }()})
}
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateConfigListenerFields(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\treturn fiber.New(fiber.Config{})\n")
	assert.NotContains(t, content, "_ = v")
}
