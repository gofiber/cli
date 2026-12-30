package migrations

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

var (
	// pkgRegex matches the requirement of Fiber, with a comment such as
	// "// indirect" behind it and in a go.mod written with CRLF line endings.
	pkgRegex         = regexp.MustCompile(`(?m)^(\s*(?:require\s+)?)(github\.com/gofiber/fiber/)(v\d+)(\s+)(v[\w.+-]+)([ \t]*(?://[^\r\n]*)?)(\r?)$`)
	fiberModuleRegex = regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+$`)
	fiberImportRegex = regexp.MustCompile(`(^|")github\.com/gofiber/fiber/v\d+`)
	// goimports does not recognize a raw-string import path, so it gets plain quotes first.
	rawFiberImportRegex = regexp.MustCompile("(?m)^(\\s*(?:import\\s*\\(?\\s*)?(?:[\\w.]+\\s+)?)`(github\\.com/gofiber/fiber/v\\d+[\\w./-]*)`")
)

func MigrateGoPkgs(cmd *cobra.Command, cwd string, _, target *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		replacement := fmt.Sprintf("${1}github.com/gofiber/fiber/v%d", target.Major())
		content = rawFiberImportRegex.ReplaceAllString(content, `$1"$2"`)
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
	var unused []string
	for _, modFile := range modFiles {
		fileContent, err := os.ReadFile(modFile) // #nosec G304 -- reading module file
		if err != nil {
			return fmt.Errorf("read %s: %w", modFile, err)
		}

		// replace old version with new version in the requirements of the go.mod file
		fileContentStr := replaceRequirements(
			string(fileContent),
			"${1}${2}v"+strconv.FormatUint(target.Major(), 10)+"${4}v"+target.String()+"${6}${7}",
		)

		if fileContentStr != string(fileContent) {
			// update go.mod file
			if err := os.WriteFile(modFile, []byte(fileContentStr), 0o600); err != nil {
				return fmt.Errorf("write %s: %w", modFile, err)
			}
			changed = true
			rel, err := filepath.Rel(cwd, modFile)
			if err != nil {
				rel = modFile
			}
			unused = append(unused, unusedReplaces(rel, fileContent, target)...)
		}
	}

	if !changed {
		return nil
	}

	cmd.Println("Migrating Go packages")
	for _, note := range unused {
		cmd.Println(note)
	}

	return nil
}

// unusedReplaces returns a note for each replace directive of goMod, the go.mod at path before
// its migration, that stops applying once the requirement of Fiber moves to target: a replaced
// Fiber, such as a local fork, would go out of use without a word. The directive stays as it is,
// since the replacement holds the old major version, which does not build under the new path.
func unusedReplaces(path string, goMod []byte, target *semver.Version) []string {
	mf, err := modfile.Parse(path, goMod, nil)
	if err != nil {
		return nil // go mod reports it
	}
	fiber := fmt.Sprintf("github.com/gofiber/fiber/v%d", target.Major())
	var notes []string
	for _, r := range mf.Replace {
		if r.Old.Path == fiber || !fiberModuleRegex.MatchString(r.Old.Path) ||
			!slices.ContainsFunc(mf.Require, func(req *modfile.Require) bool { return req.Mod.Path == r.Old.Path }) {
			continue
		}
		notes = append(notes, fmt.Sprintf("Not migrated: %s replaces %s with %s, which is no longer used now that it requires %s. "+
			"Replace %[4]s once the replacement is on v%[5]d, or remove the directive",
			path, r.Old.Path, strings.TrimSpace(r.New.Path+" "+r.New.Version), fiber, target.Major()))
	}
	return notes
}

// replaceRequirements replaces the requirement of Fiber with repl, in a require directive or an
// entry of a require block of goMod. An exclude, a replace or a retract of Fiber stays as it is.
func replaceRequirements(goMod, repl string) string {
	lines := strings.SplitAfter(goMod, "\n")
	block := ""
	for i, line := range lines {
		code := strings.TrimSpace(line)
		if j := strings.Index(code, "//"); j >= 0 {
			code = strings.TrimSpace(code[:j])
		}
		fields := strings.Fields(code)
		switch {
		case block != "":
			if code == ")" {
				block = ""
			} else if block == "require" {
				lines[i] = pkgRegex.ReplaceAllString(line, repl)
			}
		case len(fields) <= 2 && strings.HasSuffix(code, "("):
			block = strings.TrimSpace(strings.TrimSuffix(code, "("))
		case len(fields) > 0 && fields[0] == "require":
			lines[i] = pkgRegex.ReplaceAllString(line, repl)
		}
	}
	return strings.Join(lines, "")
}

// goModFiles returns the go.mod of the project in cwd, which has to exist, followed
// by those of the modules nested in it whose Go files the migration changes: a module
// whose Go files the filters all leave out stays, as do those of the directories it skips.
func goModFiles(cwd string) ([]string, error) {
	root := filepath.Join(cwd, "go.mod")
	if _, err := os.Stat(root); err != nil {
		return nil, fmt.Errorf("read %s: %w", root, err)
	}
	var nested []string
	goFiles := map[string]bool{} // path -> whether the filters let it change
	err := filepath.WalkDir(cwd, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if internal.SkipDir(cwd, path, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "go.mod" && path != root {
			nested = append(nested, path)
		}
		if strings.HasSuffix(d.Name(), ".go") {
			rel, err := filepath.Rel(cwd, path)
			goFiles[path] = err == nil && internal.FileIncluded(rel)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", cwd, err)
	}
	modDirs := map[string]bool{}
	for _, mod := range nested {
		modDirs[filepath.Dir(mod)] = true
	}
	// A Go file belongs to the nearest module around it.
	holds, changes := map[string]bool{}, map[string]bool{}
	for path, included := range goFiles {
		for d := filepath.Dir(path); d != filepath.Dir(d); d = filepath.Dir(d) {
			if modDirs[d] {
				holds[d], changes[d] = true, changes[d] || included
				break
			}
		}
	}
	files := []string{root}
	for _, mod := range nested {
		if d := filepath.Dir(mod); changes[d] || !holds[d] {
			files = append(files, mod)
		}
	}
	return files, nil
}
