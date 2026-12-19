package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateBasicauthConfig_WithComments(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mbasiccfg")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2/middleware/basicauth"
var _ = basicauth.New(basicauth.Config{
    ContextUsername: "user", // username comment
    ContextPassword: "pass", // password comment
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateBasicauthConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "ContextUsername")
	assert.NotContains(t, content, "ContextPassword")
	assert.NotContains(t, content, "username comment")
	assert.NotContains(t, content, "password comment")
	assert.Contains(t, buf.String(), "Migrating basicauth configs")
}

func Test_MigrateBasicauthConfig_Inline(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mbasiccfg_inline")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import "github.com/gofiber/fiber/v2/middleware/basicauth"
var _ = basicauth.New(basicauth.Config{ContextUsername: "user", ContextPassword: "pass"})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateBasicauthConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "ContextUsername")
	assert.NotContains(t, content, "ContextPassword")
	assert.Contains(t, content, "basicauth.Config{}")
	assert.Contains(t, buf.String(), "Migrating basicauth configs")
}

func Test_MigrateBasicauthConfig_InlineKeepsSuffixedFields(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mbasiccfg_suffix")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
type opts struct{ RequestContextKey string }
var _ = opts{RequestContextKey: "req"}`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateBasicauthConfig(cmd, dir, nil, nil))

	// Only the exact ContextKey field may be removed, not fields ending in it.
	assert.Contains(t, readFile(t, file), `opts{RequestContextKey: "req"}`)
}

// Only a basicauth.Config is changed: a literal of the project's own type that has fields
// of the same names keeps them, and its Users are not hashed.
func Test_MigrateBasicauthConfig_OnlyBasicauth(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3/middleware/basicauth"

type settings struct {
	ContextKey string
	Users      map[string]string
}

var cfg = settings{
	ContextKey: "user",
	Users:      map[string]string{"john": "doe"},
}

var mw = basicauth.New(basicauth.Config{
	Users: map[string]string{"john": "doe"},
})
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateBasicauthConfig(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3/middleware/basicauth"

type settings struct {
	ContextKey string
	Users      map[string]string
}

var cfg = settings{
	ContextKey: "user",
	Users:      map[string]string{"john": "doe"},
}

var mw = basicauth.New(basicauth.Config{
	Users: map[string]string{"john": "{SHA256}eZ75KhGvkY4/t0HfQpNPO1aO0tk6wd908bjUGieTKm8="},
})
`, readFile(t, file))
}

// A config written on one line keeps the hash of its Users when a context field leaves it.
func Test_MigrateBasicauthConfig_InlineHashesKeptUsers(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v2/middleware/basicauth"

var mw = basicauth.New(basicauth.Config{Users: map[string]string{"john": "doe"}, ContextUsername: "user"})
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateBasicauthConfig(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v2/middleware/basicauth"

var mw = basicauth.New(basicauth.Config{Users: map[string]string{"john": "{SHA256}eZ75KhGvkY4/t0HfQpNPO1aO0tk6wd908bjUGieTKm8="}})
`, readFile(t, file))
}
