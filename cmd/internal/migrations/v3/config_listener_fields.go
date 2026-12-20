package v3

import (
	"fmt"
	"go/ast"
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

// listenerFields are the fields of fiber.Config that v3 moved to fiber.ListenConfig, in
// the order the settings are written there, with their names in v3.
var listenerFields = []struct{ old, v3 string }{
	{old: "Prefork", v3: "EnablePrefork"},
	{old: "Network", v3: "ListenerNetwork"},
	{old: "DisableStartupMessage", v3: "DisableStartupMessage"},
	{old: "EnablePrintRoutes", v3: "EnablePrintRoutes"},
}

var testingPath = regexp.MustCompile(`^testing$`)

// listenerSetting is one field of fiber.ListenConfig, with its value as written. A value
// that is a constant of Fiber, such as fiber.NetworkTCP4, keeps the constant's name apart,
// so that it is written with the name the file it goes to gives Fiber.
type listenerSetting struct {
	field, value string
	fiberConst   string
	// ident is the name of the variable that the value is, for a value that is no constant
	ident    string
	portable bool
}

func (l listenerSetting) String() string { return l.render("") }

// render writes the setting for a file that names Fiber fiber, or "" to keep the value as
// written.
func (l listenerSetting) render(fiber string) string {
	if l.fiberConst != "" && fiber != "" {
		return l.field + ": " + fiber + "." + l.fiberConst
	}
	return l.field + ": " + l.value
}

type listenerSettings []listenerSetting

func (l listenerSettings) String() string { return l.render("") }

func (l listenerSettings) render(fiber string) string {
	parts := make([]string, len(l))
	for i, s := range l {
		parts[i] = s.render(fiber)
	}
	return strings.Join(parts, ", ")
}

// portable reports whether every value means the same in another function or file: a
// literal, true or false, or a constant of Fiber.
func (l listenerSettings) portable() bool {
	for _, s := range l {
		if !s.portable {
			return false
		}
	}
	return true
}

// listenerSite is a fiber.Config literal with listener fields, and the app made from it.
type listenerSite struct {
	lit      *ast.CompositeLit
	direct   *ast.CallExpr  // a Listen called on the app that fiber.New returns
	dropped  map[int]string // index of the element -> old field name
	fn       ast.Node       // the function the app is made in, nil at package level
	binding  string         // the expression the app is assigned to, "" when it is not
	settings listenerSettings
	bound    bool
	opaque   bool // made from a config this function does not declare
	// reread is set for an app whose settings may not be what they were when the app was
	// made by the time its Listen reads them, or that shares its Listen with another config:
	// they are left as notes
	reread bool
}

// listenCall is a call of Listen or Listener that may be one of an app of Fiber.
type listenCall struct {
	call  *ast.CallExpr
	cfg   *ast.CompositeLit // the fiber.ListenConfig literal it is given, if any
	fn    ast.Node
	recv  string
	bound bool
}

// listenerFile is what a file holds of listener settings and of Listen calls.
type listenerFile struct {
	src     *sourceEdits
	parents map[ast.Node]ast.Node
	fiber   string
	sites   []*listenerSite
	calls   []*listenCall
	test    bool
}

// listenerGroup is what the files of a package hold of the settings of apps listened in another
// file, and the number of Listen calls that no app of their own file accounts for.
type listenerGroup struct {
	orphans map[string]listenerSettings
	calls   int
}

// listenerScope is what the files of programs, or those of tests, hold: the group of each
// package, and whether a Listen that no app of its file accounts for is in any of them. The two
// scopes never mix: an app made in a test is not listened by the program.
type listenerScope struct {
	pkgs      map[string]*listenerGroup
	receivers bool
}

// group returns the group of the package key.
func (sc *listenerScope) group(key string) *listenerGroup {
	g := sc.pkgs[key]
	if g == nil {
		g = &listenerGroup{orphans: map[string]listenerSettings{}}
		sc.pkgs[key] = g
	}
	return g
}

// orphanAction is what is done with the settings of an app listened in another file.
type orphanAction int

const (
	orphanDrop  orphanAction = iota // remove them: no Listen exists to take them
	orphanApply                     // move them to the Listen calls no app accounts for
	orphanNote                      // leave a TODO: nothing says which Listen is whose
)

// action returns what is done with the settings of an app of the package listened in another
// file: they move only to the one Listen of the package that no app accounts for. A Listen of
// another package may be one of anything, so there the settings are left as a note.
func (g *listenerGroup) action(anyReceivers bool) (orphanAction, listenerSettings) {
	if len(g.orphans) == 1 && g.calls == 1 {
		for _, s := range g.orphans {
			if s.portable() {
				return orphanApply, s
			}
		}
	}
	if anyReceivers {
		return orphanNote, nil
	}
	return orphanDrop, nil
}

// MigrateConfigListenerFields moves Prefork, Network, DisableStartupMessage and
// EnablePrintRoutes from fiber.Config to the fiber.ListenConfig of the Listen and Listener
// calls of the app made with that config. An app made and listened in the same function
// takes its own settings. The settings of an app listened elsewhere reach the Listen calls
// no app of their file accounts for when nothing else could: one config and one receiver
// among the files of a package. Otherwise they are left as TODO notes, or dropped where no
// Listen exists, in tests or for settings that only change what is printed.
func MigrateConfigListenerFields(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	scopes := map[bool]*listenerScope{
		false: {pkgs: map[string]*listenerGroup{}},
		true:  {pkgs: map[string]*listenerGroup{}},
	}
	// The first walk only looks: what is done in a file depends on all of them.
	if _, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		f := analyzeListenerFile(rel, content)
		if f == nil {
			return content
		}
		sc := scopes[f.test]
		g := sc.group(packageKey(filepath.Dir(rel), f.src.file.Name.Name))
		for _, s := range f.sites {
			if !s.bound {
				g.orphans[s.settings.String()] = s.settings
			}
		}
		for _, c := range f.calls {
			if !c.bound {
				g.calls++
				sc.receivers = true
			}
		}
		return content
	}); err != nil {
		return fmt.Errorf("failed to migrate listener related config fields: %w", err)
	}

	changed, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		f := analyzeListenerFile(rel, content)
		if f == nil {
			return content
		}
		sc := scopes[f.test]
		return f.migrate(sc.group(packageKey(filepath.Dir(rel), f.src.file.Name.Name)), sc.receivers)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate listener related config fields: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating listener related config fields")
	return nil
}

