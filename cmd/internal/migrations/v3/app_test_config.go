package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var timePath = regexp.MustCompile(`^time$`)

const appTestZeroNote = "// TODO: v2 timed out at once for a timeout of 0, where v3 waits without one for a TestConfig " +
	"with Timeout 0: give this Test the fiber.TestConfig it needs"

// MigrateAppTestConfig turns the timeout in milliseconds that app.Test took in v2 into the
// fiber.TestConfig it takes in v3. A timeout of -1, which v2 read as none, is a TestConfig
// without one; a timeout of 0 gets a note; any other keeps failing the test when the app
// answers too late, as v2 did.
func MigrateAppTestConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	dirs, err := fiberPackages(cwd)
	if err != nil {
		return err
	}
	srcs, err := projectAppSources(cwd)
	if err != nil {
		return err
	}
	changed, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		// a test of an app is in a package of Fiber, or imports httptest for its requests;
		// another type may have a method Test too, so in a package that does not import
		// Fiber only an app that a package of Fiber of the project gives is changed
		if dirs[filepath.Dir(rel)] {
			return migrateAppTestContent(content, nil)
		}
		if !strings.Contains(content, `"net/http/httptest"`) {
			return content
		}
		return migrateAppTestContent(content, srcs)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate app.Test calls: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating app.Test usages")
	return nil
}

// migrateAppTestContent changes the calls of app.Test of content. With srcs, only a Test of
// an app that srcs shows the file to get is changed.
func migrateAppTestContent(content string, srcs *appSources) string {
	if !strings.Contains(content, ".Test(") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	var apps *appResolver
	if srcs != nil {
		apps = newAppResolver(src.file, srcs)
	}
	fiber, needFiber := src.fiberName()
	timeName := src.importName(timePath)
	needTime := timeName == ""
	if needTime {
		timeName = "time"
	}
	imported := map[string]bool{}
	for _, spec := range src.file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil {
			imported[packageNameOf(path)] = true
		}
		if spec.Name != nil {
			imported[spec.Name.Name] = true
		}
	}

	usedTime := false
	ast.Inspect(src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Test" {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && imported[id.Name] {
			return true // a function of a package
		}
		if apps != nil && !apps.isApp(sel.X) {
			return true
		}
		arg := call.Args[1]
		if isTestConfig(content, arg, fiber) {
			return true // migrated already
		}
		switch a := arg.(type) {
		case *ast.CompositeLit, *ast.FuncLit:
			return true // a TestConfig already, or not a timeout
		case *ast.BasicLit:
			if a.Kind != token.INT {
				return true
			}
			if a.Value == "0" {
				src.noteAbove(call, appTestZeroNote)
				return true
			}
		}
		if u, ok := arg.(*ast.UnaryExpr); ok && u.Op == token.SUB {
			if lit, ok := u.X.(*ast.BasicLit); ok && lit.Value == "1" {
				src.replace(arg, fiber+".TestConfig{Timeout: 0, FailOnTimeout: false}")
				return true
			}
		}
		src.replace(arg, fmt.Sprintf("%s.TestConfig{Timeout: %[2]s.Duration(%[3]s) * %[2]s.Millisecond, FailOnTimeout: true}",
			fiber, timeName, src.text(arg)))
		usedTime = true
		return true
	})

	out := src.apply()
	if out == content {
		return content
	}
	if needFiber {
		out = addImport(out, fiberV3Path)
	}
	if usedTime && needTime {
		out = addImport(out, "time")
	}
	return out
}

// isTestConfig reports whether e is a fiber.TestConfig, as far as the file tells: a conversion
// to it, or a variable, parameter or field that the file declares as one or makes so.
func isTestConfig(content string, e ast.Expr, fiber string) bool {
	const typ = "TestConfig"
	switch e := ast.Unparen(e).(type) {
	case *ast.CallExpr:
		return isPkgSelector(e.Fun, fiber, typ)
	case *ast.Ident:
		return identHasFiberType(content, e.Name, typ) ||
			identAssignedFrom(content, e.Name, fiberQualifier(content)+`\.`+typ+`[({]`)
	case *ast.SelectorExpr:
		return identHasFiberType(content, e.Sel.Name, typ)
	}
	return false
}

// appSources holds what the packages of a project that import Fiber declare to give an app
// of Fiber: functions and methods with a *fiber.App among their results, variables of a
// package and fields of structs of that type.
type appSources struct {
	// funcs maps a function, as pkg.Name, and a method, as .Name, to its results.
	funcs  map[string]appResults
	vars   map[string]bool // as pkg.Name
	fields map[string]bool
	// made maps a variable of a package to the function of its package whose call it is
	made map[string]string
	pkgs modulePackages
}

// appResults are the number of results of a function, and the index of each that is an
// app of Fiber.
type appResults struct {
	apps []int
	n    int
}

