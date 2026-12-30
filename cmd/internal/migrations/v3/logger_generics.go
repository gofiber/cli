package v3

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"
	"golang.org/x/mod/modfile"

	"github.com/gofiber/cli/cmd/internal"
)

const embeddedControlLoggerNote = "// TODO: v3 has no ControlLogger: embed a type of your own with SetLevel(%s.Level) and SetOutput(io.Writer)"

// embeddedControlLoggers returns the types of the struct fields that embed the ControlLogger of
// one of the imports names.
func embeddedControlLoggers(src *sourceEdits, names map[string]bool) []*ast.SelectorExpr {
	var fields []*ast.SelectorExpr
	ast.Inspect(src.file, func(n ast.Node) bool {
		st, ok := n.(*ast.StructType)
		if !ok {
			return true
		}
		for _, f := range st.Fields.List {
			if sel, ok := f.Type.(*ast.SelectorExpr); ok && len(f.Names) == 0 {
				if id, ok := sel.X.(*ast.Ident); ok && names[id.Name] && sel.Sel.Name == "ControlLogger" {
					fields = append(fields, sel)
				}
			}
		}
		return true
	})
	return fields
}

func MigrateLoggerGenerics(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	fiberImport := regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+/log$`)
	reLoggerType := regexp.MustCompile(`(?m)^func\s+(?:\(\w+\s+\*?\w+\)\s+)?Logger\(\)\s*(\*?\w+(?:\.\w+)*)\s*{`)

	idx, err := loggerMembers(cwd)
	if err != nil {
		return err
	}
	changed, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "", content, parser.ImportsOnly)
		if err != nil {
			return content
		}

		aliases := make([]string, 0, len(file.Imports))
		names := map[string]bool{}
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			if !fiberImport.MatchString(path) {
				continue
			}
			alias := "log"
			if imp.Name != nil {
				alias = imp.Name.Name
			} else if idx := strings.LastIndex(path, "/"); idx != -1 {
				alias = path[idx+1:]
			}
			pattern := regexp.QuoteMeta(alias)
			// The name starts a word, so that catalog.AllLogger stays. \b knows only ASCII words.
			if alias[0] < utf8.RuneSelf {
				pattern = `\b` + pattern
			}
			aliases = append(aliases, pattern)
			names[alias] = true
		}

		if len(aliases) == 0 {
			return content
		}

		aliasPattern := strings.Join(aliases, "|")
		reAllLogger := regexp.MustCompile(fmt.Sprintf("(%s)\\.AllLogger([^\\w\\[]|$)", aliasPattern))
		reConfigurableLogger := regexp.MustCompile(fmt.Sprintf("(%s)\\.ConfigurableLogger([^\\w\\[]|$)", aliasPattern))
		// v3 has no ControlLogger, and its ConfigurableLogger also asks for a method Logger:
		// a ControlLogger is the interface of its two methods.
		reControlLogger := regexp.MustCompile(fmt.Sprintf("(%s)\\.ControlLogger([^\\w\\[]|$)", aliasPattern))
		reDefaultLogger := regexp.MustCompile(fmt.Sprintf("(%s)\\.DefaultLogger\\(\\)", aliasPattern))
		reSetLogger := regexp.MustCompile(fmt.Sprintf("(%s)\\.SetLogger\\(", aliasPattern))
		reLoggerToWriter := regexp.MustCompile(fmt.Sprintf("(%s)\\.LoggerToWriter\\(", aliasPattern))

		loggerType := "any"
		if m := reLoggerType.FindStringSubmatch(content); len(m) == 2 {
			loggerType = m[1]
		}

		type replacement struct {
			re               *regexp.Regexp
			format           string
			expectedSubmatch int
		}

		replacements := []replacement{
			{reAllLogger, "%s.AllLogger[%s]%s", 3},
			{reConfigurableLogger, "%s.ConfigurableLogger[%s]%s", 3},
			{reDefaultLogger, "%s.DefaultLogger[%s]()", 2},
			{reSetLogger, "%s.SetLogger[%s](", 2},
			{reLoggerToWriter, "%s.LoggerToWriter[%s](", 2},
		}

		// An interface literal cannot be embedded in a struct: those stay, with a note.
		embedded := map[int]bool{}
		if src, ok := parseForEdits(content); ok {
			for _, sel := range embeddedControlLoggers(src, names) {
				embedded[src.offset(sel.Pos())] = true
			}
		}
		usedIO := false
		var b strings.Builder
		last := 0
		for _, m := range reControlLogger.FindAllStringSubmatchIndex(content, -1) {
			if embedded[m[0]] {
				continue
			}
			usedIO = true
			b.WriteString(content[last:m[0]])                                                                                   //nolint:errcheck // strings.Builder.WriteString never fails
			b.WriteString("interface{ SetLevel(" + content[m[2]:m[3]] + ".Level); SetOutput(io.Writer) }" + content[m[4]:m[5]]) //nolint:errcheck // strings.Builder.WriteString never fails
			last = m[1]
		}
		b.WriteString(content[last:]) //nolint:errcheck // strings.Builder.WriteString never fails
		content = b.String()
		if src, ok := parseForEdits(content); ok && len(embedded) > 0 {
			for _, sel := range embeddedControlLoggers(src, names) {
				src.noteAbove(sel, fmt.Sprintf(embeddedControlLoggerNote, src.text(sel.X)))
			}
			content = src.apply()
		}
		if usedIO && !strings.Contains(content, `"io"`) {
			content = addImport(content, "io")
		}

		for _, r := range replacements {
			content = r.re.ReplaceAllStringFunc(content, func(m string) string {
				sub := r.re.FindStringSubmatch(m)
				if len(sub) != r.expectedSubmatch {
					return m
				}

				args := []any{sub[1], loggerType}
				if len(sub) > 2 {
					args = append(args, sub[2])
				}

				return fmt.Sprintf(r.format, args...)
			})
		}
		membersOf := func(pkg, typ string) typeMembers {
			return idx.members[packageKey(filepath.Dir(rel), pkg)][typ]
		}
		return wrapLoggers(migrateCustomLoggers(content, membersOf), idx, filepath.Dir(rel))
	})
	if err != nil {
		return fmt.Errorf("failed to migrate logger generics: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating logger generics")
	return nil
}

// customLoggerNote is put above the WithContext of a logger of the app made for the AllLogger
// of v2, whose type cannot have the method Logger of the AllLogger of v3: %[1]s is the type and
// %[2]s the method to add once the member that takes its name is renamed.
const customLoggerNote = "// TODO: the AllLogger of v3 needs a method Logger(), which the %[3]s Logger of %[1]s rules out: rename the %[3]s, then add %[2]s"

var (
	fiberLogPath = regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+/log$`)
	contextPath  = regexp.MustCompile(`^context$`)
)

