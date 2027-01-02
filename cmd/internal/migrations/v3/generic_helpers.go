package v3

import (
	"fmt"
	"go/ast"
	"regexp"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var strconvPath = regexp.MustCompile(`^strconv$`)

// migrateParamsIntErrors rewrites the calls of ParamsInt whose error the code gets and that
// have no default: v2 returned 0 and an error for a parameter that is no integer, and the
// code answers it (a 400 for /users/abc). fiber.Params[int] has no error to give, so the
// call becomes strconv.Atoi(c.Params("id")), which fails for the same parameters. A call
// with a default never returned an error, and is migrated with the others below.
func migrateParamsIntErrors(content string) string {
	if !strings.Contains(content, ".ParamsInt(") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}

	name := src.importName(strconvPath)
	needsImport := false
	rewrite := func(e ast.Expr) {
		call, ok := e.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || call.Ellipsis.IsValid() {
			return
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "ParamsInt" {
			return
		}
		if ident := GetBaseIdent(sel.X); ident == nil || (!isFiberCtx(content, ident.Name) && !isCtxAlias(content, ident)) {
			return
		}

		if name == "" {
			name = "strconv"
			needsImport = true
		}
		src.replace(call, name+".Atoi("+src.text(sel.X)+".Params("+src.text(call.Args[0])+"))")
	}

	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt: // two values assigned
			if len(n.Lhs) == 2 && len(n.Rhs) == 1 {
				rewrite(n.Rhs[0])
			}
		case *ast.ValueSpec: // two values declared
			if len(n.Names) == 2 && len(n.Values) == 1 {
				rewrite(n.Values[0])
			}
		case *ast.ReturnStmt: // both values returned
			if len(n.Results) == 1 {
				rewrite(n.Results[0])
			}
		}
		return true
	})

	out := src.apply()
	if needsImport && out != content {
		out = addImport(out, "strconv")
	}
	return out
}

// isCtxAlias reports whether id is a variable that holds a Ctx of Fiber under another name, as
// ctx does after ctx := c. It needs a file parsed with parseForEditsResolved.
func isCtxAlias(content string, id *ast.Ident) bool {
	for range 8 {
		if id.Obj == nil {
			return false
		}
		var value ast.Expr
		switch d := id.Obj.Decl.(type) {
		case *ast.ValueSpec:
			for i, n := range d.Names {
				if n.Name == id.Name && d.Type == nil && len(d.Names) == len(d.Values) {
					value = d.Values[i]
				}
			}
		case *ast.AssignStmt:
			for i, l := range d.Lhs {
				if n, ok := l.(*ast.Ident); ok && n.Name == id.Name && len(d.Lhs) == len(d.Rhs) {
					value = d.Rhs[i]
				}
			}
		}
		next, ok := value.(*ast.Ident)
		if !ok {
			return false
		}
		if isFiberCtx(content, next.Name) {
			return true
		}
		id = next
	}
	return false
}

// ctxAliasUses returns the offsets in content of the identifiers that isCtxAlias reports.
func ctxAliasUses(content string) map[int]bool {
	uses := map[int]bool{}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return uses
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && isCtxAlias(content, id) {
				uses[src.offset(id.Pos())] = true
			}
		}
		return true
	})
	return uses
}

func MigrateGenericHelpers(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	reParamsIntAssign := regexp.MustCompile(`(\w+)\s*,\s*(\w+)\s*:=\s*(\w+)\.ParamsInt\(([^)]*)\)`)
	reQueryIntAssign := regexp.MustCompile(`(\w+)\s*,\s*(\w+)\s*:=\s*(\w+)\.QueryInt\(([^)]*)\)`)
	reQueryFloatAssign := regexp.MustCompile(`(\w+)\s*,\s*(\w+)\s*:=\s*(\w+)\.QueryFloat\(([^)]*)\)`)
	reQueryBoolAssign := regexp.MustCompile(`(\w+)\s*,\s*(\w+)\s*:=\s*(\w+)\.QueryBool\(([^)]*)\)`)

	reParamsInt := regexp.MustCompile(`(\w+)\.ParamsInt\(`)
	reQueryInt := regexp.MustCompile(`(\w+)\.QueryInt\(`)
	reQueryFloat := regexp.MustCompile(`(\w+)\.QueryFloat\(`)
	reQueryBool := regexp.MustCompile(`(\w+)\.QueryBool\(`)
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		content = migrateParamsIntErrors(content)

		// the helpers are functions of Fiber, under the name the file gives it
		fiber := defaultFiberName
		if src, ok := parseForEdits(content); ok {
			if name := src.importName(renameFiberPath); name != "" {
				fiber = name
			}
		}

		// only the methods of a Ctx of Fiber: another type may have methods of the same name
		replaceOnCtx := func(re *regexp.Regexp, repl string, recv int) {
			matches := re.FindAllStringSubmatchIndex(content, -1)
			if matches == nil {
				return
			}
			aliases := ctxAliasUses(content)
			src := &sourceEdits{content: content}
			for _, m := range matches {
				start, end := m[2*recv], m[2*recv+1]
				if !isFiberCtx(content, content[start:end]) && !aliases[start] {
					continue
				}
				text := re.ExpandString(nil, repl, content, m)
				src.edits = append(src.edits, textEdit{start: m[0], end: m[1], text: string(text)})
			}
			content = src.apply()
		}

		replaceOnCtx(reParamsIntAssign, "$1, $2 := "+fiber+".Params[int]($3, $4), error(nil)", 3)
		replaceOnCtx(reQueryIntAssign, "$1, $2 := "+fiber+".Query[int]($3, $4), error(nil)", 3)
		replaceOnCtx(reQueryFloatAssign, "$1, $2 := "+fiber+".Query[float64]($3, $4), error(nil)", 3)
		replaceOnCtx(reQueryBoolAssign, "$1, $2 := "+fiber+".Query[bool]($3, $4), error(nil)", 3)

		replaceOnCtx(reParamsInt, fiber+".Params[int]($1, ", 1)
		replaceOnCtx(reQueryInt, fiber+".Query[int]($1, ", 1)
		replaceOnCtx(reQueryFloat, fiber+".Query[float64]($1, ", 1)
		replaceOnCtx(reQueryBool, fiber+".Query[bool]($1, ", 1)

		return content
	})
	if err != nil {
		return fmt.Errorf("failed to migrate generic helpers: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating generic helpers")
	return nil
}
