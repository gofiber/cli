package cmd

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const renamedZapModule = "zap"

func Test_refreshContrib(t *testing.T) {
	dir := t.TempDir()
	mainSrc := `package main

import _ "github.com/gofiber/contrib/v3/monitor"

func main(){}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
	modSrc := `module test

require github.com/gofiber/contrib/v3/monitor v1.0.0
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

	old := latestContribVersionFn
	latestContribVersionFn = func(string) string { return "v1.2.3" }
	defer func() { latestContribVersionFn = old }()

	c := &cobra.Command{}
	c.SetIn(bytes.NewBufferString("\n"))
	var buf bytes.Buffer
	c.SetOut(&buf)

	changed, err := refreshContrib(c, dir, "")
	require.NoError(t, err)
	assert.True(t, changed)

	content, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)
	assert.Contains(t, string(content), "github.com/gofiber/contrib/v3/monitor")

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Contains(t, string(gm), "github.com/gofiber/contrib/v3/monitor v1.2.3")
}

// A line of a replace block of contrib reads like a requirement, and stays.
func Test_refreshContrib_KeepsReplaces(t *testing.T) {
	dir := t.TempDir()
	mainSrc := `package main

import _ "github.com/gofiber/contrib/v3/monitor"

func main(){}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
	modSrc := `module test

require github.com/gofiber/contrib/v3/monitor v1.0.0

replace (
	github.com/gofiber/contrib/v3/monitor v1.0.0 => ../monitor
)
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

	old := latestContribVersionFn
	latestContribVersionFn = func(string) string { return "v1.2.0" }
	defer func() { latestContribVersionFn = old }()

	c := &cobra.Command{}
	var buf bytes.Buffer
	c.SetOut(&buf)
	c.SetIn(strings.NewReader("\n"))

	changed, err := refreshContrib(c, dir, "")
	require.NoError(t, err)
	assert.True(t, changed)

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, `module test

require github.com/gofiber/contrib/v3/monitor v1.2.0

replace (
	github.com/gofiber/contrib/v3/monitor v1.0.0 => ../monitor
)
`, string(gm))
}

func Test_refreshContrib_RenamedModule(t *testing.T) {
	tests := []struct {
		name        string
		oldImport   string
		oldRequire  string
		newModule   string
		newVersion  string
		notContains string
	}{
		{
			name:        renamedZapModule,
			oldImport:   "github.com/gofiber/contrib/fiberzap",
			oldRequire:  "github.com/gofiber/contrib/fiberzap",
			newModule:   renamedZapModule,
			newVersion:  "v1.1.0",
			notContains: "github.com/gofiber/contrib/fiberzap",
		},
		{
			name:        "i18n",
			oldImport:   "github.com/gofiber/contrib/fiberi18n",
			oldRequire:  "github.com/gofiber/contrib/fiberi18n",
			newModule:   "i18n",
			newVersion:  "v1.0.0",
			notContains: "github.com/gofiber/contrib/fiberi18n",
		},
		{
			name:        "zerolog",
			oldImport:   "github.com/gofiber/contrib/fiberzerolog",
			oldRequire:  "github.com/gofiber/contrib/fiberzerolog",
			newModule:   "zerolog",
			newVersion:  "v1.0.0",
			notContains: "github.com/gofiber/contrib/fiberzerolog",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			mainSrc := "package main\n\nimport _ " + `"` + tt.oldImport + `"` + "\n\nfunc main(){}"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
			modSrc := "module test\n\nrequire " + tt.oldRequire + " v1.0.0\n"
			if tt.name == renamedZapModule {
				modSrc = "module test\n\nrequire " + tt.oldRequire + " v1.0.2\n"
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

			old := latestContribVersionFn
			latestContribVersionFn = func(module string) string {
				if module != tt.newModule {
					t.Fatalf("unexpected module %s", module)
				}
				return tt.newVersion
			}
			defer func() { latestContribVersionFn = old }()

			c := &cobra.Command{}
			c.SetIn(bytes.NewBufferString("\n"))
			var buf bytes.Buffer
			c.SetOut(&buf)

			changed, err := refreshContrib(c, dir, "")
			require.NoError(t, err)
			assert.True(t, changed)

			content, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
			require.NoError(t, err)
			assert.Contains(t, string(content), "github.com/gofiber/contrib/v3/"+tt.newModule)
			assert.NotContains(t, string(content), tt.notContains)

			gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
			require.NoError(t, err)
			assert.Contains(t, string(gm), "github.com/gofiber/contrib/v3/"+tt.newModule+" "+tt.newVersion)
			assert.NotContains(t, string(gm), tt.notContains)
		})
	}
}

