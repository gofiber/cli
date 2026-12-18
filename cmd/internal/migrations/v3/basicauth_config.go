package v3

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// MigrateBasicauthConfig removes ContextUsername and ContextPassword, which v3 dropped, from a
// basicauth.Config, and hashes the plaintext passwords of its Users, which v3 no longer
// accepts, with SHA-256. Only a literal of basicauth.Config is changed: a literal of the
// project's own type with fields of those names keeps them.
func MigrateBasicauthConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateBasicauthConfigContent)
	if err != nil {
		return fmt.Errorf("failed to migrate basicauth config: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating basicauth configs")
	return nil
}

func migrateBasicauthConfigContent(content string) string {
	if !strings.Contains(content, "basicauth") {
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
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Users" {
				if users, ok := kv.Value.(*ast.CompositeLit); ok {
					hashUsers(src, users)
				}
			}
		}
		src.dropElements(lit, func(i int) (bool, string) {
			if kv, ok := lit.Elts[i].(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok && (key.Name == "ContextUsername" || key.Name == "ContextPassword") {
					return true, ""
				}
			}
			return false, ""
		})
		return true
	})
	return src.apply()
}

// hashUsers replaces each plaintext password of a Users map literal by its SHA-256 digest.
// A password that already is a digest or a bcrypt hash is kept.
func hashUsers(src *sourceEdits, users *ast.CompositeLit) {
	for _, e := range users.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		lit, ok := kv.Value.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			continue
		}
		pwd, err := strconv.Unquote(lit.Value)
		if err != nil || strings.HasPrefix(pwd, "{") || strings.HasPrefix(pwd, "$2") || hexRe.MatchString(pwd) || b64Re.MatchString(pwd) {
			continue
		}
		sum := sha256.Sum256([]byte(pwd))
		src.replace(lit, strconv.Quote("{SHA256}"+base64.StdEncoding.EncodeToString(sum[:])))
	}
}
