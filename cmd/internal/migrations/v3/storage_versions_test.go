package v3

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_MigrateStorageVersions(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mstorageversions")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	content := `package main

import (
    "github.com/gofiber/fiber/v3"
    "github.com/gofiber/storage/sqlite3"
    "github.com/gofiber/storage/redis"
    "github.com/gofiber/storage/postgres"
)

func main() {
    store := sqlite3.New()
    cache := redis.New()
    pg := postgres.New()
}
`

	err = os.WriteFile(filepath.Join(dir, "main.go"), []byte(content), 0o600)
	require.NoError(t, err)

	cmd := &cobra.Command{}
	err = MigrateStorageVersions(cmd, dir, nil, nil)
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)

	result := string(data)
	assert.Contains(t, result, `"github.com/gofiber/storage/sqlite3/v2"`)
	assert.Contains(t, result, `"github.com/gofiber/storage/redis/v3"`)
	assert.Contains(t, result, `"github.com/gofiber/storage/postgres/v3"`)
	assert.NotContains(t, result, `"github.com/gofiber/storage/sqlite3"`)
	assert.NotContains(t, result, `"github.com/gofiber/storage/redis"`)
	assert.NotContains(t, result, `"github.com/gofiber/storage/postgres"`)
}

func Test_MigrateStorageVersions_AlreadyV2(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mstorageversions")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	content := `package main

import (
    "github.com/gofiber/fiber/v3"
    "github.com/gofiber/storage/sqlite3/v2"
    "github.com/gofiber/storage/redis/v3"
)

func main() {
    store := sqlite3.New()
    cache := redis.New()
}
`

	err = os.WriteFile(filepath.Join(dir, "main.go"), []byte(content), 0o600)
	require.NoError(t, err)

	cmd := &cobra.Command{}
	err = MigrateStorageVersions(cmd, dir, nil, nil)
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)

	result := string(data)
	// Should remain unchanged
	assert.Contains(t, result, `"github.com/gofiber/storage/sqlite3/v2"`)
	assert.Contains(t, result, `"github.com/gofiber/storage/redis/v3"`)
	// Should not have duplicate version suffixes
	assert.NotContains(t, result, `"github.com/gofiber/storage/sqlite3/v2/v2"`)
	assert.NotContains(t, result, `"github.com/gofiber/storage/redis/v3/v3"`)
}

func Test_MigrateStorageVersions_MixedVersions(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mstorageversions")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	content := `package main

import (
    "github.com/gofiber/storage/sqlite3"
    "github.com/gofiber/storage/redis/v3"
    "github.com/gofiber/storage/postgres"
)

func main() {
    store := sqlite3.New()
    cache := redis.New()
    pg := postgres.New()
}
`

	err = os.WriteFile(filepath.Join(dir, "main.go"), []byte(content), 0o600)
	require.NoError(t, err)

	cmd := &cobra.Command{}
	err = MigrateStorageVersions(cmd, dir, nil, nil)
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)

	result := string(data)
	// Only the non-versioned imports should be updated
	assert.Contains(t, result, `"github.com/gofiber/storage/sqlite3/v2"`)
	assert.Contains(t, result, `"github.com/gofiber/storage/postgres/v3"`)
	// Already versioned should remain unchanged
	assert.Contains(t, result, `"github.com/gofiber/storage/redis/v3"`)
	// Should not have old versions
	assert.NotContains(t, result, `"github.com/gofiber/storage/sqlite3"`)
	assert.NotContains(t, result, `"github.com/gofiber/storage/postgres"`)
}

func Test_MigrateStorageVersions_V2ToV3(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mstorageversions")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	content := `package main

import (
    "github.com/gofiber/storage/redis/v2"
    "github.com/gofiber/storage/postgres/v2"
    "github.com/gofiber/storage/sqlite3/v2"
)

func main() {
    cache := redis.New()
    pg := postgres.New()
    store := sqlite3.New()
}
`

	err = os.WriteFile(filepath.Join(dir, "main.go"), []byte(content), 0o600)
	require.NoError(t, err)

	cmd := &cobra.Command{}
	err = MigrateStorageVersions(cmd, dir, nil, nil)
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)

	result := string(data)
	// redis and postgres should upgrade from v2 to v3
	assert.Contains(t, result, `"github.com/gofiber/storage/redis/v3"`)
	assert.Contains(t, result, `"github.com/gofiber/storage/postgres/v3"`)
	// sqlite3 stays at v2 (no v3 available)
	assert.Contains(t, result, `"github.com/gofiber/storage/sqlite3/v2"`)
	// Should not have old v2 versions for redis/postgres
	assert.NotContains(t, result, `"github.com/gofiber/storage/redis/v2"`)
	assert.NotContains(t, result, `"github.com/gofiber/storage/postgres/v2"`)
}

func Test_MigrateStorageVersions_UnknownPackages(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mstorageversions")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	content := `package main

import (
    "github.com/gofiber/storage/aerospike"
    "github.com/gofiber/storage/nats"
    "github.com/gofiber/storage/sqlite3"
)

func main() {
    aero := aerospike.New()
    n := nats.New()
    store := sqlite3.New()
}
`

	err = os.WriteFile(filepath.Join(dir, "main.go"), []byte(content), 0o600)
	require.NoError(t, err)

	cmd := &cobra.Command{}
	err = MigrateStorageVersions(cmd, dir, nil, nil)
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)

	result := string(data)
	// Known package should be updated
	assert.Contains(t, result, `"github.com/gofiber/storage/sqlite3/v2"`)
	// Unknown packages should remain unchanged (they're v1/unversioned)
	assert.Contains(t, result, `"github.com/gofiber/storage/aerospike"`)
	assert.Contains(t, result, `"github.com/gofiber/storage/nats"`)
}

// The Storage of Fiber v3 has methods with a context, which a storage module of an older
// release lacks: a requirement of such a release moves up to the first that has them, unless
// a replace says where the module comes from. A requirement of an older major moves to the
// major the imports moved to, and a newer major stays.
func Test_MigrateStorageVersions_GoMod(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	main := `package main

import (
	"github.com/gofiber/storage/minio"
	"github.com/gofiber/storage/mongodb/v3"
	"github.com/gofiber/storage/mysql"
	"github.com/gofiber/storage/postgres/v3"
	"github.com/gofiber/storage/redis/v3"
)

var _, _, _, _, _ = minio.New, mongodb.New, mysql.New, postgres.New, redis.New
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(main), 0o600))
	goMod := `module example

go 1.25

require (
	github.com/gofiber/fiber/v3 v3.8.0
	github.com/gofiber/storage/minio v0.3.0
	github.com/gofiber/storage/mongodb/v3 v3.0.1
	github.com/gofiber/storage/mysql v1.3.2 // indirect
	github.com/gofiber/storage/postgres/v3 v3.5.0
	github.com/gofiber/storage/redis/v3 v3.1.0
)

replace github.com/gofiber/storage/minio => ../minio
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o600))

	var buf bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&buf)
	require.NoError(t, MigrateStorageVersions(cmd, dir, nil, nil))

	data, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)
	result := string(data)
	assert.Contains(t, result, `"github.com/gofiber/storage/mongodb/v3"`)
	assert.Contains(t, result, `"github.com/gofiber/storage/mysql/v2"`)

	data, err = os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, `module example

