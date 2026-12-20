package v3

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"regexp"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// contextMethodsMarker marks a file whose calls of Context are the ones of v3, which return a
// context.Context: a migration run again with --force must not take them for the Context of v2,
// which returned the *fasthttp.RequestCtx.
const contextMethodsMarker = "// fiber:context-methods migrated"

// markContextMethods puts contextMethodsMarker at the end of content, unless it is there.
func markContextMethods(content string) string {
	if strings.Contains(content, contextMethodsMarker) {
		return content
	}
	if strings.HasSuffix(content, "\n") {
		return content + contextMethodsMarker + "\n"
	}
	return content + "\n" + contextMethodsMarker + "\n"
}

func MigrateContextMethods(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		orig := content
		if strings.Contains(orig, contextMethodsMarker) {
			return content
		}

		// old Context() returned fasthttp.RequestCtx
		if !strings.Contains(orig, ".SetContext(") {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "", content, parser.ParseComments)
			if err == nil {
				modified := false
				ast.Inspect(file, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Context" || len(call.Args) != 0 {
						return true
					}
					if ident := GetBaseIdent(sel.X); ident != nil && isFiberCtx(orig, ident.Name) {
						sel.Sel.Name = "RequestCtx"
						modified = true
					}
					return true
				})
				if modified {
					var buf bytes.Buffer
					if err := format.Node(&buf, fset, file); err == nil {
						content = buf.String()
					}
				}
			}
		}

		// UserContext() replaced by Context()
		reUserCtx := regexp.MustCompile(`(\w+)\.UserContext\(\)`)
		content = reUserCtx.ReplaceAllStringFunc(content, func(match string) string {
			parts := reUserCtx.FindStringSubmatch(match)
			if len(parts) != 2 {
				return match
			}
			ident := parts[1]
			if isFiberCtx(orig, ident) {
				return ident + ".Context()"
			}
			return match
		})

		// SetUserContext renamed to SetContext
		reSetUserCtx := regexp.MustCompile(`(\w+)\.SetUserContext\(`)
		content = reSetUserCtx.ReplaceAllStringFunc(content, func(match string) string {
			parts := reSetUserCtx.FindStringSubmatch(match)
			if len(parts) != 2 {
				return match
			}
			ident := parts[1]
			if isFiberCtx(orig, ident) {
				return ident + ".SetContext("
			}
			return match
		})

		if content != orig {
			content = markContextMethods(content)
		}

		return content
	})
	if err != nil {
		return fmt.Errorf("failed to migrate context methods: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating context methods")
	return nil
}
