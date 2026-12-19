package v3

import (
	"fmt"
	"go/ast"
	"regexp"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// Matches imports that end with /static, capturing alias (group 1) and path (group 2)
// Also handles dot imports (import . "path/to/static")
var reStaticImport = regexp.MustCompile(`(?m)^\s*(?:(\w+|\.)\s+)?"([^"]+/static)"`)

// staticName is the name of the package of the static middleware.
const staticName = "static"

// staticMiddlewarePkg returns the package name to use for the static middleware.
// If there's already an import with package name "static", returns "staticmw".
// Excludes Fiber's own middleware paths from conflict detection.
func staticMiddlewarePkg(content string) string {
	// Check if there's already an import that would conflict with "static"
	matches := reStaticImport.FindAllStringSubmatch(content, -1)
	for _, m := range matches {
		// m[1] is the alias if present
		// m[2] is the import path
		alias := m[1]
		importPath := m[2]

		// Skip Fiber's own middleware - not a conflict
		if strings.Contains(importPath, "github.com/gofiber/fiber") {
			continue
		}

		// If no alias or alias is "static" or ".", there's a conflict
		if alias == "" || alias == staticName || alias == "." {
			return "staticmw"
		}
		// If user has their own alias (e.g., mystatic "pkg/static"), no conflict
	}
	return staticName
}

// MigrateFilesystemMiddleware migrates the filesystem middleware to the static middleware,
// in the files that import it: filesystem.New(cfg) is static.New(root, cfg), with the
// PathPrefix of the config, the directory inside its file system, for the root; Root is the
// FS of v3, from http.Dir or http.FS; Index is IndexNames; NotFoundFile, which v3 does not
// have, is left in a note; and filesystem.SendFile(c, fs, path) is the SendFile of the Ctx
// with an FS. A file system of another kind gets a note. The import of a package of the app
// named static gives the middleware the name staticmw.
func MigrateFilesystemMiddleware(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateFilesystemContent)
	if err != nil {
		return fmt.Errorf("failed to migrate filesystem middleware: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating filesystem middleware")
	return nil
}

var (
	filesystemPath = regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+/middleware/filesystem$`)
	netHTTPPath    = regexp.MustCompile(`^net/http$`)
)

const (
	staticPath           = "github.com/gofiber/fiber/v3/middleware/static"
	filesystemFSNote     = "// TODO: v3 serves an fs.FS: migrate this http.FileSystem by hand"
	filesystemNotFound   = "// TODO: Migrate to NotFoundHandler (fiber.Handler) - NotFoundFile is deprecated"
	filesystemPrefixNote = "// TODO: v3 takes the PathPrefix of the file system as the root of static.New"
)

func migrateFilesystemContent(content string) string {
	if !strings.Contains(content, "middleware/filesystem") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	var spec *ast.ImportSpec
	name := "filesystem"
	for _, imp := range src.file.Imports {
		if path, err := strconv.Unquote(imp.Path.Value); err == nil && filesystemPath.MatchString(path) {
			spec = imp
		}
	}
	if spec == nil {
		return content
	}
	if spec.Name != nil {
		if spec.Name.Name == "_" || spec.Name.Name == "." {
			return content
		}
		name = spec.Name.Name
	}

	staticPkg := staticMiddlewarePkg(content)
	if staticPkg == staticName {
		src.replace(spec, strconv.Quote(staticPath))
	} else {
		src.replace(spec, staticPkg+" "+strconv.Quote(staticPath))
	}

	m := &filesystemMigration{src: src, name: name, static: staticPkg, http: src.importName(netHTTPPath)}
	m.fiber, m.addFiber = src.fiberName()
	parents := src.parents()
	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			if isPkgSelector(n.Type, name, typeConfig) {
				call, ok := parents[n].(*ast.CallExpr)
				m.config(n, ok && isPkgSelector(call.Fun, name, funcNew) && len(call.Args) == 1 && call.Args[0] == n)
			}
		case *ast.CallExpr:
			m.call(n, parents)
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
	if m.needFiber && m.addFiber {
		out = addImport(out, fiberV3Path)
	}
	return out
}

// filesystemMigration migrates the uses of the filesystem middleware in a file.
type filesystemMigration struct {
	src                                  *sourceEdits
	name, static, http, fiber            string
	needOS, needCmp, needFiber, addFiber bool
}

// fs returns the fs.FS of v3 that the http.FileSystem e of v2 serves: the directory of
// http.Dir, the file system that http.FS wraps; "" for another one. http.Dir served the
// working directory for an empty root, where os.DirFS fails on every open, so an empty
// root is ".", and one known only at run time is "." when it is empty.
func (m *filesystemMigration) fs(e ast.Expr) string {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || m.http == "" {
		return ""
	}
	switch {
	case isPkgSelector(call.Fun, m.http, "Dir"):
		m.needOS = true
		root := m.src.text(call.Args[0])
		if v, ok := stringValue(call.Args[0]); !ok {
			m.needCmp = true
			root = "cmp.Or(" + root + `, ".")`
		} else if v == "" {
			root = `"."`
		}
		return "os.DirFS(" + root + ")"
	case isPkgSelector(call.Fun, m.http, "FS"):
		return m.src.text(call.Args[0])
	}
	return ""
}

// config changes the fields of a config of the filesystem middleware into those of the
// static middleware. The PathPrefix of a config that New takes as it is written moves to the
// root of static.New; the one of another config stays, which v3 does not compile: dropping
// it would serve the whole file system.
func (m *filesystemMigration) config(lit *ast.CompositeLit, direct bool) {
	m.src.replace(lit.Type, m.static+"."+typeConfig)
	m.src.editElements(lit, func(i int) elementEdit {
		kv, ok := lit.Elts[i].(*ast.KeyValueExpr)
		if !ok {
			return elementEdit{}
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			return elementEdit{}
		}
		switch key.Name {
		case "Root":
			if fs := m.fs(kv.Value); fs != "" {
				return elementEdit{text: "FS: " + fs}
			}
			m.src.noteAbove(kv, filesystemFSNote)
		case "Index":
			return elementEdit{text: "IndexNames: []string{" + m.src.text(kv.Value) + "}"}
		case "PathPrefix":
			if direct {
				return elementEdit{drop: true}
			}
		case "NotFoundFile":
			return elementEdit{drop: true, note: filesystemNotFound + "\n" + m.src.lineIndent(kv) + "// " + m.src.text(kv)}
		}
		return elementEdit{}
	})
}

// call changes filesystem.New and filesystem.SendFile.
func (m *filesystemMigration) call(call *ast.CallExpr, parents map[ast.Node]ast.Node) {
	switch {
	case isPkgSelector(call.Fun, m.name, funcNew):
		root := `""`
		if len(call.Args) == 1 {
			lit, ok := call.Args[0].(*ast.CompositeLit)
			if ok {
				if i, ok := configFields(lit)["PathPrefix"]; ok {
					root = m.src.text(fieldValue(lit, i))
				}
			} else {
				m.noteStmt(call, parents, filesystemPrefixNote)
			}
		}
		m.src.replace(call.Fun, m.static+"."+funcNew)
		if len(call.Args) == 0 {
			m.src.insertAt(call.Rparen, root)
		} else {
			m.src.insertAt(call.Args[0].Pos(), root+", ")
		}
	case isPkgSelector(call.Fun, m.name, methodSendFile) && len(call.Args) == 3:
		fs := m.fs(call.Args[1])
		if fs == "" {
			m.noteStmt(call, parents, filesystemFSNote)
			return
		}
		m.needFiber = true
		m.src.replace(call, fmt.Sprintf("%s.SendFile(%s, %s.SendFile{FS: %s})",
			m.src.text(call.Args[0]), m.src.text(call.Args[2]), m.fiber, fs))
	}
}

// noteStmt puts note above the statement that n is in.
func (m *filesystemMigration) noteStmt(n ast.Node, parents map[ast.Node]ast.Node, note string) {
	for p := parents[n]; p != nil; p = parents[p] {
		switch p.(type) {
		case ast.Stmt, ast.Spec, ast.Decl:
			m.src.noteAbove(p, note)
			return
		}
	}
}
