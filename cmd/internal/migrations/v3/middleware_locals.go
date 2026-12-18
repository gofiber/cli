package v3

import (
	"cmp"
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
	path *regexp.Regexp
	// assertPath matches the import path of the package of the type a read must be asserted
	// to, for a key that the app could use for a value of its own: the read of another type
	// is left as it is.
	assertPath *regexp.Regexp
	mw         string // the name of the middleware's package, or of the module of contrib
	pkg        string // the name of the package when it is not the last element of its path
	importPath string // the import path of the package in v3, "" for a middleware of Fiber
	field      string // the field of its config that set the key
	def        string // the key v2 used when the field was not set, "" for none
	defConst   string // the constant of v2 that held def, "" for none
	fn         string // the function of v3 that reads the value, "" for none
	assertType string // the type in assertPath that a read must be asserted to, as a pointer
	pointer    bool   // fn returns a pointer, which is nil when the value is missing
	// keepAssert marks a function that returns an any, as Locals did, so the assertion
	// of a read stays.
	keepAssert bool
	// dropOnly marks a field that is only removed from the config: no value of v2 was
	// kept under it.
	dropOnly bool
}

var localsValues = []localsValue{
	{mw: "requestid", field: fieldContextKey, def: "requestid", fn: fnFromContext},
	{mw: "keyauth", field: fieldContextKey, def: "token", fn: "TokenFromContext"},
	{mw: "csrf", field: fieldContextKey, fn: "TokenFromContext"},
	{mw: "csrf", field: "HandlerContextKey", def: "fiber.csrf.handler", fn: "HandlerFromContext", pointer: true},
	{mw: "basicauth", field: "ContextUsername", def: "username", fn: "UsernameFromContext"},
	{mw: "basicauth", field: "ContextPassword", def: "password"},
	{mw: "session", field: fieldContextKey, dropOnly: true},
	{
		mw: contribJWT, pkg: legacyJWTName, importPath: contribV3Prefix + contribJWT, field: fieldContextKey, def: "user",
		fn: fnFromContext, pointer: true, assertType: "Token",
		assertPath: regexp.MustCompile(`^github\.com/(?:golang-jwt/jwt(?:/v\d+)?|form3tech-oss/jwt-go|dgrijalva/jwt-go(?:/v\d+)?)$`),
	},
	{
		mw: "paseto", pkg: "pasetoware", importPath: contribV3Prefix + "paseto", field: fieldContextKey,
		def: "auth-token", defConst: "DefaultContextKey", fn: fnFromContext, keepAssert: true,
	},
}

func init() {
	for i, lv := range localsValues {
		if lv.importPath == "" {
			localsValues[i].path = middlewarePath(lv.mw)
			continue
		}
		localsValues[i].path = regexp.MustCompile(`^github\.com/gofiber/contrib/(?:v3/)?` + regexp.QuoteMeta(lv.mw) + `$`)
	}
}

// name returns the name the file gives the package of the middleware, or "" when the file
// does not import it (or only for its side effects).
func (lv *localsValue) name(src *sourceEdits) string {
	if lv.pkg == "" {
		return src.importName(lv.path)
	}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !lv.path.MatchString(path) {
			continue
		}
		if spec.Name == nil {
			return lv.pkg
		}
		if spec.Name.Name != "_" && spec.Name.Name != "." {
			return spec.Name.Name
		}
	}
	return ""
}

// readNote is put above a read of Locals that the middleware's value may be under, but whose
// type the migration cannot tell.
func (lv *localsValue) readNote(name, ctx string) string {
	return fmt.Sprintf("// TODO: v3's %s middleware keeps the token out of Locals: read it with %s.%s(%s)", lv.mw, name, lv.fn, ctx)
}

// constNote is put above a use of the constant of v2 that held the default key.
func (lv *localsValue) constNote(name string) string {
	return fmt.Sprintf("// TODO: v3's %s middleware has no %s and keeps the payload out of Locals: read it with %s.%s", lv.mw, lv.defConst, name, lv.fn)
}

// fieldContextKey is the field of a config that set the key of Locals a middleware of v2
// kept its value under.
const fieldContextKey = "ContextKey"

