package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// proxyHeaderNote is put above a ProxyHeader that v2 read from every client: v3 reads it
// only from trusted proxies, so c.IP() returns the address of the proxy instead.
const proxyHeaderNote = "// TODO: v3 reads ProxyHeader only from a proxy that TrustProxy and TrustProxyConfig trust; v2 read it from every client"

// MigrateTrustedProxyConfig renames EnableTrustedProxyCheck to TrustProxy and moves
// TrustedProxies, whatever its value, to TrustProxyConfig.Proxies, in a fiber.Config
// literal and in a selector on a config the file declares as a fiber.Config. A ProxyHeader that v2 read from
// every client is given a note: v3 ignores it unless the proxy is trusted.
func MigrateTrustedProxyConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateTrustedProxyContent)
	if err != nil {
		return fmt.Errorf("failed to migrate trusted proxy config: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating trusted proxy config")
	return nil
}

func migrateTrustedProxyContent(content string) string {
	if !strings.Contains(content, "TrustedProxies") && !strings.Contains(content, "EnableTrustedProxyCheck") &&
		!strings.Contains(content, "ProxyHeader") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	fiber := src.importName(renameFiberPath)
	if fiber == "" {
		return content
	}

	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			if isPkgSelector(n.Type, fiber, "Config") {
				migrateTrustedProxyLiteral(src, n, fiber)
			}
		case *ast.SelectorExpr:
			// A field of a config the file declares as a fiber.Config, not a field of
			// the project's own type that shares the name.
			if !isFiberConfig(src, n.X, fiber) {
				return true
			}
			switch n.Sel.Name {
			case "EnableTrustedProxyCheck":
				src.replace(n.Sel, "TrustProxy")
			case "TrustedProxies":
				src.replace(n.Sel, "TrustProxyConfig.Proxies")
			}
		}
		return true
	})
	return src.apply()
}

func migrateTrustedProxyLiteral(src *sourceEdits, lit *ast.CompositeLit, fiber string) {
	trusted := false
	var header *ast.KeyValueExpr
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		switch key.Name {
		case "EnableTrustedProxyCheck":
			src.replace(key, "TrustProxy")
			trusted = !isFalseLiteral(kv.Value)
		case "TrustProxy":
			trusted = !isFalseLiteral(kv.Value)
		case "TrustedProxies":
			// The value is wrapped rather than copied, so that a rename inside it is kept.
			src.replace(key, "TrustProxyConfig")
			src.insertAt(kv.Value.Pos(), fiber+".TrustProxyConfig{Proxies: ")
			src.insertAt(kv.Value.End(), "}")
		case "ProxyHeader":
			header = kv
		}
	}
	if header != nil && !trusted {
		src.noteAbove(header, proxyHeaderNote)
	}
}

// isPkgSelector reports whether e is pkg.name, such as fiber.Config.
func isPkgSelector(e ast.Expr, pkg, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

// isFalseLiteral reports whether e is the constant false.
func isFalseLiteral(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == identFalse
}
