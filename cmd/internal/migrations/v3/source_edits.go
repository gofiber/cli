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
	identTrue   = "true"
	identFalse  = "false"
	identNil    = "nil"
	identString = "string"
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
func isFiberConfig(src *sourceEdits, e ast.Expr, fiber string) bool {
	return isFiberConfigDepth(src, e, fiber, 0)
}

func isFiberConfigDepth(src *sourceEdits, e ast.Expr, fiber string, depth int) bool {
	if depth > 8 {
		return false
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return isFiberConfigDepth(src, e.X, fiber, depth+1)
	case *ast.StarExpr:
		return isFiberConfigDepth(src, e.X, fiber, depth+1)
	case *ast.UnaryExpr:
		return e.Op == token.AND && isFiberConfigDepth(src, e.X, fiber, depth+1)
	case *ast.CompositeLit:
		return isPkgSelector(e.Type, fiber, "Config")
	case *ast.CallExpr:
		// app.Config() of an app of Fiber, not the method Config of another type
		sel, ok := e.Fun.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == typeConfig && len(e.Args) == 0 && isFiberAppReceiver(src, sel.X, fiber, depth+1)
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
					return isFiberConfigDepth(src, d.Values[i], fiber, depth+1)
				}
			}
		case *ast.AssignStmt:
			if len(d.Lhs) != len(d.Rhs) {
				return false
			}
			for i, l := range d.Lhs {
				if id, ok := l.(*ast.Ident); ok && id.Name == e.Name {
					return isFiberConfigDepth(src, d.Rhs[i], fiber, depth+1)
				}
			}
		}
	}
	return false
}