func Test_refreshContrib_DeduplicatesRenamedModules(t *testing.T) {
	dir := t.TempDir()
	mainSrc := `package main

import (
	_ "github.com/gofiber/contrib/fiberzap"
	_ "github.com/gofiber/contrib/v3/zap"
)

func main(){}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
	modSrc := `module test

require github.com/gofiber/contrib/fiberzap v1.0.2
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

	old := latestContribVersionFn
	latestCalls := 0
	latestContribVersionFn = func(module string) string {
		latestCalls++
		if module != "zap" {
			t.Fatalf("unexpected module %s", module)
		}
		return "v1.1.0"
	}
	defer func() { latestContribVersionFn = old }()

	c := &cobra.Command{}
	c.SetIn(bytes.NewBufferString("\n"))
	var buf bytes.Buffer
	c.SetOut(&buf)

	changed, err := refreshContrib(c, dir, "")
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 1, latestCalls)
	assert.Equal(t, 1, strings.Count(buf.String(), "Version for github.com/gofiber/contrib/v3/zap"))

	content, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)
	assert.NotContains(t, string(content), "github.com/gofiber/contrib/fiberzap")

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Contains(t, string(gm), "github.com/gofiber/contrib/v3/zap v1.1.0")
	assert.NotContains(t, string(gm), "github.com/gofiber/contrib/fiberzap")
}

func Test_refreshContrib_HashDeduplicatesRenamedModules(t *testing.T) {
	dir := t.TempDir()
	mainSrc := `package main

import (
	_ "github.com/gofiber/contrib/fiberzap"
	_ "github.com/gofiber/contrib/v3/zap"
)

func main(){}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
	modSrc := `module test

require github.com/gofiber/contrib/fiberzap v1.0.2
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

	old := latestContribVersionFn
	latestCalls := 0
	latestContribVersionFn = func(module string) string {
		latestCalls++
		if module != "zap" {
			t.Fatalf("unexpected module %s", module)
		}
		return "v1.1.0"
	}
	defer func() { latestContribVersionFn = old }()

	httpmock.Activate()
	defer httpmock.DeactivateAndReset()

	clearHTTPCache()
	t.Cleanup(clearHTTPCache)
	hash := "abcdef1234567890abcdef1234567890abcdef12"
	httpmock.RegisterResponder(http.MethodGet, "https://proxy.golang.org/github.com/gofiber/contrib/v3/zap/@v/"+hash+".info",
		httpmock.NewStringResponder(http.StatusOK, `{"Version":"v1.1.1-0.20200102030405-abcdef123456"}`))

	c := &cobra.Command{}
	var buf bytes.Buffer
	c.SetOut(&buf)

	changed, err := refreshContrib(c, dir, hash)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 1, latestCalls)

	content, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)
	assert.NotContains(t, string(content), "github.com/gofiber/contrib/fiberzap")

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Contains(t, string(gm), "require github.com/gofiber/contrib/v3/zap v1.1.1-0.20200102030405-abcdef123456\n")
	assert.NotContains(t, string(gm), "github.com/gofiber/contrib/fiberzap")
}

