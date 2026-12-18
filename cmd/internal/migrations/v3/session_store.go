package v3

import (
	"fmt"
	"go/ast"
	"regexp"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var sessionPath = middlewarePath("session")

// MigrateSessionStore updates session.New assignments to session.NewStore, passes a context
// to the Delete and the Reset of a store, which v3 takes, and renames the SetExpiry of a
// session SetIdleTimeout.
func MigrateSessionStore(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		name := middlewareImportName(content, "session")
		if name == "" {
			return content
		}
		reStore := regexp.MustCompile(`(?m)(:=|=)([\t ]*)` + regexp.QuoteMeta(name) + `\.New\(`)
		content = reStore.ReplaceAllString(content, `${1}${2}`+name+`.NewStore(`)
		return migrateSessionCalls(content)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate session store: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating session store")
	return nil
}

// migrateSessionCalls passes a context to store.Delete(id) and store.Reset(): the context of
// the request of the handler the call is in, or context.Background() outside of one.
// sess.SetExpiry(d) is sess.SetIdleTimeout(d).
func migrateSessionCalls(content string) string {
	if !strings.Contains(content, ".Delete(") && !strings.Contains(content, ".Reset(") && !strings.Contains(content, ".SetExpiry(") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	session := src.importName(sessionPath)
	if session == "" {
		return content
	}
	fiber := src.importName(renameFiberPath)
	parents := src.parents()
	needContext := false

	ast.Inspect(src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch {
		case sel.Sel.Name == "SetExpiry" && len(call.Args) == 1:
			if isSession(sel.X, session) {
				src.replace(sel.Sel, "SetIdleTimeout")
			}
		case (sel.Sel.Name == funcDelete && len(call.Args) == 1) || (sel.Sel.Name == "Reset" && len(call.Args) == 0):
			if !isSessionStore(sel.X, session) {
				return true
			}
			ctx := handlerCtx(parents, call, fiber)
			if ctx == "" {
				ctx = "context.Background()"
				needContext = true
			} else {
				// the Ctx is a context that never ends: the one of the request carries the
				// deadline of a timeout middleware
				ctx += ".Context()"
			}
			if len(call.Args) == 0 {
				src.insertAt(call.Rparen, ctx)
			} else {
				src.insertAt(call.Args[0].Pos(), ctx+", ")
			}
		}
		return true
	})

	out := src.apply()
	if needContext && out != content {
		out = addImport(out, "context")
	}
	return out
}

// isSessionStore reports whether e is a *session.Store, as far as the file tells: a variable
// or parameter the file declares as one, or makes with NewStore.
func isSessionStore(e ast.Expr, session string) bool {
	id, ok := e.(*ast.Ident)
	if !ok || id.Obj == nil {
		return false
	}
	isStoreType := func(t ast.Expr) bool {
		if star, ok := t.(*ast.StarExpr); ok {
			t = star.X
		}
		return isPkgSelector(t, session, "Store")
	}
	isNewStore := func(v ast.Expr) bool {
		call, ok := v.(*ast.CallExpr)
		return ok && isPkgSelector(call.Fun, session, "NewStore")
	}
	switch d := id.Obj.Decl.(type) {
	case *ast.Field:
		return isStoreType(d.Type)
	case *ast.ValueSpec:
		if d.Type != nil {
			return isStoreType(d.Type)
		}
		for i, name := range d.Names {
			if name.Name == id.Name && i < len(d.Values) {
				return isNewStore(d.Values[i])
			}
		}
	case *ast.AssignStmt:
		if len(d.Lhs) != len(d.Rhs) {
			return false
		}
		for i, lhs := range d.Lhs {
			if l, ok := lhs.(*ast.Ident); ok && l.Name == id.Name {
				return isNewStore(d.Rhs[i])
			}
		}
	}
	return false
}

// isSession reports whether e is a *session.Session, as far as the file tells: a variable
// or parameter the file declares as one, or gets from the Get of a store.
func isSession(e ast.Expr, session string) bool {
	id, ok := e.(*ast.Ident)
	if !ok || id.Obj == nil {
		return false
	}
	isSessionType := func(t ast.Expr) bool {
		if star, ok := t.(*ast.StarExpr); ok {
			t = star.X
		}
		return isPkgSelector(t, session, "Session")
	}
	switch d := id.Obj.Decl.(type) {
	case *ast.Field:
		return isSessionType(d.Type)
	case *ast.ValueSpec:
		return d.Type != nil && isSessionType(d.Type)
	case *ast.AssignStmt:
		// a session the Get of a store returned, with its error
		if len(d.Rhs) != 1 || len(d.Lhs) == 0 {
			return false
		}
		if l, ok := d.Lhs[0].(*ast.Ident); !ok || l.Name != id.Name {
			return false
		}
		call, ok := d.Rhs[0].(*ast.CallExpr)
		if !ok {
			return false
		}
		get, ok := call.Fun.(*ast.SelectorExpr)
		return ok && get.Sel.Name == "Get" && isSessionStore(get.X, session)
	}
	return false
}

// handlerCtx returns the name of the parameter of type fiber.Ctx of the function n is in, ""
// when it has none.
func handlerCtx(parents map[ast.Node]ast.Node, n ast.Node, fiber string) string {
	if fiber == "" {
		return ""
	}
	for p := parents[n]; p != nil; p = parents[p] {
		var typ *ast.FuncType
		switch f := p.(type) {
		case *ast.FuncLit:
			typ = f.Type
		case *ast.FuncDecl:
			typ = f.Type
		default:
			continue
		}
		for _, field := range typ.Params.List {
			if isPkgSelector(field.Type, fiber, "Ctx") && len(field.Names) > 0 && field.Names[0].Name != "_" {
				return field.Names[0].Name
			}
		}
		return ""
	}
	return ""
}
