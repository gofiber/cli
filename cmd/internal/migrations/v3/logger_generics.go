package v3

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

func MigrateLoggerGenerics(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	fiberImport := regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+/log$`)
	reLoggerType := regexp.MustCompile(`(?m)^func\s+(?:\(\w+\s+\*?\w+\)\s+)?Logger\(\)\s*(\*?\w+(?:\.\w+)*)\s*{`)

	members, err := loggerMembers(cwd)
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
			aliases = append(aliases, regexp.QuoteMeta(alias))
		}

		if len(aliases) == 0 {
			return content
		}

		aliasPattern := strings.Join(aliases, "|")
		reAllLogger := regexp.MustCompile(fmt.Sprintf("(%s)\\.AllLogger([^\\w\\[]|$)", aliasPattern))
		reConfigurableLogger := regexp.MustCompile(fmt.Sprintf("(%s)\\.ConfigurableLogger([^\\w\\[]|$)", aliasPattern))
		// v3 has no ControlLogger: SetLevel and SetOutput are in its ConfigurableLogger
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
			{reControlLogger, "%s.ConfigurableLogger[%s]%s", 3},
			{reDefaultLogger, "%s.DefaultLogger[%s]()", 2},
			{reSetLogger, "%s.SetLogger[%s](", 2},
			{reLoggerToWriter, "%s.LoggerToWriter[%s](", 2},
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
			return members[packageKey(filepath.Dir(rel), pkg)][typ]
		}
		return wrapLoggers(migrateCustomLoggers(content, membersOf), membersOf)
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

// wrapLoggers puts a logger of the app whose field Logger rules out the method Logger in its
// adapter where it is an AllLogger: the value of a variable of the type AllLogger, or the
// argument of SetLogger.
func wrapLoggers(content string, members func(pkg, typ string) typeMembers) string {
	if !strings.Contains(content, "AllLogger") && !strings.Contains(content, "SetLogger") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	logName := src.importName(fiberLogPath)
	if logName == "" {
		return content
	}
	pkg := src.file.Name.Name
	wrap := func(e ast.Expr) {
		lit := e
		if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
			lit = u.X
		}
		cl, ok := lit.(*ast.CompositeLit)
		if !ok {
			return
		}
		typ, ok := cl.Type.(*ast.Ident)
		if !ok {
			return
		}
		if m := members(pkg, typ.Name); !m.field || !m.logger || m.getter {
			return
		}
		src.replace(e, loggerAdapter(typ.Name)+"{&"+src.text(cl)+"}")
	}
	isLogType := func(e ast.Expr, name string) bool {
		if idx, ok := e.(*ast.IndexExpr); ok {
			e = idx.X
		}
		return isPkgSelector(e, logName, name)
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ValueSpec:
			if n.Type != nil && isLogType(n.Type, "AllLogger") {
				for _, v := range n.Values {
					wrap(v)
				}
			}
		case *ast.CallExpr:
			if isLogType(n.Fun, "SetLogger") && len(n.Args) == 1 {
				wrap(n.Args[0])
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

// typeMembers tells which members named Logger a type of the app has.
type typeMembers struct {
	field  bool // a field named Logger, embedded or not
	method bool // a method named Logger
	getter bool // the method takes nothing and returns one value, as the Logger() T of v3
	// logger is set for a logger of the app: a type with a method WithContext that returns a
	// CommonLogger
	logger bool
}

// packageKey names a package of the app: its directory, relative to cwd, and its name, as a
// test package can share the directory.
func packageKey(dir, name string) string {
	return dir + "\x00" + name
}

// loggerMembers returns, by packageKey, the types of the app that have a member named Logger.
func loggerMembers(cwd string) (map[string]map[string]typeMembers, error) {
	members := map[string]map[string]typeMembers{}
	set := func(pkg, typ string, update func(*typeMembers)) {
		if members[pkg] == nil {
			members[pkg] = map[string]typeMembers{}
		}
		m := members[pkg][typ]
		update(&m)
		members[pkg][typ] = m
	}
	if _, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		if !strings.Contains(content, "Logger") && !strings.Contains(content, "WithContext") {
			return content
		}
		file, err := parser.ParseFile(token.NewFileSet(), "", content, parser.SkipObjectResolution)
		if err != nil {
			return content
		}
		pkg := packageKey(filepath.Dir(rel), file.Name.Name)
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
				if d.Recv == nil || len(d.Recv.List) != 1 {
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
					if d.Type.Results.NumFields() == 1 {
						if sel, ok := d.Type.Results.List[0].Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "CommonLogger" {
							set(pkg, baseTypeName(d.Recv.List[0].Type), func(m *typeMembers) { m.logger = true })
						}
					}
				}
			}
		}
		return content
	}); err != nil {
		return nil, fmt.Errorf("failed to find the members named Logger: %w", err)
	}
	return members, nil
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
