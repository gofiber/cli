package v3

import (
	"fmt"
	"go/ast"
	"path"
	"regexp"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// MigrateFaviconConfig turns the FileSystem of a config of the favicon middleware, an
// http.FileSystem in v2, into the fs.FS of v3: the directory of http.Dir, or the file system
// that http.FS wraps, the File of the config becoming a path of it. A variable declared as
// an http.FileSystem gets a note.
func MigrateFaviconConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateFaviconContent)
	if err != nil {
		return fmt.Errorf("failed to migrate favicon configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating favicon middleware configs")
	return nil
}

func migrateFaviconContent(content string) string {
	if !strings.Contains(content, "FileSystem") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	name := src.importName(middlewarePath("favicon"))
	if name == "" {
		return content
	}
	m := &filesystemMigration{src: src, http: src.importName(netHTTPPath)}
	f := &fsPaths{src: src, strings: src.importName(stringsPath), path: src.importName(pathPkgPath)}
	parents := src.parents()
	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isPkgSelector(lit.Type, name, typeConfig) {
			return true
		}
		i, ok := configFields(lit)["FileSystem"]
		if !ok {
			return true
		}
		value := fieldValue(lit, i)
		if fs := m.fs(value); fs != "" {
			m.src.replace(value, fs)
			if j, ok := configFields(lit)["File"]; ok {
				dir := isPkgSelector(value.(*ast.CallExpr).Fun, m.http, "Dir") //nolint:errcheck,forcetypeassert // fs found the call
				f.fsPath(fieldValue(lit, j), dir)
			}
		} else if m.isHTTPFileSystem(value) {
			m.noteStmt(lit, parents, filesystemFSNote)
		}
		return true
	})

	out := src.apply()
	if m.needOS {
		out = addImport(out, "os")
	}
	if m.needCmp {
		out = addImport(out, "cmp")
	}
	if f.needStrings {
		out = addImport(out, pkgStrings)
	}
	if f.needPath {
		out = addImportSpec(out, f.pathAlias, "path")
	}
	return out
}

var pathPkgPath = regexp.MustCompile(`^path$`)

// fsPaths changes the paths that an http.FileSystem of v2 opened into paths of the fs.FS
// that takes its place.
type fsPaths struct {
	src                   *sourceEdits
	strings, path         string // the names of the imports, "" when the file has none
	pathAlias             string // the name the new import of path gets, "" for none
	needStrings, needPath bool
}

// fsPath makes file, a path that an http.FileSystem opened, a path of the fs.FS that takes
// its place: http.FS opened it without its leading slash, and http.Dir, when dir is true, as
// the clean path from its root, where an fs.FS opens neither a path with a leading slash. A
// path known only at run time is changed in the same way when the app runs.
func (f *fsPaths) fsPath(file ast.Expr, dir bool) {
	if v, ok := stringValue(file); ok {
		if v == "" {
			return // no file to open
		}
		p := strings.TrimPrefix(v, "/")
		if dir {
			p = path.Clean("/" + v)[1:]
		}
		if p == "" {
			p = "."
		}
		if p != v {
			f.src.replace(file, strconv.Quote(p))
		}
		return
	}
	text := f.src.text(file)
	if dir {
		name := f.path
		if name == "" {
			name, f.needPath = "path", true
		}
		if f.shadowed(name) {
			name, f.needPath, f.pathAlias = "pathpkg", true, "pathpkg"
		}
		f.src.replace(file, name+`.Clean("/" + `+text+`)[1:]`)
		return
	}
	name := f.strings
	if name == "" {
		name, f.needStrings = pkgStrings, true
	}
	f.src.replace(file, name+`.TrimPrefix(`+text+`, "/")`)
}

// shadowed reports whether the file declares something named name, which hides a package of
// that name where it is in scope. It needs a file parsed with parseForEditsResolved.
func (f *fsPaths) shadowed(name string) bool {
	found := false
	ast.Inspect(f.src.file, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || (ok && id.Name == name && id.Obj != nil)
		return !found
	})
	return found
}

// isHTTPFileSystem reports whether e is a variable or parameter the file declares as an
// http.FileSystem. It needs a file parsed with parseForEditsResolved.
func (m *filesystemMigration) isHTTPFileSystem(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	if !ok || id.Obj == nil || m.http == "" {
		return false
	}
	switch d := id.Obj.Decl.(type) {
	case *ast.Field:
		return isPkgSelector(d.Type, m.http, "FileSystem")
	case *ast.ValueSpec:
		return d.Type != nil && isPkgSelector(d.Type, m.http, "FileSystem")
	}
	return false
}
