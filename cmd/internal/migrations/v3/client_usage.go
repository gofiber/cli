package v3

import (
	"encoding/base64"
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

const (
	// jsonAcceptNote is put above a JSON body moved to v3, which also sends an Accept header.
	jsonAcceptNote = "// TODO: v3 sends a JSON body with Accept: application/json; v2 sent no Accept header"
	// timeoutNote is put above a timeout moved to v3, which reports it with another error.
	timeoutNote = "// TODO: v3 reports a timeout as client.ErrTimeoutOrCancel; v2 reported fasthttp.ErrTimeout"
	// noBodyNote is put above a request with no body, but a GET or a HEAD, moved to v3.
	noBodyNote = "// TODO: v3 sends no Content-Type with a request that has no body; v2 sent application/octet-stream"
	// queryNote is put above a query string moved to v3 that v3 may send otherwise.
	queryNote = "// TODO: v3 encodes the query again, a space as +; v2 sent the query string as it was given"

	clientV3Path = "github.com/gofiber/fiber/v3/client"
	// agentRequest is the Request of an agent of v2, and the name of its type
	agentRequest = "Request"
	// clientNote is put above the code of the client of v2 that the migration leaves.
	clientNote = `// TODO: migrate this use of the client of v2 to the client package by hand (see "Client package" in the v3 migration guide)`
)

var (
	// clientHint matches what a file that uses the client of v2 holds.
	clientHint = regexp.MustCompile(`\.(?:AcquireAgent|ReleaseAgent|Agent|AcquireClient|ReleaseClient|Client|Args|FormFile|AcquireArgs|ReleaseArgs|AcquireFormFile|ReleaseFormFile|AcquireResponse|ReleaseResponse|Request|Response|RetryIfFunc|Get|Head|Post|Put|Patch|Delete)\b`)

	// fasthttpAliases are the names of the client of v2 that were those of fasthttp, under which
	// they move to fasthttp.
	fasthttpAliases = map[string]bool{
		"Args": true, agentRequest: true, "Response": true, "RetryIfFunc": true,
		"AcquireArgs": true, "ReleaseArgs": true, "AcquireResponse": true, "ReleaseResponse": true,
	}
	fasthttpPath = regexp.MustCompile(`^github\.com/valyala/fasthttp$`)

	// agentMethods are the functions of v2's package that made an agent for one method.
	agentMethods = map[string]string{
		funcGet: "GET", "Head": "HEAD", "Post": "POST", "Put": "PUT", "Patch": "PATCH", funcDelete: "DELETE",
	}

	// v2ClientIdents are the names of the client of v2 in the package of Fiber, which v3
	// does not have: a reference to one that is left after the migration is given a note.
	v2ClientIdents = map[string]bool{
		"Agent": true, "Client": true, "Args": true, "FormFile": true, agentRequest: true, "Response": true,
		"RetryIfFunc": true, "AcquireAgent": true, "ReleaseAgent": true, "AcquireClient": true,
		"ReleaseClient": true, "AcquireArgs": true, "ReleaseArgs": true, "AcquireFormFile": true,
		"ReleaseFormFile": true, "AcquireResponse": true, "ReleaseResponse": true,
		funcGet: true, "Head": true, "Post": true, "Put": true, "Patch": true, funcDelete: true,
	}
)

// The levels of a chain of calls on a request of v3: setters of the request return it,
// setters of its client return the client.
const (
	levelRequest = iota
	levelClient
)

// MigrateClientUsage moves code of the HTTP client of v2 to the client package of v3.
//
// An agent, made with fiber.Get and the functions of the other methods or with
// fiber.AcquireAgent, becomes a request of the client package, and every statement that uses
// it is translated where it stands: an option of the agent, or of its request, is the setter
// of the request that does the same, or of its client. Its result, Bytes, String or Struct,
// is a function that sends the request and returns the three values of v2, so the code that
// reads them stays as it was. The Parse step of v2 is dropped: v3 reports a URL it cannot
// use when the request is sent.
//
// An agent is migrated only when every use of it is understood; otherwise it is left as it
// is, and so is any other code of the client of v2, with a note above it, and the files that
// hold such notes are named.
func MigrateClientUsage(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	var noted []string
	changed, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		out, note := migrateClientContent(content)
		if note {
			noted = append(noted, rel)
		}
		return out
	})
	if err != nil {
		return fmt.Errorf("failed to migrate client usage: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating client usage")
	if len(noted) > 0 {
		cmd.Println("Client code left to migrate by hand, marked with a TODO note:")
		for _, f := range noted {
			cmd.Printf("  %s\n", f)
		}
	}
	return nil
}

// clientMigration is the migration of the client code of one file.
type clientMigration struct {
	src     *sourceEdits
	parents map[ast.Node]ast.Node
	fiber   string
	client  string // the name the client package gets in the file
	// the imports that new code needs
	needClient, needBase64, needTLS, needStrings bool
}

