package v3_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateTrustedProxyConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mtpctest")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2"
func main() {
    app := fiber.New(fiber.Config{
        EnableTrustedProxyCheck: true,
        TrustedProxies: []string{"0.8.0.0"},
    })
    _ = app
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateTrustedProxyConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "TrustProxy:       true")
	assert.Contains(t, content, "TrustProxyConfig: fiber.TrustProxyConfig{Proxies: []string{\"0.8.0.0\"}},")
	assert.Contains(t, buf.String(), "Migrating trusted proxy config")
}

func Test_MigrateTrustedProxyConfig_AnyValue(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import f "github.com/gofiber/fiber/v3"

var proxies = []string{"10.0.0.1"}

func main() {
	app := f.New(f.Config{
		EnableTrustedProxyCheck: true,
		TrustedProxies: []string{
			"10.0.0.0/8",
			"127.0.0.1",
		},
		ProxyHeader: f.HeaderXForwardedFor,
	})
	cfg := f.Config{TrustedProxies: proxies, EnableTrustedProxyCheck: true}
	cfg.TrustedProxies = append(cfg.TrustedProxies, "::1")
	_, _ = app, cfg
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateTrustedProxyConfig(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import f "github.com/gofiber/fiber/v3"

var proxies = []string{"10.0.0.1"}

func main() {
	app := f.New(f.Config{
		TrustProxy: true,
		TrustProxyConfig: f.TrustProxyConfig{Proxies: []string{
			"10.0.0.0/8",
			"127.0.0.1",
		}},
		ProxyHeader: f.HeaderXForwardedFor,
	})
	cfg := f.Config{TrustProxyConfig: f.TrustProxyConfig{Proxies: proxies}, TrustProxy: true}
	cfg.TrustProxyConfig.Proxies = append(cfg.TrustProxyConfig.Proxies, "::1")
	_, _ = app, cfg
}
`, readFile(t, file))
	assert.Equal(t, "Migrating trusted proxy config\n", buf.String())
}

// v2 read ProxyHeader from every client unless EnableTrustedProxyCheck was set; v3 reads
// it only from trusted proxies, so c.IP() changes. The config is left as v3 has it, with
// a note.
func Test_MigrateTrustedProxyConfig_ProxyHeaderNote(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	app := fiber.New(fiber.Config{
		ProxyHeader: fiber.HeaderXForwardedFor,
	})
	_ = app
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateTrustedProxyConfig(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3"

func main() {
	app := fiber.New(fiber.Config{
		// TODO: v3 reads ProxyHeader only from a proxy that TrustProxy and TrustProxyConfig trust; v2 read it from every client
		ProxyHeader: fiber.HeaderXForwardedFor,
	})
	_ = app
}
`, readFile(t, file))

	// A second run leaves the note as it is.
	require.NoError(t, v3.MigrateTrustedProxyConfig(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, 1, strings.Count(readFile(t, file), "TODO: v3 reads ProxyHeader"))
}

// A field of the project's own settings that happens to share a name with a field of v2's
// fiber.Config is not renamed: only a selector on a fiber.Config is.
func Test_MigrateTrustedProxyConfig_OnlyFiberConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

type settings struct {
	TrustedProxies          []string
	EnableTrustedProxyCheck bool
	CompressedFileSuffix    string
}

func newApp(cfg settings, base fiber.Config) *fiber.App {
	conf := fiber.Config{
		EnableTrustedProxyCheck: cfg.EnableTrustedProxyCheck,
		TrustedProxies:          cfg.TrustedProxies,
		CompressedFileSuffix:    cfg.CompressedFileSuffix,
	}
	base.TrustedProxies = cfg.TrustedProxies
	base.CompressedFileSuffix = cfg.CompressedFileSuffix
	app := fiber.New(conf)
	_ = app.Config().EnableTrustedProxyCheck
	return app
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateTrustedProxyConfig(newCmd(&buf), dir, nil, nil))
	require.NoError(t, v3.MigrateAppConfigFields(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3"

type settings struct {
	TrustedProxies          []string
	EnableTrustedProxyCheck bool
	CompressedFileSuffix    string
}

func newApp(cfg settings, base fiber.Config) *fiber.App {
	conf := fiber.Config{
		TrustProxy:             cfg.EnableTrustedProxyCheck,
		TrustProxyConfig:       fiber.TrustProxyConfig{Proxies: cfg.TrustedProxies},
		CompressedFileSuffixes: map[string]string{"gzip": cfg.CompressedFileSuffix},
	}
	base.TrustProxyConfig.Proxies = cfg.TrustedProxies
	base.CompressedFileSuffixes = map[string]string{"gzip": cfg.CompressedFileSuffix}
	app := fiber.New(conf)
	_ = app.Config().TrustProxy
	return app
}
`, readFile(t, file))
}

// A method Config of the project's own type is not the Config of an app: the fields of what
// it returns keep their names. The Config of an app the file shows is migrated.
func Test_MigrateTrustedProxyConfig_ConfigOfOtherType(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

type settings struct {
	TrustedProxies       []string
	CompressedFileSuffix string
}

type Server struct{ cfg settings }

func (s *Server) Config() *settings { return &s.cfg }

type handler struct{ app *fiber.App }

func newApp() *fiber.App { return fiber.New() }

func run(srv *Server, h handler, c fiber.Ctx) {
	_ = srv.Config().TrustedProxies
	srv.Config().CompressedFileSuffix = ".gz"
	_ = h.app.Config().EnableTrustedProxyCheck
	_ = c.App().Config().TrustedProxies
	_ = fiber.New().Config().TrustedProxies
	app := newApp()
	_ = app.Config().TrustedProxies
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateTrustedProxyConfig(newCmd(&buf), dir, nil, nil))
	require.NoError(t, v3.MigrateAppConfigFields(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `
	_ = srv.Config().TrustedProxies
	srv.Config().CompressedFileSuffix = ".gz"
	_ = h.app.Config().TrustProxy
	_ = c.App().Config().TrustProxyConfig.Proxies
	_ = fiber.New().Config().TrustProxyConfig.Proxies
	app := newApp()
	_ = app.Config().TrustProxyConfig.Proxies
`)
}