// A version the user types goes in as it is, older than the one required or not; the default,
// the latest release, never moves a module to an older release.
func Test_refreshContrib_TypedVersion(t *testing.T) {
	dir := t.TempDir()
	mainSrc := `package main

import (
	_ "github.com/gofiber/contrib/v3/monitor"
	_ "github.com/gofiber/contrib/v3/websocket"
)

func main(){}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
	modSrc := `module test

require (
	github.com/gofiber/contrib/v3/monitor v1.2.0
	github.com/gofiber/contrib/v3/websocket v1.3.0
)
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

	old := latestContribVersionFn
	latestContribVersionFn = func(string) string { return "v1.1.0" }
	defer func() { latestContribVersionFn = old }()

	c := &cobra.Command{}
	var buf bytes.Buffer
	c.SetOut(&buf)
	c.SetIn(strings.NewReader("1.0.0\n\n"))

	changed, err := refreshContrib(c, dir, "")
	require.NoError(t, err)
	assert.True(t, changed)

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, `module test

require (
	github.com/gofiber/contrib/v3/monitor v1.0.0
	github.com/gofiber/contrib/v3/websocket v1.3.0
)
`, string(gm))
}

// A pinned commit goes in as the version that the Go module proxy gives it, the one go writes:
// a pseudo-version that builds on the newest release the commit follows, which may be older than
// the latest one. Whether go mod tidy can resolve it or not, nothing is skipped.
func Test_refreshStorage_Hash(t *testing.T) {
	dir := t.TempDir()
	mainSrc := `package main

import _ "github.com/gofiber/storage/redis/v3"

func main(){}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
	modSrc := `module test

require github.com/gofiber/storage/redis/v3 v3.6.6
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

	oldLatest, oldResolvable := latestStorageVersionFn, resolvableStorageVersionFn
	latestStorageVersionFn = func(string, string) string {
		t.Fatal("a pinned commit needs no latest release")
		return ""
	}
	resolvableStorageVersionFn = func(string, string) (string, []string) {
		t.Fatal("a pinned commit needs no resolvable release")
		return "", nil
	}
	defer func() { latestStorageVersionFn, resolvableStorageVersionFn = oldLatest, oldResolvable }()

	httpmock.Activate()
	defer httpmock.DeactivateAndReset()
	clearHTTPCache()
	t.Cleanup(clearHTTPCache)
	// the commit before the tag of v3.6.6
	hash := "d05c8673c24b7a6cee94a719906d035617e53c84"
	httpmock.RegisterResponder(http.MethodGet, "https://proxy.golang.org/github.com/gofiber/storage/redis/v3/@v/"+hash+".info",
		httpmock.NewStringResponder(http.StatusOK, `{"Version":"v3.6.6-0.20261215072330-d05c8673c24b","Time":"2026-12-15T07:23:30Z"}`))

	c := &cobra.Command{}
	var buf bytes.Buffer
	c.SetOut(&buf)

	changed, err := refreshStorage(c, dir, hash)
	require.NoError(t, err)
	assert.True(t, changed)

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, "module test\n\nrequire github.com/gofiber/storage/redis/v3 v3.6.6-0.20261215072330-d05c8673c24b\n", string(gm))
	assert.NotContains(t, buf.String(), "Skipping")
}