// migrateClientContent migrates the client code of content. It reports whether it left a
// note for code it did not migrate.
func migrateClientContent(content string) (string, bool) {
	if !clientHint.MatchString(content) {
		return content, false
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content, false
	}
	fiber := src.importName(renameFiberPath)
	if fiber == "" {
		return content, false
	}
	m := &clientMigration{src: src, parents: src.parents(), fiber: fiber, client: clientPackageName(src)}

	handled := map[*ast.CallExpr]bool{}
	for _, av := range m.agentVars() {
		// The first run learns what the agent is given, which the second one needs: v3
		// overrides an Accept header for a JSON body, and v2 sent a Content-Type of its own
		// with a body that had none.
		probe := &agentTx{m: m, av: av, probing: true}
		ok := probe.run()
		tx := &agentTx{m: m, av: av, octetStream: probe.sawRawBody && !probe.sawContentType, multipart: probe.sawMultipart}
		if ok && (!probe.sawJSON || !probe.sawAccept) && tx.run() {
			src.edits = append(src.edits, tx.edits...)
			tx.commitNotes()
			if tx.noBody() {
				if target := noteTarget(m.parents, av.creation); target != nil {
					src.noteAbove(target, noBodyNote)
				}
			}
			m.needBase64 = m.needBase64 || tx.base64
			m.needTLS = m.needTLS || tx.tls
			m.needStrings = m.needStrings || tx.strs
			m.needClient = true
		}
		handled[av.creation] = true
	}
	m.anonymousChains(handled)

	out := src.apply()
	if m.needClient {
		if m.client == pkgClient {
			out = addImport(out, clientV3Path)
		} else {
			out = addNamedImport(out, m.client, clientV3Path)
		}
	}
	if m.needBase64 && src.importName(regexp.MustCompile(`^encoding/base64$`)) == "" {
		out = addImport(out, "encoding/base64")
	}
	if m.needTLS && src.importName(cryptoTLSPath) == "" {
		out = addImport(out, "crypto/tls")
	}
	if m.needStrings && src.importName(stringsPath) == "" {
		out = addImport(out, pkgStrings)
	}
	return noteClientLeftovers(out)
}

