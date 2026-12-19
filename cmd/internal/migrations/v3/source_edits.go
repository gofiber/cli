package v3

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The names of the functions of Fiber that more than one migration looks for.
const (
	funcNew        = "New"
	funcGet        = "Get"
	funcDelete     = "Delete"
	methodSendFile = "SendFile"
)

// defaultFiberName is the name new code gives Fiber in a file that does not import it.
const defaultFiberName = "fiber"

// typeConfig is the name of the config type of Fiber and of its middlewares.
const typeConfig = "Config"

// The predeclared identifiers that migrations compare values with.
const (
	identTrue  = "true"
	identFalse = "false"
	identNil   = "nil"
)

// The names of the packages that migrations add imports of.
const (
	pkgStrings = "strings"
	pkgTLS     = "tls"
	pkgClient  = "client"
)

// textEdit replaces content[start:end] with text.
type textEdit struct {
	text       string
	start, end int
}

// sourceEdits is a parsed Go file and the edits a migration makes to it. The edits are
// applied to the text of the file, so that everything a migration does not touch stays as
// its author wrote it.
type sourceEdits struct {
	content string
	fset    *token.FileSet
	file    *ast.File
	edits   []textEdit
}

// parseForEdits parses content. It reports false when the content does not parse, and the
// migration leaves the file alone.
func parseForEdits(content string) (*sourceEdits, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", content, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	return &sourceEdits{content: content, fset: fset, file: file}, true
}

// parseForEditsResolved is parseForEdits with the identifiers of the file resolved to their
// declarations, for a migration that has to tell what a name stands for.
func parseForEditsResolved(content string) (*sourceEdits, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", content, parser.ParseComments)
	if err != nil {
		return nil, false
	}
	return &sourceEdits{content: content, fset: fset, file: file}, true
}

// isFiberConfig reports whether e is a fiber.Config, as far as the file tells: a literal of
// it, the Config of an app, or a variable or parameter the file declares as one. It needs
// a file parsed with parseForEditsResolved.
func isFiberConfig(e ast.Expr, fiber string) bool {
	return isFiberConfigDepth(e, fiber, 0)
}

func isFiberConfigDepth(e ast.Expr, fiber string, depth int) bool {
	if depth > 8 {
		return false
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return isFiberConfigDepth(e.X, fiber, depth+1)
	case *ast.StarExpr:
		return isFiberConfigDepth(e.X, fiber, depth+1)
	case *ast.UnaryExpr:
		return e.Op == token.AND && isFiberConfigDepth(e.X, fiber, depth+1)
	case *ast.CompositeLit:
		return isPkgSelector(e.Type, fiber, "Config")
	case *ast.CallExpr:
		// app.Config()
		sel, ok := e.Fun.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == typeConfig && len(e.Args) == 0
	case *ast.Ident:
		if e.Obj == nil {
			return false
		}
		switch d := e.Obj.Decl.(type) {
		case *ast.Field:
			return isFiberConfigType(d.Type, fiber)
		case *ast.ValueSpec:
			if d.Type != nil {
				return isFiberConfigType(d.Type, fiber)
			}
			for i, n := range d.Names {
				if n.Name == e.Name && i < len(d.Values) {
					return isFiberConfigDepth(d.Values[i], fiber, depth+1)
				}
			}
		case *ast.AssignStmt:
			if len(d.Lhs) != len(d.Rhs) {
				return false
			}
			for i, l := range d.Lhs {
				if id, ok := l.(*ast.Ident); ok && id.Name == e.Name {
					return isFiberConfigDepth(d.Rhs[i], fiber, depth+1)
				}
			}
		}
	}
	return false
}

// isPkgConfig reports whether e is the Config of the package the file knows as pkg, as far
// as the file tells: a literal of it, its ConfigDefault, or a variable or parameter the file
// declares as one. It needs a file parsed with parseForEditsResolved.
func isPkgConfig(e ast.Expr, pkg string) bool {
	return isPkgConfigDepth(e, pkg, 0)
}

