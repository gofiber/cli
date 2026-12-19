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

// An agent becomes a request of the client package, statement by statement, and its result
// keeps the three values of v2, so the code that reads them, errs included, stays as it was.
// An errs of another function is not touched.
func Test_MigrateClientUsage_SimpleAgent(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
)

func fetch(c fiber.Ctx) error {
	agent := fiber.Get("https://example.com/api")
	agent.Set("Accept", "application/json")
	agent.Set("User-Agent", "inventory/2.1")
	agent.Timeout(5 * time.Second)
	code, body, errs := agent.Bytes()
	if len(errs) > 0 {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"errs": errs})
	}
	return c.Status(code).Send(body)
}

func validate(name string) (err error) {
	var errs []error
	if name == "" {
		errs = append(errs, errors.New("name"))
	}
	if len(errs) > 0 {
		err = errs[0]
	}
	return err
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/client"
)

func fetch(c fiber.Ctx) error {
	agent := client.New().R().SetMethod("GET").SetURL("https://example.com/api")
	agent.SetHeader("Accept", "application/json")
	agent.SetUserAgent("inventory/2.1")
	// TODO: v3 reports a timeout as client.ErrTimeoutOrCancel; v2 reported fasthttp.ErrTimeout
	agent.SetTimeout(5 * time.Second)
	code, body, errs := func() (int, []byte, []error) {
		resp, err := agent.Send()
		if err != nil {
			return 0, nil, []error{err}
		}
		defer resp.Close()
		return resp.StatusCode(), append([]byte(nil), resp.Body()...), nil
	}()
	if len(errs) > 0 {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"errs": errs})
	}
	return c.Status(code).Send(body)
}

func validate(name string) (err error) {
	var errs []error
	if name == "" {
		errs = append(errs, errors.New("name"))
	}
	if len(errs) > 0 {
		err = errs[0]
	}
	return err
}
`, readFile(t, file))
	assert.Equal(t, "Migrating client usage\n", buf.String())

	// A second run finds nothing left to migrate.
	buf.Reset()
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))
	assert.Empty(t, buf.String())
}

// The flow of AcquireAgent keeps each statement where it was, an option set inside an if
// included; the Parse step of v2 has no counterpart, since v3 reports a URL it cannot use
// when the request is sent. Two agents of two functions are migrated each on its own.
func Test_MigrateClientUsage_AcquireAgent(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"strings"

	"github.com/gofiber/fiber/v3"
)

type order struct{ ID int }

func create(base, token string, payload []byte) (int, error) {
	a := fiber.AcquireAgent()
	defer fiber.ReleaseAgent(a)
	req := a.Request()
	req.Header.SetMethod(fiber.MethodPost)
	req.SetRequestURI(base + "/orders")
	req.Header.SetContentType(fiber.MIMEApplicationJSON)
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	if token == "" {
		req.Header.Set("X-Anonymous", "1")
	}
	req.SetBody(payload)
	if err := a.Parse(); err != nil {
		return 0, err
	}
	var out order
	if code, _, errs := a.Struct(&out); len(errs) > 0 {
		return code, errs[0]
	}
	return out.ID, nil
}

func remove(base string) (string, error) {
	a := fiber.AcquireAgent()
	req := a.Request()
	req.Header.SetMethod(fiber.MethodDelete)
	req.SetRequestURI(base + "/orders/42")
	if err := a.Parse(); err != nil {
		return "", err
	}
	_, body, errs := a.String()
	if len(errs) > 0 {
		return "", errs[0]
	}
	return body, nil
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import (
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/client"
)

type order struct{ ID int }

func create(base, token string, payload []byte) (int, error) {
	a := client.New().R()
	defer client.ReleaseRequest(a)
	req := a
	req.SetMethod(fiber.MethodPost)
	req.SetURL(base + "/orders")
	req.SetHeader("Content-Type", fiber.MIMEApplicationJSON)
	req.SetHeader("Authorization", "Bearer "+strings.TrimSpace(token))
	if token == "" {
		req.SetHeader("X-Anonymous", "1")
	}
	req.SetRawBody(append([]byte(nil), payload...))
	var out order
	if code, _, errs := func() (int, []byte, []error) {
		resp, err := a.Send()
		if err != nil {
			return 0, nil, []error{err}
		}
		defer resp.Close()
		body := append([]byte(nil), resp.Body()...)
		if err := resp.JSON(&out); err != nil {
			return resp.StatusCode(), body, []error{err}
		}
		return resp.StatusCode(), body, nil
	}(); len(errs) > 0 {
		return code, errs[0]
	}
	return out.ID, nil
}

func remove(base string) (string, error) {
	// TODO: v3 sends no Content-Type with a request that has no body; v2 sent application/octet-stream
	a := client.New().R()
	req := a
	req.SetMethod(fiber.MethodDelete)
	req.SetURL(base + "/orders/42")
	_, body, errs := func() (int, string, []error) {
		resp, err := a.Send()
		if err != nil {
			return 0, "", []error{err}
		}
		defer resp.Close()
		return resp.StatusCode(), string(resp.Body()), nil
	}()
	if len(errs) > 0 {
		return "", errs[0]
	}
	return body, nil
}
`, readFile(t, file))
}