// clientPackageName returns client, or fiberclient for a file that already has a name
// client of its own, or the name the file gives the client package of v3.
func clientPackageName(src *sourceEdits) string {
	if name := src.importName(regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+/client$`)); name != "" {
		return name
	}
	taken := false
	ast.Inspect(src.file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == pkgClient && id.Obj != nil {
			taken = true
		}
		return !taken
	})
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err == nil && ((spec.Name != nil && spec.Name.Name == pkgClient) || (spec.Name == nil && packageNameOf(path) == pkgClient)) {
			taken = true
		}
	}
	if taken {
		return "fiberclient"
	}
	return pkgClient
}

// agentVar is a variable that holds an agent made by the function of v2's package.
type agentVar struct {
	ident    *ast.Ident
	stmt     ast.Stmt
	creation *ast.CallExpr // fiber.Get(url) or fiber.AcquireAgent()
	rhs      ast.Expr      // the creation, with the options called on it
}

// agentVars returns the variables of the file that are given an agent where they are
// declared.
func (m *clientMigration) agentVars() []agentVar {
	var vars []agentVar
	ast.Inspect(m.src.file, func(n ast.Node) bool {
		var ident *ast.Ident
		var rhs ast.Expr
		var stmt ast.Stmt
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE || len(n.Lhs) != 1 || len(n.Rhs) != 1 {
				return true
			}
			id, ok := n.Lhs[0].(*ast.Ident)
			if !ok {
				return true
			}
			ident, rhs, stmt = id, n.Rhs[0], n
		case *ast.DeclStmt:
			gd, ok := n.Decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR || len(gd.Specs) != 1 {
				return true
			}
			vs, ok := gd.Specs[0].(*ast.ValueSpec)
			if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 || vs.Type != nil {
				return true
			}
			ident, rhs, stmt = vs.Names[0], vs.Values[0], n
		default:
			return true
		}
		if ident.Name == "_" || ident.Obj == nil {
			return true
		}
		root, elems := m.flatten(rhs)
		creation, ok := root.(*ast.CallExpr)
		if !ok || !m.isCreation(creation) || hasResult(elems) {
			return true
		}
		vars = append(vars, agentVar{ident: ident, stmt: stmt, creation: creation, rhs: rhs})
		return true
	})
	return vars
}

// isCreation reports whether call makes an agent: fiber.Get(url) and the functions of the
// other methods, or fiber.AcquireAgent().
func (m *clientMigration) isCreation(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if id, ok := sel.X.(*ast.Ident); !ok || id.Name != m.fiber || id.Obj != nil {
		return false
	}
	if _, ok := agentMethods[sel.Sel.Name]; ok {
		return len(call.Args) == 1 && call.Ellipsis == token.NoPos
	}
	return sel.Sel.Name == "AcquireAgent" && len(call.Args) == 0
}

// chainElem is one call in a chain of calls on an agent or its request: a method of the
// agent, such as Set, or of the request, such as Header.Set.
type chainElem struct {
	call *ast.CallExpr
	name string
}

// flatten splits a chain of method calls into its root and the calls on it, innermost
// first. The field Header of a request is folded into the name of the call on it.
func (m *clientMigration) flatten(e ast.Expr) (ast.Expr, []chainElem) {
	var elems []chainElem
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok || m.isCreation(call) {
			break
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			break
		}
		name := sel.Sel.Name
		e = sel.X
		if hdr, ok := e.(*ast.SelectorExpr); ok && hdr.Sel.Name == "Header" {
			name = "Header." + name
			e = hdr.X
		}
		elems = append([]chainElem{{call: call, name: name}}, elems...)
	}
	return e, elems
}

func hasResult(elems []chainElem) bool {
	return slices.ContainsFunc(elems, func(e chainElem) bool { return isResult(e.name) })
}

// The results of an agent of v2.
const (
	resultBytes  = "Bytes"
	resultString = "String" //nolint:usestdlibvars // the method of the agent, not a constant kind
	resultStruct = "Struct"
)

func isResult(name string) bool {
	return name == resultBytes || name == resultString || name == resultStruct
}

// agentTx is the migration of one agent variable: its edits are kept only if every use of
// the agent is understood.
type agentTx struct {
	m     *clientMigration
	notes map[ast.Node][]string // the notes to put above statements
	cur   ast.Node              // the statement being migrated, for notes
	av    agentVar
	url   string // the URL last given to the request, for QueryString
	// method is the method of the request, as far as the migration can tell, "?" when it cannot
	method string
	edits  []textEdit

	results int
	// files counts the files given before the multipart form of the agent
	files int
	// probing is the first run, which learns what the agent is given
	probing bool
	// what the agent is given: its options decide each other's migration
	sawJSON, sawAccept, sawContentType, sawRawBody, sawMultipart, sawBody bool
	// multipart is set when the agent writes a multipart form, which the files given before
	// it go in, and multipartDone once it is written
	multipart, multipartDone bool
	// octetStream sets the Content-Type v2 sent with a body that had none
	octetStream bool
	base64      bool
	tls         bool
	strs        bool
}

func (tx *agentTx) note(text string) {
	if tx.cur == nil {
		return
	}
	if tx.notes == nil {
		tx.notes = map[ast.Node][]string{}
	}
	if !slices.Contains(tx.notes[tx.cur], text) {
		tx.notes[tx.cur] = append(tx.notes[tx.cur], text)
	}
}

// commitNotes puts the notes of the transaction above their statements.
func (tx *agentTx) commitNotes() {
	for stmt, notes := range tx.notes {
		for _, n := range notes {
			tx.m.src.noteAbove(stmt, n)
		}
	}
}

func (tx *agentTx) replace(n ast.Node, text string) {
	src := tx.m.src
	tx.edits = append(tx.edits, textEdit{start: src.offset(n.Pos()), end: src.offset(n.End()), text: text})
}

// deleteStmt removes a statement, with its lines when it stands on lines of its own.
func (tx *agentTx) deleteStmt(stmt ast.Stmt) {
	src := tx.m.src
	if start, end, ok := src.ownsLine(stmt); ok {
		tx.edits = append(tx.edits, textEdit{start: start, end: end})
		return
	}
	tx.replace(stmt, "")
}

// run migrates the agent and reports whether every use of it was understood.
func (tx *agentTx) run() bool {
	if !tx.creation() {
		return false
	}
	for _, u := range tx.uses(tx.av.ident) {
		if !tx.use(u) {
			return false
		}
	}
	return tx.results == 1
}

// uses returns the identifiers of the file that stand for the variable declared by id, but
// the declaration, in the order they are written.
func (tx *agentTx) uses(id *ast.Ident) []*ast.Ident {
	var uses []*ast.Ident
	ast.Inspect(tx.m.src.file, func(n ast.Node) bool {
		if u, ok := n.(*ast.Ident); ok && u != id && u.Obj == id.Obj {
			uses = append(uses, u)
		}
		return true
	})
	return uses
}

// creation turns the making of the agent into the making of a request.
func (tx *agentTx) creation() bool {
	tx.cur = tx.av.stmt
	_, elems := tx.m.flatten(tx.av.rhs)
	text, ok := tx.newRequest(tx.av.creation, elems)
	if !ok {
		return false
	}
	tx.replace(tx.av.rhs, text)
	return true
}

// newRequest returns the expression that makes the request of v3 for the creation of an
// agent and the options called on it: the settings of the client first, then those of the
// request.
func (tx *agentTx) newRequest(creation *ast.CallExpr, elems []chainElem) (string, bool) {
	var clientPart, requestPart strings.Builder
	sel := creation.Fun.(*ast.SelectorExpr) //nolint:errcheck,forcetypeassert // isCreation checked it
	if method, ok := agentMethods[sel.Sel.Name]; ok {
		tx.method = method
		tx.url = tx.m.src.text(creation.Args[0])
		fmt.Fprintf(&requestPart, ".SetMethod(%q).SetURL(%s)", method, tx.url)
	}
	for _, e := range elems {
		level, text, ok := tx.option(e)
		if !ok {
			return "", false
		}
		if level == levelClient {
			clientPart.WriteString(text) //nolint:errcheck // strings.Builder.WriteString never fails
		} else {
			requestPart.WriteString(text) //nolint:errcheck // strings.Builder.WriteString never fails
		}
	}
	return tx.m.client + ".New()" + clientPart.String() + ".R()" + requestPart.String(), true
}

// use migrates one use of the agent, or of a variable that holds its request.
func (tx *agentTx) use(u *ast.Ident) bool {
	m := tx.m
	top, elems := tx.chainFrom(u)
	parent := m.parents[top]

	if len(elems) == 0 {
		// fiber.ReleaseAgent(a), deferred or not.
		call, ok := parent.(*ast.CallExpr)
		if ok && len(call.Args) == 1 && call.Args[0] == top && isPkgSelector(call.Fun, m.fiber, "ReleaseAgent") {
			tx.replace(call.Fun, m.client+".ReleaseRequest")
			return true
		}
		// a.Name = "agent": the User-Agent the agent sent.
		if sel, ok := parent.(*ast.SelectorExpr); ok && sel.X == top && sel.Sel.Name == "Name" {
			assign, ok := m.parents[sel].(*ast.AssignStmt)
			if ok && assign.Tok == token.ASSIGN && len(assign.Lhs) == 1 && len(assign.Rhs) == 1 && assign.Lhs[0] == sel {
				tx.replace(assign, u.Name+".SetUserAgent("+m.src.text(assign.Rhs[0])+")")
				return true
			}
		}
		return false
	}

	switch {
	case elems[0].name == agentRequest && len(elems[0].call.Args) == 0:
		if len(elems) == 1 {
			// req := a.Request(): req is the request too.
			assign, ok := parent.(*ast.AssignStmt)
			if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || assign.Rhs[0] != top {
				return false
			}
			req, ok := assign.Lhs[0].(*ast.Ident)
			if !ok || req.Obj == nil {
				return false
			}
			tx.replace(top, u.Name)
			for _, ru := range tx.uses(req) {
				if !tx.use(ru) {
					return false
				}
			}
			return true
		}
		// a.Request().Header.Set(k, v) and the like.
		return tx.statement(u.Name, elems[1:], top, parent)
	case elems[len(elems)-1].name == "Parse" && len(elems) == 1:
		return tx.parse(top, parent)
	case isResult(elems[len(elems)-1].name):
		return tx.result(u.Name, elems, top)
	default:
		return tx.statement(u.Name, elems, top, parent)
	}
}

// chainFrom climbs from u through the calls made on it, and on what they return.
func (tx *agentTx) chainFrom(u *ast.Ident) (ast.Expr, []chainElem) {
	var top ast.Expr = u
	for {
		sel, ok := tx.m.parents[top].(*ast.SelectorExpr)
		if !ok || sel.X != top {
			break
		}
		next := ast.Node(sel)
		if sel.Sel.Name == "Header" {
			inner, ok := tx.m.parents[sel].(*ast.SelectorExpr)
			if !ok || inner.X != sel {
				break
			}
			next = inner
		}
		call, ok := tx.m.parents[next].(*ast.CallExpr)
		if !ok || call.Fun != next {
			break
		}
		top = call
	}
	_, elems := tx.m.flatten(top)
	return top, elems
}

// statement migrates options called on the agent, or its request, in a statement of their
// own.
func (tx *agentTx) statement(base string, elems []chainElem, top ast.Expr, parent ast.Node) bool {
	stmt, ok := parent.(*ast.ExprStmt)
	if !ok {
		return false
	}
	tx.cur = stmt
	text, ok := tx.chain(base, elems)
	if !ok {
		return false
	}
	if text == base {
		tx.deleteStmt(stmt)
		return true
	}
	tx.replace(top, text)
	return true
}

// chain renders options called on a request held by base.
func (tx *agentTx) chain(base string, elems []chainElem) (string, bool) {
	var b strings.Builder
	b.WriteString(base) //nolint:errcheck // strings.Builder.WriteString never fails
	level := levelRequest
	for _, e := range elems {
		l, text, ok := tx.option(e)
		if !ok {
			return "", false
		}
		if text == "" {
			continue
		}
		switch {
		case l == levelClient && level == levelRequest:
			b.WriteString(".Client()") //nolint:errcheck // strings.Builder.WriteString never fails
			level = levelClient
		case l == levelRequest && level == levelClient:
			return "", false
		}
		b.WriteString(text) //nolint:errcheck // strings.Builder.WriteString never fails
	}
	return b.String(), true
}

// parse drops the Parse step of v2: on its own, assigned to _, or checked in an if.
func (tx *agentTx) parse(top ast.Expr, parent ast.Node) bool {
	switch p := parent.(type) {
	case *ast.ExprStmt:
		tx.deleteStmt(p)
		return true
	case *ast.AssignStmt:
		if len(p.Lhs) != 1 || len(p.Rhs) != 1 || p.Rhs[0] != top {
			return false
		}
		if id, ok := p.Lhs[0].(*ast.Ident); ok && id.Name == "_" {
			if _, inIf := tx.m.parents[p].(*ast.IfStmt); !inIf {
				tx.deleteStmt(p)
				return true
			}
		}
		// if err := a.Parse(); err != nil { ... }
		if ifStmt, ok := tx.m.parents[p].(*ast.IfStmt); ok {
			if ifStmt.Init != p || ifStmt.Else != nil {
				return false
			}
			tx.deleteStmt(ifStmt)
			return true
		}
		// err := a.Parse() followed by if err != nil { ... }, where err is used nowhere else.
		return tx.parseThenCheck(p)
	}
	return false
}

// parseThenCheck drops err := a.Parse() and the if that checks err right behind it, when
// err is used nowhere else.
func (tx *agentTx) parseThenCheck(assign *ast.AssignStmt) bool {
	errID, ok := assign.Lhs[0].(*ast.Ident)
	if !ok || assign.Tok != token.DEFINE || errID.Obj == nil {
		return false
	}
	block, ok := tx.m.parents[assign].(*ast.BlockStmt)
	if !ok {
		return false
	}
	i := slices.Index(block.List, ast.Stmt(assign))
	if i < 0 || i+1 >= len(block.List) {
		return false
	}
	ifStmt, ok := block.List[i+1].(*ast.IfStmt)
	if !ok || ifStmt.Init != nil || ifStmt.Else != nil {
		return false
	}
	cond, ok := ifStmt.Cond.(*ast.BinaryExpr)
	if !ok || cond.Op != token.NEQ {
		return false
	}
	if x, ok := cond.X.(*ast.Ident); !ok || x.Obj != errID.Obj {
		return false
	}
	if y, ok := cond.Y.(*ast.Ident); !ok || y.Name != identNil {
		return false
	}
	for _, u := range tx.uses(errID) {
		if u.Pos() < ifStmt.Pos() || u.End() > ifStmt.End() {
			return false
		}
	}
	tx.deleteStmt(assign)
	tx.deleteStmt(ifStmt)
	return true
}

// result replaces the call of Bytes, String or Struct by a function that sends the request
// and returns the three values of v2.
func (tx *agentTx) result(base string, elems []chainElem, top ast.Expr) bool {
	tx.cur = noteTarget(tx.m.parents, top)
	last := elems[len(elems)-1]
	req, ok := tx.chain(base, elems[:len(elems)-1])
	if !ok || strings.Contains(req, ".Client()") {
		return false
	}
	text, ok := tx.m.sendFunc(req, last, top)
	if !ok {
		return false
	}
	tx.replace(top, text)
	tx.results++
	return true
}

// sendFunc returns the function, called in place, that sends the request req and returns
// what the result call of v2 did.
func (m *clientMigration) sendFunc(req string, last chainElem, top ast.Expr) (string, bool) {
	taken := identNames(top)
	resp, errName := freshName("resp", taken), freshName("err", taken)
	indent := m.src.lineIndent(top)
	var b strings.Builder
	line := func(depth int, format string, args ...any) {
		fmt.Fprintf(&b, "%s%s%s\n", indent, strings.Repeat("\t", depth), fmt.Sprintf(format, args...))
	}
	switch last.name {
	case resultBytes, resultString:
		if len(last.call.Args) != 0 {
			return "", false
		}
		typ, zero, value := "[]byte", "nil", fmt.Sprintf("append([]byte(nil), %s.Body()...)", resp)
		if last.name == resultString {
			typ, zero, value = "string", `""`, fmt.Sprintf("string(%s.Body())", resp)
		}
		fmt.Fprintf(&b, "func() (int, %s, []error) {\n", typ)
		line(1, "%s, %s := %s.Send()", resp, errName, req)
		line(1, "if %s != nil {", errName)
		line(2, "return 0, %s, []error{%s}", zero, errName)
		line(1, "}")
		line(1, "defer %s.Close()", resp)
		line(1, "return %s.StatusCode(), %s, nil", resp, value)
	case resultStruct:
		if len(last.call.Args) != 1 || last.call.Ellipsis != token.NoPos {
			return "", false
		}
		body := freshName("body", taken)
		b.WriteString("func() (int, []byte, []error) {\n") //nolint:errcheck // strings.Builder.WriteString never fails
		line(1, "%s, %s := %s.Send()", resp, errName, req)
		line(1, "if %s != nil {", errName)
		line(2, "return 0, nil, []error{%s}", errName)
		line(1, "}")
		line(1, "defer %s.Close()", resp)
		line(1, "%s := append([]byte(nil), %s.Body()...)", body, resp)
		line(1, "if %s := %s.JSON(%s); %s != nil {", errName, resp, m.src.text(last.call.Args[0]), errName)
		line(2, "return %s.StatusCode(), %s, []error{%s}", resp, body, errName)
		line(1, "}")
		line(1, "return %s.StatusCode(), %s, nil", resp, body)
	default:
		return "", false
	}
	b.WriteString(indent + "}()") //nolint:errcheck // strings.Builder.WriteString never fails
	return b.String(), true
}

// option returns the setter of v3 that does what an option of v2 did: the level it is
// called on, and its text, "" for an option that has nothing left to do.
func (tx *agentTx) option(e chainElem) (int, string, bool) {
	args := e.call.Args
	if e.call.Ellipsis != token.NoPos {
		return 0, "", false
	}
	text := func(i int) string { return tx.m.src.text(args[i]) }
	n := len(args)
	switch {
	case (e.name == "Set" || e.name == "Header.Set") && n == 2:
		return levelRequest, tx.header("SetHeader", args[0], text(1)), true
	case (e.name == "Add" || e.name == "Header.Add") && n == 2:
		return levelRequest, tx.header("AddHeader", args[0], text(1)), true
	case e.name == "Header.SetContentType" || e.name == "ContentType":
		tx.sawContentType = true
		if n != 1 {
			return 0, "", false
		}
		return levelRequest, `.SetHeader("Content-Type", ` + text(0) + ")", true
	case (e.name == "UserAgent" || e.name == "Header.SetUserAgent") && n == 1:
		return levelRequest, ".SetUserAgent(" + text(0) + ")", true
	case (e.name == "Referer" || e.name == "Header.SetReferer") && n == 1:
		return levelRequest, ".SetReferer(" + text(0) + ")", true
	case (e.name == "Cookie" || e.name == "Header.SetCookie") && n == 2:
		return levelRequest, ".SetCookie(" + text(0) + ", " + text(1) + ")", true
	case e.name == "Cookies" && n > 0 && n%2 == 0:
		var b strings.Builder
		for i := 0; i < n; i += 2 {
			b.WriteString(".SetCookie(" + text(i) + ", " + text(i+1) + ")") //nolint:errcheck // strings.Builder.WriteString never fails
		}
		return levelRequest, b.String(), true
	case e.name == "Header.SetMethod" && n == 1:
		tx.method = tx.methodName(args[0])
		return levelRequest, ".SetMethod(" + text(0) + ")", true
	case e.name == "SetRequestURI" && n == 1:
		tx.url = text(0)
		return levelRequest, ".SetURL(" + text(0) + ")", true
	case e.name == "QueryString" && n == 1 && tx.url != "":
		if !plainQuery(args[0]) {
			tx.note(queryNote)
		}
		return levelRequest, ".SetURL(" + tx.withQuery(args[0]) + ")", true
	case e.name == "BasicAuth" && n == 2:
		return levelRequest, `.SetHeader("Authorization", ` + tx.basicAuth(args[0], args[1]) + ")", true
	case e.name == "Timeout" && n == 1:
		tx.note(timeoutNote)
		return levelRequest, ".SetTimeout(" + text(0) + ")", true
	case e.name == "MaxRedirectsCount" && n == 1:
		return levelRequest, ".SetMaxRedirects(" + text(0) + ")", true
	case e.name == "JSON" && n == 1:
		tx.sawJSON = true
		tx.sawBody = true
		tx.note(jsonAcceptNote)
		return levelRequest, ".SetJSON(" + text(0) + ")", true
	case e.name == "XML" && n == 1:
		tx.sawBody = true
		return levelRequest, ".SetXML(" + text(0) + ")", true
	case (e.name == "Body" || e.name == "SetBody") && n == 1:
		tx.sawRawBody = true
		tx.sawBody = true
		return levelRequest, ".SetRawBody(" + tx.copied(args[0]) + ")" + tx.octetStreamHeader(), true
	case (e.name == "BodyString" || e.name == "SetBodyString") && n == 1:
		tx.sawRawBody = true
		tx.sawBody = true
		return levelRequest, ".SetRawBody([]byte(" + text(0) + "))" + tx.octetStreamHeader(), true
	case e.name == "Form" && n == 1:
		// v2 sent the form as a raw body of the form type
		tx.sawContentType = true
		form := `.SetHeader("Content-Type", "application/x-www-form-urlencoded")`
		if id, ok := args[0].(*ast.Ident); ok && id.Name == identNil {
			return levelRequest, form, true
		}
		tx.sawBody = true
		return levelRequest, form + ".SetRawBody(append([]byte(nil), " + tx.operand(args[0]) + ".QueryString()...))", true
	case (e.name == "SendFile" && (n == 1 || n == 2)) || (e.name == "SendFiles" && n > 0):
		// v2 sends a file in the multipart form that MultipartForm writes after it, and no
		// other: v3 sends every file
		if !tx.probing && (!tx.multipart || tx.multipartDone) {
			return 0, "", false
		}
		files := make([]string, 0, (n+1)/2)
		if e.name == "SendFile" {
			files = append(files, tx.file(args...))
		} else {
			for i := 0; i < n; i += 2 {
				files = append(files, tx.file(args[i:min(i+2, n)]...))
			}
		}
		tx.files += len(files)
		tx.sawBody = true
		return levelRequest, ".AddFiles(" + strings.Join(files, ", ") + ")", true
	case e.name == "MultipartForm" && n == 1:
		// a multipart form of the files given before it, with no fields, is the body v3 sends
		// for files
		if id, ok := args[0].(*ast.Ident); !ok || id.Name != identNil {
			return 0, "", false
		}
		tx.sawMultipart = true
		if !tx.probing && (tx.files == 0 || tx.multipartDone) {
			return 0, "", false
		}
		tx.multipartDone = true
		return levelRequest, "", true
	case e.name == "Boundary" && n == 1:
		// v2 writes a multipart form with the boundary it has then
		if !tx.probing && tx.multipartDone {
			return 0, "", false
		}
		return levelRequest, ".SetBoundary(" + text(0) + ")", true
	case strings.Contains(e.name, "Bytes") && n == 2 && slices.Contains([]string{"SetBytesK", "SetBytesV", "SetBytesKV", "AddBytesK", "AddBytesV", "AddBytesKV"}, e.name):
		setter := "SetHeader"
		if strings.HasPrefix(e.name, "Add") {
			setter = "AddHeader"
		}
		value := text(1)
		if strings.HasSuffix(e.name, "V") {
			value = tx.bytesString(args[1])
		}
		if strings.HasSuffix(e.name, "K") || strings.HasSuffix(e.name, "KV") {
			if lit := byteLiteral(args[0]); lit != nil {
				return levelRequest, tx.header(setter, lit, value), true
			}
			// a header named by a variable may be either
			tx.sawAccept, tx.sawContentType = true, true
			return levelRequest, "." + setter + "(" + tx.bytesString(args[0]) + ", " + value + ")", true
		}
		return levelRequest, tx.header(setter, args[0], value), true
	case e.name == "UserAgentBytes" && n == 1:
		return levelRequest, ".SetUserAgent(" + tx.bytesString(args[0]) + ")", true
	case e.name == "RefererBytes" && n == 1:
		return levelRequest, ".SetReferer(" + tx.bytesString(args[0]) + ")", true
	case e.name == "ContentTypeBytes" && n == 1:
		tx.sawContentType = true
		return levelRequest, `.SetHeader("Content-Type", ` + tx.bytesString(args[0]) + ")", true
	case e.name == "CookieBytesK" && n == 2:
		return levelRequest, ".SetCookie(" + tx.bytesString(args[0]) + ", " + text(1) + ")", true
	case e.name == "CookieBytesKV" && n == 2:
		return levelRequest, ".SetCookie(" + tx.bytesString(args[0]) + ", " + tx.bytesString(args[1]) + ")", true
	case e.name == "ConnectionClose" && n == 0:
		return levelRequest, `.SetHeader("Connection", "close")`, true
	case e.name == "Reuse" && n == 0:
		return levelRequest, "", true
	case e.name == "Debug" && n == 0:
		return levelClient, ".Debug()", true
	case e.name == "TLSConfig" && n == 1:
		return levelClient, ".SetTLSConfig(" + text(0) + ")", true
	case e.name == "InsecureSkipVerify" && n == 0:
		tx.tls = true
		return levelClient, ".SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true})", true
	case e.name == "JSONEncoder" && n == 1:
		return levelClient, ".SetJSONMarshal(" + text(0) + ")", true
	case e.name == "JSONDecoder" && n == 1:
		return levelClient, ".SetJSONUnmarshal(" + text(0) + ")", true
	}
	return 0, "", false
}

// noBody reports whether v2 sent the request with the Content-Type of a body it did not have:
// a request of a method other than GET and HEAD with no body.
func (tx *agentTx) noBody() bool {
	return !tx.sawBody && tx.method != "" && tx.method != "?" && tx.method != "GET" && tx.method != "HEAD"
}

// methodName returns the method that e names, a literal or a constant of Fiber, or "?".
func (tx *agentTx) methodName(e ast.Expr) string {
	switch m := e.(type) {
	case *ast.BasicLit:
		if s, err := strconv.Unquote(m.Value); err == nil {
			return strings.ToUpper(s)
		}
	case *ast.SelectorExpr:
		if isPkgSelector(m, tx.m.fiber, m.Sel.Name) && strings.HasPrefix(m.Sel.Name, "Method") {
			return strings.ToUpper(strings.TrimPrefix(m.Sel.Name, "Method"))
		}
	}
	return "?"
}

// plainQuery reports whether e is a query string that v3 sends as it is: a literal of
// characters that it does not encode.
func plainQuery(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return !isPlainQueryRune(r) })
}

// isPlainQueryRune reports whether v3 sends r of a query string as it is.
func isPlainQueryRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-._~=&", r)
}

// file returns a file of the client package for the path and the optional field name of a
// file of SendFile or SendFiles of v2. v3 names a file without a field name as v2 did, after
// its place in the request.
func (tx *agentTx) file(args ...ast.Expr) string {
	c := tx.m.client
	f := c + ".AcquireFile(" + c + ".SetFilePath(" + tx.m.src.text(args[0]) + ")"
	if len(args) > 1 {
		if lit, ok := args[1].(*ast.BasicLit); !ok || lit.Value != `""` {
			f += ", " + c + ".SetFileFieldName(" + tx.m.src.text(args[1]) + ")"
		}
	}
	return f + ")"
}

// copied returns the text of a copy of the []byte e, which v2 copied as it took it and v3 keeps
// as it is: the slice may be reused before the request is sent. A conversion or a literal makes a
// slice of its own.
func (tx *agentTx) copied(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.CompositeLit:
		return tx.m.src.text(e)
	case *ast.CallExpr:
		if arr, ok := v.Fun.(*ast.ArrayType); ok && arr.Len == nil {
			return tx.m.src.text(e)
		}
	}
	return "append([]byte(nil), " + tx.m.src.text(e) + "...)"
}

// operand returns the text of e as the operand of a selector.
func (tx *agentTx) operand(e ast.Expr) string {
	switch e.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.ParenExpr:
		return tx.m.src.text(e)
	default:
		return "(" + tx.m.src.text(e) + ")"
	}
}

// bytesString returns a string of the []byte e: the literal of a conversion of a literal, or a
// conversion of e.
func (tx *agentTx) bytesString(e ast.Expr) string {
	if lit := byteLiteral(e); lit != nil {
		return tx.m.src.text(lit)
	}
	return "string(" + tx.m.src.text(e) + ")"
}

// byteLiteral returns the string literal that e converts to a []byte, or nil.
func byteLiteral(e ast.Expr) *ast.BasicLit {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return nil
	}
	arr, ok := call.Fun.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return nil
	}
	if elt, ok := arr.Elt.(*ast.Ident); !ok || elt.Name != "byte" {
		return nil
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return nil
	}
	return lit
}

// header returns the setter of a header: v3 writes User-Agent and Referer from settings of
// their own, over a header set by name.
func (tx *agentTx) header(setter string, key ast.Expr, value string) string {
	name := ""
	switch k := key.(type) {
	case *ast.BasicLit:
		if s, err := strconv.Unquote(k.Value); err == nil {
			name = strings.ToLower(s)
		}
	case *ast.SelectorExpr:
		if isPkgSelector(k, tx.m.fiber, k.Sel.Name) {
			name = strings.ToLower(strings.TrimPrefix(k.Sel.Name, "Header"))
		}
	}
	switch name {
	case "user-agent", "useragent":
		return ".SetUserAgent(" + value + ")"
	case "referer":
		return ".SetReferer(" + value + ")"
	case "accept":
		tx.sawAccept = true
	case "content-type", "contenttype":
		tx.sawContentType = true
	}
	if _, isLit := key.(*ast.BasicLit); !isLit {
		if _, isSel := key.(*ast.SelectorExpr); !isSel || name == "" {
			// A header named by a variable may be either.
			tx.sawAccept, tx.sawContentType = true, true
		}
	}
	return "." + setter + "(" + tx.m.src.text(key) + ", " + value + ")"
}

// octetStreamHeader returns the setter of the Content-Type v2 sent with a body that set
// none, which v3 leaves out.
func (tx *agentTx) octetStreamHeader() string {
	if !tx.octetStream {
		return ""
	}
	return `.SetHeader("Content-Type", "application/octet-stream")`
}

// withQuery returns the URL of the request with the query string of v2's QueryString,
// which replaced the query of the URL.
func (tx *agentTx) withQuery(query ast.Expr) string {
	u, uerr := strconv.Unquote(tx.url)
	q, qerr := strconv.Unquote(tx.m.src.text(query))
	if uerr == nil && qerr == nil {
		base, _, _ := strings.Cut(u, "?")
		return strconv.Quote(base + "?" + q)
	}
	tx.strs = true
	return fmt.Sprintf(`strings.SplitN(%s, "?", 2)[0] + "?" + %s`, tx.url, tx.m.src.text(query))
}

// basicAuth returns the value of the Authorization header v2's BasicAuth sent.
func (tx *agentTx) basicAuth(user, pass ast.Expr) string {
	u, uerr := unquoteBasicLit(user)
	p, perr := unquoteBasicLit(pass)
	if uerr == nil && perr == nil {
		return strconv.Quote("Basic " + base64.StdEncoding.EncodeToString([]byte(u+":"+p)))
	}
	tx.base64 = true
	return fmt.Sprintf(`"Basic "+base64.StdEncoding.EncodeToString([]byte(%s+":"+%s))`, tx.m.src.text(user), tx.m.src.text(pass))
}

func unquoteBasicLit(e ast.Expr) (string, error) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", strconv.ErrSyntax
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", fmt.Errorf("unquote %s: %w", lit.Value, err)
	}
	return s, nil
}

// anonymousChains migrates a result asked of an agent made in the same expression, such as
// fiber.Get(url).Bytes().
func (m *clientMigration) anonymousChains(handled map[*ast.CallExpr]bool) {
	ast.Inspect(m.src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		root, elems := m.flatten(call)
		creation, ok := root.(*ast.CallExpr)
		if !ok || handled[creation] || !m.isCreation(creation) || len(elems) == 0 || !isResult(elems[len(elems)-1].name) {
			return true
		}
		if hasResult(elems[:len(elems)-1]) {
			return true
		}
		probe := &agentTx{m: m, probing: true}
		if _, ok := probe.newRequest(creation, elems[:len(elems)-1]); !ok || (probe.sawJSON && probe.sawAccept) {
			return true
		}
		tx := &agentTx{m: m, cur: noteTarget(m.parents, call), octetStream: probe.sawRawBody && !probe.sawContentType, multipart: probe.sawMultipart}
		req, ok := tx.newRequest(creation, elems[:len(elems)-1])
		if !ok {
			return true
		}
		text, ok := m.sendFunc(req, elems[len(elems)-1], call)
		if !ok {
			return true
		}
		m.src.replace(call, text)
		if tx.noBody() {
			tx.note(noBodyNote)
		}
		tx.commitNotes()
		m.needClient = true
		m.needBase64 = m.needBase64 || tx.base64
		m.needTLS = m.needTLS || tx.tls
		m.needStrings = m.needStrings || tx.strs
		handled[creation] = true
		return false
	})
}

// noteClientLeftovers moves the names of the client of v2 that were those of fasthttp to
// fasthttp, puts a note above each statement or declaration of content that still names the
// client of v2, and reports whether it put one.
func noteClientLeftovers(content string) (string, bool) {
	src, ok := parseForEdits(content)
	if !ok {
		return content, false
	}
	fiber := src.importName(renameFiberPath)
	if fiber == "" {
		return content, false
	}
	fasthttp, needFasthttp := src.importName(fasthttpPath), false
	if fasthttp == "" {
		fasthttp = "fasthttp"
	}
	parents := src.parents()
	noted := map[ast.Node]bool{}
	ast.Inspect(src.file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || !v2ClientIdents[sel.Sel.Name] || !isPkgSelector(sel, fiber, sel.Sel.Name) {
			return true
		}
		if fasthttpAliases[sel.Sel.Name] {
			src.replace(sel.X, fasthttp)
			needFasthttp = true
			return true
		}
		if target := noteTarget(parents, sel); target != nil && !noted[target] {
			noted[target] = true
			src.noteAbove(target, clientNote)
		}
		return true
	})
	out := src.apply()
	if needFasthttp && src.importName(fasthttpPath) == "" {
		out = addImport(out, "github.com/valyala/fasthttp")
	}
	return out, len(noted) > 0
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

// addNamedImport adds an import of path under name.
func addNamedImport(content, name, path string) string {
	return addImportSpec(content, name, path)
}
