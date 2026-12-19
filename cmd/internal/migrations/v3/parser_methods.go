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

func MigrateParserMethods(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		content = migrateAllParams(content)
		orig := content
		re := regexp.MustCompile(`\.(AllParams|BodyParser|CookieParser|ParamsParser|QueryParser)\(`)
		matches := re.FindAllStringSubmatchIndex(content, -1)
		if len(matches) == 0 {
			return content
		}

		var b strings.Builder
		last := 0
		for _, m := range matches {
			if m[0] < last {
				continue
			}

			startCall := m[0]
			if startCall > 0 {
				if _, err := b.WriteString(content[last:startCall]); err != nil {
					return content
				}
			}

			end, inner := extractCall(content, m[1])
			identStart := startCall - 1
			for identStart >= 0 {
				ch := content[identStart]
				if !isIdentifierChar(ch) {
					break
				}
				identStart--
			}
			ident := content[identStart+1 : startCall]
			method := content[m[2]:m[3]]

			if isFiberCtx(orig, ident) {
				var repl string
				switch method {
				case "AllParams", "ParamsParser":
					repl = ".Bind().URI("
				case "BodyParser":
					repl = ".Bind().Body("
				case "CookieParser":
					repl = ".Bind().Cookie("
				case "QueryParser":
					repl = ".Bind().Query("
				default:
					return content
				}
				if _, err := b.WriteString(repl + inner + ")"); err != nil {
					return content
				}
			} else {
				if _, err := b.WriteString(content[startCall:end]); err != nil {
					return content
				}
			}

			last = end
		}

		if _, err := b.WriteString(content[last:]); err != nil {
			return content
		}

		return b.String()
	})
	if err != nil {
		return fmt.Errorf("failed to migrate parser methods: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating parser methods")
	return nil
}

// migrateAllParams turns c.AllParams(), which returned the params of the route in a map,
// into a function literal that builds the map: v3 has no method that returns it.
func migrateAllParams(content string) string {
	if !strings.Contains(content, ".AllParams()") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "AllParams" {
			return true
		}
		ident := GetBaseIdent(sel.X)
		if ident == nil || !isFiberCtx(content, ident.Name) {
			return true
		}
		ctx := src.text(sel.X)
		params := unusedName(ctx, "params", "all", "values")
		name := unusedName(ctx, "name", "key", "param")
		indent := src.lineIndent(call)
		src.replace(call, fmt.Sprintf("func() map[string]string {\n"+
			"%[1]s\t%[2]s := make(map[string]string, len(%[3]s.Route().Params))\n"+
			"%[1]s\tfor _, %[4]s := range %[3]s.Route().Params {\n"+
			"%[1]s\t\t%[2]s[%[4]s] = %[3]s.Params(%[4]s)\n"+
			"%[1]s\t}\n"+
			"%[1]s\treturn %[2]s\n"+
			"%[1]s}()", indent, params, ctx, name))
		return false
	})
	return src.apply()
}

// unusedName returns the first of names that is no identifier of text.
func unusedName(text string, names ...string) string {
	for _, name := range names {
		if !regexp.MustCompile(`\b` + name + `\b`).MatchString(text) {
			return name
		}
	}
	return names[len(names)-1] + "_"
}