// An agent the migration does not understand every use of is left as it is, with a note,
// and so is any other code of the client of v2; the files that hold such notes are named.
func Test_MigrateClientUsage_LeavesUnknownUsesWithNotes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func upload(path string) error {
	a := fiber.Post("https://example.com/upload")
	a.Host("uploads.internal")
	_, _, errs := a.Bytes()
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

func send(a *fiber.Agent) {
	_, _, _ = a.Bytes()
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3"

func upload(path string) error {
	// TODO: migrate this use of the client of v2 to the client package by hand (see "Client package" in the v3 migration guide)
	a := fiber.Post("https://example.com/upload")
	a.Host("uploads.internal")
	_, _, errs := a.Bytes()
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// TODO: migrate this use of the client of v2 to the client package by hand (see "Client package" in the v3 migration guide)
func send(a *fiber.Agent) {
	_, _, _ = a.Bytes()
}
`, readFile(t, file))
	assert.Equal(t, "Migrating client usage\nClient code left to migrate by hand, marked with a TODO note:\n  main.go\n", buf.String())

	// The notes are not added again.
	before := readFile(t, file)
	buf.Reset()
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, before, readFile(t, file))
	assert.Empty(t, buf.String())
}

// A result asked of an agent made in the same expression, and options of v2 that map to
// settings of the request or of its client.
func Test_MigrateClientUsage_ChainsAndOptions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"crypto/tls"

	"github.com/gofiber/fiber/v3"
)

type note struct{ Text string }

func post(cfg *tls.Config) (int, string, []error) {
	return fiber.Post("https://example.com/notes").JSON(note{Text: "x"}).String()
}

func search() []error {
	a := fiber.Get("https://example.com/search")
	a.QueryString("q=fiber&page=2")
	a.BasicAuth("john", "doe")
	a.Referer("https://example.com")
	a.TLSConfig(&tls.Config{MinVersion: tls.VersionTLS13})
	a.Debug()
	a.Reuse()
	_, _, errs := a.Bytes()
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `	// TODO: v3 sends a JSON body with Accept: application/json; v2 sent no Accept header
	return func() (int, string, []error) {
		resp, err := client.New().R().SetMethod("POST").SetURL("https://example.com/notes").SetJSON(note{Text: "x"}).Send()
		if err != nil {
			return 0, "", []error{err}
		}
		defer resp.Close()
		return resp.StatusCode(), string(resp.Body()), nil
	}()
`)
	assert.Contains(t, content, `	a := client.New().R().SetMethod("GET").SetURL("https://example.com/search")
	a.SetURL("https://example.com/search?q=fiber&page=2")
	a.SetHeader("Authorization", "Basic am9objpkb2U=")
	a.SetReferer("https://example.com")
	a.Client().SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS13})
	a.Client().Debug()
	_, _, errs := func() (int, []byte, []error) {
`)
}

// Options of v2 with an exact counterpart in v3: the form of Form, which v2 sent as a raw body
// of the form type, the files of SendFile and SendFiles, the boundary, and the headers given as
// bytes. The Args, Request and Response of v2 were those of fasthttp.
func Test_MigrateClientUsage_ExactEquivalents(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func form(url string) []error {
	args := fiber.AcquireArgs()
	defer fiber.ReleaseArgs(args)
	args.Set("name", "ada")
	a := fiber.Post(url)
	a.Form(args)
	_, _, errs := a.Bytes()
	return errs
}

func files(url, path string) []error {
	a := fiber.Post(url)
	a.Boundary("myBoundary")
	a.SendFile(path)
	a.SendFile(path, "upload")
	a.SendFiles(path, "a", path)
	a.MultipartForm(nil)
	_, _, errs := a.Bytes()
	return errs
}

// v2 copied the form when it was given: the args may go back to their pool before the request
func released(url string) []error {
	args := fiber.AcquireArgs()
	args.Set("name", "ada")
	a := fiber.Post(url)
	a.Form(args)
	fiber.ReleaseArgs(args)
	_, _, errs := a.Bytes()
	return errs
}

// v2 sends no file without a multipart form after it
func unsent(url, path string) []error {
	a := fiber.Post(url)
	a.SendFile(path)
	_, _, errs := a.Bytes()
	return errs
}

func headers(url string, key, value []byte) []error {
	a := fiber.Get(url)
	a.SetBytesK([]byte("X-A"), "1")
	a.SetBytesV("X-B", []byte("2"))
	a.SetBytesKV([]byte("X-C"), []byte("3"))
	a.AddBytesKV(key, value)
	a.UserAgentBytes([]byte("bot"))
	_, _, errs := a.Bytes()
	return errs
}

func response() {
	resp := fiber.AcquireResponse()
	defer fiber.ReleaseResponse(resp)
	var _ *fiber.Request
	var _ fiber.RetryIfFunc
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `	args := fasthttp.AcquireArgs()
	defer fasthttp.ReleaseArgs(args)
	args.Set("name", "ada")
	a := client.New().R().SetMethod("POST").SetURL(url)
	a.SetHeader("Content-Type", "application/x-www-form-urlencoded").SetRawBody(append([]byte(nil), args.QueryString()...))
`)
	assert.Contains(t, content, `	a := client.New().R().SetMethod("POST").SetURL(url)
	a.SetBoundary("myBoundary")
	a.AddFiles(client.AcquireFile(client.SetFilePath(path)))
	a.AddFiles(client.AcquireFile(client.SetFilePath(path), client.SetFileFieldName("upload")))
	a.AddFiles(client.AcquireFile(client.SetFilePath(path), client.SetFileFieldName("a")), client.AcquireFile(client.SetFilePath(path)))
	_, _, errs := func() (int, []byte, []error) {
`)
	assert.Contains(t, content, `	a := client.New().R().SetMethod("POST").SetURL(url)
	a.SetHeader("Content-Type", "application/x-www-form-urlencoded").SetRawBody(append([]byte(nil), args.QueryString()...))
	fasthttp.ReleaseArgs(args)
`)
	assert.Contains(t, content, `func unsent(url, path string) []error {
	// TODO: migrate this use of the client of v2 to the client package by hand (see "Client package" in the v3 migration guide)
	a := fiber.Post(url)
	a.SendFile(path)
`)
	assert.Contains(t, content, `	a := client.New().R().SetMethod("GET").SetURL(url)
	a.SetHeader("X-A", "1")
	a.SetHeader("X-B", "2")
	a.SetHeader("X-C", "3")
	a.AddHeader(string(key), string(value))
	a.SetUserAgent("bot")
`)
	assert.Contains(t, content, `	resp := fasthttp.AcquireResponse()
	defer fasthttp.ReleaseResponse(resp)
	var _ *fasthttp.Request
	var _ fasthttp.RetryIfFunc
`)
	assert.Contains(t, content, "\t\"github.com/valyala/fasthttp\"\n")
	assert.Equal(t, 1, strings.Count(content, "TODO"))
}

// Defaults of the client that v3 changed get a note: v2 sent a Content-Type of
// application/octet-stream with a request without a body, but a GET or a HEAD, and sent a
// query string as it was given, where v3 encodes it again.
func Test_MigrateClientUsage_ChangedDefaults(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func remove(url string) []error {
	a := fiber.Delete(url)
	_, _, errs := a.Bytes()
	return errs
}

func ping(url string) (int, string, []error) {
	return fiber.Post(url).String()
}

func get(url string) (int, string, []error) {
	return fiber.Get(url).String()
}

func search(url string) []error {
	a := fiber.Get(url)
	a.QueryString("q=hello%20world")
	a.QueryString("tag=red&tag=blue")
	_, _, errs := a.Bytes()
	return errs
}

func upload(url, path string) (int, []byte, []error) {
	return fiber.Post(url).SendFile(path).MultipartForm(nil).Bytes()
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `func remove(url string) []error {
	// TODO: v3 sends no Content-Type with a request that has no body; v2 sent application/octet-stream
	a := client.New().R().SetMethod("DELETE").SetURL(url)
`)
	assert.Contains(t, content, `func ping(url string) (int, string, []error) {
	// TODO: v3 sends no Content-Type with a request that has no body; v2 sent application/octet-stream
	return func() (int, string, []error) {
`)
	assert.Contains(t, content, `	// TODO: v3 encodes the query again, a space as +; v2 sent the query string as it was given
	a.SetURL(strings.SplitN(url, "?", 2)[0] + "?" + "q=hello%20world")
	a.SetURL(strings.SplitN(url, "?", 2)[0] + "?" + "tag=red&tag=blue")
`)
	assert.Contains(t, content, ".SetMethod(\"POST\").SetURL(url).AddFiles(client.AcquireFile(client.SetFilePath(path))).Send()")
	assert.Equal(t, 2, strings.Count(content, "no Content-Type"))
	assert.Equal(t, 1, strings.Count(content, "encodes the query"))
	assert.NotContains(t, content, "TODO: migrate")

	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// A file that already has a name client keeps it: the package is imported under another
// name.
func Test_MigrateClientUsage_ClientNameTaken(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

var client = "inventory"

func fetch() []error {
	_, _, errs := fiber.Get("https://example.com/" + client).Bytes()
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\tfiberclient \"github.com/gofiber/fiber/v3/client\"\n")
	assert.Contains(t, content, `resp, err := fiberclient.New().R().SetMethod("GET").SetURL("https://example.com/" + client).Send()`)
}

// A file without client code is left alone.
func Test_MigrateClientUsage_NoChanges(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := `package main

import "github.com/gofiber/fiber/v3"

func main() {
	app := fiber.New()
	app.Get("/", func(c fiber.Ctx) error { return c.SendString(c.Get("X")) })
}
`
	file := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(file, []byte(src), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, src, readFile(t, file))
	assert.Empty(t, buf.String())
}

// The options of v2 that v3 does otherwise: a body sent without a Content-Type keeps the one
// v2 gave it, and a JSON body next to an Accept header of the agent, which v3 would replace,
// is left with a note.
func Test_MigrateClientUsage_BodyHeaders(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func send(body string, v any) []error {
	a := fiber.Post("https://example.com/raw")
	a.BodyString(body)
	_, _, errs := a.Bytes()

	j := fiber.Post("https://example.com/json")
	j.Set("Accept", "application/xml")
	j.JSON(v)
	_, _, errs2 := j.Bytes()
	return append(errs, errs2...)
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\ta.SetRawBody([]byte(body)).SetHeader(\"Content-Type\", \"application/octet-stream\")\n")
	assert.Contains(t, content, "\t// TODO: migrate this use of the client of v2 to the client package by hand (see \"Client package\" in the v3 migration guide)\n\tj := fiber.Post(\"https://example.com/json\")\n")
}
