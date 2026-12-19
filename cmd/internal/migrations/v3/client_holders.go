package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// deferredOpt is an option of v2 whose effect the migration puts where the request is sent: a
// JSON body of its own, a stream, a response to copy to. v2 took what it was given where the
// option stands, so the send must follow it in its block, with no statement between them that
// names what it was given.
type deferredOpt struct {
	stmt  ast.Node // the statement of the option
	value ast.Expr // what the option was given, if anything
	sent  bool
}

// sentWith reports whether the request sent at the statement res is sent with what the option d
// was given: d is in res, or before it in its block with no statement between them that names
// what d was given.
func (m *clientMigration) sentWith(d *deferredOpt, res ast.Node) bool {
	if d.stmt == res {
		return true
	}
	opt, ok := d.stmt.(ast.Stmt)
	send, isStmt := res.(ast.Stmt)
	if !ok || !isStmt || m.parents[opt] != m.parents[send] {
		return false
	}
	list := stmtList(m.parents[opt])
	i, j := slices.Index(list, opt), slices.Index(list, send)
	if i < 0 || j <= i {
		return false
	}
	if d.value == nil {
		return true
	}
	names := m.namesOf(d.value)
	for _, s := range list[i+1 : j] {
		if m.mentions(s, names) {
			return false
		}
	}
	return true
}

// stmtList returns the statements of a block, or of a clause of a switch or a select.
func stmtList(n ast.Node) []ast.Stmt {
	switch b := n.(type) {
	case *ast.BlockStmt:
		return b.List
	case *ast.CaseClause:
		return b.Body
	case *ast.CommClause:
		return b.Body
	}
	return nil
}

// readNames are the variables an expression reads: by object, and by name those the file does
// not declare.
type readNames struct {
	objs  map[any]bool
	names map[string]bool
}

// namesOf returns the variables that e reads.
func (m *clientMigration) namesOf(e ast.Expr) readNames {
	r := readNames{objs: map[any]bool{}, names: map[string]bool{}}
	ast.Inspect(e, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || m.isSelected(id) {
			return true
		}
		switch {
		case id.Obj != nil:
			r.objs[id.Obj] = true
		case !m.imports[id.Name] && types.Universe.Lookup(id.Name) == nil:
			r.names[id.Name] = true
		}
		return true
	})
	return r
}

// mentions reports whether n names one of the variables of r.
func (m *clientMigration) mentions(n ast.Node, r readNames) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && !m.isSelected(id) {
			found = (id.Obj != nil && r.objs[id.Obj]) || (id.Obj == nil && r.names[id.Name])
		}
		return !found
	})
	return found
}

// isSelected reports whether id is the name a selector selects: a field, a method, or a name of
// a package.
func (m *clientMigration) isSelected(id *ast.Ident) bool {
	sel, ok := m.parents[id].(*ast.SelectorExpr)
	return ok && sel.Sel == id
}

// nameUses counts the Go files under a directory, and in all, that hold the names which the
// client code of a file declares and another file may use.
type nameUses struct {
	dirs map[string]map[string]int
	all  map[string]int
}

// elsewhere returns whether a name that a file of dir declares is held by another file: of dir,
// or of any directory for an exported name.
func (u *nameUses) elsewhere(dir string) func(string) bool {
	return func(name string) bool {
		if token.IsExported(name) {
			return u.all[name] > 1
		}
		return u.dirs[dir][name] > 1
	}
}

