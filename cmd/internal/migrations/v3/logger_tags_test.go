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

func Test_MigrateLoggerTags(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mloggertest")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/middleware/logger"
)
var _ = logger.TagHeader
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerTags(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "TagHeader")
	assert.Contains(t, content, "TagReqHeader")
	assert.Contains(t, buf.String(), "Migrating logger tag constants")
}

// v3 has no ${header:} tag, and the logger panics on a format that names a tag it does not
// know; the values the requestid and basicauth middlewares kept in Locals are tags of their
// own. A format held in a constant of another file is found by the tags it uses.
func Test_MigrateLoggerTags_Format(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	withLogger := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v3/middleware/logger"

var _ = logger.New(logger.Config{Format: "[" + logger.TagHeader + "Authorization] ${header:Accept}\n"})
`)
	constants := filepath.Join(dir, "format.go")
	require.NoError(t, os.WriteFile(constants, []byte(`package main

const format = "${time} ${header:X-Trace} ${locals:requestid} ${locals:username} ${status}\n"

// other is no logger format: none of its tags is one of the logger's.
const other = "${header:Host}"
`), 0o600))

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateLoggerTags(newCmd(&buf), dir, nil, nil))

	assert.Equal(t, `package main

import "github.com/gofiber/fiber/v3/middleware/logger"

var _ = logger.New(logger.Config{Format: "[" + logger.TagReqHeader + "Authorization] ${reqHeader:Accept}\n"})
`, readFile(t, withLogger))
	assert.Equal(t, `package main

const format = "${time} ${reqHeader:X-Trace} ${requestid} ${username} ${status}\n"

// other is no logger format: none of its tags is one of the logger's.
const other = "${header:Host}"
`, readFile(t, constants))
}