// migrateCustomLoggers moves a logger of the app made for the AllLogger of v2, a type with a
// method WithContext(ctx context.Context) that returns a CommonLogger of Fiber, to the AllLogger
// of v3: its WithContext takes an any, from which a body that uses the context gets it, and the
// type gets a method Logger that returns the logger itself. members tells which members named
// Logger a type of a package of the file has, in any of its files: a field of that name rules the
// method out, and the WithContext gets a note instead.
func migrateCustomLoggers(content string, members func(pkg, typ string) typeMembers) string {
	if !strings.Contains(content, "WithContext") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	logName, contextName := src.importName(fiberLogPath), src.importName(contextPath)
	if logName == "" || contextName == "" {
		return content
	}
	for _, decl := range src.file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 || fn.Name.Name != "WithContext" || fn.Body == nil || fn.Type.Results == nil {
			continue
		}
		params, results := fn.Type.Params.List, fn.Type.Results.List
		if len(params) != 1 || len(params[0].Names) > 1 || !isPkgSelector(params[0].Type, contextName, "Context") ||
			len(results) != 1 || !isPkgSelector(results[0].Type, logName, "CommonLogger") {
			continue
		}

		// WithContext takes an any
		param := params[0]
		if len(param.Names) == 1 && usesDecl(fn.Body, param.Names[0]) {
			name := param.Names[0].Name
			v := unusedName(src.text(fn), "v", "value", "arg")
			src.replace(param, v+" any")
			indent := src.lineIndent(fn)
			assertion := fmt.Sprintf("\n%s\t%s, _ := %s.(%s.Context)", indent, name, v, contextName)
			// a body that uses the parameter has a statement: on the line of the brace, it goes
			// on the next line, after the assertion
			if src.fset.Position(fn.Body.List[0].Pos()).Line == src.fset.Position(fn.Body.Lbrace).Line {
				assertion += "\n" + indent + "\t"
			}
			src.insertAt(fn.Body.Lbrace+1, assertion)
		} else {
			src.replace(param.Type, "any")
		}

		recv := fn.Recv.List[0]
		recvName := "l"
		if len(recv.Names) == 1 && recv.Names[0].Name != "_" {
			recvName = recv.Names[0].Name
		}
		method := fmt.Sprintf("func (%s %s) Logger() any { return %s }", recvName, src.text(recv.Type), recvName)
		typ := baseTypeName(recv.Type)
		m := members(src.file.Name.Name, typ)
		switch {
		case m.getter:
			// the method is there
		case m.field && typ != "" && !strings.ContainsAny(src.text(recv.Type), "[]"):
			// an adapter that embeds the logger has the method, and stands for it where it is an
			// AllLogger
			end := lineEnd(content, src.offset(fn.End()))
			text := fmt.Sprintf("\n// %[1]s is a %[2]s as an AllLogger of v3, whose method Logger the field Logger of %[2]s rules out.\n"+
				"type %[1]s struct{ *%[2]s }\n\n"+
				"// Logger returns the logger, for the AllLogger of v3.\n"+
				"func (l %[1]s) Logger() any { return l.%[2]s }\n", loggerAdapter(typ), typ)
			if !strings.HasSuffix(content[:end], "\n") {
				text = "\n" + text
			}
			src.edits = append(src.edits, textEdit{start: end, end: end, text: text})
		case m.field:
			src.noteAbove(fn, fmt.Sprintf(customLoggerNote, typ, method, "field"))
		case m.method:
			src.noteAbove(fn, fmt.Sprintf(customLoggerNote, typ, method, "method"))
		default:
			end := lineEnd(content, src.offset(fn.End()))
			text := "\n// Logger returns the logger, for the AllLogger of v3.\n" + method + "\n"
			if !strings.HasSuffix(content[:end], "\n") {
				text = "\n" + text
			}
			src.edits = append(src.edits, textEdit{start: end, end: end, text: text})
		}
	}
	return src.apply()
}