func isPkgConfigDepth(e ast.Expr, pkg string, depth int) bool {
	if depth > 8 {
		return false
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return isPkgConfigDepth(e.X, pkg, depth+1)
	case *ast.StarExpr:
		return isPkgConfigDepth(e.X, pkg, depth+1)
	case *ast.UnaryExpr:
		return e.Op == token.AND && isPkgConfigDepth(e.X, pkg, depth+1)
	case *ast.CompositeLit:
		return isPkgSelector(e.Type, pkg, typeConfig)
	case *ast.SelectorExpr:
		return isPkgSelector(e, pkg, "ConfigDefault")
	case *ast.Ident:
		if e.Obj == nil {
			return false
		}
		switch d := e.Obj.Decl.(type) {
		case *ast.Field:
			return isFiberConfigType(d.Type, pkg)
		case *ast.ValueSpec:
			if d.Type != nil {
				return isFiberConfigType(d.Type, pkg)
			}
			for i, n := range d.Names {
				if n.Name == e.Name && i < len(d.Values) {
					return isPkgConfigDepth(d.Values[i], pkg, depth+1)
				}
			}
		case *ast.AssignStmt:
			if len(d.Lhs) != len(d.Rhs) {
				return false
			}
			for i, l := range d.Lhs {
				if id, ok := l.(*ast.Ident); ok && id.Name == e.Name {
					return isPkgConfigDepth(d.Rhs[i], pkg, depth+1)
				}
			}
		}
	}
	return false
}

func isFiberConfigType(t ast.Expr, fiber string) bool {
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	return isPkgSelector(t, fiber, "Config")
}

func (s *sourceEdits) offset(pos token.Pos) int {
	return s.fset.Position(pos).Offset
}

// text returns the source text of the node.
func (s *sourceEdits) text(n ast.Node) string {
	return s.content[s.offset(n.Pos()):s.offset(n.End())]
}

// replace replaces the text of the node.
func (s *sourceEdits) replace(n ast.Node, text string) {
	s.edits = append(s.edits, textEdit{start: s.offset(n.Pos()), end: s.offset(n.End()), text: text})
}

// insertAfter inserts text right behind the node.
func (s *sourceEdits) insertAfter(n ast.Node, text string) {
	s.insertAt(n.End(), text)
}

// insertAt inserts text at the position.
func (s *sourceEdits) insertAt(pos token.Pos, text string) {
	at := s.offset(pos)
	s.edits = append(s.edits, textEdit{start: at, end: at, text: text})
}

// apply returns the content with the edits made. Of edits that overlap, the one that starts
// first is made. An insertion at the offset where a replacement starts is made too, in
// front of it.
func (s *sourceEdits) apply() string {
	edits := slices.Clone(s.edits)
	slices.SortStableFunc(edits, func(a, b textEdit) int {
		if a.start != b.start {
			return a.start - b.start
		}
		if (a.start == a.end) != (b.start == b.end) {
			if a.start == a.end {
				return -1
			}
			return 1
		}
		return b.end - a.end
	})

	parts := make([]string, 0, 2*len(edits)+1)
	last := 0
	for _, e := range edits {
		if e.start < last {
			continue
		}
		parts = append(parts, s.content[last:e.start], e.text)
		last = e.end
	}
	parts = append(parts, s.content[last:])
	return strings.Join(parts, "")
}

// fiberName returns the name the file gives Fiber. For a file that does not import Fiber it
// returns defaultFiberName and true: new code that names Fiber needs the import added.
func (s *sourceEdits) fiberName() (string, bool) {
	if name := s.importName(renameFiberPath); name != "" {
		return name, false
	}
	return defaultFiberName, true
}