// clientNameUses returns how many Go files under cwd hold each name that the client code of v2 of
// a file declares: a function or a method with an agent of v2 in its signature, a field of that
// type, or a variable of the package that holds a Client. It reads the files that the migration
// leaves out too: they are built with the others.
func clientNameUses(cwd string) (*nameUses, error) {
	u := &nameUses{dirs: map[string]map[string]int{}, all: map[string]int{}}
	var files []string
	names := map[string]bool{}
	err := filepath.WalkDir(cwd, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		files = append(files, path)
		content, err := os.ReadFile(path) // #nosec G304 -- a file of the project being migrated
		if err != nil {
			return fmt.Errorf("read file %s: %w", path, err)
		}
		if clientHint.Match(content) {
			for _, name := range clientDeclNames(string(content)) {
				names[name] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("find the names of the client code: %w", err)
	}
	if len(names) == 0 {
		return u, nil
	}
	for _, path := range files {
		content, err := os.ReadFile(path) // #nosec G304 -- a file of the project being migrated
		if err != nil {
			return nil, fmt.Errorf("read file %s: %w", path, err)
		}
		rel, err := filepath.Rel(cwd, path)
		if err != nil {
			rel = path
		}
		dir := filepath.Dir(rel)
		for word := range identNamesOf(string(content)) {
			if !names[word] {
				continue
			}
			if u.dirs[dir] == nil {
				u.dirs[dir] = map[string]int{}
			}
			u.dirs[dir][word]++
			u.all[word]++
		}
	}
	return u, nil
}

// clientDeclNames returns the names that the client code of v2 of content declares, which
// another file may use: the functions and the methods with an agent of v2 among their parameters
// or their results, the fields of that type, and the variables of the package that hold a
// Client.
func clientDeclNames(content string) []string {
	src, ok := parseForEdits(content)
	if !ok {
		return nil
	}
	fiber := src.importName(renameFiberPath)
	if fiber == "" {
		return nil
	}
	holds := func(n ast.Node, names ...string) bool {
		found := false
		ast.Inspect(n, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				found = slices.ContainsFunc(names, func(name string) bool { return isPkgSelector(sel, fiber, name) })
			}
			return !found
		})
		return found
	}
	var names []string
	for _, decl := range src.file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if holds(d.Type, "Agent") {
				names = append(names, d.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if vs, ok := spec.(*ast.ValueSpec); ok && holds(vs, "Client", "AcquireClient") {
					for _, n := range vs.Names {
						names = append(names, n.Name)
					}
				}
			}
		}
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		if st, ok := n.(*ast.StructType); ok {
			for _, f := range st.Fields.List {
				if holds(f.Type, "Agent") {
					for _, n := range f.Names {
						names = append(names, n.Name)
					}
				}
			}
		}
		return true
	})
	return names
}

// declarations finds the struct types and the methods that the file declares, and the names it
// gives the packages it imports.
func (m *clientMigration) declarations() {
	m.structs = map[string]*ast.TypeSpec{}
	m.agentFields = map[string]map[string]bool{}
	m.methods = map[string]map[string]*ast.FuncDecl{}
	m.imports = map[string]bool{}
	for _, spec := range m.src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := packageNameOf(path)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		m.imports[name] = true
	}
	for _, decl := range m.src.file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok && ts.TypeParams == nil {
					if _, isStruct := ts.Type.(*ast.StructType); isStruct {
						m.structs[ts.Name.Name] = ts
					}
				}
			}
		case *ast.FuncDecl:
			if d.Recv == nil || len(d.Recv.List) != 1 {
				continue
			}
			typ := d.Recv.List[0].Type
			if star, ok := typ.(*ast.StarExpr); ok {
				typ = star.X
			}
			if id, ok := typ.(*ast.Ident); ok {
				if m.methods[id.Name] == nil {
					m.methods[id.Name] = map[string]*ast.FuncDecl{}
				}
				m.methods[id.Name][d.Name.Name] = d
			}
		}
	}
}

