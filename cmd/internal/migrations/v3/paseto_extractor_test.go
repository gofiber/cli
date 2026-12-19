package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigratePasetoExtractor_HeaderPrefix(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mpaseto")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import pasetoware "github.com/gofiber/contrib/paseto"
var _ = pasetoware.New(pasetoware.Config{
    TokenLookup: [2]string{"header", "Authorization"},
    TokenPrefix: "Bearer",
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigratePasetoExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.NotContains(t, content, "TokenPrefix")
	assert.Contains(t, content, `Extractor: extractors.FromAuthHeader("Bearer")`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating paseto middleware configs")
}

func Test_MigratePasetoExtractor_QueryNoPrefix(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mpaseto_query")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import pasetoware "github.com/gofiber/contrib/paseto"
var _ = pasetoware.New(pasetoware.Config{
    TokenLookup: [2]string{pasetoware.LookupQuery, "token"},
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigratePasetoExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Contains(t, content, `Extractor: extractors.FromQuery("token")`)
	assert.Contains(t, buf.String(), "Migrating paseto middleware configs")
}

func Test_MigratePasetoExtractor_UnsupportedLookup(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mpaseto_todo")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    pasetoware "github.com/gofiber/contrib/paseto"
    "strings"
)
var _ = pasetoware.New(pasetoware.Config{
    TokenLookup: [2]string{strings.ToUpper("header"), "Authorization"},
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigratePasetoExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "// TODO: migrate TokenLookup: [2]string{strings.ToUpper(\"header\"), \"Authorization\"}")
	assert.NotContains(t, content, "TokenPrefix")
	assert.Contains(t, buf.String(), "Migrating paseto middleware configs")

	// a second run leaves the config to the note: it gets no default Extractor
	require.NoError(t, v3.MigratePasetoExtractor(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

func Test_MigratePasetoExtractor_CustomAlias(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mpaseto_alias")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import authpaseto "github.com/gofiber/contrib/paseto/v3"
var _ = authpaseto.New(authpaseto.Config{
    TokenLookup: [2]string{"cookie", "session"},
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigratePasetoExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Contains(t, content, `Extractor: extractors.FromCookie("session")`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating paseto middleware configs")
}

func Test_MigratePasetoExtractor_ContribV3Import(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mpaseto_v3import")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import pasetoware "github.com/gofiber/contrib/v3/paseto"
var _ = pasetoware.New(pasetoware.Config{
    TokenLookup: [2]string{"cookie", "session"},
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigratePasetoExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TokenLookup")
	assert.Contains(t, content, `Extractor: extractors.FromCookie("session")`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating paseto middleware configs")
}

func Test_MigratePasetoExtractor_SkipUnrelatedPackage(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mpaseto_skip")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	original := `package main
import pasetoware "example.com/paseto"
var _ = pasetoware.Config{
    TokenLookup: [2]string{"header", "Authorization"},
}`
	file := writeTempFile(t, dir, original)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigratePasetoExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Equal(t, original, content)
	assert.Empty(t, buf.String())
}

// The lookup of v2 read the whole Authorization header unless a TokenPrefix was set; v3 reads a
// Bearer token unless told otherwise. So a config without a TokenPrefix keeps reading the whole
// header, wherever it sits and whatever its literal holds, and a prefix on a source other than
// the Authorization header, which v2 cut and no extractor of v3 cuts, gets a note.
func Test_MigratePasetoExtractor_Semantics(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"errors"

	"github.com/gofiber/contrib/paseto"
	"github.com/gofiber/fiber/v3"
)

var key = []byte("symmetric-key-of-32-bytes-length")

var plain = pasetoware.New(pasetoware.Config{
	SymmetricKey: key,
})

var nested = pasetoware.New(pasetoware.Config{
	SymmetricKey: key,
	TokenLookup:  [2]string{pasetoware.LookupQuery, "token"},
	ErrorHandler: func(c fiber.Ctx, err error) error {
		if errors.Is(err, pasetoware.ErrIncorrectTokenPrefix) {
			return fiber.ErrBadRequest
		}
		return fiber.ErrUnauthorized
	},
})

var prefixed = pasetoware.New(pasetoware.Config{
	SymmetricKey: key,
	TokenLookup:  [2]string{"cookie", "token"},
	TokenPrefix:  "Bearer",
})

var inline = pasetoware.New(pasetoware.Config{SymmetricKey: key})
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigratePasetoExtractor(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `var plain = pasetoware.New(pasetoware.Config{
	SymmetricKey: key,
	Extractor:    extractors.FromAuthHeader(""),
})`)
	assert.Contains(t, content, "\tExtractor:    extractors.FromQuery(\"token\"),\n")
	assert.Contains(t, content, "errors.Is(err, pasetoware.ErrMissingToken)")
	assert.Contains(t, content, `var prefixed = pasetoware.New(pasetoware.Config{
	SymmetricKey: key,
	// TODO: migrate TokenLookup: [2]string{"cookie", "token"} with TokenPrefix "Bearer": v2 cut the prefix from the token, which extractors.FromCookie does not
})`)
	assert.Contains(t, content, `var inline = pasetoware.New(pasetoware.Config{SymmetricKey: key, Extractor: extractors.FromAuthHeader("")})`)
	assert.Contains(t, content, `"github.com/gofiber/fiber/v3/extractors"`)
	assert.Contains(t, buf.String(), "Migrating paseto middleware configs")

	// a second run leaves the file as it is
	require.NoError(t, v3.MigratePasetoExtractor(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}