// noteAbove puts note on a line of its own above the line n starts on, with the indentation
// of that line, unless one of the comment lines right above holds it already.
func (s *sourceEdits) noteAbove(n ast.Node, note string) {
	at := s.offset(n.Pos())
	lineStart := strings.LastIndexByte(s.content[:at], '\n') + 1
	indentEnd := lineStart
	for indentEnd < len(s.content) && (s.content[indentEnd] == ' ' || s.content[indentEnd] == '\t') {
		indentEnd++
	}
	// The comment lines right above hold the notes put there before.
	for end := lineStart; end > 0; {
		prevStart := strings.LastIndexByte(s.content[:end-1], '\n') + 1
		line := strings.TrimSpace(s.content[prevStart : end-1])
		if line == note {
			return
		}
		if !strings.HasPrefix(line, "//") {
			break
		}
		end = prevStart
	}
	s.insertAt(s.file.FileStart+token.Pos(lineStart), s.content[lineStart:indentEnd]+note+"\n")
}

// importName returns the name the file gives the package whose import path matches re, or
// "" when the file does not import it (or only for its side effects).
func (s *sourceEdits) importName(re *regexp.Regexp) string {
	for _, spec := range s.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !re.MatchString(path) {
			continue
		}
		if spec.Name != nil {
			if spec.Name.Name == "_" || spec.Name.Name == "." {
				continue
			}
			return spec.Name.Name
		}
		return packageNameOf(path)
	}
	return ""
}

// packageNameOf returns the name a package of Fiber has, which is the last element of its
// import path before a major version.
func packageNameOf(path string) string {
	parts := strings.Split(path, "/")
	last := parts[len(parts)-1]
	if len(parts) > 1 && len(last) > 1 && last[0] == 'v' && strings.Trim(last[1:], "0123456789") == "" {
		last = parts[len(parts)-2]
	}
	return last
}