go 1.25

require (
	github.com/gofiber/fiber/v3 v3.8.0
	github.com/gofiber/storage/minio v0.3.0
	github.com/gofiber/storage/mongodb/v3 v3.0.1
	github.com/gofiber/storage/mysql/v2 v2.2.0 // indirect
	github.com/gofiber/storage/postgres/v3 v3.5.0
	github.com/gofiber/storage/redis/v3 v3.4.1
)

replace github.com/gofiber/storage/minio => ../minio
`, string(data))
	assert.Contains(t, buf.String(), "Migrated storage package versions")

	// a second run leaves the files as they are
	buf.Reset()
	require.NoError(t, MigrateStorageVersions(cmd, dir, nil, nil))
	again, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, string(data), string(again))
	assert.Empty(t, buf.String())
}

// A requirement of the module of the new major that the go.mod has already is the one that
// stays: the requirement of the old major goes with go mod tidy.
func Test_MigrateStorageVersions_GoModBothMajors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(`package main

import "github.com/gofiber/storage/redis/v3"

var _ = redis.New
`), 0o600))
	goMod := `module example

go 1.25

require (
	github.com/gofiber/storage/redis v1.3.4
	github.com/gofiber/storage/redis/v3 v3.5.0
)
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o600))

	require.NoError(t, MigrateStorageVersions(&cobra.Command{}, dir, nil, nil))

	data, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, goMod, string(data))
}

// A replace of a storage module of an older major stays as it was, with a note: the imports
// moved to the new major, which it does not apply to.
func Test_MigrateStorageVersions_ReplaceOfOldMajor(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(`package main

import "github.com/gofiber/storage/redis"

var _ = redis.New
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(`module example

go 1.25

require github.com/gofiber/storage/redis v1.3.4

replace github.com/gofiber/storage/redis => ../redis
`), 0o600))

	require.NoError(t, MigrateStorageVersions(&cobra.Command{}, dir, nil, nil))

	data, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, `module example

go 1.25

require github.com/gofiber/storage/redis/v3 v3.4.1

// TODO: the migration requires github.com/gofiber/storage/redis/v3 in place of github.com/gofiber/storage/redis, which this replace does not apply to
replace github.com/gofiber/storage/redis => ../redis
`, string(data))
}

func Test_MigrateStorageVersions_ReplaceOfOldMajorBesideNew(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(`package main

import "github.com/gofiber/storage/redis"

var _ = redis.New
`), 0o600))
	goMod := `module example

go 1.25

require (
	github.com/gofiber/storage/redis v1.3.4
	github.com/gofiber/storage/redis/v3 v3.4.1
)

replace (
	github.com/gofiber/storage/redis => ../redis
)
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o600))

	require.NoError(t, MigrateStorageVersions(&cobra.Command{}, dir, nil, nil))
	require.NoError(t, MigrateStorageVersions(&cobra.Command{}, dir, nil, nil))

	data, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, `module example

go 1.25

require (
	github.com/gofiber/storage/redis v1.3.4
	github.com/gofiber/storage/redis/v3 v3.4.1
)

replace (
	// TODO: the migration requires github.com/gofiber/storage/redis/v3 in place of github.com/gofiber/storage/redis, which this replace does not apply to
	github.com/gofiber/storage/redis => ../redis
)
`, string(data))
}
