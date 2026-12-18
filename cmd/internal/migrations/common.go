package migrations

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	// pkgRegex matches the requirement of Fiber, with a comment such as
	// "// indirect" behind it and in a go.mod written with CRLF line endings.
	pkgRegex         = regexp.MustCompile(`(?m)^(\s*(?:require\s+)?)(github\.com/gofiber/fiber/)(v\d+)(\s+)(v[\w.+-]+)([ \t]*(?://[^\r\n]*)?)(\r?)$`)
	fiberImportRegex = regexp.MustCompile(`(^|")github\.com/gofiber/fiber/v\d+`)
)

func MigrateGoPkgs(cmd *cobra.Command, cwd string, _, target *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		replacement := fmt.Sprintf("${1}github.com/gofiber/fiber/v%d", target.Major())
		return fiberImportRegex.ReplaceAllString(content, replacement)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate Go packages: %w", err)
	}

	// Every module of the project that requires Fiber moves to the target, the
	// ones nested in it too: their imports were rewritten above.
	modFiles, err := goModFiles(cwd)
	if err != nil {
		return err
	}
	for _, modFile := range modFiles {
		fileContent, err := os.ReadFile(modFile) // #nosec G304 -- reading module file
		if err != nil {
			return fmt.Errorf("read %s: %w", modFile, err)
		}

		// replace old version with new version in go.mod file
		fileContentStr := pkgRegex.ReplaceAllString(
			string(fileContent),
			"${1}${2}v"+strconv.FormatUint(target.Major(), 10)+"${4}v"+target.String()+"${6}${7}",
		)

		if fileContentStr != string(fileContent) {
			// update go.mod file
			if err := os.WriteFile(modFile, []byte(fileContentStr), 0o600); err != nil {
				return fmt.Errorf("write %s: %w", modFile, err)
			}
			changed = true
		}
	}

	if !changed {
		return nil
	}

	cmd.Println("Migrating Go packages")

	return nil
}

// goModFiles returns the go.mod of the project in cwd, which has to exist, followed
// by those of the modules nested in it. Vendor directories are skipped.
func goModFiles(cwd string) ([]string, error) {
	root := filepath.Join(cwd, "go.mod")
	if _, err := os.Stat(root); err != nil {
		return nil, fmt.Errorf("read %s: %w", root, err)
	}
	files := []string{root}
	err := filepath.WalkDir(cwd, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "vendor" {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "go.mod" && path != root {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", cwd, err)
	}
	return files, nil
}
