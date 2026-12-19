package v3

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	contribI18nPath    = regexp.MustCompile(`^github\.com/gofiber/contrib/(?:v3/i18n|fiberi18n(?:/v\d+)?)$`)
	contribZerologPath = regexp.MustCompile(`^github\.com/gofiber/contrib/(?:v3/zerolog|fiberzerolog(?:/v\d+)?)$`)
	contribSentryPath  = regexp.MustCompile(`^github\.com/gofiber/contrib/(?:v3/sentry|fibersentry(?:/v\d+)?)$`)
	sentryGoPath       = regexp.MustCompile(`^github\.com/getsentry/sentry-go$`)
	slicesPath         = regexp.MustCompile(`^slices$`)
)

// The notes put above the uses of the modules of contrib whose API v3 changed.
const (
	contribI18nNote     = "// TODO: the i18n of contrib for v3 is no middleware: New makes a translator, which Localize and MustLocalize are methods of"
	contribI18nNextNote = "// TODO: the translator of v3 has no Next: it localizes the messages of every request"
	contribZerologNote  = "// TODO: the zerolog of contrib for v3 has no SkipURIs: skip these paths in Next"
	contribSentryNote   = "// TODO: sentry-go has no SetExtra: the value is a context of its own, which Sentry shows under Contexts, not Additional Data"
)

// MigrateContribAPI migrates the uses of the modules of contrib whose API v3 changed past a
// rename. The SkipURIs of the zerolog middleware, which skipped the middleware for those
// paths, is its Next. The i18n middleware is a translator: a package whose one i18n middleware
// is a handler of a Use of its own gets a translator in its place, whose methods Localize and
// MustLocalize take the place of the functions of v2 in the files of the package; other uses
// get a note. The sentry middleware brings a sentry-go without the extras of a scope to its
// module, whose files set contexts in their place.
func MigrateContribAPI(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	scan, err := scanContribAPI(cwd)
	if err != nil {
		return err
	}
	changed, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		return migrateContribAPIContent(content, scan.file(rel, content))
	})
	if err != nil {
		return fmt.Errorf("failed to migrate the APIs of contrib: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating the APIs of contrib that v3 changed")
	return nil
}

// contribAPIScan is what MigrateContribAPI learns of the project before it changes a file.
type contribAPIScan struct {
	// the packages, by packageKey, that use the i18n middleware
	i18n map[string]*i18nPackage
	// the modules that use the sentry of contrib
	sentry  map[string]bool
	modules goModules
}

// i18nPackage is how a package uses the i18n middleware.
type i18nPackage struct {
	names       map[string]bool // the identifiers of the package
	middlewares int             // the i18n middlewares that a Use of the package takes
	rewritable  bool            // the one middleware is a handler of a Use of its own, in no test file
}

// contribAPIFile is what migrateContribAPIContent needs to know of the package and the module
// of a file.
type contribAPIFile struct {
	translator string // the name of the translator of the package, "" if it gets none
	sentry     bool   // the module uses the sentry of contrib
}

func scanContribAPI(cwd string) (*contribAPIScan, error) {
	scan := &contribAPIScan{
		modules: goModules{cwd: cwd, dirs: map[string]string{}},
		i18n:    map[string]*i18nPackage{},
		sentry:  map[string]bool{},
	}
	if _, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		if !strings.Contains(content, "gofiber/contrib") {
			return content
		}
		src, ok := parseForEdits(content)
		if !ok {
			return content
		}
		if src.importName(contribSentryPath) != "" {
			scan.sentry[scan.modules.of(rel)] = true
		}
		i18n := src.importName(contribI18nPath)
		if i18n == "" {
			return content
		}
		key := packageKey(filepath.Dir(rel), src.file.Name.Name)
		pkg := scan.i18n[key]
		if pkg == nil {
			pkg = &i18nPackage{names: map[string]bool{}}
			scan.i18n[key] = pkg
		}
		parents := src.parents()
		ast.Inspect(src.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isPkgSelector(call.Fun, i18n, funcNew) {
				return true
			}
			if use := i18nUse(parents, call); use != nil {
				pkg.middlewares++
				_, own := parents[use].(*ast.ExprStmt)
				pkg.rewritable = own && !strings.HasSuffix(rel, "_test.go")
			}
			return true
		})
		return content
	}); err != nil {
		return nil, fmt.Errorf("failed to scan the uses of contrib: %w", err)
	}

	// the identifiers of the packages that use the i18n middleware, so that the name of the
	// translator is new to each
	if len(scan.i18n) > 0 {
		if _, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
			file, err := parser.ParseFile(token.NewFileSet(), "", content, parser.SkipObjectResolution)
			if err != nil {
				return content
			}
			if pkg := scan.i18n[packageKey(filepath.Dir(rel), file.Name.Name)]; pkg != nil {
				ast.Inspect(file, func(n ast.Node) bool {
					if id, ok := n.(*ast.Ident); ok {
						pkg.names[id.Name] = true
					}
					return true
				})
			}
			return content
		}); err != nil {
			return nil, fmt.Errorf("failed to scan the uses of contrib: %w", err)
		}
	}
	return scan, nil
}

