package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

func MigrateLimiterConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateLimiterContent)
	if err != nil {
		return fmt.Errorf("failed to migrate limiter configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating limiter middleware configs")
	return nil
}

// limiterRenames are the fields of the limiter config of v2 that v3 spells otherwise.
var limiterRenames = map[string]string{
	"Duration": "Expiration",
	"Store":    "Storage",
	"Key":      "KeyGenerator",
}

// migrateLimiterContent renames the fields of the configs of the limiter middleware, found on
// the syntax tree; a field whose new name the config sets already is left alone.
func migrateLimiterContent(content string) string {
	if !strings.Contains(content, "limiter") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	name := src.importName(middlewarePath("limiter"))
	if name == "" {
		return content
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isPkgSelector(lit.Type, name, typeConfig) {
			return true
		}
		fields := configFields(lit)
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			if to, ok := limiterRenames[key.Name]; ok {
				if _, set := fields[to]; !set {
					src.replace(key, to)
				}
			}
		}
		return true
	})
	return src.apply()
}