func (f *listenerFile) migrate(g *listenerGroup, anyReceivers bool) string {
	action, orphanSettings := g.action(anyReceivers)
	needFiber := false
	for _, s := range f.sites {
		var note func(old string, set listenerSetting) string
		// An app listened in its function may be the one a Listen of another function is called on.
		elsewhere := s.bound && s.direct == nil && g.calls > 0 && action != orphanApply
		if (((!s.bound && action == orphanNote) || elsewhere) && !f.test) || s.reread {
			note = func(old string, set listenerSetting) string {
				return fmt.Sprintf("// TODO: migrate %s: %s (%s in the fiber.ListenConfig of this app's Listen)", old, set.value, set)
			}
		}
		if !s.bound && action == orphanDrop && !f.test {
			// Prefork and Network change how an app listens wherever it does; the
			// startup message settings only what it prints.
			note = func(old string, set listenerSetting) string {
				if old != "Prefork" && old != "Network" {
					return ""
				}
				return fmt.Sprintf("// TODO: migrate %s: %s (%s in the fiber.ListenConfig of this app's Listen)", old, set.value, set)
			}
		}
		f.src.dropElements(s.lit, func(i int) (bool, string) {
			old, ok := s.dropped[i]
			if !ok {
				return false, ""
			}
			kv := s.lit.Elts[i].(*ast.KeyValueExpr) //nolint:errcheck,forcetypeassert // dropped holds key-value elements only
			// Only a Listen of this function takes the value over.
			if !s.bound || s.reread {
				for _, name := range identsOf(kv.Value) {
					f.keepRead(s.lit, name)
				}
			}
			if note == nil {
				return true, ""
			}
			return true, note(old, listenerSetting{field: newListenerField(old), value: f.src.text(kv.Value)})
		})
		for _, c := range f.calls {
			if s.direct != nil && c.call == s.direct {
				needFiber = f.applyListenSettings(c.call, c.cfg, s.settings) || needFiber
			}
		}
	}
	for _, c := range f.calls {
		switch {
		case c.bound:
			for _, s := range f.sites {
				if s.bound && !s.reread && f.callTakes(c, s) {
					needFiber = f.applyListenSettings(c.call, c.cfg, s.settings) || needFiber
					break
				}
			}
		case action == orphanApply:
			needFiber = f.applyListenSettings(c.call, c.cfg, orphanSettings) || needFiber
		}
	}
	out := f.src.apply()
	if needFiber && f.fiber == "" && out != f.src.content {
		out = addImport(out, fiberV3Path)
	}
	return out
}

