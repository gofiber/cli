package v3

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"
	"golang.org/x/mod/modfile"

	"github.com/gofiber/cli/cmd/internal"
)

var contribImportRe = regexp.MustCompile(`(["\x60])github\.com/gofiber/contrib/([^"\x60\s]+)`)

const (
	contribPrefix   = "github.com/gofiber/contrib/"
	contribV3Prefix = "github.com/gofiber/contrib/v3/"
)

// MigrateContribPackages updates imports and module requirements that reference
// github.com/gofiber/contrib to use the v3 module path.
func MigrateContribPackages(cmd *cobra.Command, cwd string, _, target *semver.Version) error {
	changedImports, err := internal.ChangeFileContent(cwd, func(content string) string {
		content = keepContribPackageNames(content)
		content = contribImportRe.ReplaceAllStringFunc(content, func(match string) string {
			sub := contribImportRe.FindStringSubmatch(match)
			if len(sub) != 3 {
				return match
			}
			rest := sub[2]
			if hasVersionPrefix(rest) {
				return match
			}
			rest = internal.NormalizeContribModule(rest)
			return sub[1] + contribV3Prefix + rest
		})
		content = migrateLegacyJWTImport(content)
		content = migrateLegacyModuleImports(content)
		return migrateFilterFields(content)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate contrib imports: %w", err)
	}

	modChanged := false
	walkErr := filepath.WalkDir(cwd, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "go.mod" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat %s: %w", path, err)
		}

		b, err := os.ReadFile(path) // #nosec G304 -- reading module file
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		content := string(b)
		contribMods := contribRequirements(content)
		legacyJWT := legacyJWTModules(content)
		legacyMods := legacyModuleRequirements(content)
		if len(contribMods) == 0 && len(legacyJWT) == 0 && len(legacyMods) == 0 {
			return nil
		}

		updated := content

		// the replaces of a moved module stay, with a note
		for _, old := range contribMods {
			module := internal.NormalizeContribModule(strings.TrimPrefix(old, contribPrefix))

			version, err := contribV3Version(module, target)
			if err != nil {
				return fmt.Errorf("fetch contrib %s version: %w", module, err)
			}

			updated = requireMovedModule(updated, old, contribV3Prefix+module, version)
			updated = noteMovedReplaces(updated, old, contribV3Prefix+module)
		}

		// the standalone jwt module of the v2 era moved to contrib
		for _, legacy := range legacyJWT {
			version, err := contribV3Version(contribJWT, target)
			if err != nil {
				return fmt.Errorf("fetch contrib jwt version: %w", err)
			}

			updated = requireMovedModule(updated, legacy, contribV3Prefix+contribJWT, version)
			updated = noteMovedReplaces(updated, legacy, contribV3Prefix+contribJWT)
		}

		// the standalone websocket module of the v2 era moved to contrib
		for _, legacy := range legacyMods {
			version, err := contribV3Version(legacy.contrib, target)
			if err != nil {
				return fmt.Errorf("fetch contrib %s version: %w", legacy.contrib, err)
			}

			updated = requireMovedModule(updated, legacy.path, legacy.target, version)
			updated = noteMovedReplaces(updated, legacy.path, legacy.target)
		}

		if updated == content {
			return nil
		}
		if err := os.WriteFile(path, []byte(updated), info.Mode().Perm()); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
		modChanged = true
		return nil
	})
	if walkErr != nil {
		return fmt.Errorf("failed to migrate contrib modules: %w", walkErr)
	}

	if !changedImports && !modChanged {
		return nil
	}

	cmd.Println("Migrating contrib packages")
	return nil
}

// keepContribPackageNames names the import of a renamed module of contrib after its package of
// v2, which is the name of the module of v2: the package of github.com/gofiber/contrib/fiberzap
// is fiberzap, and the one of github.com/gofiber/contrib/v3/zap is zap. Only the import of the
// module itself gets a name; a package inside the module keeps its name.
func keepContribPackageNames(content string) string {
	if !strings.Contains(content, contribPrefix) {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}

	for _, spec := range src.file.Imports {
		if spec.Name != nil {
			continue
		}
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		rest, found := strings.CutPrefix(path, contribPrefix)
		if !found || hasVersionPrefix(rest) {
			continue
		}
		renamed := internal.NormalizeContribModule(rest)
		if renamed == rest || strings.Contains(renamed, "/") {
			continue
		}
		legacy, _, _ := strings.Cut(rest, "/")
		src.insertAt(spec.Path.Pos(), legacy+" ")
	}

	return src.apply()
}

func hasVersionPrefix(rest string) bool {
	if len(rest) < 2 || rest[0] != 'v' || rest[1] < '0' || rest[1] > '9' {
		return false
	}
	i := 2
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == len(rest) {
		return true
	}
	return rest[i] == '/'
}

// contribRequirements returns the modules of contrib of the v2 era that a go.mod requires.
func contribRequirements(goMod string) []string {
	file, err := modfile.ParseLax("go.mod", []byte(goMod), nil)
	if err != nil {
		return nil
	}
	var paths []string
	for _, req := range file.Require {
		rest, ok := strings.CutPrefix(req.Mod.Path, contribPrefix)
		if ok && rest != "" && !hasVersionPrefix(rest) && !slices.Contains(paths, req.Mod.Path) {
			paths = append(paths, req.Mod.Path)
		}
	}
	return paths
}