// typedAgentVars returns the agents that holders of the type of the agent of v2 hand over: the
// parameters of that type, the fields of that type in each function, the agents made for such a
// field in a literal, and what a function that returns an agent returns, where it is called. It
// reports whether the types of the file can follow them to v3: each of those types is the type
// of a holder the migration follows, what such a holder holds goes where the migration follows
// it, and no other file names one.
func (m *clientMigration) typedAgentVars() ([]agentVar, bool) {
	follow := true
	funcs := map[any]*ast.FuncDecl{} // the functions that return an agent, by object
	sigs := map[*ast.FuncDecl]bool{} // the functions and the methods with an agent in their signature
	ast.Inspect(m.src.file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && isPkgSelector(sel, m.fiber, "Agent") && !m.holderType(sel, funcs, sigs) {
			follow = false
		}
		return true
	})
	var vars []agentVar
	sigFuncs, sigMethods := map[any]bool{}, map[string]bool{}
	for _, decl := range m.src.file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || !sigs[fd] {
			continue
		}
		follow = follow && !m.elsewhere(fd.Name.Name)
		if fd.Recv == nil {
			sigFuncs[fd.Name.Obj] = true
		} else {
			sigMethods[fd.Name.Name] = true
		}
		for _, f := range fd.Type.Params.List {
			if !m.isAgentType(f.Type) {
				continue
			}
			for _, name := range f.Names {
				if name.Name != "_" && name.Obj != nil {
					vars = append(vars, agentVar{ident: name, typed: true})
				}
			}
		}
	}
	fieldNames := map[string]bool{}
	for _, fields := range m.agentFields {
		for f := range fields {
			fieldNames[f] = true
			follow = follow && !m.elsewhere(f)
		}
	}

	type key struct {
		fd    *ast.FuncDecl
		obj   any
		field string
	}
	byKey := map[key]*agentVar{}
	var order []key
	ast.Inspect(m.src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			// a function of the agent is called, and what one that returns an agent returns goes
			// where the migration follows it
			if n.Obj == nil || !sigFuncs[n.Obj] {
				return true
			}
			if fd, ok := n.Obj.Decl.(*ast.FuncDecl); !ok || fd.Name == n {
				return true
			}
			call, ok := m.parents[n].(*ast.CallExpr)
			if !ok || call.Fun != n {
				follow = false
				return true
			}
			if fd := funcs[n.Obj]; fd != nil {
				av, ok := m.resultHolder(call, fd)
				switch {
				case !ok:
					follow = false
				case av != nil:
					vars = append(vars, *av)
				}
			}
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok && id.Obj == nil && m.imports[id.Name] {
				return true
			}
			if sigMethods[n.Sel.Name] {
				if call, ok := m.parents[n].(*ast.CallExpr); !ok || call.Fun != n {
					follow = false
				}
			}
			if !fieldNames[n.Sel.Name] {
				return true
			}
			t := m.typeOf(n.X)
			switch {
			case t == "" || (!m.agentFields[t][n.Sel.Name] && m.embeds(t)):
				// a field of a value of a type the file cannot tell
				follow = false
				return true
			case !m.agentFields[t][n.Sel.Name]:
				return true
			}
			x, isIdent := n.X.(*ast.Ident)
			fd := m.enclosingDecl(n)
			if !isIdent || fd == nil {
				follow = false
				return true
			}
			k := key{fd: fd, obj: x.Obj, field: n.Sel.Name}
			av := byKey[k]
			if av == nil {
				av = &agentVar{typed: true}
				byKey[k] = av
				order = append(order, k)
			}
			// the field given an agent made here
			if assign, ok := m.parents[n].(*ast.AssignStmt); ok && assign.Tok == token.ASSIGN && len(assign.Lhs) == 1 &&
				assign.Lhs[0] == n && len(assign.Rhs) == 1 && av.creation == nil {
				root, elems := m.flatten(assign.Rhs[0])
				if creation, ok := root.(*ast.CallExpr); ok && m.isCreation(creation) && !hasResult(elems) {
					av.creation, av.rhs, av.stmt = creation, assign.Rhs[0], assign
					return true
				}
			}
			av.exprUses = append(av.exprUses, n)
		case *ast.CompositeLit:
			// an agent made for a field in a literal of its struct
			t := m.structName(n.Type)
			for _, elt := range n.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if field, isIdent := kv.Key.(*ast.Ident); !isIdent || !m.agentFields[t][field.Name] {
					continue
				}
				root, elems := m.flatten(kv.Value)
				creation, isCall := root.(*ast.CallExpr)
				stmt, isStmt := noteTarget(m.parents, n).(ast.Stmt)
				if isCall && isStmt && m.isCreation(creation) && !hasResult(elems) {
					vars = append(vars, agentVar{creation: creation, rhs: kv.Value, stmt: stmt, typed: true, handedOn: true})
				}
			}
		}
		return true
	})
	for _, k := range order {
		vars = append(vars, *byKey[k])
	}
	return vars, follow
}