// fnFromContext is the function of most packages of v3 that reads the value of a request.
const fnFromContext = "FromContext"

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
	// The first walk only looks: which middlewares the project uses, and the keys their
	// configs set.
	if _, err := internal.ChangeFileContent(cwd, func(content string) string {
		recordLocalsKeys(content, keys, used)
		return content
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
	if !strings.Contains(content, "middleware/") && !strings.Contains(content, contribPrefix) {
		return
	}
	src, ok := parseForEdits(content)
	if !ok {
		return
	}
	for i, lv := range localsValues {
		name := lv.name(src)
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
	if !strings.Contains(content, "Locals(") && !strings.Contains(content, "middleware/") && !strings.Contains(content, contribPrefix) {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	parents := src.parents()
	names := make([]string, len(localsValues))
	for i := range localsValues {
		names[i] = localsValues[i].name(src)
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

	out := noteLocalsConsts(src.apply(), names)
	if out == content {
		return content
	}
	for _, lv := range localsValues {
		if !needImport[lv.mw] {
			continue
		}
		needImport[lv.mw] = false
		if lv.importPath == "" {
			out = addImport(out, "github.com/gofiber/fiber/v3/middleware/"+lv.mw)
			continue
		}
		out = addImportSpec(out, lv.pkg, lv.importPath)
	}
	return out
}

// noteLocalsConsts puts a note above each use of a constant of v2 that held a middleware's
// default key and that the reads of Locals did not take.
func noteLocalsConsts(content string, names []string) string {
	if !strings.Contains(content, ".DefaultContextKey") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	parents := src.parents()
	ast.Inspect(src.file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		for i, lv := range localsValues {
			if lv.defConst == "" || names[i] != x.Name || sel.Sel.Name != lv.defConst {
				continue
			}
			for p := parents[sel]; p != nil; p = parents[p] {
				switch p.(type) {
				case ast.Stmt, ast.Spec, ast.Decl:
					src.noteAbove(p, lv.constNote(names[i]))
					return true
				}
			}
		}
		return true
	})
	return src.apply()
}

// localsRead reports whether call reads Locals under a key that one middleware of the
// project set, and which. A key a config sets is taken first; a key that several set is
// taken for the one the file imports.
func localsRead(call *ast.CallExpr, keys localsKeys, names []string) (int, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Locals" || len(call.Args) != 1 {
		return 0, false
	}
	// the constant of v2 that held the default key names its middleware
	if key, ok := call.Args[0].(*ast.SelectorExpr); ok {
		x, ok := key.X.(*ast.Ident)
		if !ok {
			return 0, false
		}
		for i, lv := range localsValues {
			if lv.defConst != "" && names[i] == x.Name && key.Sel.Name == lv.defConst {
				return i, true
			}
		}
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
	ctx := src.text(call.Fun.(*ast.SelectorExpr).X) //nolint:errcheck,forcetypeassert // localsRead checked it
	ta, asserted := parents[call].(*ast.TypeAssertExpr)
	if lv.assertType != "" {
		if !asserted || ta.Type == nil {
			for p := parents[call]; p != nil; p = parents[p] {
				if stmt, ok := p.(ast.Stmt); ok {
					src.noteAbove(stmt, lv.readNote(cmp.Or(name, lv.pkg), ctx))
					break
				}
			}
			return
		}
		if !assertsTo(src, ta.Type, lv.assertPath, lv.assertType) {
			return
		}
	}
	if name == "" {
		name = cmp.Or(lv.pkg, lv.mw)
		needImport[lv.mw] = true
	}
	read := fmt.Sprintf("%s.%s(%s)", name, lv.fn, ctx)

	if !asserted || lv.keepAssert {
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

// assertsTo reports whether t is a pointer to the type named typ of a package whose import
// path matches path.
func assertsTo(src *sourceEdits, t ast.Expr, path *regexp.Regexp, typ string) bool {
	star, ok := t.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != typ {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	name := src.importName(path)
	// the package of github.com/form3tech-oss/jwt-go is jwt
	return x.Name == name || (name == "jwt-go" && x.Name == "jwt")
}
