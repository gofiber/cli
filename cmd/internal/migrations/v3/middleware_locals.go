package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// localsValue is a value that a middleware of v2 kept in Locals under a key its config
// set, and the function of v3 that reads it: v3 keeps these values out of Locals.
type localsValue struct {
	path    *regexp.Regexp
	mw      string // the name of the middleware's package
	field   string // the field of its config that set the key
	def     string // the key v2 used when the field was not set, "" for none
	fn      string // the function of v3 that reads the value, "" for none
	pointer bool   // fn returns a pointer, which is nil when the value is missing
	// dropOnly marks a field that is only removed from the config: no value of v2 was
	// kept under it.
	dropOnly bool
}

var localsValues = []localsValue{
	{mw: mwRequestID, field: fieldContextKey, def: "requestid", fn: "FromContext"},
	{mw: "keyauth", field: fieldContextKey, def: "token", fn: "TokenFromContext"},
	{mw: mwCSRF, field: fieldContextKey, fn: "TokenFromContext"},
	{mw: mwCSRF, field: "HandlerContextKey", def: "fiber.csrf.handler", fn: "HandlerFromContext", pointer: true},
	{mw: "basicauth", field: "ContextUsername", def: "username", fn: "UsernameFromContext"},
	{mw: "basicauth", field: "ContextPassword", def: "password"},
	{mw: mwSession, field: fieldContextKey, dropOnly: true},
}

func init() {
	for i := range localsValues {
		localsValues[i].path = middlewarePath(localsValues[i].mw)
	}
}

// fieldContextKey is the field of a config that set the key of Locals a middleware of v2
// kept its value under.
const fieldContextKey = "ContextKey"

// localsBasicauthNote is put above a read of the password basicauth kept in Locals in v2.
const localsBasicauthNote = "// TODO: v3's basicauth middleware does not expose the password"

// MigrateMiddlewareLocals turns a read of a value that a middleware of v2 kept in Locals,
// such as c.Locals("requestid"), into the function of v3 that reads it, such as
// requestid.FromContext(c), and removes the fields that set those keys from the configs.
// A key is taken for a middleware's only in a project that uses that middleware, under its
// default key or the one a config of the project sets: a key the app sets itself stays a
// key of Locals. A comma-ok type assertion keeps telling whether the value was there.
func MigrateMiddlewareLocals(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	keys := localsKeys{custom: map[string][]int{}, defaults: map[string][]int{}}
	used := map[string]bool{}
	// The first walk only looks, at the files the filters leave out too: which middlewares
	// the project uses, and the keys their configs set.
	if err := internal.ReadGoFiles(cwd, func(_, content string) {
		recordLocalsKeys(content, keys, used)
	}); err != nil {
		return fmt.Errorf("failed to gather middleware locals: %w", err)
	}
	for i, lv := range localsValues {
		if lv.def != "" && used[lv.mw] && !slices.Contains(keys.defaults[lv.def], i) {
			keys.defaults[lv.def] = append(keys.defaults[lv.def], i)
		}
	}

	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		return migrateMiddlewareLocalsContent(content, keys)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate middleware locals: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating middleware locals")
	return nil
}

// localsKeys are the keys of Locals under which the project's middlewares kept their
// values: the keys their configs set, and the default keys of the middlewares it uses. A
// key a config sets is taken over another middleware's default key of the same spelling.
type localsKeys struct {
	custom, defaults map[string][]int
}

// recordLocalsKeys notes the middlewares of localsValues that the file imports, and the
// keys that their configs in the file set.
func recordLocalsKeys(content string, keys localsKeys, used map[string]bool) {
	if !strings.Contains(content, "middleware/") {
		return
	}
	src, ok := parseForEdits(content)
	if !ok {
		return
	}
	for i, lv := range localsValues {
		name := src.importName(lv.path)
		if name == "" || lv.dropOnly {
			continue
		}
		used[lv.mw] = true
		ast.Inspect(src.file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !isPkgSelector(lit.Type, name, "Config") {
				return true
			}
			for _, e := range lit.Elts {
				kv, ok := e.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := kv.Key.(*ast.Ident)
				if !ok || key.Name != lv.field {
					continue
				}
				if v, ok := kv.Value.(*ast.BasicLit); ok && v.Kind == token.STRING {
					if k, err := strconv.Unquote(v.Value); err == nil && !slices.Contains(keys.custom[k], i) {
						keys.custom[k] = append(keys.custom[k], i)
					}
				}
			}
			return true
		})
	}
}