// keepRead reads the local variable name in front of the statement of lit, whose field that
// read it is dropped: a variable that is only set does not compile.
func (f *listenerFile) keepRead(lit *ast.CompositeLit, name string) {
	var stmt ast.Node
	for n := ast.Node(lit); n != nil; n = f.parents[n] {
		switch p := f.parents[n].(type) {
		case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause:
			if stmt == nil {
				stmt = n
			}
		case *ast.FuncDecl, *ast.FuncLit:
			if stmt != nil && declares(p, name) {
				f.src.insertAt(stmt.Pos(), "_ = "+name+"\n"+f.src.lineIndent(stmt))
				return
			}
			if _, ok := p.(*ast.FuncDecl); ok {
				return
			}
		}
	}
}

// identsOf returns the names that e reads, each once: not those of the fields it selects, nor
// those it declares itself.
func identsOf(e ast.Expr) []string {
	var names []string
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			ast.Inspect(n.X, visit)
			return false
		case *ast.Ident:
			if !slices.Contains(names, n.Name) {
				names = append(names, n.Name)
			}
		}
		return true
	}
	ast.Inspect(e, visit)
	return slices.DeleteFunc(names, func(n string) bool { return declares(e, n) })
}

// declares reports whether fn declares a variable name, other than as a parameter.
func declares(fn ast.Node, name string) bool {
	isName := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == name
	}
	found := false
	ast.Inspect(fn, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			found = found || (n.Tok == token.DEFINE && slices.ContainsFunc(n.Lhs, isName))
		case *ast.ValueSpec:
			found = found || slices.ContainsFunc(n.Names, func(id *ast.Ident) bool { return id.Name == name })
		case *ast.RangeStmt:
			found = found || (n.Tok == token.DEFINE && ((n.Key != nil && isName(n.Key)) || (n.Value != nil && isName(n.Value))))
		}
		return !found
	})
	return found
}

func newListenerField(old string) string {
	for _, lf := range listenerFields {
		if lf.old == old {
			return lf.v3
		}
	}
	return old
}

// applyListenSettings gives the call the settings: in the fiber.ListenConfig literal it is
// given, which keeps the fields it sets, or in a new one. It reports whether new code names
// the package of Fiber.
func (f *listenerFile) applyListenSettings(call *ast.CallExpr, cfg *ast.CompositeLit, settings listenerSettings) bool {
	fiber := f.fiber
	if fiber == "" {
		fiber = defaultFiberName
	}
	if cfg == nil {
		if len(call.Args) != 1 {
			return false
		}
		f.src.insertAt(call.Args[0].End(), ", "+fiber+".ListenConfig{"+settings.render(fiber)+"}")
		return true
	}
	present := map[string]bool{}
	for _, e := range cfg.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok {
				present[id.Name] = true
			}
		}
	}
	var add listenerSettings
	for _, s := range settings {
		if !present[s.field] {
			add = append(add, s)
		}
	}
	if len(add) == 0 {
		return false
	}
	text := add.render(fiber)
	if len(cfg.Elts) > 0 {
		if start, end, own := f.src.ownsLine(cfg.Elts[len(cfg.Elts)-1]); own {
			// A literal written over several lines gets a line of its own for each.
			indentEnd := start
			for indentEnd < len(f.src.content) && (f.src.content[indentEnd] == ' ' || f.src.content[indentEnd] == '\t') {
				indentEnd++
			}
			indent := f.src.content[start:indentEnd]
			var b strings.Builder
			for _, s := range add {
				b.WriteString(indent + s.render(fiber) + ",\n") //nolint:errcheck // strings.Builder.WriteString never fails
			}
			f.src.insertAt(f.src.file.FileStart+token.Pos(end), b.String())
			return false
		}
		text = ", " + text
	}
	f.src.insertAt(cfg.Rbrace, text)
	return false
}

// callTakes reports whether the Listen call is one of the app of the site.
func (*listenerFile) callTakes(c *listenCall, s *listenerSite) bool {
	if s.binding == "" {
		return false
	}
	if c.recv == s.binding && (c.fn == s.fn || s.fn == nil) {
		return true
	}
	return false
}