// loggerAdapter returns the name of the adapter of a logger of the app whose field Logger rules out
// the method Logger.
func loggerAdapter(typ string) string {
	return typ + "V3"
}

// loggerAdapterNote is put above a logger given to the AllLogger of v3 that the step cannot tell:
// %[1]s is a logger type of the app whose field Logger rules out the method Logger, %[2]s its
// adapter, and %[3]s the field of the adapter that holds the logger.
const loggerAdapterNote = "// TODO: if this logger is a *%[1]s, wrap it in %[2]s (%[2]s{%[3]s: logger}): its field Logger rules out the method Logger of the AllLogger of v3"

// loggerType is a named type as a file refers to it: qual is the name of its package, "" for the
// package of the file, and ptr is set for a pointer to it.
type loggerType struct {
	qual, name string
	ptr        bool
}

// typeRef returns the named type that e refers to, T, *T, pkg.T or *pkg.T, an instance of a
// generic type included.
func typeRef(e ast.Expr) (loggerType, bool) {
	var t loggerType
	if star, ok := e.(*ast.StarExpr); ok {
		t.ptr, e = true, star.X
	}
	switch x := e.(type) {
	case *ast.IndexExpr:
		e = x.X
	case *ast.IndexListExpr:
		e = x.X
	}
	switch x := e.(type) {
	case *ast.Ident:
		t.name = x.Name
		return t, true
	case *ast.SelectorExpr:
		pkg, ok := x.X.(*ast.Ident)
		t.qual, t.name = pkg.Name, x.Sel.Name
		return t, ok
	}
	return t, false
}

