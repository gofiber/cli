package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// MigrateCacheConfig renames the fields of the configs of the cache middleware that v3 spells
// otherwise: Store is Storage, Key is KeyGenerator, and CacheControl, which turned the header
// on, is DisableCacheControl, which turns it off, with the opposite value.
func MigrateCacheConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateCacheContent)
	if err != nil {
		return fmt.Errorf("failed to migrate cache configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating cache middleware configs")
	return nil
}

func migrateCacheContent(content string) string {
	if !strings.Contains(content, "cache") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	name := src.importName(middlewarePath("cache"))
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
			switch key.Name {
			case "Store":
				if _, set := fields["Storage"]; !set {
					src.replace(key, "Storage")
				}
			case "Key":
				if _, set := fields["KeyGenerator"]; !set {
					src.replace(key, "KeyGenerator")
				}
			case "CacheControl":
				src.replace(key, "DisableCacheControl")
				src.replace(kv.Value, invertBool(src, kv.Value))
			}
		}
		return true
	})
	return src.apply()
}

// invertBool returns the text of the opposite of the boolean e.
func invertBool(src *sourceEdits, e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		switch x.Name {
		case identTrue:
			return identFalse
		case identFalse:
			return identTrue
		}
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			return src.text(x.X)
		}
	}
	return "!(" + src.text(e) + ")"
}