// A pinned commit that pins no module, such as a mistyped one, fails, and so does one that the
// Go module proxy gives no answer for: neither leaves the project half pinned.
func Test_refreshStorage_HashFailures(t *testing.T) {
	write := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(`package main

import (
	_ "github.com/gofiber/storage/mongodb/v2"
	_ "github.com/gofiber/storage/redis/v3"
)
`), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module test\n\nrequire (\n\tgithub.com/gofiber/storage/mongodb/v2 v2.2.0\n\tgithub.com/gofiber/storage/redis/v3 v3.6.6\n)\n"), 0o600))
		return dir
	}
	const proxy = "https://proxy.golang.org/github.com/gofiber/storage/"

	t.Run("unknown commit", func(t *testing.T) {
		httpmock.Activate()
		defer httpmock.DeactivateAndReset()
		clearHTTPCache()
		t.Cleanup(clearHTTPCache)
		httpmock.RegisterResponder(http.MethodGet, proxy+"mongodb/v2/@v/0000000.info", httpmock.NewStringResponder(http.StatusNotFound, "not found: unknown revision 0000000"))
		httpmock.RegisterResponder(http.MethodGet, proxy+"redis/v3/@v/0000000.info", httpmock.NewStringResponder(http.StatusGone, "not found: unknown revision 0000000"))

		dir := write(t)
		_, err := refreshStorage(&cobra.Command{}, dir, "0000000")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "commit 0000000")
		assert.Contains(t, err.Error(), "unknown revision 0000000")
	})

	t.Run("no answer", func(t *testing.T) {
		httpmock.Activate()
		defer httpmock.DeactivateAndReset()
		clearHTTPCache()
		t.Cleanup(clearHTTPCache)
		httpmock.RegisterResponder(http.MethodGet, proxy+"mongodb/v2/@v/d05c8673c24b.info", httpmock.NewStringResponder(http.StatusServiceUnavailable, "unavailable"))
		httpmock.RegisterResponder(http.MethodGet, proxy+"redis/v3/@v/d05c8673c24b.info",
			httpmock.NewStringResponder(http.StatusOK, `{"Version":"v3.6.6-0.20261215072330-d05c8673c24b"}`))

		dir := write(t)
		_, err := refreshStorage(&cobra.Command{}, dir, "d05c8673c24b")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "github.com/gofiber/storage/mongodb/v2")
		gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
		require.NoError(t, err)
		assert.Contains(t, string(gm), "github.com/gofiber/storage/redis/v3 v3.6.6\n")
	})
}

// A contrib commit that pins no module fails too.
func Test_refreshContrib_UnknownHash(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport _ \"github.com/gofiber/contrib/v3/monitor\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module test\n\nrequire github.com/gofiber/contrib/v3/monitor v1.2.11\n"), 0o600))

	old := latestContribVersionFn
	latestContribVersionFn = func(string) string { return "v1.2.11" }
	defer func() { latestContribVersionFn = old }()

	httpmock.Activate()
	defer httpmock.DeactivateAndReset()
	clearHTTPCache()
	t.Cleanup(clearHTTPCache)
	httpmock.RegisterResponder(http.MethodGet, "https://proxy.golang.org/github.com/gofiber/contrib/v3/monitor/@v/0000000.info",
		httpmock.NewStringResponder(http.StatusNotFound, "not found: unknown revision 0000000"))

	_, err := refreshContrib(&cobra.Command{}, dir, "0000000")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "commit 0000000")

	// a module whose latest release the proxy gives no answer for cannot be pinned either
	latestContribVersionFn = func(string) string { return "" }
	_, err = refreshContrib(&cobra.Command{}, dir, "0000000")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "github.com/gofiber/contrib/v3/monitor")
}