// wrapLoggers puts a logger of the app whose field Logger rules out the method Logger in its
// adapter where it is an AllLogger: the value of a variable of the type AllLogger, or the
// argument of SetLogger. A logger there that the step cannot tell, it leaves with a note that
// names the adapters it may need. dir is the directory of the file.
func wrapLoggers(content string, idx *loggerIndex, dir string) string {
	if !strings.Contains(content, "AllLogger") && !strings.Contains(content, "SetLogger") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	logName := src.importName(fiberLogPath)
	if logName == "" {
		return content
	}
	// the packages whose loggers may get here: the package of the file, by "", and those of
	// the module it imports, by the name it gives them
	pkgs := map[string]string{"": packageKey(dir, src.file.Name.Name)}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		key, name := idx.packageOf(path)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if key != "" && name != "_" && name != "." {
			pkgs[name] = key
		}
	}
	adapterOf := func(t loggerType) string {
		key, ok := pkgs[t.qual]
		if !ok || (t.qual != "" && !token.IsExported(t.name)) || !idx.members[key][t.name].needsAdapter() {
			return ""
		}
		if t.qual == "" {
			return loggerAdapter(t.name)
		}
		return t.qual + "." + loggerAdapter(t.name)
	}
	// the adapters that a logger here may need, for the note
	var notes []string
	for _, qual := range slices.Sorted(maps.Keys(pkgs)) {
		for _, typ := range slices.Sorted(maps.Keys(idx.members[pkgs[qual]])) {
			t := loggerType{qual: qual, name: typ}
			if adapter := adapterOf(t); adapter != "" {
				name := typ
				if qual != "" {
					name = qual + "." + typ
				}
				notes = append(notes, fmt.Sprintf(loggerAdapterNote, name, adapter, typ))
			}
		}
	}
	if len(notes) == 0 {
		return content
	}

	// result returns the type that a call of a function of the module returns.
	result := func(call *ast.CallExpr) (loggerType, bool) {
		var t loggerType
		var fn string
		switch f := call.Fun.(type) {
		case *ast.Ident:
			if f.Obj != nil {
				fd, ok := f.Obj.Decl.(*ast.FuncDecl)
				if !ok || fd.Recv != nil || fd.Type.Results.NumFields() != 1 {
					return t, false
				}
				return typeRef(fd.Type.Results.List[0].Type)
			}
			fn = f.Name
		case *ast.SelectorExpr:
			pkg, ok := f.X.(*ast.Ident)
			if !ok || pkg.Obj != nil {
				return t, false
			}
			t.qual, fn = pkg.Name, f.Sel.Name
		default:
			return t, false
		}
		res, ok := idx.results[pkgs[t.qual]][fn]
		if !ok {
			return t, false
		}
		t.ptr, t.name = strings.HasPrefix(res, "*"), strings.TrimPrefix(res, "*")
		return t, true
	}
	// declared returns the type of the variable id, as its declaration tells.
	declared := func(id *ast.Ident) (loggerType, bool) {
		if id.Obj == nil || id.Obj.Kind != ast.Var {
			return loggerType{}, false
		}
		var typ, value ast.Expr
		switch d := id.Obj.Decl.(type) {
		case *ast.Field:
			typ = d.Type
		case *ast.ValueSpec:
			typ = d.Type
			for i, name := range d.Names {
				if name.Obj == id.Obj && len(d.Values) == len(d.Names) {
					value = d.Values[i]
				}
			}
		case *ast.AssignStmt:
			for i, lhs := range d.Lhs {
				if name, ok := lhs.(*ast.Ident); ok && name.Obj == id.Obj && d.Tok == token.DEFINE && len(d.Lhs) == len(d.Rhs) {
					value = d.Rhs[i]
				}
			}
		}
		if typ != nil {
			return typeRef(typ)
		}
		switch v := value.(type) {
		case *ast.CompositeLit:
			return typeRef(v.Type)
		case *ast.UnaryExpr:
			if lit, ok := v.X.(*ast.CompositeLit); ok && v.Op == token.AND {
				t, ok := typeRef(lit.Type)
				t.ptr = true
				return t, ok
			}
		case *ast.CallExpr:
			return result(v)
		}
		return loggerType{}, false
	}
	// wrapped returns e in its adapter, and reports whether the step can tell what e is: ""
	// and true for a logger that needs no adapter.
	wrapped := func(e ast.Expr) (string, bool) {
		var t loggerType
		ok := false
		switch v := e.(type) {
		case *ast.CompositeLit:
			t, ok = typeRef(v.Type)
			if adapter := adapterOf(t); ok && adapter != "" {
				return adapter + "{" + t.name + ": &" + src.text(v) + "}", true
			}
			return "", true
		case *ast.UnaryExpr:
			switch x := v.X.(type) {
			case *ast.CompositeLit:
				t, ok = typeRef(x.Type)
			case *ast.Ident:
				t, ok = declared(x)
				ok = ok && !t.ptr
			}
			if !ok || v.Op != token.AND {
				return "", false
			}
			t.ptr = true
		case *ast.Ident:
			if isNilIdent(v) && v.Obj == nil {
				return "", true
			}
			t, ok = declared(v)
		case *ast.CallExpr:
			t, ok = result(v)
		}
		adapter := adapterOf(t)
		switch {
		case !ok:
			return "", false
		case adapter == "":
			return "", true
		case !t.ptr:
			// a value of the logger: its adapter takes a pointer
			if id, isIdent := e.(*ast.Ident); isIdent {
				return adapter + "{" + t.name + ": &" + id.Name + "}", true
			}
			return "", false
		}
		return adapter + "{" + t.name + ": " + src.text(e) + "}", true
	}
	parents := src.parents()
	sink := func(e ast.Expr) {
		text, known := wrapped(e)
		switch {
		case text != "":
			src.replace(e, text)
		case !known:
			for _, note := range notes {
				src.noteAbove(noteTarget(parents, e), note)
			}
		}
	}
	isLogType := func(e ast.Expr, name string) bool {
		if idx, ok := e.(*ast.IndexExpr); ok {
			e = idx.X
		}
		return isPkgSelector(e, logName, name)
	}
	isAllLogger := func(e ast.Expr) bool { return isLogType(e, "AllLogger") }
	// sinks puts each value in its adapter where the types its holders were declared with
	// are AllLogger: a parameter, a result, a variable or a field
	sinks := func(values, typs []ast.Expr) {
		if len(values) != len(typs) {
			return
		}
		for i, v := range values {
			if isAllLogger(typs[i]) {
				sink(v)
			}
		}
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ValueSpec:
			if n.Type != nil && isAllLogger(n.Type) {
				for _, v := range n.Values {
					sink(v)
				}
			}
		case *ast.CallExpr:
			if isLogType(n.Fun, "SetLogger") && len(n.Args) == 1 {
				sink(n.Args[0])
			}
			// a function of the file
			if fn, ok := n.Fun.(*ast.Ident); ok && fn.Obj != nil && n.Ellipsis == token.NoPos {
				if fd, ok := fn.Obj.Decl.(*ast.FuncDecl); ok {
					sinks(n.Args, fieldTypes(fd.Type.Params))
				}
			}
		case *ast.ReturnStmt:
			for p := parents[n]; p != nil; p = parents[p] {
				if fd, ok := p.(*ast.FuncDecl); ok {
					sinks(n.Results, fieldTypes(fd.Type.Results))
					break
				}
				if fl, ok := p.(*ast.FuncLit); ok {
					sinks(n.Results, fieldTypes(fl.Type.Results))
					break
				}
			}
		case *ast.AssignStmt:
			if n.Tok != token.ASSIGN || len(n.Lhs) != len(n.Rhs) {
				return true
			}
			for i, lhs := range n.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && id.Obj != nil && id.Obj.Kind == ast.Var {
					if vs, ok := id.Obj.Decl.(*ast.ValueSpec); ok && vs.Type != nil && isAllLogger(vs.Type) {
						sink(n.Rhs[i])
					}
				}
			}
		case *ast.CompositeLit:
			// a field of a struct type of the file
			id, ok := n.Type.(*ast.Ident)
			if !ok || id.Obj == nil {
				return true
			}
			spec, ok := id.Obj.Decl.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, elt := range n.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := kv.Key.(*ast.Ident)
				if !ok {
					continue
				}
				for _, f := range st.Fields.List {
					if isAllLogger(f.Type) && slices.ContainsFunc(f.Names, func(n *ast.Ident) bool { return n.Name == key.Name }) {
						sink(kv.Value)
					}
				}
			}
		}
		return true
	})
	return src.apply()
}

