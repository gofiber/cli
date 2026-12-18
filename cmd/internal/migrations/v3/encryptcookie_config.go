package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

func MigrateEncryptcookieConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateEncryptcookieContent)
	if err != nil {
		return fmt.Errorf("failed to migrate encryptcookie configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating encryptcookie middleware configs")
	return nil
}

// encryptcookieCallNote is put above a call of EncryptCookie or DecryptCookie with the
// arguments of v2, outside an Encryptor or a Decryptor, which has no name to pass.
const encryptcookieCallNote = "// TODO: v3 takes the name of the cookie first, and binds the encrypted value to it"

// migrateEncryptcookieContent gives the Encryptor and the Decryptor of a config of the
// encryptcookie middleware the name of the cookie, which v3 passes first, and passes it to
// the EncryptCookie and DecryptCookie they call, which take it first too. Another call of
// those with the arguments of v2 gets a note.
func migrateEncryptcookieContent(content string) string {
	if !strings.Contains(content, "encryptcookie") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	name := src.importName(middlewarePath("encryptcookie"))
	if name == "" {
		return content
	}
	isCookieFunc := func(call *ast.CallExpr) bool {
		return len(call.Args) == 2 &&
			(isPkgSelector(call.Fun, name, "EncryptCookie") || isPkgSelector(call.Fun, name, "DecryptCookie"))
	}

	handled := map[*ast.CallExpr]bool{}
	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isPkgSelector(lit.Type, name, typeConfig) {
			return true
		}
		for _, field := range []string{"Encryptor", "Decryptor"} {
			i, ok := configFields(lit)[field]
			if !ok {
				continue
			}
			fn, ok := fieldValue(lit, i).(*ast.FuncLit)
			if !ok {
				continue
			}
			var calls []*ast.CallExpr
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && isCookieFunc(call) {
					calls = append(calls, call)
				}
				return true
			})
			param := addCookieNameParam(src, fn, len(calls) > 0)
			if param == "" {
				continue
			}
			for _, call := range calls {
				src.insertAt(call.Args[0].Pos(), param+", ")
				handled[call] = true
			}
		}
		return true
	})

	parents := src.parents()
	ast.Inspect(src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || !isCookieFunc(call) || handled[call] {
			return true
		}
		for p := parents[call]; p != nil; p = parents[p] {
			if stmt, ok := p.(ast.Stmt); ok {
				src.noteAbove(stmt, encryptcookieCallNote)
				break
			}
		}
		return true
	})
	return src.apply()
}

// addCookieNameParam gives fn, a function of v2 that takes the value and the key, the name of
// the cookie as its first parameter, which is _ unless named is true. It returns the name of
// the parameter, "" for a function that does not take the two parameters of v2.
func addCookieNameParam(src *sourceEdits, fn *ast.FuncLit, named bool) string {
	params := fn.Type.Params.List
	count := 0
	for _, p := range params {
		count += max(len(p.Names), 1)
	}
	if count != 2 || len(params) == 0 {
		return ""
	}
	param := "_"
	if named {
		param = unusedName(src.text(fn), "name", "cookieName", "cookie")
	}
	first := params[0]
	insertion := param + " string, "
	if src.fset.Position(first.Pos()).Line != src.fset.Position(fn.Type.Params.Opening).Line {
		insertion = param + " string,\n" + src.lineIndent(first)
	}
	src.insertAt(first.Pos(), insertion)
	return param
}
