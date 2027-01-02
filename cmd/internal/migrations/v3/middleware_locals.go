package v3

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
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

// localsKeyNote and localsKeyNoFnNote are put above a field that set a key of Locals the
// migration cannot resolve, which stays: the reads of that key are left as they are.
const (
	localsKeyNote = "// TODO: v3 keeps the value of the %s middleware out of Locals: read it with %s.%s(c) " +
		"where the app reads c.Locals(%s), and remove %s"
	localsKeyNoFnNote = "// TODO: v3 keeps the value of the %s middleware out of Locals, with no function that reads it: " +
		"change the reads of c.Locals(%s), and remove %s"
)

// localsWrittenNote is put above a read of a key of Locals that a middleware of the project
// kept its value under in v2, which the app writes too: the read may be of the app's value.
const localsWrittenNote = "// TODO: the app sets this key of Locals itself, and the %s middleware of v2 kept its value " +
	"under it: if this read is the middleware's, use %s.%s(%s)"

// MigrateMiddlewareLocals turns a read of a value that a middleware of v2 kept in Locals,
// such as c.Locals("requestid"), into the function of v3 that reads it, such as
// requestid.FromContext(c), and removes the fields that set those keys from the configs.
// A key is taken for a middleware's only in a project that uses that middleware, under its
// default key or the one a config of the project sets: a key the app sets itself stays a
// key of Locals. A comma-ok type assertion keeps telling whether the value was there.
func MigrateMiddlewareLocals(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	keys := localsKeys{
		custom:   map[string][]int{},
		defaults: map[string][]int{},
		written:  map[string]bool{},
		consts:   map[string]map[string]string{},
	}
	used := map[string]bool{}
	// The first walks only look, at the files the filters leave out too: the string
	// constants of each package, then which middlewares the project uses, the keys their
	// configs set, and the keys the app writes itself.
	if err := internal.ReadGoFiles(cwd, func(rel, content string) {
		recordStringConsts(filepath.Dir(rel), content, keys.consts)
	}); err != nil {
		return fmt.Errorf("failed to gather middleware locals: %w", err)
	}
	if err := internal.ReadGoFiles(cwd, func(rel, content string) {
		recordLocalsKeys(filepath.Dir(rel), content, keys, used)
	}); err != nil {
		return fmt.Errorf("failed to gather middleware locals: %w", err)
	}
	for i, lv := range localsValues {
		if lv.def != "" && used[lv.mw] && !slices.Contains(keys.defaults[lv.def], i) {
			keys.defaults[lv.def] = append(keys.defaults[lv.def], i)
		}
	}

	changed, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		return migrateMiddlewareLocalsContent(filepath.Dir(rel), content, keys)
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
// written are the keys the app writes itself, and consts the string constants of each
// package, by packageKey, which keys may name.
type localsKeys struct {
	custom, defaults map[string][]int
	written          map[string]bool
	consts           map[string]map[string]string
}

// resolve returns the string key that e, in a file of the package pkg, by packageKey,
// stands for: a string literal, or a constant of a string that the file or its package
// declares. It needs a file parsed with parseForEditsResolved.
func (k localsKeys) resolve(pkg string, e ast.Expr) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		return stringValue(v)
	case *ast.ParenExpr:
		return k.resolve(pkg, v.X)
	case *ast.Ident:
		if v.Obj == nil {
			value, ok := k.consts[pkg][v.Name]
			return value, ok
		}
		spec, ok := v.Obj.Decl.(*ast.ValueSpec)
		if v.Obj.Kind != ast.Con || !ok {
			return "", false
		}
		return constString(spec, v.Name)
	}
	return "", false
}

// constString returns the string that the constant name of spec holds: a string literal,
// untyped or of type string; another type makes a key of its own.
func constString(spec *ast.ValueSpec, name string) (string, bool) {
	if len(spec.Values) != len(spec.Names) {
		return "", false
	}
	if t, ok := spec.Type.(*ast.Ident); spec.Type != nil && (!ok || t.Name != identString) {
		return "", false
	}
	for i, n := range spec.Names {
		if n.Name == name {
			return stringValue(spec.Values[i])
		}
	}
	return "", false
}

// recordStringConsts notes the constants of a string that the file, in dir, declares at
// its top, by the packageKey of its package.
func recordStringConsts(dir, content string, consts map[string]map[string]string) {
	if !strings.Contains(content, "const") {
		return
	}
	src, ok := parseForEdits(content)
	if !ok {
		return
	}
	pkg := packageKey(dir, src.file.Name.Name)
	for _, d := range src.file.Decls {
		gen, ok := d.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, name := range vs.Names {
				if v, ok := constString(vs, name.Name); ok {
					if consts[pkg] == nil {
						consts[pkg] = map[string]string{}
					}
					consts[pkg][name.Name] = v
				}
			}
		}
	}
}

// recordLocalsKeys notes the middlewares of localsValues that the file, of the package in
// dir, imports, the keys that their configs in the file set, and the keys of Locals that
// the file writes.
func recordLocalsKeys(dir, content string, keys localsKeys, used map[string]bool) {
	if !strings.Contains(content, "middleware/") && !strings.Contains(content, "Locals(") {
		return
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return
	}
	pkg := packageKey(dir, src.file.Name.Name)
	ast.Inspect(src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Locals" {
			if k, ok := keys.resolve(pkg, call.Args[0]); ok {
				keys.written[k] = true
			}
		}
		return true
	})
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
				if k, ok := keys.resolve(pkg, kv.Value); ok && !slices.Contains(keys.custom[k], i) {
					keys.custom[k] = append(keys.custom[k], i)
				}
			}
			return true
		})
	}
}

