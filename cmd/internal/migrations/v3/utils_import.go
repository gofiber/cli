package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	fiberUtilsPath  = regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+/utils$`)
	stringsPath     = regexp.MustCompile(`^strings$`)
	testifyRequire  = regexp.MustCompile(`^github\.com/stretchr/testify/require$`)
	utilsRenamedTo  = map[string]string{"TrimBytes": "Trim", "TrimLeftBytes": "TrimLeft", "TrimRightBytes": "TrimRight", "EqualFoldBytes": "EqualFold", "GetString": "ToString"}
	utilsV3Path     = "github.com/gofiber/utils/v2"
	testifyRequireV = "github.com/stretchr/testify/require"
)

// MigrateUtilsImport moves the utils package of Fiber v2 to github.com/gofiber/utils/v2.
// Only the calls made through the import of Fiber's utils change, under the name the file
// gives it; a package of the project that is also named utils is left alone.
//
//   - The []byte helpers TrimBytes, TrimLeftBytes, TrimRightBytes and EqualFoldBytes are the
//     generic Trim, TrimLeft, TrimRight and EqualFold of utils/v2, which also take the
//     strings the helpers of the same names took in v2, with the same byte cutset.
//   - GetString(b) is ToString(b), GetBytes(s) is []byte(s), ImmutableString(s) is
//     CopyString(s), which copies the string as v2 did, and AddTrailingSlash(s), which v3
//     dropped, is strings.TrimSuffix(s, "/") followed by "/".
//   - The Timestamp variable is the Timestamp function, and an atomic load of it a call.
//   - AssertEqual, which stopped the test with tb.Fatal, is require.Equal of testify.
func MigrateUtilsImport(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateUtilsContent)
	if err != nil {
		return fmt.Errorf("failed to migrate utils imports: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating utils imports")
	return nil
}

func migrateUtilsContent(content string) string {
	if !strings.Contains(content, "/utils\"") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	found := false
	for _, spec := range src.file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil && fiberUtilsPath.MatchString(path) {
			src.replace(spec.Path, strconv.Quote(utilsV3Path))
			found = true
		}
	}
	if !found {
		return content
	}
	utils := src.importName(fiberUtilsPath)
	if utils == "" {
		return src.apply()
	}

	stringsName := src.importName(stringsPath)
	needStrings := false
	if stringsName == "" {
		stringsName = pkgStrings
	}
	requireName := src.importName(testifyRequire)
	needRequire := false
	if requireName == "" {
		requireName = "require"
	}
	parents := src.parents()

	isUtils := func(e ast.Expr, name string) bool { return isPkgSelector(e, utils, name) }
	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			switch {
			// The function is replaced and the argument kept, so that a call inside it
			// is migrated too.
			case len(n.Args) == 1 && isUtils(n.Fun, "GetBytes"):
				src.replace(n.Fun, "[]byte")
				return true
			case len(n.Args) == 1 && isUtils(n.Fun, "ImmutableString"):
				// v2's ImmutableString copied the string, which may be one of the
				// request's buffer
				src.replace(n.Fun, utils+".CopyString")
				return true
			case len(n.Args) == 1 && isUtils(n.Fun, "AddTrailingSlash"):
				paren := needsParens(parents[n], n)
				if paren {
					src.insertAt(n.Pos(), "(")
				}
				src.replace(n.Fun, stringsName+".TrimSuffix")
				src.insertAt(n.Args[0].End(), `, "/"`)
				src.insertAt(n.End(), ` + "/"`)
				if paren {
					src.insertAt(n.End(), ")")
				}
				needStrings = true
				return true
			case len(n.Args) == 1:
				// An atomic load of the Timestamp variable, which v2 asked for.
				if u, ok := n.Args[0].(*ast.UnaryExpr); ok && u.Op == token.AND && isUtils(u.X, "Timestamp") {
					if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "LoadUint32" {
						src.replace(n, utils+".Timestamp()")
						return false
					}
				}
			}
		case *ast.SelectorExpr:
			id, ok := n.X.(*ast.Ident)
			if !ok || id.Name != utils {
				return true
			}
			if to, ok := utilsRenamedTo[n.Sel.Name]; ok {
				src.replace(n.Sel, to)
				return true
			}
			switch n.Sel.Name {
			case "Timestamp":
				if call, ok := parents[n].(*ast.CallExpr); !ok || call.Fun != n {
					src.replace(n, utils+".Timestamp()")
				}
			case "AssertEqual":
				src.replace(n, requireName+".Equal")
				needRequire = true
			}
		}
		return true
	})

	out := src.apply()
	if needStrings && src.importName(stringsPath) == "" {
		out = addImport(out, "strings")
	}
	if needRequire && src.importName(testifyRequire) == "" {
		out = addImport(out, testifyRequireV)
	}
	return out
}

// needsParens reports whether an expression made of a sum, put in the place of n, has to be
// parenthesized to keep its meaning there.
func needsParens(parent, n ast.Node) bool {
	switch p := parent.(type) {
	case *ast.CallExpr:
		return p.Fun == n
	case *ast.AssignStmt, *ast.ReturnStmt, *ast.KeyValueExpr, *ast.ValueSpec, *ast.CompositeLit, *ast.ExprStmt, *ast.ParenExpr:
		return false
	case *ast.BinaryExpr:
		return p.Op != token.ADD || p.Y == n
	}
	return true
}