// file returns what migrateContribAPIContent needs to know of the file at rel.
func (s *contribAPIScan) file(rel, content string) contribAPIFile {
	f := contribAPIFile{sentry: len(s.sentry) > 0 && s.sentry[s.modules.of(rel)]}
	if len(s.i18n) == 0 || !strings.Contains(content, "i18n") {
		return f
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", content, parser.PackageClauseOnly)
	if err != nil {
		return f
	}
	if pkg := s.i18n[packageKey(filepath.Dir(rel), file.Name.Name)]; pkg != nil && pkg.middlewares == 1 && pkg.rewritable {
		for _, name := range []string{"translator", "i18nTranslator", "appTranslator"} {
			if !pkg.names[name] {
				f.translator = name
				break
			}
		}
	}
	return f
}

// i18nUse returns the call of Use that takes the call of New of the i18n of contrib as a
// handler, or nil.
func i18nUse(parents map[ast.Node]ast.Node, newCall *ast.CallExpr) *ast.CallExpr {
	use, ok := parents[newCall].(*ast.CallExpr)
	if !ok {
		return nil
	}
	sel, ok := use.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Use" || !slices.Contains(use.Args, ast.Expr(newCall)) {
		return nil
	}
	return use
}

func migrateContribAPIContent(content string, f contribAPIFile) string {
	if !strings.Contains(content, "gofiber/contrib") && (!f.sentry || !strings.Contains(content, "Extra")) {
		return content
	}
	if f.translator != "" {
		content = dropI18nNext(content)
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	i18n := src.importNameAs(contribI18nPath, "fiberi18n")
	zerolog := src.importNameAs(contribZerologPath, "fiberzerolog")
	sentry := ""
	if f.sentry {
		// the package of sentry-go is sentry
		sentry = src.importNameAs(sentryGoPath, "sentry")
	}
	if i18n == "" && zerolog == "" && sentry == "" {
		return content
	}
	fiber, addFiber := src.fiberName()
	slicesName := src.importName(slicesPath)
	needFiber, needSlices := false, false
	parents := src.parents()
	stmtOf := func(n ast.Node) ast.Stmt {
		for p := parents[n]; p != nil; p = parents[p] {
			if stmt, ok := p.(ast.Stmt); ok {
				return stmt
			}
		}
		return nil
	}
	note := func(n ast.Node, text string) {
		if stmt := stmtOf(n); stmt != nil {
			src.noteAbove(stmt, text)
		}
	}

	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sentry != "" {
				migrateSentryExtra(src, n, sentry, parents, note)
			}
			if i18n == "" {
				return true
			}
			switch {
			case isPkgSelector(n.Fun, i18n, funcNew):
				use := i18nUse(parents, n)
				switch {
				case use != nil && f.translator != "":
					useI18nTranslator(src, n, use, parents[use], i18n, f.translator)
				case use == nil && isI18nTranslator(src, parents, n, i18n):
					// a translator of v3 already
				default:
					note(n, contribI18nNote)
				}
			case isPkgSelector(n.Fun, i18n, "Localize") || isPkgSelector(n.Fun, i18n, "MustLocalize"):
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && f.translator != "" {
					src.replace(sel.X, f.translator)
				} else {
					note(n, contribI18nNote)
				}
			}
		case *ast.CompositeLit:
			if zerolog == "" || !isPkgSelector(n.Type, zerolog, typeConfig) {
				return true
			}
			fields := configFields(n)
			i, ok := fields["SkipURIs"]
			if !ok {
				return true
			}
			if _, hasNext := fields["Next"]; hasNext {
				src.noteAbove(n.Elts[i], contribZerologNote)
				return true
			}
			if slicesName == "" {
				slicesName, needSlices = "slices", true
			}
			needFiber = true
			paths := src.text(fieldValue(n, i))
			c := unusedName(paths, "c", "ctx", "fc")
			src.replace(n.Elts[i], fmt.Sprintf("Next: func(%[1]s %[2]s.Ctx) bool { return %[3]s.Contains(%[4]s, %[1]s.Path()) }",
				c, fiber, slicesName, paths))
		}
		return true
	})

	out := src.apply()
	if needSlices && out != content {
		out = addImport(out, "slices")
	}
	if needFiber && addFiber && out != content {
		out = addImport(out, fiberV3Path)
	}
	return out
}

