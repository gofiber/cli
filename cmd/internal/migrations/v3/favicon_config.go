package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// MigrateFaviconConfig turns the FileSystem of a config of the favicon middleware, an
// http.FileSystem in v2, into the fs.FS of v3: the directory of http.Dir, or the file system
// that http.FS wraps. A variable declared as an http.FileSystem gets a note.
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
	return out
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