// projectAppSources returns what the Go files under cwd that import Fiber declare to give
// an app of Fiber, the files that the filters of the migration leave out included.
func projectAppSources(cwd string) (*appSources, error) {
	srcs := &appSources{
		funcs: map[string]appResults{}, vars: map[string]bool{}, fields: map[string]bool{},
		made: map[string]string{}, pkgs: newModulePackages(cwd),
	}
	if err := internal.ReadGoFiles(cwd, func(rel, content string) {
		if src, ok := parseForEdits(content); ok {
			srcs.pkgs.record(rel, src.file.Name.Name)
			srcs.add(src.file, src.importName(renameFiberPath))
		}
	}); err != nil {
		return nil, fmt.Errorf("find the apps of fiber of the project: %w", err)
	}
	for v, fn := range srcs.made {
		if res, ok := srcs.funcs[fn]; ok && res.n == 1 {
			srcs.vars[v] = true
		}
	}
	return srcs, nil
}

// add records what file, which names Fiber fiber, or "" when it does not import it, declares to
// give an app.
func (a *appSources) add(file *ast.File, fiber string) {
	pkg := file.Name.Name
	isApp := func(t ast.Expr) bool {
		star, ok := t.(*ast.StarExpr)
		return ok && isPkgSelector(star.X, fiber, "App")
	}
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			typs := fieldTypes(d.Type.Results)
			var apps []int
			for i, t := range typs {
				if isApp(t) {
					apps = append(apps, i)
				}
			}
			if len(apps) == 0 {
				continue
			}
			key := pkg + "." + d.Name.Name
			if d.Recv != nil {
				key = "." + d.Name.Name
			}
			a.funcs[key] = appResults{apps: apps, n: len(typs)}
		case *ast.GenDecl:
			if d.Tok != token.VAR {
				continue
			}
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					var value ast.Expr
					if len(vs.Values) == len(vs.Names) {
						value = vs.Values[i]
					}
					if (vs.Type != nil && isApp(vs.Type)) || isFiberNewCall(value, fiber) {
						a.vars[pkg+"."+name.Name] = true
					} else if call, ok := value.(*ast.CallExpr); ok {
						if fn, ok := call.Fun.(*ast.Ident); ok {
							a.made[pkg+"."+name.Name] = pkg + "." + fn.Name
						}
					}
				}
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		st, ok := n.(*ast.StructType)
		if !ok {
			return true
		}
		for _, f := range st.Fields.List {
			if !isApp(f.Type) {
				continue
			}
			if len(f.Names) == 0 {
				a.fields["App"] = true // embedded
			}
			for _, name := range f.Names {
				a.fields[name.Name] = true
			}
		}
		return true
	})
}

// isFiberNewCall reports whether e is a call of fiber.New.
func isFiberNewCall(e ast.Expr, fiber string) bool {
	call, ok := e.(*ast.CallExpr)
	return ok && isPkgSelector(call.Fun, fiber, funcNew)
}

// appResolver tells the expressions of a file that are apps of Fiber that its imports give,
// as appSources knows them.
type appResolver struct {
	srcs  *appSources
	quals map[string]string // the name of each import of the file, to that of its package
	vars  map[string]bool   // the variables of the file assigned an app
}

func newAppResolver(file *ast.File, srcs *appSources) *appResolver {
	r := &appResolver{srcs: srcs, quals: map[string]string{}, vars: map[string]bool{}}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := packageNameOf(path)
		if _, declared, ok := srcs.pkgs.packageOf(path); ok {
			name = declared
		}
		local := name
		if spec.Name != nil {
			local = spec.Name.Name
		}
		r.quals[local] = name
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			r.assign(n.Lhs, n.Rhs)
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, len(n.Names))
			for i, name := range n.Names {
				lhs[i] = name
			}
			r.assign(lhs, n.Values)
		}
		return true
	})
	return r
}

// assign records the variables of lhs that rhs assigns an app.
func (r *appResolver) assign(lhs, rhs []ast.Expr) {
	if len(lhs) == len(rhs) {
		for i := range lhs {
			if id, ok := lhs[i].(*ast.Ident); ok && r.isApp(rhs[i]) {
				r.vars[id.Name] = true
			}
		}
		return
	}
	if len(rhs) != 1 {
		return
	}
	call, ok := rhs[0].(*ast.CallExpr)
	if !ok {
		return
	}
	res, ok := r.srcs.funcs[r.callKey(call)]
	if !ok || res.n != len(lhs) {
		return
	}
	for _, i := range res.apps {
		if id, ok := lhs[i].(*ast.Ident); ok {
			r.vars[id.Name] = true
		}
	}
}

// isApp reports whether e is an app of Fiber: a variable assigned one, a variable or a
// field declared one, or a call of a function or a method that gives only one.
func (r *appResolver) isApp(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return r.isApp(e.X)
	case *ast.Ident:
		return r.vars[e.Name]
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			if pkg, ok := r.quals[id.Name]; ok {
				return r.srcs.vars[pkg+"."+e.Sel.Name]
			}
		}
		return r.srcs.fields[e.Sel.Name]
	case *ast.CallExpr:
		res, ok := r.srcs.funcs[r.callKey(e)]
		return ok && res.n == 1
	}
	return false
}

// callKey returns the key of appSources.funcs that call calls: pkg.Name for a function of an
// imported package, .Name for a method.
func (r *appResolver) callKey(call *ast.CallExpr) string {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if id, ok := sel.X.(*ast.Ident); ok {
		if pkg, ok := r.quals[id.Name]; ok {
			return pkg + "." + sel.Sel.Name
		}
	}
	return "." + sel.Sel.Name
}
