package v3_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateEncryptcookieConfig(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mencryptcookie")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/encryptcookie"
)
var _ = encryptcookie.New(encryptcookie.Config{
    Encryptor: func(value, key string) (string, error) { return "", nil },
    Decryptor: func(value string, key string) (string, error) { return "", nil },
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateEncryptcookieConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "Encryptor: func(_ string, value, key string) (string, error)")
	assert.Contains(t, content, "Decryptor: func(_ string, value string, key string) (string, error)")
	assert.Contains(t, buf.String(), "Migrating encryptcookie middleware configs")
}

func Test_MigrateEncryptcookieConfig_MultiLine(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mencryptcookieml")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/encryptcookie"
)
var _ = encryptcookie.New(encryptcookie.Config{
    Encryptor: func(
        value string,
        key string,
    ) (string, error) { return "", nil },
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateEncryptcookieConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\n\tEncryptor: func(\n\t\t_ string,\n\t\tvalue string,\n\t\tkey string,")
	assert.Contains(t, buf.String(), "Migrating encryptcookie middleware configs")
}

func Test_MigrateEncryptcookieConfig_Idempotent(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mencryptcookieidem")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/encryptcookie"
)
var _ = encryptcookie.New(encryptcookie.Config{
    Encryptor: func(value, key string) (string, error) { return "", nil },
})`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateEncryptcookieConfig(cmd, dir, nil, nil))
	first := readFile(t, file)
	require.NoError(t, v3.MigrateEncryptcookieConfig(cmd, dir, nil, nil))
	second := readFile(t, file)
	assert.Equal(t, first, second)
}

func Test_MigrateEncryptcookieConfig_EncryptorDecryptorMigrated(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mencryptcookiealready")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	input := `package main
import (
    "github.com/gofiber/fiber/v2/middleware/encryptcookie"
)
var _ = encryptcookie.New(encryptcookie.Config{
    Encryptor: func(_ string, value, key string) (string, error) { return "", nil },
    Decryptor: func(_ string, value string, key string) (string, error) { return "", nil },
})`

	file := writeTempFile(t, dir, input)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateEncryptcookieConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Equal(t, input, content)
	assert.Empty(t, buf.String())
}

// v3 binds an encrypted cookie to its name: the encryptor and the decryptor take it first,
// and so do EncryptCookie and DecryptCookie, which a custom function passes it to.
func Test_MigrateEncryptcookieConfig_CookieName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/encryptcookie"
)

func register(app *fiber.App, key string) {
	app.Use(encryptcookie.New(encryptcookie.Config{
		Key: key,
		Encryptor: func(decryptedString, key string) (string, error) {
			return encryptcookie.EncryptCookie(decryptedString, key)
		},
		Decryptor: func(encryptedString, key string) (string, error) {
			return encryptcookie.DecryptCookie(encryptedString, key)
		},
	}))
}

func seal(value, key string) (string, error) {
	return encryptcookie.EncryptCookie(value, key)
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateEncryptcookieConfig(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t\tEncryptor: func(name string, decryptedString, key string) (string, error) {\n\t\t\treturn encryptcookie.EncryptCookie(name, decryptedString, key)\n")
	assert.Contains(t, content, "\t\tDecryptor: func(name string, encryptedString, key string) (string, error) {\n\t\t\treturn encryptcookie.DecryptCookie(name, encryptedString, key)\n")
	assert.Contains(t, content, "\t// TODO: v3 takes the name of the cookie first, and binds the encrypted value to it\n\treturn encryptcookie.EncryptCookie(value, key)\n")
	assert.Contains(t, buf.String(), "Migrating encryptcookie middleware configs")

	require.NoError(t, v3.MigrateEncryptcookieConfig(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}