// usesDecl reports whether body refers to what the identifier decl declares. The key of a
// composite literal names a field as often as it refers to a variable, and counts for nothing.
func usesDecl(body ast.Node, decl *ast.Ident) bool {
	if decl.Obj == nil {
		return false
	}
	used := false
	refersTo := func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Obj == decl.Obj {
			used = true
		}
		return !used
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.KeyValueExpr:
			if _, ok := n.Key.(*ast.Ident); ok {
				ast.Inspect(n.Value, refersTo)
				return false
			}
		case *ast.SelectorExpr:
			ast.Inspect(n.X, refersTo)
			return false
		case *ast.Ident:
			refersTo(n)
		}
		return !used
	})
	return used
}

// needsAdapter reports whether a logger of the app gets an adapter for the AllLogger of v3: its
// field Logger rules out the method Logger.
func (m typeMembers) needsAdapter() bool {
	return m.field && m.logger && !m.getter
}

// typeMembers tells which members named Logger a type of the app has.
type typeMembers struct {
	field  bool // a field named Logger, embedded or not
	method bool // a method named Logger
	getter bool // the method takes nothing and returns one value, as the Logger() T of v3
	// logger is set for a logger of the app: a type, not a generic one, with a method
	// WithContext of a context, or of an any once migrated, that returns a CommonLogger of Fiber
	logger bool
}

