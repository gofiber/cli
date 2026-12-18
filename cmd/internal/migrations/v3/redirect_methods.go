package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// The notes put above a redirect whose behavior v3 changed.
const (
	redirectStatusNote = "// TODO: v3 redirects with 303 See Other by default, where v2 used 302 Found"
	redirectQueryNote  = `// TODO: v3 takes the query of a route from RedirectConfig.Queries, where v2 took it from the "queries" key of the map`
)

// MigrateRedirectMethods turns the redirects of the Ctx of v2, c.Redirect(location, status),
// c.RedirectBack(fallback, status) and c.RedirectToRoute(name, params, status), into the
// Redirect of v3: c.Redirect().Status(status).To(location), .Back(fallback) and
// .Route(name, RedirectConfig). v3 redirects with 303 See Other where v2 redirected with
// 302 Found, so a redirect without a status gets a note.
func MigrateRedirectMethods(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateRedirectContent)
	if err != nil {
		return fmt.Errorf("failed to migrate redirect methods: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating redirect methods")
	return nil
}

func migrateRedirectContent(content string) string {
	if !strings.Contains(content, ".Redirect") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	fiber, addFiber := src.fiberName()
	parents := src.parents()
	needFiber := false

	ast.Inspect(src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || call.Ellipsis.IsValid() {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident := GetBaseIdent(sel.X)
		if ident == nil || !isFiberCtx(content, ident.Name) {
			return true
		}

		var method, target string
		var status ast.Expr
		var notes []string
		args := call.Args
		switch sel.Sel.Name {
		case "Redirect":
			if len(args) == 0 {
				return true // the Redirect of v3
			}
			method, target = "To", src.text(args[0])
			if len(args) > 1 {
				status = args[1]
			}
		case "RedirectBack":
			method = "Back"
			if len(args) > 0 {
				target = src.text(args[0])
			}
			if len(args) > 1 {
				status = args[1]
			}
		case "RedirectToRoute":
			if len(args) == 0 {
				return true
			}
			method, target = "Route", src.text(args[0])
			rest := args[1:]
			if len(rest) == 1 && isStatusArg(rest[0]) {
				status, rest = rest[0], nil
			}
			if len(rest) > 1 {
				status = rest[1]
			}
			if len(rest) > 0 && !isNilIdent(rest[0]) {
				cfg, note := redirectConfig(src, rest[0], fiber)
				target += ", " + cfg
				needFiber = true
				if note != "" {
					notes = append(notes, note)
				}
			}
		default:
			return true
		}

		chain := src.text(sel.X) + ".Redirect()"
		if status != nil {
			chain += ".Status(" + src.text(status) + ")"
		} else {
			notes = append(notes, redirectStatusNote)
		}
		src.replace(call, chain+"."+method+"("+target+")")
		for p := parents[call]; p != nil; p = parents[p] {
			if stmt, ok := p.(ast.Stmt); ok {
				for _, note := range notes {
					src.noteAbove(stmt, note)
				}
				break
			}
		}
		return false
	})

	out := src.apply()
	if needFiber && addFiber && out != content {
		out = addImport(out, fiberV3Path)
	}
	return out
}

// redirectConfig returns the RedirectConfig of v3 that holds the params of the route that
// RedirectToRoute took, and a note when the migration cannot tell whether the map holds the
// query under its "queries" key, which v3 takes from Queries.
func redirectConfig(src *sourceEdits, params ast.Expr, fiber string) (cfg, note string) {
	lit, ok := params.(*ast.CompositeLit)
	if !ok {
		return fmt.Sprintf("%s.RedirectConfig{Params: %s}", fiber, src.text(params)), redirectQueryNote
	}
	var kept []string
	queries := ""
	for _, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if key, ok := stringValue(kv.Key); ok && key == "queries" {
				queries = src.text(kv.Value)
				continue
			}
		}
		kept = append(kept, src.text(e))
	}
	if queries == "" {
		return fmt.Sprintf("%s.RedirectConfig{Params: %s}", fiber, src.text(params)), ""
	}
	typ := ""
	if lit.Type != nil {
		typ = src.text(lit.Type)
	}
	return fmt.Sprintf("%s.RedirectConfig{Params: %s{%s}, Queries: %s}", fiber, typ, strings.Join(kept, ", "), queries), ""
}

// isNilIdent reports whether e is the identifier nil.
func isNilIdent(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == identNil
}

// isStatusArg reports whether e reads like a status code: an integer literal or a constant
// named Status.
func isStatusArg(expr ast.Expr) bool {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind != token.INT {
			return false
		}
		_, err := strconv.Atoi(v.Value)
		return err == nil
	case *ast.UnaryExpr:
		return (v.Op == token.ADD || v.Op == token.SUB) && isStatusArg(v.X)
	case *ast.SelectorExpr:
		_, ok := v.X.(*ast.Ident)
		return ok && strings.HasPrefix(v.Sel.Name, "Status")
	}

	return false
}

// stringValue returns the string a literal holds.
func stringValue(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	return v, err == nil
}
