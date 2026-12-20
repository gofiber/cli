package migrations

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"
	"golang.org/x/mod/modfile"

	"github.com/gofiber/cli/cmd/internal"
)

// MigrateGoVersion ensures that all go.mod files referencing Fiber declare at
// least the provided Go version. The directories internal.SkipDir names are skipped.
func MigrateGoVersion(minVersion string) func(*cobra.Command, string, *semver.Version, *semver.Version) error {
	minVer := semver.MustParse(minVersion)
	return func(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
		dirs, err := fiberModuleDirs(cwd)
		if err != nil {
			return fmt.Errorf("find modules: %w", err)
		}
		anyChanged := false
		for _, dir := range dirs {
			modFile := filepath.Join(dir, "go.mod")
			b, err := os.ReadFile(modFile) // #nosec G304
			if err != nil {
				return fmt.Errorf("read %s: %w", modFile, err)
			}
			lines := strings.Split(string(b), "\n")
			changed := false
			for i, line := range lines {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "go ") {
					currVer, err := semver.NewVersion(strings.TrimSpace(strings.TrimPrefix(trimmed, "go")))
					if err != nil {
						return fmt.Errorf("parse go version in %s: %w", modFile, err)
					}
					if currVer.LessThan(minVer) {
						lines[i] = "go " + minVer.String()
						// Keep the line ending of a go.mod written with CRLF.
						if strings.HasSuffix(line, "\r") {
							lines[i] += "\r"
						}
						changed = true
					}
					break
				}
			}
			if changed {
				if err := os.WriteFile(modFile, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
					return fmt.Errorf("write %s: %w", modFile, err)
				}
				anyChanged = true
			}
		}
		if anyChanged {
			cmd.Printf("Ensuring go version >= %s\n", minVer.String())
		}
		return nil
	}
}

// fiberGoVersions holds the go directive of the go.mod of the releases of Fiber v3,
// newest first: a project that requires such a release has to declare at least that
// version of Go.
var fiberGoVersions = []struct {
	from      *semver.Version
	goVersion string
}{
	{from: semver.MustParse("3.6.0-0"), goVersion: "1.26"},
	{from: semver.MustParse("3.0.0-rc.1"), goVersion: "1.25"},
	{from: semver.MustParse("3.0.0-beta.5"), goVersion: "1.24"},
	{from: semver.MustParse("3.0.0-beta.4"), goVersion: "1.23"},
	{from: semver.MustParse("3.0.0-0"), goVersion: "1.21"},
}

// MigrateGoVersionForTarget raises the go directive of the go.mod files that require
// Fiber to the version that the target release of Fiber declares.
func MigrateGoVersionForTarget(cmd *cobra.Command, cwd string, curr, target *semver.Version) error {
	for _, v := range fiberGoVersions {
		if !target.LessThan(v.from) {
			return MigrateGoVersion(v.goVersion)(cmd, cwd, curr, target)
		}
	}
	return nil
}

// fiberModuleDirs returns directories under root containing a go.mod file that
// requires github.com/gofiber/fiber, outside the directories internal.SkipDir names.
func fiberModuleDirs(root string) ([]string, error) {
	var dirs []string
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && internal.SkipDir(root, path, d.Name()) {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "go.mod" {
			b, err := os.ReadFile(path) // #nosec G304 -- reading module file
			if err != nil {
				return fmt.Errorf("read %s: %w", path, err)
			}
			mf, err := modfile.Parse(path, b, nil)
			if err != nil {
				return fmt.Errorf("parse %s: %w", path, err)
			}
			for _, r := range mf.Require {
				if strings.HasPrefix(r.Mod.Path, "github.com/gofiber/fiber") {
					dirs = append(dirs, filepath.Dir(path))
					break
				}
			}
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("walk %s: %w", root, walkErr)
	}
	return dirs, nil
}
