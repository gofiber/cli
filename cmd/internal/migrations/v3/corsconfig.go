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

// corsListFields are the fields of the CORS config that v2 took as a string of comma-separated
// values and v3 takes as a slice.
var corsListFields = []string{"AllowOrigins", "AllowMethods", "AllowHeaders", "ExposeHeaders"}

var (
	corsPath    = middlewarePath("cors")
	unicodePath = regexp.MustCompile(`^unicode$`)
)

// MigrateCORSConfig turns the lists of the CORS config, which v2 took as one string, into the
// slices of v3, in a literal of the config and in an assignment to a field of one. v2 split
// the string at its commas and dropped the spaces, and an empty string was the default:
//
//   - a literal is split now, and an empty one is nil, which v3 takes for the default; a list
//     of one empty entry would allow no header;
//   - strings.Join(list, sep) is the list, and a constant of Fiber is a list of it;
//   - another value is split when the app runs, by strings.FieldsFunc, which gives no entry
//     for an empty string.
func MigrateCORSConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateCORSContent)
	if err != nil {
		return fmt.Errorf("failed to migrate CORS configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating CORS middleware configs")
	return nil
}

func migrateCORSContent(content string) string {
	if !strings.Contains(content, "cors") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	cors := src.importName(corsPath)
	if cors == "" {
		return content
	}
	l := &corsLists{
		src:     src,
		fiber:   src.importName(renameFiberPath),
		strings: src.importName(renameStringsPath),
		unicode: src.importName(unicodePath),
	}

	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			if !isPkgSelector(n.Type, cors, typeConfig) {
				return true
			}
			for _, e := range n.Elts {
				kv, ok := e.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if key, ok := kv.Key.(*ast.Ident); ok && slices.Contains(corsListFields, key.Name) {
					l.convert(kv.Value)
				}
			}
		case *ast.AssignStmt:
			if n.Tok != token.ASSIGN || len(n.Lhs) != len(n.Rhs) {
				return true
			}
			for i, lhs := range n.Lhs {
				sel, ok := lhs.(*ast.SelectorExpr)
				if ok && slices.Contains(corsListFields, sel.Sel.Name) && isPkgConfig(sel.X, cors) {
					l.convert(n.Rhs[i])
				}
			}
		}
		return true
	})

	out := src.apply()
	if l.needStrings {
		out = addImport(out, pkgStrings)
	}
	if l.needUnicode {
		out = addImport(out, "unicode")
	}
	return out
}

// corsLists turns the values of the lists of a file into slices.
type corsLists struct {
	src                      *sourceEdits
	fiber, strings, unicode  string
	needStrings, needUnicode bool
}

// convert replaces the string v by the slice of v3 that holds the same list.
func (l *corsLists) convert(v ast.Expr) {
	if l.isSlice(v, 0) {
		return
	}
	switch e := v.(type) {
	case *ast.CompositeLit:
		return // a slice already
	case *ast.Ident:
		if e.Name == identNil {
			return
		}
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return
		}
		s, err := strconv.Unquote(e.Value)
		if err != nil {
			return
		}
		var items []string
		for item := range strings.SplitSeq(s, ",") {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, strconv.Quote(item))
			}
		}
		if len(items) == 0 {
			l.src.replace(v, identNil)
			return
		}
		l.src.replace(v, "[]string{"+strings.Join(items, ", ")+"}")
		return
	case *ast.CallExpr:
		// the list that strings.Join joined
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Join" && len(e.Args) == 2 && l.isPkg(sel.X, l.strings) {
			if list, ok := e.Args[0].(*ast.CompositeLit); ok {
				l.src.replace(v, l.src.text(list))
				return
			}
		}
	case *ast.SelectorExpr:
		// a constant of Fiber, such as fiber.HeaderAuthorization
		if l.isPkg(e.X, l.fiber) {
			l.src.replace(v, "[]string{"+l.src.text(v)+"}")
			return
		}
	}

	stringsName, unicodeName := l.strings, l.unicode
	if stringsName == "" {
		stringsName, l.needStrings = pkgStrings, true
	}
	if unicodeName == "" {
		unicodeName, l.needUnicode = "unicode", true
	}
	l.src.replace(v, fmt.Sprintf("%s.FieldsFunc(%s, func(r rune) bool { return r == ',' || %s.IsSpace(r) })",
		stringsName, l.src.text(v), unicodeName))
}

// isPkg reports whether e names the package the file knows as name.
func (*corsLists) isPkg(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && name != "" && id.Name == name && id.Obj == nil
}

// isSlice reports whether e is a slice already, as far as the file tells: a slice literal, a
// call of strings that returns one, or a variable or parameter the file declares as one.
func (l *corsLists) isSlice(e ast.Expr, depth int) bool {
	if depth > 8 {
		return false
	}
	switch e := e.(type) {
	case *ast.CompositeLit:
		_, ok := e.Type.(*ast.ArrayType)
		return ok
	case *ast.CallExpr:
		sel, ok := e.Fun.(*ast.SelectorExpr)
		return ok && l.isPkg(sel.X, l.strings) &&
			slices.Contains([]string{"Split", "SplitN", "SplitAfter", "Fields", "FieldsFunc"}, sel.Sel.Name)
	case *ast.Ident:
		if e.Obj == nil {
			return false
		}
		switch d := e.Obj.Decl.(type) {
		case *ast.Field:
			_, ok := d.Type.(*ast.ArrayType)
			return ok
		case *ast.ValueSpec:
			if d.Type != nil {
				_, ok := d.Type.(*ast.ArrayType)
				return ok
			}
			for i, n := range d.Names {
				if n.Name == e.Name && i < len(d.Values) {
					return l.isSlice(d.Values[i], depth+1)
				}
			}
		case *ast.AssignStmt:
			if len(d.Lhs) != len(d.Rhs) {
				return false
			}
			for i, lhs := range d.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && id.Name == e.Name {
					return l.isSlice(d.Rhs[i], depth+1)
				}
			}
		}
	}
	return false
}