// analyzeListenerFile finds the listener settings of the file and its Listen calls. It
// returns nil for a file that holds neither, or that does not parse.
func analyzeListenerFile(rel, content string) *listenerFile {
	if !strings.Contains(content, ".Listen") && !strings.Contains(content, "Prefork") &&
		!strings.Contains(content, "Network") && !strings.Contains(content, "DisableStartupMessage") &&
		!strings.Contains(content, "EnablePrintRoutes") {
		return nil
	}
	src, ok := parseForEdits(content)
	if !ok {
		return nil
	}
	f := &listenerFile{
		src:   src,
		fiber: src.importName(renameFiberPath),
		test:  strings.HasSuffix(rel, "_test.go") || src.importName(testingPath) != "",
	}

	parents := src.parents()
	f.parents = parents
	enclosingFunc := func(n ast.Node) ast.Node {
		for p := parents[n]; p != nil; p = parents[p] {
			switch p.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				return p
			}
		}
		return nil
	}

	imported := map[string]bool{}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if spec.Name != nil {
			imported[spec.Name.Name] = true
		} else {
			imported[packageNameOf(path)] = true
		}
	}

	var made []*listenerSite // every app made, its settings left out
	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			if f.fiber != "" && isPkgSelector(n.Type, f.fiber, "Config") {
				if s := f.site(n, parents, enclosingFunc); s != nil {
					f.sites = append(f.sites, s)
				}
			}
		case *ast.CallExpr:
			if f.isNew(n) {
				fn := enclosingFunc(n)
				opaque := slices.ContainsFunc(n.Args, func(a ast.Expr) bool { return !ownConfig(a, fn) })
				made = append(made, &listenerSite{binding: f.bindingOf(n, parents), fn: fn, opaque: opaque})
			}
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Listen" && sel.Sel.Name != "Listener") {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && imported[id.Name] {
				return true // a function of a package, such as net.Listen
			}
			c := &listenCall{call: n, fn: enclosingFunc(n), recv: src.text(sel.X)}
			switch len(n.Args) {
			case 1:
			case 2:
				lit, ok := n.Args[1].(*ast.CompositeLit)
				if !ok || f.fiber == "" || !isPkgSelector(lit.Type, f.fiber, "ListenConfig") {
					return true
				}
				c.cfg = lit
			default:
				return true
			}
			f.calls = append(f.calls, c)
		}
		return true
	})
	if len(f.sites) == 0 && len(f.calls) == 0 {
		return nil
	}

	// An app made and listened in the same function, or made at package level, takes its
	// own settings. A site whose app is listened in no call of the file is an orphan.
	for _, c := range f.calls {
		takers := map[string]bool{}
		sites := 0
		for _, s := range f.sites {
			if f.callTakes(c, s) {
				c.bound, s.bound = true, true
				takers[s.settings.String()] = true
				sites++
			}
		}
		// An app made without listener settings may be the one listened, too.
		apps, own := 0, 0
		for _, m := range made {
			if f.callTakes(c, m) {
				apps++
				if !m.opaque {
					own++
				}
			}
		}
		// The config of another function may be one listened elsewhere.
		c.bound = c.bound || own > 0
		if sites > 0 && apps > sites {
			takers[""] = true
		}
		if len(takers) > 1 {
			for _, s := range f.sites {
				s.reread = s.reread || f.callTakes(c, s)
			}
		}
	}
	for _, s := range f.sites {
		if s.direct != nil {
			s.bound = true
		}
		if s.direct != nil {
			for _, c := range f.calls {
				if c.call == s.direct {
					c.bound = true
				}
			}
		}
		// An app listened after it is made reads at its Listen what its config read when it
		// was made: only a constant, or a variable the function does not set again, is the same.
		if s.bound && s.direct == nil {
			for _, set := range s.settings {
				if !set.portable && (set.ident == "" || assignedIn(s.fn, set.ident)) {
					s.reread = true
				}
			}
		}
	}
	return f
}

// assignedIn reports whether fn sets the variable name after its declaration: assigns it, steps
// it, or takes its address.
func assignedIn(fn ast.Node, name string) bool {
	if fn == nil {
		return true
	}
	isName := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == name
	}
	set := false
	ast.Inspect(fn, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			set = set || (n.Tok != token.DEFINE && slices.ContainsFunc(n.Lhs, isName))
		case *ast.IncDecStmt:
			set = set || isName(n.X)
		case *ast.UnaryExpr:
			set = set || (n.Op == token.AND && isName(n.X))
		case *ast.RangeStmt:
			set = set || (n.Tok == token.ASSIGN && ((n.Key != nil && isName(n.Key)) || (n.Value != nil && isName(n.Value))))
		}
		return !set
	})
	return set
}

