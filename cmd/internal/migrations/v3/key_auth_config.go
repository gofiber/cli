package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var keyauthPath = middlewarePath("keyauth")

// MigrateKeyAuthConfig turns the KeyLookup and the AuthScheme of a config of the keyauth
// middleware into the Extractor of v3, which reads the same key from the request: v2 cut the
// AuthScheme from a header, and took Bearer for the scheme only when the config set neither
// a scheme nor a KeyLookup, so a KeyLookup without a scheme read the whole header. A lookup
// the migration cannot tell gets a note.
func MigrateKeyAuthConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateKeyAuthContent)
	if err != nil {
		return fmt.Errorf("failed to migrate keyauth configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating keyauth middleware configs")
	return nil
}

func migrateKeyAuthContent(content string) string {
	if !strings.Contains(content, "keyauth") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	name := src.importName(keyauthPath)
	if name == "" {
		return content
	}

	needExtractors, needCmp := false, false
	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isPkgSelector(lit.Type, name, typeConfig) {
			return true
		}
		if wrote, usesCmp := migrateLookupFields(src, lit, "KeyLookup", "AuthScheme"); wrote {
			needExtractors = true
			needCmp = needCmp || usesCmp
		}
		return true
	})

	out := src.apply()
	if needExtractors {
		out = addImport(out, extractorsPath)
	}
	if needCmp {
		out = addImport(out, "cmp")
	}
	return out
}
