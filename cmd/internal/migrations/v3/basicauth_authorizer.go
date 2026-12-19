package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// MigrateBasicauthAuthorizer gives the Authorizer of a basicauth.Config the context v3
// passes it: a function literal of v2 gets the parameter, and a function given by name is
// wrapped in one that calls it. Another Authorizer, as a method value or a variable, is
// evaluated once when the config is made, as v2 did, by a function that wraps its value.
// An Authorizer that already takes three parameters is left alone, and so is the
// Authorizer of a literal that is not a basicauth.Config.
func MigrateBasicauthAuthorizer(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateBasicauthAuthorizerContent)
	if err != nil {
		return fmt.Errorf("failed to migrate basicauth authorizer: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating basicauth authorizer")
	return nil
}

func migrateBasicauthAuthorizerContent(content string) string {
	if !strings.Contains(content, "Authorizer") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	ba := src.importName(basicauthPath)
	if ba == "" {
		return content
	}
	fiber, needFiber := src.fiberName()
	// the functions of the file, whose value cannot change
	funcs := map[string]bool{}
	for _, d := range src.file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil {
			funcs[fn.Name.Name] = true
		}
	}
	used := false
	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isPkgSelector(lit.Type, ba, "Config") {
			return true
		}
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "Authorizer" {
				continue
			}
			switch v := kv.Value.(type) {
			case *ast.FuncLit:
				params := v.Type.Params
				if params == nil || params.NumFields() != 2 {
					continue
				}
				src.insertAt(params.List[len(params.List)-1].End(), ", _ "+fiber+".Ctx")
				used = true
			case *ast.Ident, *ast.SelectorExpr:
				if isNilIdent(v) {
					continue // the middleware checks the Users, in v3 as in v2
				}
				names := identNames(v)
				user, pass := freshName("user", names), freshName("pass", names)
				if id, ok := v.(*ast.Ident); ok && funcs[id.Name] {
					src.replace(v, fmt.Sprintf("func(%s, %s string, _ %s.Ctx) bool { return %s(%s, %s) }",
						user, pass, fiber, id.Name, user, pass))
					used = true
					continue
				}
				// v2 evaluated the Authorizer once, when the config was made: a method
				// value of a call is made once, and a variable assigned anew later does
				// not change it. A nil one stays nil, so that the middleware checks the
				// Users.
				authorize := freshName("authorize", names)
				src.replace(v, fmt.Sprintf("func(%[1]s func(string, string) bool) func(string, string, %[2]s.Ctx) bool {\n"+
					"\tif %[1]s == nil {\n\t\treturn nil\n\t}\n"+
					"\treturn func(%[3]s, %[4]s string, _ %[2]s.Ctx) bool { return %[1]s(%[3]s, %[4]s) }\n"+
					"}(%[5]s)", authorize, fiber, user, pass, src.text(v)))
				used = true
			}
		}
		return true
	})
	out := src.apply()
	if used && needFiber && out != content {
		out = addImport(out, fiberV3Path)
	}
	return out
}

// identNames returns the names of the identifiers in n.
func identNames(n ast.Node) map[string]bool {
	names := map[string]bool{}
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			names[id.Name] = true
		}
		return true
	})
	return names
}

// freshName returns name, or name with a number behind it, that is none of taken.
func freshName(name string, taken map[string]bool) string {
	candidate := name
	for i := 2; taken[candidate]; i++ {
		candidate = fmt.Sprintf("%s%d", name, i)
	}
	taken[candidate] = true
	return candidate
}
