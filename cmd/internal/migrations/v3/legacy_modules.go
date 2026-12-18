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

	"golang.org/x/mod/modfile"
)

// legacyModule is a standalone module of the v2 era that moved in v3: websocket into
// contrib, the others into the middlewares of Fiber. Its package keeps its name.
type legacyModule struct {
	path    string // the import path of v2, which is the path of the module
	target  string // the import path of v3
	contrib string // the module of contrib v3 it moved to, "" for a middleware of Fiber
}

const fiberV3Middleware = "github.com/gofiber/fiber/v3/middleware/"

var legacyModules = []legacyModule{
	{path: "github.com/gofiber/websocket/v2", target: contribV3Prefix + "websocket", contrib: "websocket"},
	{path: "github.com/gofiber/adaptor/v2", target: fiberV3Middleware + "adaptor"},
	{path: "github.com/gofiber/helmet/v2", target: fiberV3Middleware + "helmet"},
	{path: "github.com/gofiber/keyauth/v2", target: fiberV3Middleware + "keyauth"},
	{path: "github.com/gofiber/redirect/v2", target: fiberV3Middleware + "redirect"},
	{path: "github.com/gofiber/rewrite/v2", target: fiberV3Middleware + "rewrite"},
}

// filterConfig is a package of v3 whose config said Filter in v2, in a standalone module or in
// a module of contrib, where v3 says Next. No middleware of Fiber v2 had a field named Filter,
// so the field of such a config comes from v2.
type filterConfig struct {
	pkg string // the name of the package when it is not the last element of its path
	// inverted marks a Filter that said when to run the middleware, where Next says when
	// to skip it: the Filter of websocket upgraded the request when it returned true.
	inverted bool
}

var filterConfigs = map[string]filterConfig{
	contribV3Prefix + "websocket":  {inverted: true},
	contribV3Prefix + contribJWT:   {pkg: legacyJWTName},
	fiberV3Middleware + "helmet":   {},
	fiberV3Middleware + "keyauth":  {},
	fiberV3Middleware + "redirect": {},
	fiberV3Middleware + "rewrite":  {},
}

const fieldFilter = "Filter"

// migrateLegacyModuleImports moves the imports of the standalone modules of the v2 era to
// their packages in v3. A file that imports the package of v3 already keeps that import: the
// code that names the module takes its name.
func migrateLegacyModuleImports(content string) string {
	if !strings.Contains(content, "github.com/gofiber/") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	// the names the file gives the packages of v3, at any major version of Fiber
	names := map[string]string{}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		path = fiberMajorRe.ReplaceAllString(path, "github.com/gofiber/fiber/v3/")
		name := packageNameOf(path)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name != "_" && name != "." {
			names[path] = name
		}
	}

	renames := map[string]string{}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		for _, m := range legacyModules {
			if path != m.path {
				continue
			}
			existing, ok := names[m.target]
			if !ok {
				src.replace(spec.Path, strconv.Quote(m.target))
				continue
			}
			legacy := packageNameOf(m.path)
			if spec.Name != nil {
				legacy = spec.Name.Name
			}
			if start, end, own := src.ownsLine(spec); own {
				src.edits = append(src.edits, textEdit{start: start, end: end})
			} else {
				src.replace(spec, "")
			}
			renames[legacy] = existing
		}
	}
	if len(renames) > 0 {
		ast.Inspect(src.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Obj == nil {
				if to, ok := renames[x.Name]; ok {
					src.replace(x, to)
				}
			}
			return true
		})
	}
	return src.apply()
}

// fiberMajorRe matches the root of the import path of Fiber at any major version.
var fiberMajorRe = regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+/`)

// migrateFilterFields turns the Filter of a config of filterConfigs into Next, negated for a
// Filter that said when to run the middleware.
func migrateFilterFields(content string) string {
	if !strings.Contains(content, fieldFilter) {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	inverted := map[string]bool{}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		cfg, ok := filterConfigs[path]
		if !ok {
			continue
		}
		name := cmp.Or(cfg.pkg, packageNameOf(path))
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name != "_" && name != "." {
			inverted[name] = cfg.inverted
		}
	}
	if len(inverted) == 0 {
		return content
	}

	fiber, addFiber := src.fiberName()
	needFiber := false
	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != typeConfig {
			return true
		}
		x, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		inv, ok := inverted[x.Name]
		if !ok {
			return true
		}
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok || key.Name != fieldFilter {
				continue
			}
			src.replace(key, "Next")
			if inv && negateFilter(src, kv.Value, fiber) {
				needFiber = true
			}
		}
		return true
	})

	out := src.apply()
	if needFiber && addFiber {
		out = addImport(out, fiberV3Path)
	}
	return out
}

// negateFilter makes the function v sets Filter to return the opposite. It reports whether
// the new code names the Ctx of Fiber.
func negateFilter(src *sourceEdits, v ast.Expr, fiber string) bool {
	if id, ok := v.(*ast.Ident); ok && id.Name == identNil {
		return false
	}
	if fn, ok := v.(*ast.FuncLit); ok && negateReturns(src, fn) {
		return false
	}

	// a function that the code names: call it from a function that negates it
	used := map[string]bool{}
	ast.Inspect(v, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			used[id.Name] = true
		}
		return true
	})
	param := "c"
	for _, name := range []string{"c", "ctx", "fc", "fctx"} {
		if !used[name] {
			param = name
			break
		}
	}
	fn := src.text(v)
	switch v.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.ParenExpr, *ast.FuncLit:
	default:
		fn = "(" + fn + ")"
	}
	src.replace(v, fmt.Sprintf("func(%s %s.Ctx) bool { return !%s(%s) }", param, fiber, fn, param))
	return true
}

// negateReturns negates the result of each return of fn, outside the functions inside it. It
// reports false, and changes nothing, for a function whose result has a name, which a return
// can leave out.
func negateReturns(src *sourceEdits, fn *ast.FuncLit) bool {
	results := fn.Type.Results
	if results == nil || len(results.List) != 1 || len(results.List[0].Names) != 0 {
		return false
	}
	var returns []*ast.ReturnStmt
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			returns = append(returns, n)
		}
		return true
	})
	for _, ret := range returns {
		if len(ret.Results) != 1 {
			return false
		}
	}
	for _, ret := range returns {
		src.replace(ret.Results[0], negation(src, ret.Results[0]))
	}
	return true
}

// negation returns the text of the negation of e.
func negation(src *sourceEdits, e ast.Expr) string {
	switch x := e.(type) {
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			return src.text(x.X)
		}
	case *ast.Ident:
		switch x.Name {
		case identTrue:
			return identFalse
		case identFalse:
			return identTrue
		}
		return "!" + x.Name
	case *ast.CallExpr, *ast.SelectorExpr, *ast.ParenExpr, *ast.IndexExpr:
		return "!" + src.text(e)
	}
	return "!(" + src.text(e) + ")"
}

// legacyModuleRequirements returns the standalone modules of the v2 era that moved to contrib
// and that a go.mod requires. The requirement of a module that moved into Fiber goes with
// the next go mod tidy, as nothing imports the module anymore.
func legacyModuleRequirements(goMod string) []legacyModule {
	file, err := modfile.ParseLax("go.mod", []byte(goMod), nil)
	if err != nil {
		return nil
	}
	var mods []legacyModule
	for _, req := range file.Require {
		for _, m := range legacyModules {
			if m.contrib != "" && req.Mod.Path == m.path && !slices.Contains(mods, m) {
				mods = append(mods, m)
			}
		}
	}
	return mods
}
