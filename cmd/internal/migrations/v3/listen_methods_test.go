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

func Test_MigrateListenMethods(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mlisten")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2"
    "crypto/tls"
)
func main() {
    app := fiber.New()
    cert, _ := tls.LoadX509KeyPair("cert.pem", "key.pem")
    app.ListenTLS(":443", "cert.pem", "key.pem")
    app.ListenTLSWithCertificate(":443", cert)
    app.ListenMutualTLS(":443", "cert.pem", "key.pem", "ca.pem")
    app.ListenMutualTLSWithCertificate(":443", cert, "ca.pem")
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateListenMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "ListenTLS(")
	assert.NotContains(t, content, "ListenTLSWithCertificate(")
	assert.NotContains(t, content, "ListenMutualTLS(")
	assert.NotContains(t, content, "ListenMutualTLSWithCertificate(")
	assert.Equal(t, 4, strings.Count(content, ".Listen("))
	assert.Contains(t, buf.String(), "Migrating listen methods")
}

func Test_MigrateListenMethods_SkipNonFiber(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mlistenskip")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
type server struct{}
func (server) ListenTLS(a, b, c string) {}
func (server) ListenTLSWithCertificate(a string, b struct{}) {}
func (server) ListenMutualTLS(a, b, c, d string) {}
func (server) ListenMutualTLSWithCertificate(a string, b struct{}, c string) {}
func main() {
    var s server
    cert := struct{}{}
    s.ListenTLS(":443", "cert.pem", "key.pem")
    s.ListenTLSWithCertificate(":443", cert)
    s.ListenMutualTLS(":443", "cert.pem", "key.pem", "ca.pem")
    s.ListenMutualTLSWithCertificate(":443", cert, "ca.pem")
}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateListenMethods(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "s.ListenTLS(")
	assert.Contains(t, content, "s.ListenTLSWithCertificate(")
	assert.Contains(t, content, "s.ListenMutualTLS(")
	assert.Contains(t, content, "s.ListenMutualTLSWithCertificate(")
	assert.NotContains(t, buf.String(), "Migrating listen methods")
}

// Each TLS helper of v2 is a Listen with the ListenConfig that sets up the same TLS.
func Test_MigrateListenMethods_ListenConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"crypto/tls"
	"crypto/x509"

	"github.com/gofiber/fiber/v3"
)

func main() {
	app := fiber.New()
	var cert tls.Certificate
	pool := x509.NewCertPool()
	_ = app.ListenTLS(":443", "cert.pem", "key.pem")
	_ = app.ListenMutualTLS(":443", "cert.pem", "key.pem", "ca.pem")
	_ = app.ListenTLSWithCertificate(":443", cert)
	_ = app.ListenMutualTLSWithCertificate(":443", cert, pool)
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateListenMethods(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"crypto/tls"
	"crypto/x509"

	"github.com/gofiber/fiber/v3"
)

func main() {
	app := fiber.New()
	var cert tls.Certificate
	pool := x509.NewCertPool()
	_ = app.Listen(":443", fiber.ListenConfig{CertFile: "cert.pem", CertKeyFile: "key.pem"})
	_ = app.Listen(":443", fiber.ListenConfig{CertFile: "cert.pem", CertKeyFile: "key.pem", CertClientFile: "ca.pem"})
	_ = app.Listen(":443", fiber.ListenConfig{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}})
	_ = app.Listen(":443", fiber.ListenConfig{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}})
}
`, readFile(t, file))
	assert.Equal(t, "Migrating listen methods\n", buf.String())
}

// The app may come from another package, the file may give Fiber another name, and it
// may not import crypto/tls: the imports the new code needs are added.
func Test_MigrateListenMethods_Imports(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"example.com/app/server"
	"example.com/app/certs"
)

func main() {
	s := server.New()
	_ = s.App.ListenTLSWithCertificate(":443", certs.Load())
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateListenMethods(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t_ = s.App.Listen(\":443\", fiber.ListenConfig{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certs.Load()}}})\n")
	assert.Contains(t, content, "\t\"crypto/tls\"\n")
	assert.Contains(t, content, "\t\"github.com/gofiber/fiber/v3\"\n")
}

// A TLS helper called on a type of the project that declares a method of that name, in any of
// its files, is no helper of Fiber: it stays. A Fiber app the file shows is one, by its variable
// or by the field that holds it, is migrated all the same.
func Test_MigrateListenMethods_ProjectMethod(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"server.go": `package main

type Server struct{}

func (s *Server) ListenTLS(addr, cert, key string) error { return nil }
`,
		"main.go": `package main

import "github.com/gofiber/fiber/v3"

type service struct {
	App *fiber.App
}

func run(srv *Server, s *service) {
	_ = srv.ListenTLS(":8443", "cert.pem", "key.pem")
	app := fiber.New()
	_ = app.ListenTLS(":443", "cert.pem", "key.pem")
	_ = s.App.ListenTLS(":444", "cert.pem", "key.pem")
}
`,
	})

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateListenMethods(newCmd(&buf), dir, nil, nil))

	content := readFile(t, filepath.Join(dir, "main.go"))
	assert.Contains(t, content, `_ = srv.ListenTLS(":8443", "cert.pem", "key.pem")`)
	assert.Contains(t, content, `_ = app.Listen(":443", fiber.ListenConfig{CertFile: "cert.pem", CertKeyFile: "key.pem"})`)
	assert.Contains(t, content, `_ = s.App.Listen(":444", fiber.ListenConfig{CertFile: "cert.pem", CertKeyFile: "key.pem"})`)
}

// v2 refused to listen without a certificate and a key, and ListenMutualTLS without the file of
// its client CAs, where a ListenConfig of v3 without them listens in plain text, or without
// asking for client certificates. Paths that may be empty keep that check; literal ones need
// none.
func Test_MigrateListenMethods_EmptyPaths(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func run(cert, key, ca string) {
	app := fiber.New()
	_ = app.ListenTLS(":443", cert, key)
	_ = app.ListenMutualTLS(":444", "cert.pem", "key.pem", ca)
	_ = app.ListenTLS(":445", "cert.pem", "key.pem")
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateListenMethods(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `	_ = func(addr, certFile, keyFile string) error {
		if certFile == "" || keyFile == "" {
			return errors.New("tls: provide a valid cert or key path")
		}
		return app.Listen(addr, fiber.ListenConfig{CertFile: certFile, CertKeyFile: keyFile})
	}(":443", cert, key)
`)
	assert.Contains(t, content, `	_ = func(addr, certFile, keyFile, clientCertFile string) error {
		if certFile == "" || keyFile == "" {
			return errors.New("tls: provide a valid cert or key path")
		}
		if clientCertFile == "" {
			return errors.New("tls: provide a valid client certificate path")
		}
		return app.Listen(addr, fiber.ListenConfig{CertFile: certFile, CertKeyFile: keyFile, CertClientFile: clientCertFile})
	}(":444", "cert.pem", "key.pem", ca)
`)
	assert.Contains(t, content, `	_ = app.Listen(":445", fiber.ListenConfig{CertFile: "cert.pem", CertKeyFile: "key.pem"})
`)
	assert.Contains(t, content, "\t\"errors\"\n")
}