func migrateMiddlewareLocalsContent(content string, keys localsKeys) string {
	if !strings.Contains(content, "Locals(") && !strings.Contains(content, "middleware/") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	parents := src.parents()
	names := make([]string, len(localsValues))
	for i, lv := range localsValues {
		names[i] = src.importName(lv.path)
	}
	needImport := map[string]bool{}

	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if idx, ok := localsRead(n, keys, names); ok {
				migrateLocalsRead(src, parents, n, localsValues[idx], names[idx], needImport)
			}
		case *ast.CompositeLit:
			// The fields that set the keys are gone in v3.
			for i, lv := range localsValues {
				if names[i] == "" || !isPkgSelector(n.Type, names[i], "Config") {
					continue
				}
				src.dropElements(n, func(j int) (bool, string) {
					kv, ok := n.Elts[j].(*ast.KeyValueExpr)
					if !ok {
						return false, ""
					}
					key, ok := kv.Key.(*ast.Ident)
					if !ok {
						return false, ""
					}
					for _, other := range localsValues {
						if other.mw == lv.mw && other.field == key.Name {
							return true, ""
						}
					}
					return false, ""
				})
				break
			}
		}
		return true
	})

	out := src.apply()
	if out == content {
		return content
	}
	for _, lv := range localsValues {
		if needImport[lv.mw] {
			out = addImport(out, "github.com/gofiber/fiber/v3/middleware/"+lv.mw)
			needImport[lv.mw] = false
		}
	}
	return out
}

// localsRead reports whether call reads Locals under a key that one middleware of the
// project set, and which. A key a config sets is taken first; a key that several set is
// taken for the one the file imports.
func localsRead(call *ast.CallExpr, keys localsKeys, names []string) (int, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Locals" || len(call.Args) != 1 {
		return 0, false
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return 0, false
	}
	key, err := strconv.Unquote(lit.Value)
	if err != nil {
		return 0, false
	}
	for _, idxs := range [][]int{keys.custom[key], keys.defaults[key]} {
		if len(idxs) == 1 {
			return idxs[0], true
		}
		var imported []int
		for _, i := range idxs {
			if names[i] != "" {
				imported = append(imported, i)
			}
		}
		if len(imported) == 1 {
			return imported[0], true
		}
		if len(idxs) > 1 {
			return 0, false
		}
	}
	return 0, false
}

// migrateLocalsRead replaces the read of Locals by the function of v3 that reads the value.
func migrateLocalsRead(src *sourceEdits, parents map[ast.Node]ast.Node, call *ast.CallExpr, lv localsValue, name string, needImport map[string]bool) {
	if lv.fn == "" {
		for p := parents[call]; p != nil; p = parents[p] {
			if stmt, ok := p.(ast.Stmt); ok {
				src.noteAbove(stmt, localsBasicauthNote)
				break
			}
		}
		return
	}
	if name == "" {
		name = lv.mw
		needImport[lv.mw] = true
	}
	ctx := src.text(call.Fun.(*ast.SelectorExpr).X) //nolint:errcheck,forcetypeassert // localsRead checked it
	read := fmt.Sprintf("%s.%s(%s)", name, lv.fn, ctx)

	ta, ok := parents[call].(*ast.TypeAssertExpr)
	if !ok {
		src.replace(call, read)
		return
	}
	// v.(T) is what the function returns already; v, ok := v.(T) tells whether the
	// middleware set the value, which the function says with its zero value.
	missing := `""`
	if lv.pointer {
		missing = identNil
	}
	commaOK := false
	switch p := parents[ta].(type) {
	case *ast.AssignStmt:
		commaOK = len(p.Lhs) == 2 && len(p.Rhs) == 1
	case *ast.ValueSpec:
		commaOK = len(p.Names) == 2 && len(p.Values) == 1
	}
	if commaOK {
		src.replace(ta, fmt.Sprintf("%s, %s != %s", read, read, missing))
		return
	}
	src.replace(ta, read)
}