// isI18nTranslator reports whether the call of New of the i18n of contrib makes a translator of
// v3: the value of a variable that the file declares of the type of the translator, as the
// migration does, or whose Localize or MustLocalize the file calls.
func isI18nTranslator(src *sourceEdits, parents map[ast.Node]ast.Node, newCall *ast.CallExpr, i18n string) bool {
	var name string
	switch p := parents[newCall].(type) {
	case *ast.AssignStmt:
		if len(p.Lhs) != 1 || len(p.Rhs) != 1 {
			return false
		}
		id, ok := p.Lhs[0].(*ast.Ident)
		if !ok {
			return false
		}
		name = id.Name
	case *ast.ValueSpec:
		if len(p.Names) != 1 || len(p.Values) != 1 {
			return false
		}
		name = p.Names[0].Name
	default:
		return false
	}
	translator := false
	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ValueSpec:
			star, ok := n.Type.(*ast.StarExpr)
			if ok && isPkgSelector(star.X, i18n, "I18n") && slices.ContainsFunc(n.Names, func(id *ast.Ident) bool { return id.Name == name }) {
				translator = true
			}
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && x.Name == name && (n.Sel.Name == "Localize" || n.Sel.Name == "MustLocalize") {
				translator = true
			}
		}
		return !translator
	})
	return translator
}

// useI18nTranslator puts the translator of the package in the place of the i18n middleware that
// the call of Use takes, whose statement is stmt: it gets the result of the call of New, and the
// declaration of a variable of the package above the declaration that holds the Use. The Use
// keeps its other handlers.
func useI18nTranslator(src *sourceEdits, newCall, use *ast.CallExpr, stmt ast.Node, i18n, translator string) {
	assign := translator + " = " + src.text(newCall)
	var handlers []string
	for _, arg := range use.Args {
		if arg == ast.Expr(newCall) {
			continue
		}
		if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			continue // a prefix, which the translator has no use for
		}
		handlers = append(handlers, src.text(arg))
	}
	if len(handlers) == 0 {
		src.replace(stmt, assign)
	} else {
		src.insertAt(stmt.Pos(), assign+"\n"+src.lineIndent(stmt))
		src.replace(use, src.text(use.Fun)+"("+strings.Join(handlers, ", ")+")")
	}

	for _, decl := range src.file.Decls {
		if decl.Pos() > stmt.Pos() || decl.End() < stmt.End() {
			continue
		}
		at := decl.Pos()
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Doc != nil {
				at = d.Doc.Pos()
			}
		case *ast.GenDecl:
			if d.Doc != nil {
				at = d.Doc.Pos()
			}
		}
		src.insertAt(at, fmt.Sprintf("// %s localizes messages, as the i18n middleware did in v2.\nvar %s *%s.I18n\n\n", translator, translator, i18n))
		return
	}
}

// dropI18nNext takes the Next out of the configs of the i18n of contrib, which the translator
// of v3 has no field for, with a note.
func dropI18nNext(content string) string {
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	i18n := src.importNameAs(contribI18nPath, "fiberi18n")
	if i18n == "" {
		return content
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isPkgSelector(lit.Type, i18n, typeConfig) {
			return true
		}
		if i, ok := configFields(lit)["Next"]; ok {
			src.editElements(lit, func(j int) elementEdit {
				if j == i {
					return elementEdit{drop: true, note: contribI18nNextNote}
				}
				return elementEdit{}
			})
		}
		return true
	})
	return src.apply()
}

// migrateSentryExtra moves a call of the extras of a scope of sentry-go, which sentry-go no
// longer has, to the contexts of the scope: an extra is a context of its own, whose value is
// its "value".
func migrateSentryExtra(src *sourceEdits, call *ast.CallExpr, sentry string, parents map[ast.Node]ast.Node, note func(ast.Node, string)) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	scope := src.text(sel.X)
	switch {
	case sel.Sel.Name == "SetExtra" && len(call.Args) == 2:
		note(call, contribSentryNote)
		src.replace(call, fmt.Sprintf(`%s.SetContext(%s, %s.Context{"value": %s})`, scope, src.text(call.Args[0]), sentry, src.text(call.Args[1])))
	case sel.Sel.Name == "SetExtras" && len(call.Args) == 1:
		stmt, ok := parents[call].(*ast.ExprStmt)
		if !ok {
			note(call, contribSentryNote)
			return
		}
		text := src.text(stmt) + " " + sentry
		k, v := unusedName(text, "k", "key", "name"), unusedName(text, "v", "value", "val")
		src.noteAbove(stmt, contribSentryNote)
		indent := src.lineIndent(stmt)
		src.replace(stmt, fmt.Sprintf("for %[1]s, %[2]s := range %[3]s {\n%[4]s\t%[5]s.SetContext(%[1]s, %[6]s.Context{\"value\": %[2]s})\n%[4]s}",
			k, v, src.text(call.Args[0]), indent, scope, sentry))
	case sel.Sel.Name == "RemoveExtra" && len(call.Args) == 1:
		src.replace(sel.Sel, "RemoveContext")
	}
}
