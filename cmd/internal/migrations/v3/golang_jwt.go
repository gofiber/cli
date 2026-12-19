package v3

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

const (
	golangJWTV4 = "github.com/golang-jwt/jwt/v4"
	golangJWTV5 = "github.com/golang-jwt/jwt/v5"
)

// golangJWTNote is put above the import of golang-jwt v4 that becomes one of v5.
const golangJWTNote = "// TODO: the jwt of contrib for v3 gives a token of golang-jwt v5: check the changes of v5 to this code"

// MigrateGolangJWT moves each import of golang-jwt v4 to v5 in a Go module in which a file
// imports the standalone jwt module of the v2 era. That module gave a token of golang-jwt v4,
// and the jwt of contrib for v3 that takes its place gives one of v5: the code that reads the
// token, in any file of the module, has to read one of v5. The jwt of contrib for v2 gave one
// of v5 already, so a module that used it keeps its imports of v4, which serve other code. It
// runs before the migration of contrib, which takes the imports of the standalone module away.
func MigrateGolangJWT(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	modules := goModules{cwd: cwd, dirs: map[string]string{}}
	legacy := map[string]bool{}
	if _, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		if importsLegacyJWT(content) {
			legacy[modules.of(rel)] = true
		}
		return content
	}); err != nil {
		return fmt.Errorf("find the modules that use the standalone jwt module: %w", err)
	}
	if len(legacy) == 0 {
		return nil
	}

	changed, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		if !legacy[modules.of(rel)] {
			return content
		}
		return moveGolangJWTImports(content)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate golang-jwt: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating golang-jwt v4 to v5")
	return nil
}

// importsLegacyJWT reports whether content imports the standalone jwt module of the v2 era.
func importsLegacyJWT(content string) bool {
	if !strings.Contains(content, "gofiber/jwt") {
		return false
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", content, parser.ImportsOnly)
	if err != nil {
		return false
	}
	for _, spec := range file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil && legacyJWTPath.MatchString(path) {
			return true
		}
	}
	return false
}

// moveGolangJWTImports moves the imports of golang-jwt v4 and of its packages to v5, with a
// note above each.
func moveGolangJWTImports(content string) string {
	if !strings.Contains(content, golangJWTV4) {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if rest, ok := strings.CutPrefix(path, golangJWTV4); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
			src.replace(spec.Path, strconv.Quote(golangJWTV5+rest))
			src.noteAbove(spec, golangJWTNote)
		}
	}
	return src.apply()
}

// goModules finds the Go module of a file that a migration walks: the directory, relative to
// cwd, of the nearest go.mod up the tree from the file, cwd included. A file with no go.mod
// above it below cwd is in the module of cwd's own, which has the empty name.
type goModules struct {
	dirs map[string]string
	cwd  string
}

// of returns the module of the file at rel, a path relative to cwd.
func (m goModules) of(rel string) string {
	dir := filepath.Dir(rel)
	if mod, ok := m.dirs[dir]; ok {
		return mod
	}
	mod := ""
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(m.cwd, d, "go.mod")); err == nil {
			mod = d
			break
		}
		if d == "." || d == filepath.Dir(d) {
			break
		}
	}
	m.dirs[dir] = mod
	return mod
}