// site returns the listener settings of a fiber.Config literal and how its app is held, or
// nil for a literal without listener fields.
func (f *listenerFile) site(lit *ast.CompositeLit, parents map[ast.Node]ast.Node, enclosingFunc func(ast.Node) ast.Node) *listenerSite {
	s := &listenerSite{lit: lit, dropped: map[int]string{}}
	byField := map[string]ast.Expr{}
	for i, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		for _, lf := range listenerFields {
			if key.Name == lf.old {
				s.dropped[i] = lf.old
				byField[lf.old] = kv.Value
			}
		}
	}
	if len(s.dropped) == 0 {
		return nil
	}
	for _, lf := range listenerFields {
		v, ok := byField[lf.old]
		if !ok {
			continue
		}
		set := listenerSetting{field: lf.v3, value: f.src.text(v)}
		switch v := v.(type) {
		case *ast.BasicLit:
			set.portable = true
		case *ast.Ident:
			set.portable = v.Name == identTrue || v.Name == identFalse
			if !set.portable {
				set.ident = v.Name
			}
		case *ast.SelectorExpr:
			if isPkgSelector(v, f.fiber, v.Sel.Name) {
				set.portable, set.fiberConst = true, v.Sel.Name
			}
		}
		s.settings = append(s.settings, set)
	}

	// The call of fiber.New that makes the app: the literal is its argument, or the
	// literal is held in a variable that is.
	newCall := f.newCallOf(lit, parents)
	if newCall == nil {
		if name := assignedName(lit, parents); name != "" {
			fn := enclosingFunc(lit)
			ast.Inspect(f.src.file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || newCall != nil || !f.isNew(call) || enclosingFunc(call) != fn {
					return true
				}
				for _, a := range call.Args {
					if id, ok := a.(*ast.Ident); ok && id.Name == name {
						newCall = call
					}
				}
				return true
			})
		}
	}
	if newCall == nil {
		return s
	}
	s.fn = enclosingFunc(newCall)
	s.binding = f.bindingOf(newCall, parents)
	// A Listen called on the app that fiber.New returns.
	if p, ok := parents[newCall].(*ast.SelectorExpr); ok {
		if call, ok := parents[p].(*ast.CallExpr); ok && call.Fun == p && (p.Sel.Name == "Listen" || p.Sel.Name == "Listener") {
			s.direct = call
		}
	}
	return s
}

// bindingOf returns the expression the app that newCall makes is assigned to, "" when it is not.
func (f *listenerFile) bindingOf(newCall *ast.CallExpr, parents map[ast.Node]ast.Node) string {
	switch p := parents[newCall].(type) {
	case *ast.AssignStmt:
		for i, rhs := range p.Rhs {
			if rhs == newCall && i < len(p.Lhs) {
				return f.src.text(p.Lhs[i])
			}
		}
	case *ast.ValueSpec:
		for i, v := range p.Values {
			if v == newCall && i < len(p.Names) {
				return p.Names[i].Name
			}
		}
	}
	return ""
}

// newCallOf returns the call of fiber.New that the literal is an argument of.
func (f *listenerFile) newCallOf(lit *ast.CompositeLit, parents map[ast.Node]ast.Node) *ast.CallExpr {
	call, ok := parents[lit].(*ast.CallExpr)
	if !ok || !f.isNew(call) || !slices.Contains(call.Args, ast.Expr(lit)) {
		return nil
	}
	return call
}

func (f *listenerFile) isNew(call *ast.CallExpr) bool {
	return isPkgSelector(call.Fun, f.fiber, funcNew) || isPkgSelector(call.Fun, f.fiber, "NewWithCustomCtx")
}

// assignedName returns the name of the variable the literal is assigned to, if any.
func assignedName(lit *ast.CompositeLit, parents map[ast.Node]ast.Node) string {
	switch p := parents[lit].(type) {
	case *ast.AssignStmt:
		for i, rhs := range p.Rhs {
			if rhs == lit && i < len(p.Lhs) {
				if id, ok := p.Lhs[i].(*ast.Ident); ok {
					return id.Name
				}
			}
		}
	case *ast.ValueSpec:
		for i, v := range p.Values {
			if v == lit && i < len(p.Names) {
				return p.Names[i].Name
			}
		}
	}
	return ""
}

// ownConfig reports whether a, an argument of fiber.New, is a literal or a variable of fn.
func ownConfig(a ast.Expr, fn ast.Node) bool {
	if _, ok := a.(*ast.CompositeLit); ok {
		return true
	}
	id, ok := a.(*ast.Ident)
	return ok && fn != nil && declares(fn, id.Name)
}
