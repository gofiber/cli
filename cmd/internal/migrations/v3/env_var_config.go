package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

func MigrateEnvVarConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateEnvVarContent)
	if err != nil {
		return fmt.Errorf("failed to migrate EnvVar configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating EnvVar middleware configs")
	return nil
}

// to the new Fiber v3 handler based API. It replaces the old middleware usage
//
//	app.Use(healthcheck.New(...))
//
// with explicit registrations using `app.Get` on the liveness and readiness
// endpoints and adapts the configuration structure.

// envvarExcludeNote takes the place of the ExcludeVars of v2, which v3 does not have.
const envvarExcludeNote = "// TODO: v3 exports only the variables of ExportVars, where v2 exported every variable that this config did not exclude"

// migrateEnvVarContent removes the ExcludeVars of the configs of the envvar middleware: v3
// exports only the variables of ExportVars, so a note takes its place.
func migrateEnvVarContent(content string) string {
	if !strings.Contains(content, "ExcludeVars") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	name := src.importName(middlewarePath("envvar"))
	if name == "" {
		return content
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isPkgSelector(lit.Type, name, typeConfig) {
			return true
		}
		src.dropElements(lit, func(i int) (bool, string) {
			kv, ok := lit.Elts[i].(*ast.KeyValueExpr)
			if !ok {
				return false, ""
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok || key.Name != "ExcludeVars" {
				return false, ""
			}
			return true, envvarExcludeNote
		})
		return true
	})
	return src.apply()
}
