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
	_ = a.Request().Header.Peek("X-Trace")
	_, _, errs := a.Bytes()
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

func peek(a *fiber.Agent) []byte {
	return a.Request().Header.Peek("X-Trace")
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3"

func upload(path string) error {
	// TODO: migrate this use of the client of v2 to the client package by hand (see "Client package" in the v3 migration guide)
	a := fiber.Post("https://example.com/upload")
	_ = a.Request().Header.Peek("X-Trace")
	_, _, errs := a.Bytes()
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// TODO: migrate this use of the client of v2 to the client package by hand (see "Client package" in the v3 migration guide)
func peek(a *fiber.Agent) []byte {
	return a.Request().Header.Peek("X-Trace")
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
	_, _, errs := func() (int, []byte, []error) {
		resp, err := a.Send()
		raw := &fasthttp.Response{}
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
	// TODO: v3 sends no Content-Type with a request that has no body; v2 sent application/octet-stream
	a := client.New().R().SetMethod("POST").SetURL(url)
	// TODO: v2 sent no file of SendFile(path) without a MultipartForm after it, and neither does this request: add it with AddFiles if it should go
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
	assert.Equal(t, 2, strings.Count(content, "TODO"))
	assert.NotContains(t, content, "TODO: migrate")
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

// Options of v2 that v3 does otherwise compile: an approximation with a note where v3 cannot do
// the same, exactly where it can.
func Test_MigrateClientUsage_OtherOptions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"os"
	"strings"

	"github.com/gofiber/fiber/v3"
)

func debug(url string) []error {
	a := fiber.Get(url)
	a.Debug(os.Stdout)
	_, _, errs := a.Bytes()
	return errs
}

func host(url string) []error {
	a := fiber.Get(url)
	a.Host("api.internal")
	_, _, errs := a.Bytes()
	return errs
}

func retry(url string) []error {
	a := fiber.Get(url)
	a.RetryIf(func(req *fiber.Request) bool { return true })
	_, _, errs := a.Bytes()
	return errs
}

func dest(url string) string {
	resp := fiber.AcquireResponse()
	defer fiber.ReleaseResponse(resp)
	buf := make([]byte, 0, 64)
	a := fiber.Get(url)
	a.Dest(buf)
	a.SetResponse(resp)
	_, _, _ = a.Bytes()
	return string(resp.Header.ContentType())
}

func stream(url string) []error {
	a := fiber.Post(url)
	a.ContentType("text/plain")
	a.BodyStream(strings.NewReader("streamed"), -1)
	_, _, errs := a.Bytes()
	return errs
}

func streamChain(url string) []error {
	_, _, errs := fiber.Post(url).BodyStream(strings.NewReader("streamed"), 8).Bytes()
	return errs
}

func stdout(url string) []error {
	_, _, errs := fiber.Get(url).Debug().Bytes()
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `	a := client.New().R().SetMethod("GET").SetURL(url)
	_, _, errs := func() (int, []byte, []error) {
		resp, err := a.Send()
		raw := &fasthttp.Response{}
		if resp != nil {
			raw = resp.RawResponse
		}
		fmt.Fprintf(os.Stdout, "Connected to %s(%s)\r\n\r\n", a.RawRequest.URI().Host(), raw.RemoteAddr())
		_, _ = a.RawRequest.WriteTo(os.Stdout)
		_, _ = raw.WriteTo(os.Stdout)
		if err != nil {
			return 0, nil, []error{err}
		}
`)
	assert.Contains(t, content, `	_, _, errs := func() (int, []byte, []error) {
		req := client.New().R().SetMethod("GET").SetURL(url)
		resp, err := req.Send()
		raw := &fasthttp.Response{}
`)
	assert.Contains(t, content, `	a.Client().AddFinalRequestHook(func(_ *client.Client, r *client.Request) error {
		r.RawRequest.UseHostHeader = true
		r.RawRequest.Header.SetHost("api.internal")
		return nil
	})
`)
	assert.Contains(t, content, `	a.Client().AddFinalRequestHook(func(retryIf fasthttp.RetryIfFunc) client.RequestHook {
		return func(c *client.Client, _ *client.Request) error {
			c.FasthttpClient().RetryIfErr = func(req *fasthttp.Request, _ int, _ error) (bool, bool) {
				return false, retryIf(req)
			}
			return nil
		}
	}(func(req *fasthttp.Request) bool { return true }))
`)
	assert.NotContains(t, content, "Dest(")
	assert.NotContains(t, content, "SetResponse(")
	assert.Contains(t, content, ".RawResponse.CopyTo(resp)\n")
	assert.Contains(t, content, `	a.SetHeader("Content-Type", "text/plain")
	a.RawRequest.SetBodyStream(strings.NewReader("streamed"), -1)
	_, _, errs := func() (int, []byte, []error) {
		resp, err := a.Send()
`)
	assert.Contains(t, content, `		req := client.New().R().SetMethod("POST").SetURL(url).SetHeader("Content-Type", "application/octet-stream")
		req.RawRequest.SetBodyStream(strings.NewReader("streamed"), 8)
		resp, err := req.Send()
`)
	assert.NotContains(t, content, "io.ReadAll")
	assert.NotContains(t, content, "SetRawBody")
	assert.NotContains(t, content, "Debug(")
	assert.NotContains(t, content, "TODO")
	assert.NotContains(t, content, "fiber.")

	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// A JSON body with an Accept set by hand, or with a Content-Type of its own, goes as a raw body
// that the request marshals: v3 sets both headers of a JSON body of its own.
func Test_MigrateClientUsage_JSONOfItsOwn(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func accept(url string, v any) []error {
	a := fiber.Post(url)
	a.Set("Accept", "application/xml")
	a.JSON(v)
	_, _, errs := a.Bytes()
	return errs
}

func ctype(url string, v any) []error {
	a := fiber.Post(url)
	a.JSON(v, "application/vnd.api+json")
	_, _, errs := a.Bytes()
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `	a.SetHeader("Accept", "application/xml")
	a.SetHeader("Content-Type", "application/json")
	_, _, errs := func() (int, []byte, []error) {
		body, err := json.Marshal(v)
		if err != nil {
			return 0, nil, []error{err}
		}
		resp, err := a.SetRawBody(body).Send()
`)
	assert.Contains(t, content, `	a.SetHeader("Content-Type", "application/vnd.api+json")
`)
	assert.Contains(t, content, "\t\"encoding/json\"\n")
	assert.NotContains(t, content, "TODO")

	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// An agent of v2 made to Reuse sends its request again for each result.
func Test_MigrateClientUsage_Reuse(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func twice(url string) []error {
	a := fiber.Get(url)
	a.Reuse()
	_, _, errs := a.Bytes()
	if len(errs) > 0 {
		return errs
	}
	_, _, errs = a.Bytes()
	fiber.ReleaseAgent(a)
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Equal(t, 2, strings.Count(content, "a.Send()"))
	assert.Contains(t, content, "\tclient.ReleaseRequest(a)\n")
	assert.NotContains(t, content, "TODO")
	assert.NotContains(t, content, "fiber.")
}

// Files and forms of v2 that v3 sends otherwise: a file that v2 never sent without a multipart
// form after it, fields of a multipart form, a FormFile, and fields with no file.
func Test_MigrateClientUsage_MultipartForms(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func unsent(url, path string) []error {
	a := fiber.Post(url)
	a.SendFile(path)
	_, _, errs := a.Bytes()
	return errs
}

func multipart(url, path string) []error {
	args := fiber.AcquireArgs()
	defer fiber.ReleaseArgs(args)
	args.Set("title", "report")
	ff := fiber.AcquireFormFile()
	defer fiber.ReleaseFormFile(ff)
	ff.Fieldname = "attachment"
	ff.Name = "notes.txt"
	ff.Content = []byte("hello")
	a := fiber.Post(url)
	a.Boundary("b")
	a.SendFile(path, "upload")
	a.FileData(ff)
	a.MultipartForm(args)
	_, _, errs := a.Bytes()
	return errs
}

func fieldsOnly(url string) []error {
	args := fiber.AcquireArgs()
	args.Set("a", "1")
	a := fiber.Post(url)
	a.MultipartForm(args)
	_, _, errs := a.Bytes()
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `func unsent(url, path string) []error {
	// TODO: v3 sends no Content-Type with a request that has no body; v2 sent application/octet-stream
	a := client.New().R().SetMethod("POST").SetURL(url)
	// TODO: v2 sent no file of SendFile(path) without a MultipartForm after it, and neither does this request: add it with AddFiles if it should go
	_, _, errs := func() (int, []byte, []error) {
`)
	assert.Contains(t, content, `	ff := client.AcquireFile()
	defer client.ReleaseFile(ff)
	ff.SetFieldName("attachment")
	ff.SetName("notes.txt")
	ff.SetReader(io.NopCloser(bytes.NewReader([]byte("hello"))))
	a := client.New().R().SetMethod("POST").SetURL(url)
	a.SetBoundary("b")
	a.AddFiles(client.AcquireFile(client.SetFilePath(path), client.SetFileFieldName("upload")))
	a.AddFiles(ff)
	args.VisitAll(func(k, v []byte) {
		a.AddFormData(string(k), string(v))
	})
`)
	assert.Contains(t, content, `	// TODO: v3 sends fields without a file as a form of application/x-www-form-urlencoded; v2 sent a multipart form
	args.VisitAll(func(k, v []byte) {
`)
	assert.NotContains(t, content, "TODO: migrate")
	assert.NotContains(t, content, "fiber.")

	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// An agent handed from function to function, or kept in a field, is a request of v3 in each:
// the types of the file follow, once every such agent of the file is migrated.
func Test_MigrateClientUsage_AgentsAcrossFunctions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func newAgent(url string) *fiber.Agent {
	a := fiber.Get(url)
	a.Set("Accept", "application/json")
	return a
}

func send(a *fiber.Agent) (int, []byte, []error) {
	return a.Bytes()
}

func Run(url string) []error {
	_, _, errs := send(newAgent(url))
	return errs
}

type Upstream struct {
	base  string
	agent *fiber.Agent
}

func (u *Upstream) Fetch(path string) []error {
	u.agent = fiber.Get(u.base + path)
	u.agent.Set("Accept", "application/json")
	_, _, errs := u.agent.Bytes()
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `func newAgent(url string) *client.Request {
	a := client.New().R().SetMethod("GET").SetURL(url)
	a.SetHeader("Accept", "application/json")
	return a
}

func send(a *client.Request) (int, []byte, []error) {
	return func() (int, []byte, []error) {
		resp, err := a.Send()
`)
	assert.Contains(t, content, `	agent *client.Request
}

func (u *Upstream) Fetch(path string) []error {
	u.agent = client.New().R().SetMethod("GET").SetURL(u.base + path)
	u.agent.SetHeader("Accept", "application/json")
	_, _, errs := func() (int, []byte, []error) {
		resp, err := u.agent.Send()
`)
	assert.NotContains(t, content, "TODO")
	assert.NotContains(t, content, "fiber.")

	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// An option that v3 applies as the request is sent, a JSON body of its own, a stream, a response
// or a file, needs the send in its block: an agent handed on, or sent elsewhere, keeps its note.
func Test_MigrateClientUsage_OptionsAtTheSend(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3"

func newAgent(u string, v any) *fiber.Agent {
	a := fiber.Post(u)
	a.JSON(v, "application/vnd.api+json")
	return a
}

func send(a *fiber.Agent) []error {
	_, _, errs := a.Bytes()
	return errs
}

func maybe(u string, v any) []error {
	a := fiber.Post(u)
	if v != nil {
		a.JSON(v, "application/vnd.api+json")
	}
	_, _, errs := a.Bytes()
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	note := "// TODO: migrate this use of the client of v2 to the client package by hand (see \"Client package\" in the v3 migration guide)\n"
	assert.Contains(t, content, "func newAgent(u string, v any) *fiber.Agent {\n\t"+note+"\ta := fiber.Post(u)\n")
	assert.Contains(t, content, "func maybe(u string, v any) []error {\n\t"+note+"\ta := fiber.Post(u)\n")
	assert.NotContains(t, content, "client.Request")
	assert.NotContains(t, content, "SetHeader(")
}

// What an option applied at the send was given must still be what it had there, and an agent
// handed on may be given its multipart form, or its Content-Type, where the migration cannot see.
// A FormFile that no multipart form writes was never sent.
func Test_MigrateClientUsage_OptionsOfAgentsHandedOn(t *testing.T) {
	t.Parallel()

	head := "package main\n\nimport (\n\t\"bytes\"\n\n\t\"github.com/gofiber/fiber/v3\"\n\t\"github.com/valyala/fasthttp\"\n)\n\nvar _ = bytes.NewReader\nvar _ *fasthttp.Response\n\n"
	cases := map[string]string{
		"changed": `type payload struct{ ID int }

func changed(u string, p *payload) []error {
	a := fiber.Post(u)
	a.JSON(p, "application/vnd.api+json")
	p.ID = 2
	_, _, errs := a.Bytes()
	return errs
}
`,
		"respond": `func respond(u string, resp *fasthttp.Response) *fiber.Agent {
	a := fiber.Get(u)
	a.SetResponse(resp)
	return a
}
`,
		"stream": `func stream(u string, b []byte) *fiber.Agent {
	a := fiber.Post(u).ContentType("text/plain").BodyStream(bytes.NewReader(b), len(b))
	return a
}
`,
		"upload": `func upload(u, path string) *fiber.Agent {
	a := fiber.Post(u)
	a.SendFile(path)
	return a
}
`,
		"finish": `func finish(u string) []error {
	a := fiber.Post(u)
	return send(a)
}

func send(a *fiber.Agent) []error {
	a.MultipartForm(nil)
	_, _, errs := a.Bytes()
	return errs
}
`,
		"fields": `func fields(u string, args *fasthttp.Args) []error {
	a := fiber.Post(u)
	return send(a, args)
}

func send(a *fiber.Agent, args *fasthttp.Args) []error {
	a.MultipartForm(args)
	_, _, errs := a.Bytes()
	return errs
}
`,
		"boundary": `func boundary(u string) *fiber.Agent {
	a := fiber.Post(u)
	a.Boundary("b")
	return a
}
`,
		"raw": `func raw(u string, b []byte) *fiber.Agent {
	a := fiber.Post(u)
	a.Body(b)
	return a
}
`,
		"formfile": `func formFile(u string) []error {
	ff := fiber.AcquireFormFile()
	defer fiber.ReleaseFormFile(ff)
	ff.Content = []byte("x")
	a := fiber.Post(u)
	a.FileData(ff)
	_, _, errs := a.Bytes()
	return errs
}
`,
	}
	dir := t.TempDir()
	files := map[string]string{}
	for name, body := range cases {
		files[name+"/main.go"] = head + body
	}
	writeFiles(t, dir, files)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	note := "\t// TODO: migrate this use of the client of v2 to the client package by hand (see \"Client package\" in the v3 migration guide)\n"
	for name := range cases {
		content := readFile(t, filepath.Join(dir, name, "main.go"))
		assert.Contains(t, content, note+"\ta := fiber.", name)
		for _, s := range []string{"client.", "SetRawBody", "AddFiles", "CopyTo", "SetBodyStream", "SetHeader("} {
			assert.NotContains(t, content, s, name)
		}
	}
}

// A stream that a statement gives the agent goes to the raw request there, as v2 gave it the
// request: an agent handed on takes it too.
func Test_MigrateClientUsage_StreamOfAgentHandedOn(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"bytes"

	"github.com/gofiber/fiber/v3"
)

func stream(u string, b []byte) *fiber.Agent {
	a := fiber.Post(u)
	a.ContentType("text/plain")
	a.BodyStream(bytes.NewReader(b), len(b))
	return a
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	assert.Contains(t, readFile(t, file), `func stream(u string, b []byte) *client.Request {
	a := client.New().R().SetMethod("POST").SetURL(u)
	a.SetHeader("Content-Type", "text/plain")
	a.RawRequest.SetBodyStream(bytes.NewReader(b), len(b))
	return a
}
`)
}

// The types of the file follow agents that holders the migration follows hand over: a variable
// that a function of the file returns one to, a field of a struct of the file, given in a literal
// or by assignment, and a parameter of a method of the file. An agent given anywhere else, or a
// method taken as a value, keeps the types as they are, and so does a function that another
// package may call.
func Test_MigrateClientUsage_HoldersOfAgents(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"follow/main.go": `package follow

import "github.com/gofiber/fiber/v3"

type svc struct {
	base  string
	agent *fiber.Agent
}

type other struct{ agent string }

func newSvc(base string) *svc {
	return &svc{base: base, agent: fiber.Get(base)}
}

func (s *svc) send(a *fiber.Agent) []error {
	_, _, errs := a.Bytes()
	return errs
}

func (s *svc) fetch() []error {
	return s.send(s.agent)
}

func pair(u string) (*fiber.Agent, error) {
	a := fiber.Get(u)
	return a, nil
}

func run(u string) []error {
	o := other{}
	o.agent = "x"
	a, err := pair(u)
	if err != nil {
		return nil
	}
	_, _, errs := a.Bytes()
	return errs
}
`,
		"block/main.go": `package block

import (
	"log"

	"github.com/gofiber/fiber/v3"
)

func send(a *fiber.Agent) []error {
	log.Println(a)
	_, _, errs := a.Bytes()
	return errs
}
`,
		"method/main.go": `package method

import "github.com/gofiber/fiber/v3"

type svc struct{}

func (s *svc) send(a *fiber.Agent) []error {
	_, _, errs := a.Bytes()
	return errs
}

func run(s *svc, u string) []error {
	f := s.send
	return f(nil)
}
`,
		"lib/lib.go": `package lib

import "github.com/gofiber/fiber/v3"

func NewAgent(u string) *fiber.Agent {
	a := fiber.Get(u)
	return a
}
`,
		"app/main.go": `package app

import "example.com/m/lib"

func run(u string) []error {
	_, _, errs := lib.NewAgent(u).Bytes()
	return errs
}
`,
	})

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	follow := readFile(t, filepath.Join(dir, "follow", "main.go"))
	assert.Contains(t, follow, "\tagent *client.Request\n")
	assert.Contains(t, follow, "return &svc{base: base, agent: client.New().R().SetMethod(\"GET\").SetURL(base)}")
	assert.Contains(t, follow, "func (s *svc) send(a *client.Request) []error {")
	assert.Contains(t, follow, "\treturn s.send(s.agent)\n")
	assert.Contains(t, follow, "func pair(u string) (*client.Request, error) {")
	assert.Contains(t, follow, "\to.agent = \"x\"\n\ta, err := pair(u)\n")
	assert.Equal(t, 2, strings.Count(follow, "resp, err := a.Send()"))
	assert.NotContains(t, follow, "TODO")
	assert.NotContains(t, follow, "fiber.")

	for _, f := range []string{"block/main.go", "method/main.go", "lib/lib.go"} {
		content := readFile(t, filepath.Join(dir, f))
		assert.Contains(t, content, "*fiber.Agent", f)
		assert.NotContains(t, content, "client.Request", f)
		assert.Contains(t, content, "TODO: migrate", f)
	}
}

// An agent of a Client that is handed on goes with the types of the file: when they stay, the
// client stays too.
func Test_MigrateClientUsage_ClientAgentsHandedOn(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"log"

	"github.com/gofiber/fiber/v3"
)

var shared = &fiber.Client{UserAgent: "x"}

func newAgent(u string) *fiber.Agent {
	a := shared.Get(u)
	return a
}

func send(a *fiber.Agent) []error {
	log.Println(a)
	_, _, errs := a.Bytes()
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "var shared = &fiber.Client{UserAgent: \"x\"}")
	assert.Contains(t, content, "\ta := shared.Get(u)\n")
	assert.NotContains(t, content, "client.")
}

// The types of the file follow its agents only when every value of those types is migrated: a
// variable given an agent by a function of the file is one, and a function, a field or a variable
// that another file of the package uses keeps the types as they are.
func Test_MigrateClientUsage_AgentTypesAndOtherHolders(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"local/main.go": `package local

import "github.com/gofiber/fiber/v3"

func newAgent(u string) *fiber.Agent {
	a := fiber.Get(u)
	return a
}

func run(u string) []error {
	a := newAgent(u)
	_, _, errs := a.Bytes()
	return errs
}
`,
		"shared/a.go": `package shared

import "github.com/gofiber/fiber/v3"

func newAgent(u string) *fiber.Agent {
	a := fiber.Get(u)
	return a
}

var client = &fiber.Client{UserAgent: "x"}
`,
		"shared/b.go": `package shared

func use(u string) []error {
	_, _, errs := newAgent(u).Bytes()
	_, _, errs2 := client.Get(u).Bytes()
	return append(errs, errs2...)
}
`,
		"nested/main.go": `package nested

import "github.com/gofiber/fiber/v3"

type inner struct{ agent *fiber.Agent }

type outer struct{ in inner }

func (o *outer) fetch(u string) []error {
	o.in.agent = fiber.Get(u)
	_, _, errs := o.in.agent.Bytes()
	return errs
}
`,
		"pkgvar/main.go": `package pkgvar

import "github.com/gofiber/fiber/v3"

var pending *fiber.Agent

func send(a *fiber.Agent) []error {
	_, _, errs := a.Bytes()
	return errs
}
`,
	})

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	local := readFile(t, filepath.Join(dir, "local", "main.go"))
	assert.Contains(t, local, "func newAgent(u string) *client.Request {\n\ta := client.New().R().SetMethod(\"GET\").SetURL(u)\n\treturn a\n}\n")
	assert.Contains(t, local, "\ta := newAgent(u)\n\t_, _, errs := func() (int, []byte, []error) {\n\t\tresp, err := a.Send()\n")
	assert.NotContains(t, local, "TODO")

	shared := readFile(t, filepath.Join(dir, "shared", "a.go"))
	assert.Contains(t, shared, "*fiber.Agent")
	assert.Contains(t, shared, "&fiber.Client{")
	assert.Equal(t, `package shared

func use(u string) []error {
	_, _, errs := newAgent(u).Bytes()
	_, _, errs2 := client.Get(u).Bytes()
	return append(errs, errs2...)
}
`, readFile(t, filepath.Join(dir, "shared", "b.go")))

	for _, f := range []string{"nested/main.go", "pkgvar/main.go"} {
		content := readFile(t, filepath.Join(dir, f))
		assert.Contains(t, content, "*fiber.Agent", f)
		assert.NotContains(t, content, "client.Request", f)
	}
}

// A Client of v2, made of fields or acquired from its pool, is a client of v3 with setters, and
// the agents it makes are its requests.
func Test_MigrateClientUsage_Clients(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"
)

var shared = &fiber.Client{
	UserAgent:                "billing/1.0",
	NoDefaultUserAgentHeader: false,
	JSONEncoder:              json.Marshal,
	JSONDecoder:              json.Unmarshal,
}

func Pooled(url string) []error {
	cc := fiber.AcquireClient()
	defer fiber.ReleaseClient(cc)
	cc.UserAgent = "pooled/1.0"
	a := cc.Get(url)
	_, _, errs := a.String()
	return errs
}

func Shared(url string) []error {
	_, _, errs := shared.Post(url).JSON(fiber.Map{"a": 1}).Bytes()
	return errs
}
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateClientUsage(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "var shared = client.New().SetUserAgent(\"billing/1.0\").SetJSONMarshal(json.Marshal).SetJSONUnmarshal(json.Unmarshal)\n")
	assert.Contains(t, content, `	cc := client.New()
	cc.SetUserAgent("pooled/1.0")
	a := cc.R().SetMethod("GET").SetURL(url)
`)
	assert.NotContains(t, content, "ReleaseClient")
	assert.Contains(t, content, `		resp, err := shared.R().SetMethod("POST").SetURL(url).SetJSON(fiber.Map{"a": 1}).Send()
`)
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
// goes as a raw body.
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
	assert.Contains(t, content, "\tj.SetHeader(\"Accept\", \"application/xml\")\n\tj.SetHeader(\"Content-Type\", \"application/json\")\n")
	assert.Contains(t, content, "\t\tresp, err := j.SetRawBody(body).Send()\n")
	assert.NotContains(t, content, "TODO")
}