// A module that a pinned commit does not hold at the major the project uses, such as one that
// moved to another major, stays as the project requires it, with a line that says why; the
// others are pinned.
func Test_refreshStorage_HashOfAnotherMajor(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(`package main

import (
	_ "github.com/gofiber/storage/mongodb/v2"
	_ "github.com/gofiber/storage/redis/v3"
)
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module test\n\nrequire (\n\tgithub.com/gofiber/storage/mongodb/v2 v2.2.0\n\tgithub.com/gofiber/storage/redis/v3 v3.6.6\n)\n"), 0o600))

	httpmock.Activate()
	defer httpmock.DeactivateAndReset()
	clearHTTPCache()
	t.Cleanup(clearHTTPCache)
	const hash = "d05c8673c24b"
	httpmock.RegisterResponder(http.MethodGet, "https://proxy.golang.org/github.com/gofiber/storage/mongodb/v2/@v/"+hash+".info",
		httpmock.NewStringResponder(http.StatusNotFound, `not found: mongodb/go.mod has non-.../v2 module path "github.com/gofiber/storage/mongodb/v3"`))
	httpmock.RegisterResponder(http.MethodGet, "https://proxy.golang.org/github.com/gofiber/storage/redis/v3/@v/"+hash+".info",
		httpmock.NewStringResponder(http.StatusOK, `{"Version":"v3.6.6-0.20261215072330-d05c8673c24b"}`))

	c := &cobra.Command{}
	var buf bytes.Buffer
	c.SetOut(&buf)

	changed, err := refreshStorage(c, dir, hash)
	require.NoError(t, err)
	assert.True(t, changed)

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, "module test\n\nrequire (\n\tgithub.com/gofiber/storage/mongodb/v2 v2.2.0\n\tgithub.com/gofiber/storage/redis/v3 v3.6.6-0.20261215072330-d05c8673c24b\n)\n", string(gm))
	assert.Contains(t, buf.String(), "Could not pin github.com/gofiber/storage/mongodb/v2 to commit d05c8673c24b: ")
	assert.Contains(t, buf.String(), "it stays as the project requires it\n")
}

func Test_refreshStorage(t *testing.T) {
	dir := t.TempDir()
	mainSrc := `package main

import _ "github.com/gofiber/storage/redis"

func main(){}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
	modSrc := `module test

require github.com/gofiber/storage/redis v1.0.0
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

	old := resolvableStorageVersionFn
	resolvableStorageVersionFn = func(string, string) (string, []string) { return "v2.3.4", nil }
	defer func() { resolvableStorageVersionFn = old }()

	c := &cobra.Command{}
	var buf bytes.Buffer
	c.SetOut(&buf)

	changed, err := refreshStorage(c, dir, "")
	require.NoError(t, err)
	assert.True(t, changed)

	content, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)
	assert.Contains(t, string(content), "github.com/gofiber/storage/redis/v2")

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Contains(t, string(gm), "github.com/gofiber/storage/redis/v2 v2.3.4")
}

// Releases of gofiber/storage require modules of the repository, such as its testhelpers, at
// versions that were never published, which go mod tidy cannot resolve: the refresh takes the
// newest release whose requirements resolve, and says which ones it skipped.
func Test_latestStorageVersion_SkipsUnresolvableReleases(t *testing.T) {
	httpmock.Activate()
	defer httpmock.DeactivateAndReset()
	clearHTTPCache()
	t.Cleanup(clearHTTPCache)

	const proxy = "https://proxy.golang.org/github.com/gofiber/storage/"
	broken := "module github.com/gofiber/storage/mysql/v2\n\ngo 1.24\n\nrequire github.com/gofiber/storage/testhelpers/tck v1.0.0\n\nreplace github.com/gofiber/storage/testhelpers/tck => ../testhelpers/tck\n"
	httpmock.RegisterResponder(http.MethodGet, proxy+"mysql/v2/@v/list", httpmock.NewStringResponder(200, "v2.2.0\nv2.4.7\nv2.3.0\nv2.5.0-rc.1\nv2.1.0\n"))
	httpmock.RegisterResponder(http.MethodGet, proxy+"mysql/v2/@v/v2.4.7.mod", httpmock.NewStringResponder(200, broken))
	httpmock.RegisterResponder(http.MethodGet, proxy+"mysql/v2/@v/v2.3.0.mod", httpmock.NewStringResponder(200, broken))
	httpmock.RegisterResponder(http.MethodGet, proxy+"mysql/v2/@v/v2.2.0.mod", httpmock.NewStringResponder(200,
		"module github.com/gofiber/storage/mysql/v2\n\ngo 1.23\n\nrequire (\n\tgithub.com/go-sql-driver/mysql v1.9.0\n\tgithub.com/gofiber/storage/testhelpers/tck v0.1.0\n)\n"))
	httpmock.RegisterResponder(http.MethodGet, proxy+"testhelpers/tck/@v/v1.0.0.info", httpmock.NewStringResponder(404, "not found"))
	httpmock.RegisterResponder(http.MethodGet, proxy+"testhelpers/tck/@v/v0.1.0.info", httpmock.NewStringResponder(200, `{"Version":"v0.1.0"}`))

	version, skipped := latestStorageVersion("mysql", "v2")
	assert.Equal(t, "v2.2.0", version)
	assert.Equal(t, []string{"Skipping 2 releases of github.com/gofiber/storage/mysql/v2, v2.3.0 to v2.4.7: they require github.com/gofiber/storage/testhelpers/tck v1.0.0, which the Go module proxy does not have"}, skipped)
	assert.Equal(t, 1, httpmock.GetCallCountInfo()["GET "+proxy+"testhelpers/tck/@v/v1.0.0.info"])
}

// No release that resolves: the module stays as the project requires it.
func Test_latestStorageVersion_NoReleaseResolves(t *testing.T) {
	httpmock.Activate()
	defer httpmock.DeactivateAndReset()
	clearHTTPCache()
	t.Cleanup(clearHTTPCache)

	const proxy = "https://proxy.golang.org/github.com/gofiber/storage/"
	httpmock.RegisterResponder(http.MethodGet, proxy+"valkey/@v/list", httpmock.NewStringResponder(200, "v0.2.0\n"))
	httpmock.RegisterResponder(http.MethodGet, proxy+"valkey/@v/v0.2.0.mod", httpmock.NewStringResponder(200,
		"module github.com/gofiber/storage/valkey\n\nrequire github.com/gofiber/storage/testhelpers/redis v0.0.0-00010101000000-000000000000\n"))
	httpmock.RegisterResponder(http.MethodGet, proxy+"testhelpers/redis/@v/v0.0.0-00010101000000-000000000000.info", httpmock.NewStringResponder(410, "gone"))

	version, skipped := latestStorageVersion("valkey", "")
	assert.Empty(t, version)
	assert.Equal(t, []string{
		"Skipping github.com/gofiber/storage/valkey v0.2.0: it requires github.com/gofiber/storage/testhelpers/redis v0.0.0-00010101000000-000000000000, which the Go module proxy does not have",
		"No release of github.com/gofiber/storage/valkey resolves: it stays as the project requires it",
	}, skipped)
}

// A release the proxy gives no answer for, after a few tries, is one the refresh cannot vouch
// for: the module stays as the project requires it. A failure that passes is tried again.
func Test_latestStorageVersion_ProxyFailures(t *testing.T) {
	httpmock.Activate()
	defer httpmock.DeactivateAndReset()
	clearHTTPCache()
	t.Cleanup(clearHTTPCache)

	const proxy = "https://proxy.golang.org/github.com/gofiber/storage/"
	httpmock.RegisterResponder(http.MethodGet, proxy+"mysql/v2/@v/list", httpmock.NewStringResponder(200, "v2.2.0\nv2.4.7\n"))
	httpmock.RegisterResponder(http.MethodGet, proxy+"mysql/v2/@v/v2.4.7.mod", httpmock.NewStringResponder(503, "unavailable"))

	version, lines := latestStorageVersion("mysql", "v2")
	assert.Empty(t, version)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "Could not check github.com/gofiber/storage/mysql/v2 v2.4.7: ")
	assert.Contains(t, lines[0], "it stays as the project requires it")
	assert.Equal(t, 3, httpmock.GetCallCountInfo()["GET "+proxy+"mysql/v2/@v/v2.4.7.mod"])

	// a failure that passes
	calls := 0
	httpmock.RegisterResponder(http.MethodGet, proxy+"redis/v3/@v/list", httpmock.NewStringResponder(200, "v3.6.6\n"))
	httpmock.RegisterResponder(http.MethodGet, proxy+"redis/v3/@v/v3.6.6.mod", func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return httpmock.NewStringResponse(502, "bad gateway"), nil
		}
		return httpmock.NewStringResponse(200, "module github.com/gofiber/storage/redis/v3\n"), nil
	})
	version, lines = latestStorageVersion("redis", "v3")
	assert.Equal(t, "v3.6.6", version)
	assert.Empty(t, lines)

	// a list the proxy gives no answer for
	httpmock.RegisterResponder(http.MethodGet, proxy+"valkey/@v/list", httpmock.NewErrorResponder(errors.New("connection reset")))
	version, lines = latestStorageVersion("valkey", "")
	assert.Empty(t, version)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "Could not list the releases of github.com/gofiber/storage/valkey: ")
}

// The refresh moves the requirements only: a line of a replace or an exclude block reads the
// same, and stays. A newer release that the project requires already stays too.
func Test_refreshStorage_KeepsNewerReleasesAndOtherDirectives(t *testing.T) {
	dir := t.TempDir()
	mainSrc := `package main

import (
	_ "github.com/gofiber/storage/mysql/v2"
	_ "github.com/gofiber/storage/redis/v3"
)

func main(){}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
	modSrc := `module test

require (
	github.com/gofiber/storage/mysql/v2 v2.4.7
	github.com/gofiber/storage/redis/v3 v3.4.1 // indirect
)

replace (
	github.com/gofiber/storage/redis/v3 v3.4.1 => ../redis
)

exclude (
	github.com/gofiber/storage/redis/v3 v3.5.0
)
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

	old := resolvableStorageVersionFn
	resolvableStorageVersionFn = func(module, _ string) (string, []string) {
		if module == "mysql" {
			return "v2.2.0", []string{"Skipping github.com/gofiber/storage/mysql/v2 v2.4.7: it requires github.com/gofiber/storage/testhelpers/tck v1.0.0, which the Go module proxy does not have"}
		}
		return "v3.6.6", nil
	}
	defer func() { resolvableStorageVersionFn = old }()

	c := &cobra.Command{}
	var buf bytes.Buffer
	c.SetOut(&buf)

	changed, err := refreshStorage(c, dir, "")
	require.NoError(t, err)
	assert.True(t, changed)

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Equal(t, `module test

require (
	github.com/gofiber/storage/mysql/v2 v2.4.7
	github.com/gofiber/storage/redis/v3 v3.6.6 // indirect
)

replace (
	github.com/gofiber/storage/redis/v3 v3.4.1 => ../redis
)

exclude (
	github.com/gofiber/storage/redis/v3 v3.5.0
)
`, string(gm))
	assert.Contains(t, buf.String(), "Skipping github.com/gofiber/storage/mysql/v2 v2.4.7: it requires github.com/gofiber/storage/testhelpers/tck v1.0.0, which the Go module proxy does not have\n")
	assert.Contains(t, buf.String(), "Refreshing storage packages\n")
}

func Test_refreshTemplates(t *testing.T) {
	dir := t.TempDir()
	mainSrc := `package main

import _ "github.com/gofiber/template/html/v2"

func main(){}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o600))
	modSrc := `module test

require github.com/gofiber/template/html/v2 v2.0.0
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o600))

	old := latestTemplateVersionFn
	latestTemplateVersionFn = func(string, string) string { return "v3.2.1" }
	defer func() { latestTemplateVersionFn = old }()

	c := &cobra.Command{}
	var buf bytes.Buffer
	c.SetOut(&buf)

	changed, err := refreshTemplates(c, dir, "")
	require.NoError(t, err)
	assert.True(t, changed)

	content, err := os.ReadFile(filepath.Join(dir, "main.go")) // #nosec G304
	require.NoError(t, err)
	assert.Contains(t, string(content), "github.com/gofiber/template/html/v3")

	gm, err := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304
	require.NoError(t, err)
	assert.Contains(t, string(gm), "github.com/gofiber/template/html/v3 v3.2.1")
}