func migrateMiddlewareLocalsContent(dir, content string, keys localsKeys) string {
	if !strings.Contains(content, "Locals(") && !strings.Contains(content, "middleware/") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	pkg := packageKey(dir, src.file.Name.Name)
	parents := src.parents()
	names := make([]string, len(localsValues))
	for i, lv := range localsValues {
		names[i] = src.importName(lv.path)
	}
	needImport := map[string]bool{}

	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			idx, key, ok := localsRead(pkg, n, keys, names)
			if !ok {
				return true
			}
			lv := localsValues[idx]
			if keys.written[key] && lv.fn != "" {
				// the app may read the value it wrote
				qualifier := cmp.Or(names[idx], lv.mw)
				ctx := src.text(n.Fun.(*ast.SelectorExpr).X) //nolint:errcheck,forcetypeassert // localsRead checked it
				noteStmtAbove(src, parents, n, fmt.Sprintf(localsWrittenNote, lv.mw, qualifier, lv.fn, ctx))
				return true
			}
			migrateLocalsRead(src, parents, n, lv, names[idx], needImport)
		case *ast.CompositeLit:
			// The fields that set the keys are gone in v3. A key the migration cannot
			// resolve keeps its field, with a note, as the reads of it are left as
			// they are.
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
						if other.mw != lv.mw || other.field != key.Name {
							continue
						}
						if _, ok := keys.resolve(pkg, kv.Value); ok || other.dropOnly {
							return true, ""
						}
						note := fmt.Sprintf(localsKeyNoFnNote, other.mw, src.text(kv.Value), other.field)
						if other.fn != "" {
							note = fmt.Sprintf(localsKeyNote, other.mw, names[i], other.fn, src.text(kv.Value), other.field)
						}
						src.noteAbove(kv, note)
						return false, ""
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

// localsRead reports whether call, in a file of the package pkg, by packageKey, reads
// Locals under a key that one middleware of the project set, and which, and the key. A key
// a config sets is taken first; a key that several set is taken for the one the file
// imports.
func localsRead(pkg string, call *ast.CallExpr, keys localsKeys, names []string) (int, string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Locals" || len(call.Args) != 1 {
		return 0, "", false
	}
	key, ok := keys.resolve(pkg, call.Args[0])
	if !ok {
		return 0, "", false
	}
	for _, idxs := range [][]int{keys.custom[key], keys.defaults[key]} {
		if len(idxs) == 1 {
			return idxs[0], key, true
		}
		var imported []int
		for _, i := range idxs {
			if names[i] != "" {
				imported = append(imported, i)
			}
		}
		if len(imported) == 1 {
			return imported[0], key, true
		}
		if len(idxs) > 1 {
			return 0, "", false
		}
	}
	return 0, "", false
}

// noteStmtAbove puts note above the statement that n is in.
func noteStmtAbove(src *sourceEdits, parents map[ast.Node]ast.Node, n ast.Node, note string) {
	for p := parents[n]; p != nil; p = parents[p] {
		if stmt, ok := p.(ast.Stmt); ok {
			src.noteAbove(stmt, note)
			return
		}
	}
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

	var outer ast.Expr = call
	for p, ok := parents[outer].(*ast.ParenExpr); ok; p, ok = parents[outer].(*ast.ParenExpr) {
		outer = p
	}
	ta, ok := parents[outer].(*ast.TypeAssertExpr)
	if !ok && lv.pointer {
		src.replace(call, read) // a nil pointer in an any would no longer be nil
		return
	}
	if !ok {
		// The function returns "" for a missing value, where Locals gave nil.
		if cmpr, ok := parents[outer].(*ast.BinaryExpr); ok && (cmpr.Op == token.EQL || cmpr.Op == token.NEQ) {
			for _, operand := range []ast.Expr{cmpr.X, cmpr.Y} {
				if id, ok := operand.(*ast.Ident); ok && isNilIdent(id) && id.Obj == nil {
					src.replace(operand, `""`)
				}
			}
		}
		// A variable the read declares, which the function asserts or sets later, stays an any.
		var name *ast.Ident
		switch p := parents[outer].(type) {
		case *ast.AssignStmt:
			if i := slices.Index(p.Rhs, outer); p.Tok == token.DEFINE && i >= 0 && i < len(p.Lhs) {
				if id, ok := p.Lhs[i].(*ast.Ident); ok {
					name = id
				}
			}
		case *ast.ValueSpec:
			if i := slices.Index(p.Values, outer); p.Type == nil && i >= 0 && i < len(p.Names) {
				name = p.Names[i]
			}
		}
		if fn := enclosingFuncOf(parents, call); name != nil && (assertedIn(fn, name.Name) || assignedIn(fn, name.Name)) {
			read = "any(" + read + ")"
		}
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

func enclosingFuncOf(parents map[ast.Node]ast.Node, n ast.Node) ast.Node {
	for p := parents[n]; p != nil; p = parents[p] {
		switch p.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return p
		}
	}
	return nil
}

// assertedIn reports whether fn asserts the type of the variable name.
func assertedIn(fn ast.Node, name string) bool {
	if fn == nil {
		return false
	}
	found := false
	ast.Inspect(fn, func(n ast.Node) bool {
		if ta, ok := n.(*ast.TypeAssertExpr); ok {
			id, ok := ast.Unparen(ta.X).(*ast.Ident)
			found = found || (ok && id.Name == name)
		}
		return !found
	})
	return found
}
