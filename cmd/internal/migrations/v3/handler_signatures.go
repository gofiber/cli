package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

func MigrateHandlerSignatures(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	sigReplacer := strings.NewReplacer("*fiber.Ctx", "fiber.Ctx")

	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		return migrateCtxPointers(sigReplacer.Replace(content))
	})
	if err != nil {
		return fmt.Errorf("failed to migrate handler signatures: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating handler signatures")

	return nil
}

// migrateCtxPointers turns *f.Ctx into f.Ctx in a file that imports Fiber under another
// name than fiber, where the Ctx of v2 was a struct and the one of v3 is an interface. An
// identifier that the file declares, such as a local variable of that name, is not Fiber.
func migrateCtxPointers(content string) string {
	if !strings.Contains(content, ".Ctx") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	name := src.importName(renameFiberPath)
	if name == "" || name == defaultFiberName {
		return content
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		star, ok := n.(*ast.StarExpr)
		if !ok {
			return true
		}
		sel, ok := star.X.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Ctx" {
			return true
		}
		if x, ok := sel.X.(*ast.Ident); ok && x.Name == name && x.Obj == nil {
			src.replace(star, src.text(sel))
		}
		return true
	})
	return src.apply()
}