// packageKey names a package of the app: its directory, relative to cwd, and its name, as a
// test package can share the directory.
func packageKey(dir, name string) string {
	return dir + "\x00" + name
}

// loggerIndex is what the loggers of the app need to know of the packages of the module.
type loggerIndex struct {
	// members are the types of the app that have a member named Logger, by packageKey
	members map[string]map[string]typeMembers
	// results are the types that the functions of the app return, "T" or "*T" of a type of their
	// package, by packageKey
	results map[string]map[string]string
	pkgs    modulePackages
}

// packageOf returns the packageKey of the package of the module that path imports, and its name.
func (x *loggerIndex) packageOf(path string) (string, string) {
	dir, name, ok := x.pkgs.packageOf(path)
	if !ok {
		return "", ""
	}
	return packageKey(dir, name), name
}

// modulePackages are the names that the packages of the module in a directory declare.
type modulePackages struct {
	names  map[string]string // by directory, but test packages
	module string            // the module path, "" without a go.mod
}

func newModulePackages(cwd string) modulePackages {
	m := modulePackages{names: map[string]string{}}
	if data, err := os.ReadFile(filepath.Join(cwd, "go.mod")); err == nil { // #nosec G304 -- the go.mod of the project
		m.module = modfile.ModulePath(data)
	}
	return m
}

// record notes the package name that the file at rel declares.
func (m modulePackages) record(rel, name string) {
	if !strings.HasSuffix(name, "_test") {
		m.names[filepath.Dir(rel)] = name
	}
}

// packageOf returns the directory of the package of the module that path imports, and its name.
func (m modulePackages) packageOf(path string) (dir, name string, ok bool) {
	switch {
	case m.module == "":
		return "", "", false
	case path == m.module:
		dir = "."
	case strings.HasPrefix(path, m.module+"/"):
		dir = filepath.FromSlash(strings.TrimPrefix(path, m.module+"/"))
	default:
		return "", "", false
	}
	name, ok = m.names[dir]
	return dir, name, ok
}