// holderType reports whether sel, fiber.Agent, is the type of a holder the migration follows: a
// parameter of a function or a method, a result of a function, or a field of a struct type the
// file declares. It records the function, in sigs and, for a result, in funcs, or the field.
func (m *clientMigration) holderType(sel *ast.SelectorExpr, funcs map[any]*ast.FuncDecl, sigs map[*ast.FuncDecl]bool) bool {
	star, ok := m.parents[sel].(*ast.StarExpr)
	if !ok {
		return false
	}
	field, ok := m.parents[star].(*ast.Field)
	if !ok || field.Type != star {
		return false
	}
	list, ok := m.parents[field].(*ast.FieldList)
	if !ok {
		return false
	}
	switch owner := m.parents[list].(type) {
	case *ast.FuncType:
		fd, ok := m.parents[owner].(*ast.FuncDecl)
		if !ok || fd.Type != owner {
			return false
		}
		switch {
		case list == owner.Params:
		case list == owner.Results && fd.Recv == nil:
			funcs[fd.Name.Obj] = fd
		default:
			return false
		}
		sigs[fd] = true
		return true
	case *ast.StructType:
		spec, ok := m.parents[owner].(*ast.TypeSpec)
		if !ok || len(field.Names) == 0 || m.structs[spec.Name.Name] != spec {
			return false
		}
		if m.agentFields[spec.Name.Name] == nil {
			m.agentFields[spec.Name.Name] = map[string]bool{}
		}
		for _, name := range field.Names {
			m.agentFields[spec.Name.Name][name.Name] = true
		}
		return true
	}
	return false
}

// resultHolder returns the agent that a call of fd, a function that returns one, hands over: a
// variable the call declares, or the call itself, whose uses the migration follows, or nil for an
// agent the call drops. It reports false when the migration cannot follow the agent.
func (m *clientMigration) resultHolder(call *ast.CallExpr, fd *ast.FuncDecl) (*agentVar, bool) {
	results := fieldTypes(fd.Type.Results)
	at := -1
	for i, r := range results {
		if m.isAgentType(r) {
			if at >= 0 {
				return nil, false
			}
			at = i
		}
	}
	switch p := m.parents[call].(type) {
	case *ast.AssignStmt:
		if p.Tok == token.DEFINE && len(p.Rhs) == 1 && len(p.Lhs) == len(results) {
			id, ok := p.Lhs[at].(*ast.Ident)
			switch {
			case !ok:
				return nil, false
			case id.Name == "_":
				return nil, true
			case id.Obj == nil || id.Obj.Decl != p:
				return nil, false
			}
			return &agentVar{ident: id, stmt: p, typed: true}, true
		}
	case *ast.ValueSpec:
		decl, ok := m.parents[m.parents[p]].(*ast.DeclStmt)
		if ok && len(p.Names) == len(results) && len(p.Values) == 1 && p.Type == nil {
			id := p.Names[at]
			if id.Name == "_" {
				return nil, true
			}
			return &agentVar{ident: id, stmt: decl, typed: true}, true
		}
	}
	if len(results) != 1 {
		return nil, false
	}
	return &agentVar{exprUses: []ast.Expr{call}, typed: true}, true
}

// handedTo reports whether parent hands the agent top to a holder of the type of the agent of v2
// that the file declares, which the migration follows: a result of the function that returns
// it, a parameter of the function or the method of the file it is given to, or a field of a
// struct type of the file.
func (m *clientMigration) handedTo(parent ast.Node, top ast.Expr) bool {
	switch p := parent.(type) {
	case *ast.ReturnStmt:
		fd := m.enclosingFunc(p)
		if fd == nil || fd.Recv != nil {
			return false
		}
		results := fieldTypes(fd.Type.Results)
		i := slices.Index(p.Results, top)
		return i >= 0 && len(p.Results) == len(results) && m.isAgentType(results[i])
	case *ast.CallExpr:
		i := slices.Index(p.Args, top)
		fd := m.callee(p)
		if i < 0 || fd == nil || p.Ellipsis != token.NoPos {
			return false
		}
		params := fieldTypes(fd.Type.Params)
		return i < len(params) && m.isAgentType(params[i])
	case *ast.AssignStmt:
		sel, ok := p.Lhs[0].(*ast.SelectorExpr)
		return ok && p.Tok == token.ASSIGN && len(p.Lhs) == 1 && len(p.Rhs) == 1 && p.Rhs[0] == top &&
			m.agentFields[m.typeOf(sel.X)][sel.Sel.Name]
	case *ast.KeyValueExpr:
		lit, ok := m.parents[p].(*ast.CompositeLit)
		key, isIdent := p.Key.(*ast.Ident)
		return ok && isIdent && p.Value == top && m.agentFields[m.structName(lit.Type)][key.Name]
	}
	return false
}

