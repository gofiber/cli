package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var etagPath = middlewarePath("etag")

const etagV3Path = "github.com/gofiber/fiber/v3/middleware/etag"

// MigrateAppConfigFields migrates the fields of fiber.Config that v3 removed:
//
//   - ETag, which had v2 set an ETag on every response, is the etag middleware, registered
//     on the app right after the statement that makes it; a value that is not a constant
//     decides whether it is registered. Where no such statement exists, as when the app is
//     returned, a TODO note takes the field's place.
//   - CompressedFileSuffix, the suffix of the gzip files, is the gzip entry of
//     CompressedFileSuffixes, which v3 completes with its defaults for the other codings.
func MigrateAppConfigFields(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		return migrateETagContent(migrateCompressedFileSuffixContent(content))
	})
	if err != nil {
		return fmt.Errorf("failed to migrate removed app config fields: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating removed app config fields")
	return nil
}

const compressedSuffixNote = "// TODO: v3 names the br files .fiber.br and the zstd files .fiber.zst by default and panics " +
	"when two codings share a suffix: set the suffixes of the other codings too"

func migrateCompressedFileSuffixContent(content string) string {
	if !strings.Contains(content, "CompressedFileSuffix") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	fiber := src.importName(renameFiberPath)
	if fiber == "" {
		return content
	}
	noteDefault := func(n ast.Node, value ast.Expr) {
		v, ok := stringValue(value)
		v = strings.TrimSpace(v)
		if ok && (strings.EqualFold(v, ".fiber.br") || strings.EqualFold(v, ".fiber.zst")) {
			src.noteAbove(n, compressedSuffixNote)
		}
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			if !isPkgSelector(n.Type, fiber, "Config") {
				return true
			}
			for _, e := range n.Elts {
				kv, ok := e.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "CompressedFileSuffix" {
					src.replace(key, "CompressedFileSuffixes")
					src.insertAt(kv.Value.Pos(), `map[string]string{"gzip": `)
					src.insertAt(kv.Value.End(), "}")
					noteDefault(kv, kv.Value)
				}
			}
		case *ast.AssignStmt:
			// An assignment to the field of a config held in a variable.
			if len(n.Lhs) != 1 || len(n.Rhs) != 1 {
				return true
			}
			if sel, ok := n.Lhs[0].(*ast.SelectorExpr); ok && sel.Sel.Name == "CompressedFileSuffix" && isFiberConfig(src, sel.X, fiber) {
				src.replace(sel.Sel, "CompressedFileSuffixes")
				src.insertAt(n.Rhs[0].Pos(), `map[string]string{"gzip": `)
				src.insertAt(n.Rhs[0].End(), "}")
				noteDefault(n, n.Rhs[0])
			}
		}
		return true
	})
	return src.apply()
}

func migrateETagContent(content string) string {
	if !strings.Contains(content, "ETag") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	fiber := src.importName(renameFiberPath)
	if fiber == "" {
		return content
	}
	etag := src.importName(etagPath)
	name := etag
	if name == "" {
		name = "etag"
	}
	parents := src.parents()
	needEtag := false

	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isPkgSelector(lit.Type, fiber, "Config") {
			return true
		}
		idx := -1
		for i, e := range lit.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "ETag" {
					idx = i
				}
			}
		}
		if idx < 0 {
			return true
		}
		value := lit.Elts[idx].(*ast.KeyValueExpr).Value //nolint:errcheck,forcetypeassert // checked above
		note := ""
		if !isFalseLiteral(value) {
			stmt, app := appStatement(lit, parents, fiber)
			if stmt == nil {
				note = fmt.Sprintf("// TODO: migrate ETag: %s (register the etag middleware on the app: app.Use(%s.New()))", src.text(value), name)
			} else {
				indent := src.lineIndent(stmt)
				use := fmt.Sprintf("%s.Use(%s.New())", app, name)
				if id, ok := value.(*ast.Ident); !ok || id.Name != identTrue {
					use = fmt.Sprintf("if %s {\n%s\t%s\n%s}", src.text(value), indent, use, indent)
				}
				src.insertAt(stmt.End(), "\n"+indent+use)
				needEtag = true
			}
		}
		src.dropElements(lit, func(i int) (bool, string) {
			if i == idx {
				return true, note
			}
			return false, ""
		})
		return true
	})

	out := src.apply()
	if needEtag && etag == "" && out != content {
		out = addImport(out, etagV3Path)
	}
	return out
}

// appStatement returns the statement in a function body that makes an app with fiber.New
// of the config literal and assigns it, and the expression it is assigned to.
func appStatement(lit *ast.CompositeLit, parents map[ast.Node]ast.Node, fiber string) (ast.Stmt, string) {
	call, ok := parents[lit].(*ast.CallExpr)
	if !ok || !isPkgSelector(call.Fun, fiber, funcNew) {
		return nil, ""
	}
	switch p := parents[call].(type) {
	case *ast.AssignStmt:
		if len(p.Lhs) != len(p.Rhs) {
			return nil, ""
		}
		if _, ok := parents[p].(*ast.BlockStmt); !ok {
			return nil, ""
		}
		for i, rhs := range p.Rhs {
			if rhs == call {
				// An app assigned to the blank identifier, or to an index of a slice or
				// a map, has no name to register the middleware on.
				if t := exprText(p.Lhs[i]); t != "" && t != "_" {
					return p, t
				}
				return nil, ""
			}
		}
	case *ast.ValueSpec:
		decl, ok := parents[parents[p]].(*ast.DeclStmt)
		if !ok {
			return nil, ""
		}
		for i, v := range p.Values {
			if v == call && i < len(p.Names) {
				return decl, p.Names[i].Name
			}
		}
	}
	return nil, ""
}

// exprText returns the source of a simple expression, an identifier or a selector of one.
func exprText(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		if x := exprText(e.X); x != "" {
			return x + "." + e.Sel.Name
		}
	}
	return ""
}