// loggerMembers returns the types of the app that have a member named Logger, and what the loggers
// of the app need to know of the packages of the module.
func loggerMembers(cwd string) (*loggerIndex, error) {
	idx := &loggerIndex{
		members: map[string]map[string]typeMembers{}, results: map[string]map[string]string{},
		pkgs: newModulePackages(cwd),
	}
	members := idx.members
	set := func(pkg, typ string, update func(*typeMembers)) {
		if members[pkg] == nil {
			members[pkg] = map[string]typeMembers{}
		}
		m := members[pkg][typ]
		update(&m)
		members[pkg][typ] = m
	}
	// The files that the filters of the migration leave out count too: a member of a type
	// may be declared in any file of its package.
	if err := internal.ReadGoFiles(cwd, func(rel, content string) {
		file, err := parser.ParseFile(token.NewFileSet(), "", content, parser.SkipObjectResolution)
		if err != nil {
			return
		}
		dir := filepath.Dir(rel)
		pkg := packageKey(dir, file.Name.Name)
		idx.pkgs.record(rel, file.Name.Name)
		importName := func(re *regexp.Regexp) string {
			src := &sourceEdits{file: file}
			return src.importName(re)
		}
		logName, contextName := importName(fiberLogPath), importName(contextPath)
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					for _, field := range st.Fields.List {
						if fieldNamed(field, "Logger") {
							set(pkg, ts.Name.Name, func(m *typeMembers) { m.field = true })
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil {
					// what a function of the package returns
					if d.Type.Results.NumFields() == 1 {
						if t, ok := typeRef(d.Type.Results.List[0].Type); ok && t.qual == "" {
							if idx.results[pkg] == nil {
								idx.results[pkg] = map[string]string{}
							}
							idx.results[pkg][d.Name.Name] = map[bool]string{true: "*", false: ""}[t.ptr] + t.name
						}
					}
					continue
				}
				if len(d.Recv.List) != 1 {
					continue
				}
				switch d.Name.Name {
				case "Logger":
					getter := d.Type.Params.NumFields() == 0 && d.Type.Results.NumFields() == 1
					set(pkg, baseTypeName(d.Recv.List[0].Type), func(m *typeMembers) {
						m.method = true
						m.getter = m.getter || getter
					})
				case "WithContext":
					// a generic logger gets no adapter
					recv := d.Recv.List[0].Type
					if star, ok := recv.(*ast.StarExpr); ok {
						recv = star.X
					}
					if id, ok := recv.(*ast.Ident); ok && isLoggerWithContext(d, logName, contextName) {
						set(pkg, id.Name, func(m *typeMembers) { m.logger = true })
					}
				}
			}
		}
	}); err != nil {
		return nil, fmt.Errorf("failed to find the members named Logger: %w", err)
	}
	return idx, nil
}

// isLoggerWithContext reports whether fn is the WithContext of a logger of the app: it takes a
// context, or an any once migrated, and returns a CommonLogger of Fiber.
func isLoggerWithContext(fn *ast.FuncDecl, logName, contextName string) bool {
	params, results := fn.Type.Params.List, fn.Type.Results
	if logName == "" || len(params) != 1 || len(params[0].Names) > 1 || results.NumFields() != 1 ||
		!isPkgSelector(results.List[0].Type, logName, "CommonLogger") {
		return false
	}
	switch t := params[0].Type.(type) {
	case *ast.Ident:
		return t.Name == "any"
	case *ast.InterfaceType:
		return t.Methods.NumFields() == 0
	}
	return contextName != "" && isPkgSelector(params[0].Type, contextName, "Context")
}

// fieldNamed reports whether field declares a field called name: an embedded type of that
// name, or a field of its own.
func fieldNamed(field *ast.Field, name string) bool {
	if len(field.Names) == 0 {
		return baseTypeName(field.Type) == name
	}
	return slices.ContainsFunc(field.Names, func(id *ast.Ident) bool { return id.Name == name })
}

// baseTypeName returns the name of the type that e refers to, a pointer, a qualified name or
// an instance of a generic type included: the name of an embedded field, or of the type of a
// receiver.
func baseTypeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return baseTypeName(t.X)
	case *ast.ParenExpr:
		return baseTypeName(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.IndexExpr:
		return baseTypeName(t.X)
	case *ast.IndexListExpr:
		return baseTypeName(t.X)
	default:
		return ""
	}
}