// callee returns the function or the method of the file that call calls, or nil.
func (m *clientMigration) callee(call *ast.CallExpr) *ast.FuncDecl {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		if fun.Obj != nil {
			if fd, ok := fun.Obj.Decl.(*ast.FuncDecl); ok {
				return fd
			}
		}
	case *ast.SelectorExpr:
		if t := m.typeOf(fun.X); t != "" {
			return m.methods[t][fun.Sel.Name]
		}
	}
	return nil
}

// typeOf returns the name of the struct type of the file that x is a value of, or points to, as
// its declaration tells: a parameter or a variable of that type, or given a literal of it. It
// returns "" when it cannot tell.
func (m *clientMigration) typeOf(x ast.Expr) string {
	id, ok := x.(*ast.Ident)
	if !ok || id.Obj == nil || id.Obj.Kind != ast.Var {
		return ""
	}
	var typ ast.Expr
	switch d := id.Obj.Decl.(type) {
	case *ast.Field:
		typ = d.Type
	case *ast.ValueSpec:
		typ = d.Type
		if typ == nil && len(d.Names) == len(d.Values) {
			for i, name := range d.Names {
				if name.Obj == id.Obj {
					typ = literalType(d.Values[i])
				}
			}
		}
	case *ast.AssignStmt:
		if d.Tok == token.DEFINE && len(d.Lhs) == len(d.Rhs) {
			for i, lhs := range d.Lhs {
				if name, ok := lhs.(*ast.Ident); ok && name.Obj == id.Obj {
					typ = literalType(d.Rhs[i])
				}
			}
		}
	}
	return m.structName(typ)
}

// literalType returns the type of the literal e, T{...} or &T{...}, or nil.
func literalType(e ast.Expr) ast.Expr {
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = u.X
	}
	if lit, ok := e.(*ast.CompositeLit); ok {
		return lit.Type
	}
	return nil
}

// structName returns the name of the struct type of the file that typ names, T or *T, or "".
func (m *clientMigration) structName(typ ast.Expr) string {
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	id, ok := typ.(*ast.Ident)
	if !ok || m.structs[id.Name] == nil {
		return ""
	}
	// a type of a scope inside the file with the same name is another type
	if id.Obj != nil && id.Obj.Decl != m.structs[id.Name] {
		return ""
	}
	return id.Name
}

// embeds reports whether the struct type t of the file embeds a field, whose fields it has too.
func (m *clientMigration) embeds(t string) bool {
	st, ok := m.structs[t].Type.(*ast.StructType)
	return ok && slices.ContainsFunc(st.Fields.List, func(f *ast.Field) bool { return len(f.Names) == 0 })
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

// enclosingFunc returns the function declaration that n is in, or nil when n is in a function
// literal, or in no function.
func (m *clientMigration) enclosingFunc(n ast.Node) *ast.FuncDecl {
	for p := m.parents[n]; p != nil; p = m.parents[p] {
		switch f := p.(type) {
		case *ast.FuncDecl:
			return f
		case *ast.FuncLit:
			return nil
		}
	}
	return nil
}

// enclosingDecl returns the function declaration that n is in, through function literals, or
// nil.
func (m *clientMigration) enclosingDecl(n ast.Node) *ast.FuncDecl {
	for p := m.parents[n]; p != nil; p = m.parents[p] {
		if f, ok := p.(*ast.FuncDecl); ok {
			return f
		}
	}
	return nil
}