// middlewarePath matches the import path of a middleware of Fiber, at any major version.
func middlewarePath(name string) *regexp.Regexp {
	return regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+/middleware/` + regexp.QuoteMeta(name) + `$`)
}

// ownsLine reports whether e stands on lines of its own: nothing but white space before it
// on its first line, and nothing but a comma and a line comment behind it on its last. It
// returns the start of its first line and the end of its last, after the newline.
func (s *sourceEdits) ownsLine(e ast.Node) (start, end int, ok bool) {
	c := s.content
	start = s.offset(e.Pos())
	for start > 0 && (c[start-1] == ' ' || c[start-1] == '\t') {
		start--
	}
	if start > 0 && c[start-1] != '\n' {
		return 0, 0, false
	}
	end = s.offset(e.End())
	for end < len(c) && (c[end] == ' ' || c[end] == '\t') {
		end++
	}
	if end < len(c) && c[end] == ',' {
		end++
	}
	for end < len(c) && (c[end] == ' ' || c[end] == '\t') {
		end++
	}
	if strings.HasPrefix(c[end:], "//") {
		for end < len(c) && c[end] != '\n' {
			end++
		}
	}
	if end >= len(c) || c[end] != '\n' {
		return 0, 0, false
	}
	return start, end + 1, true
}

// elementEdit says what becomes of an element of a composite literal: it goes when drop is
// true, with note in its place when note is not "", and it stays otherwise, with text in
// its place when text is not "".
type elementEdit struct {
	text, note string
	drop       bool
}

// dropElements removes the elements of lit for which drop reports true, with the comma
// and a line comment behind them. A non-empty note takes the place of its element: on the
// element's line in a literal whose elements stand on lines of their own, above the line
// of the literal otherwise. A literal left with neither elements nor notes is written as
// {}, and one written on a single line has its kept elements joined anew.
func (s *sourceEdits) dropElements(lit *ast.CompositeLit, drop func(i int) (bool, string)) {
	s.editElements(lit, func(i int) elementEdit {
		ok, note := drop(i)
		return elementEdit{drop: ok, note: note}
	})
}

// editElements changes the elements of lit as edit says: the elements that go are removed
// as dropElements removes them, and an element that stays with a new text gets it in
// place of its own.
func (s *sourceEdits) editElements(lit *ast.CompositeLit, edit func(i int) elementEdit) {
	type dropped struct {
		note       string
		start, end int
		ownLine    bool
	}
	type swap struct {
		e    ast.Expr
		text string
	}
	var gone []dropped
	var kept []string
	var swaps []swap
	ownLines, notes := true, false
	for i, e := range lit.Elts {
		ed := edit(i)
		if !ed.drop {
			text := s.text(e)
			if ed.text != "" {
				text = ed.text
				swaps = append(swaps, swap{e: e, text: ed.text})
			}
			kept = append(kept, text)
			continue
		}
		start, end, own := s.ownsLine(e)
		ownLines = ownLines && own
		notes = notes || ed.note != ""
		gone = append(gone, dropped{note: ed.note, start: start, end: end, ownLine: own})
	}
	if len(gone) == 0 || (ownLines && (len(kept) > 0 || notes)) {
		for _, sw := range swaps {
			s.replace(sw.e, sw.text)
		}
	}
	if len(gone) == 0 {
		return
	}
	switch {
	case ownLines && (len(kept) > 0 || notes):
		for _, g := range gone {
			text := ""
			if g.note != "" {
				indentEnd := g.start
				for indentEnd < len(s.content) && (s.content[indentEnd] == ' ' || s.content[indentEnd] == '\t') {
					indentEnd++
				}
				text = s.content[g.start:indentEnd] + g.note + "\n"
			}
			s.edits = append(s.edits, textEdit{start: g.start, end: g.end, text: text})
		}
	default:
		for _, g := range gone {
			if g.note != "" {
				s.noteAbove(lit, g.note)
			}
		}
		s.edits = append(s.edits, textEdit{
			start: s.offset(lit.Lbrace) + 1,
			end:   s.offset(lit.Rbrace),
			text:  strings.Join(kept, ", "),
		})
	}
}

// parents maps each node of the file to the node that holds it.
func (s *sourceEdits) parents() map[ast.Node]ast.Node {
	parents := map[ast.Node]ast.Node{}
	var stack []ast.Node
	ast.Inspect(s.file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if len(stack) > 0 {
			parents[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		return true
	})
	return parents
}

// lineIndent returns the white space that the line n starts on begins with.
func (s *sourceEdits) lineIndent(n ast.Node) string {
	at := s.offset(n.Pos())
	start := strings.LastIndexByte(s.content[:at], '\n') + 1
	end := start
	for end < at && (s.content[end] == ' ' || s.content[end] == '\t') {
		end++
	}
	return s.content[start:end]
}

// configFields returns the index in lit of each field that its elements set.
func configFields(lit *ast.CompositeLit) map[string]int {
	fields := map[string]int{}
	for i, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); ok {
			fields[key.Name] = i
		}
	}
	return fields
}

// fieldValue returns the value the element at i of lit sets.
func fieldValue(lit *ast.CompositeLit, i int) ast.Expr {
	return lit.Elts[i].(*ast.KeyValueExpr).Value //nolint:errcheck,forcetypeassert // configFields found it
}

// lineEnd returns the offset just past the end of the line that offset i is on, its newline
// included.
func lineEnd(s string, i int) int {
	if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
		return i + j + 1
	}
	return len(s)
}

// noteTarget returns the statement of a block, or the declaration of the file, that holds n.
func noteTarget(parents map[ast.Node]ast.Node, n ast.Node) ast.Node {
	for p := n; p != nil; p = parents[p] {
		switch parents[p].(type) {
		case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause:
			if _, ok := p.(ast.Stmt); ok {
				return p
			}
		case *ast.File:
			return p
		}
	}
	return nil
}

// fieldTypes returns the type of each of the parameters or the results of list.
func fieldTypes(list *ast.FieldList) []ast.Expr {
	if list == nil {
		return nil
	}
	var typs []ast.Expr
	for _, f := range list.List {
		for range max(1, len(f.Names)) {
			typs = append(typs, f.Type)
		}
	}
	return typs
}