// isFiberAppReceiver reports whether e is an app of Fiber, as far as the file tells: a call
// of fiber.New or of a function of the file that returns only a *fiber.App, the App of a
// Ctx, a variable or parameter the file declares as a *fiber.App or makes so, or a field
// the file declares as a *fiber.App. It needs a file parsed with parseForEditsResolved.
func isFiberAppReceiver(src *sourceEdits, e ast.Expr, fiber string, depth int) bool {
	if depth > 8 {
		return false
	}
	isAppType := func(t ast.Expr) bool {
		star, ok := t.(*ast.StarExpr)
		return ok && isPkgSelector(star.X, fiber, "App")
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return isFiberAppReceiver(src, x.X, fiber, depth+1)
	case *ast.CallExpr:
		if isPkgSelector(x.Fun, fiber, funcNew) {
			return true
		}
		// a function of the file whose only result is a *fiber.App
		if id, ok := x.Fun.(*ast.Ident); ok && id.Obj != nil && id.Obj.Kind == ast.Fun {
			fn, ok := id.Obj.Decl.(*ast.FuncDecl)
			if !ok {
				return false
			}
			results := fieldTypes(fn.Type.Results)
			return len(results) == 1 && isAppType(results[0])
		}
		// c.App() of a Ctx
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "App" || len(x.Args) != 0 {
			return false
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Obj == nil {
			return false
		}
		field, ok := id.Obj.Decl.(*ast.Field)
		if !ok {
			return false
		}
		t := field.Type
		if star, ok := t.(*ast.StarExpr); ok {
			t = star.X
		}
		return isPkgSelector(t, fiber, "Ctx")
	case *ast.Ident:
		if x.Obj == nil {
			return false
		}
		switch d := x.Obj.Decl.(type) {
		case *ast.Field:
			return isAppType(d.Type)
		case *ast.ValueSpec:
			if d.Type != nil {
				return isAppType(d.Type)
			}
			if len(d.Values) == len(d.Names) {
				for i, n := range d.Names {
					if n.Name == x.Name {
						return isFiberAppReceiver(src, d.Values[i], fiber, depth+1)
					}
				}
			}
		case *ast.AssignStmt:
			if len(d.Lhs) == len(d.Rhs) {
				for i, l := range d.Lhs {
					if id, ok := l.(*ast.Ident); ok && id.Name == x.Name {
						return isFiberAppReceiver(src, d.Rhs[i], fiber, depth+1)
					}
				}
			}
		}
	case *ast.SelectorExpr:
		return identHasFiberType(src.content, x.Sel.Name, "App")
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

// dropElements removes the elements of lit for which drop reports true: an element that
// stands on lines of its own with its lines, its comma and line comment included, another
// with the comma that parts it from the elements that stay. A non-empty note takes the
// place of its element: on the element's line for an element on lines of its own, above
// the line of the literal otherwise. A literal left with neither elements nor notes is
// written as {}; the elements that stay keep their text and their lines.
func (s *sourceEdits) dropElements(lit *ast.CompositeLit, drop func(i int) (bool, string)) {
	s.editElements(lit, func(i int) elementEdit {
		ok, note := drop(i)
		return elementEdit{drop: ok, note: note}
	})
}

// editElements changes the elements of lit as edit says: the elements that go are removed
// as dropElements removes them, and an element that stays with a new text gets it in
// place of its own. The text of the elements that stay is left as it is otherwise, so
// that the edits made inside them are kept.
func (s *sourceEdits) editElements(lit *ast.CompositeLit, edit func(i int) elementEdit) {
	eds := make([]elementEdit, len(lit.Elts))
	kept, notes := 0, false
	for i, e := range lit.Elts {
		eds[i] = edit(i)
		if eds[i].drop {
			notes = notes || eds[i].note != ""
			continue
		}
		kept++
		if eds[i].text != "" {
			s.replace(e, eds[i].text)
		}
	}
	if kept == len(lit.Elts) {
		return
	}
	if kept == 0 && (!notes || !s.ownLines(lit.Elts)) {
		for _, ed := range eds {
			if ed.note != "" {
				s.noteAbove(lit, ed.note)
			}
		}
		s.edits = append(s.edits, textEdit{start: s.offset(lit.Lbrace) + 1, end: s.offset(lit.Rbrace)})
		return
	}
	for i := 0; i < len(lit.Elts); i++ {
		if !eds[i].drop {
			continue
		}
		j := i
		for j+1 < len(lit.Elts) && eds[j+1].drop {
			j++
		}
		s.dropRun(lit, eds, i, j)
		i = j
	}
}

// ownLines reports whether each of elts stands on lines of its own.
func (s *sourceEdits) ownLines(elts []ast.Expr) bool {
	for _, e := range elts {
		if _, _, ok := s.ownsLine(e); !ok {
			return false
		}
	}
	return true
}

// dropRun removes the elements i to j of lit, which go as eds says. Elements that stand on
// lines of their own go with their lines, a note taking the place of each that has one.
// Others go with the comma and the white space that part them from the element behind
// them when it is on the same line or the run starts the literal, and from the element in
// front of them otherwise, so that the lines of the elements that stay are kept. Their
// notes go above the line of the literal.
func (s *sourceEdits) dropRun(lit *ast.CompositeLit, eds []elementEdit, i, j int) {
	if s.ownLines(lit.Elts[i : j+1]) {
		for k := i; k <= j; k++ {
			start, end, _ := s.ownsLine(lit.Elts[k])
			text := ""
			if eds[k].note != "" {
				indentEnd := start
				for indentEnd < len(s.content) && (s.content[indentEnd] == ' ' || s.content[indentEnd] == '\t') {
					indentEnd++
				}
				text = s.content[start:indentEnd] + eds[k].note + "\n"
			}
			s.edits = append(s.edits, textEdit{start: start, end: end, text: text})
		}
		return
	}
	for k := i; k <= j; k++ {
		if eds[k].note != "" {
			s.noteAbove(lit, eds[k].note)
		}
	}
	if next := j + 1; next < len(lit.Elts) &&
		(i == 0 || s.fset.Position(lit.Elts[j].End()).Line == s.fset.Position(lit.Elts[next].Pos()).Line) {
		s.edits = append(s.edits, textEdit{start: s.offset(lit.Elts[i].Pos()), end: s.offset(lit.Elts[next].Pos())})
		return
	}
	s.edits = append(s.edits, textEdit{start: s.offset(lit.Elts[i-1].End()), end: s.offset(lit.Elts[j].End())})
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
