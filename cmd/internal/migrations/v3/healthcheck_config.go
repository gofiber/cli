package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var healthcheckPath = middlewarePath("healthcheck")

// healthcheckUseNote is put above a Use of the healthcheck whose config is not a literal the
// migration can split: in v3 a healthcheck answers every request that reaches it.
const healthcheckUseNote = "// TODO: v3 serves one probe per route: register app.Get(healthcheck.LivenessEndpoint, " +
	"healthcheck.New(...)) and app.Get(healthcheck.ReadinessEndpoint, healthcheck.New(...)) instead of this Use"

// healthcheckVarNote is put above the liveness route that replaces a Use of the
// healthcheck with a config the migration cannot take apart.
const healthcheckVarNote = "// TODO: v3 serves one probe per route: this keeps the liveness probe of %s; " +
	"register the readiness probe with app.Get(%s, healthcheck.New(...))"

// healthcheckEndpointNote is put above the routes of a config whose endpoint may be empty, which
// v2 read as its default.
const healthcheckEndpointNote = "// TODO: v2 served %s.%s for an empty %[2]s, where v3 serves the path as it is"

// healthcheckConfigNote is put above a v2 config of the healthcheck that is not used where the
// migration can split it: it keeps the liveness probe only.
const healthcheckConfigNote = "// TODO: v3 serves one probe per route: this config keeps the liveness probe; " +
	"give the readiness probe a config of its own and register each with app.Get(path, healthcheck.New(cfg))"

// MigrateHealthcheckConfig turns the healthcheck of v2, which one Use mounted for both of
// its probes, into the routes of v3: a Get for the liveness and one for the readiness
// probe, each with a config whose Probe is that probe and whose path is the endpoint of
// v2, below the prefix of the Use. The handlers in front of the healthcheck in the Use stay
// in a Use in front of the routes, and those behind it, which ran when it passed a request
// on, in one behind them. The first argument of the Use is a prefix only when the file
// shows it is a string; a Use whose first argument the file does not show to be a string
// or a handler gets a note, as does one with two healthchecks. A config that is not a
// literal is left with a note, and a literal used elsewhere keeps its liveness probe, with
// a note.
func MigrateHealthcheckConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateHealthcheckContent)
	if err != nil {
		return fmt.Errorf("failed to migrate healthcheck configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating healthcheck middleware configs")
	return nil
}

func migrateHealthcheckContent(content string) string {
	if !strings.Contains(content, "healthcheck") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	hc := src.importName(healthcheckPath)
	if hc == "" {
		return content
	}
	fiber, _ := src.fiberName()

	ast.Inspect(src.file, func(n ast.Node) bool {
		stmt, ok := n.(*ast.ExprStmt)
		if !ok {
			return true
		}
		use, ok := stmt.X.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := use.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Use" || len(use.Args) == 0 {
			return true
		}
		// The healthcheck among the arguments: the handlers in front of it ran before it,
		// and those behind it when it passed a request on.
		at := -1
		for i, a := range use.Args {
			if call, ok := a.(*ast.CallExpr); ok && isPkgSelector(call.Fun, hc, funcNew) {
				if at >= 0 {
					src.noteAbove(stmt, healthcheckUseNote)
					return false
				}
				at = i
			}
		}
		if at < 0 {
			return true
		}
		newCall := use.Args[at].(*ast.CallExpr) //nolint:errcheck,forcetypeassert // found above
		before, after := use.Args[:at], use.Args[at+1:]
		// A path prefix comes first, when the file shows it is a string.
		prefix := ""
		if len(before) > 0 {
			switch useArgKind(before[0], fiber, 0) {
			case useArgPath:
				prefix = src.text(before[0])
				before = before[1:]
			case useArgUnknown:
				src.noteAbove(stmt, healthcheckUseNote)
				return false
			}
		}
		recv := src.text(sel.X)
		indent := src.lineIndent(stmt)
		uses := func(handlers []ast.Expr) string {
			args := make([]string, 0, len(handlers)+1)
			if prefix != "" {
				args = append(args, prefix)
			}
			for _, a := range handlers {
				args = append(args, src.text(a))
			}
			return fmt.Sprintf("%s.Use(%s)", recv, strings.Join(args, ", "))
		}
		lead, trail := "", ""
		if len(before) > 0 {
			lead = uses(before) + "\n" + indent
		}
		if len(after) > 0 {
			trail = "\n" + indent + uses(after)
		}

		var lit *ast.CompositeLit
		switch len(newCall.Args) {
		case 0:
		case 1:
			if l, ok := newCall.Args[0].(*ast.CompositeLit); ok && isPkgSelector(l.Type, hc, "Config") {
				lit = l
				break
			}
			// A config the migration cannot take apart keeps the liveness probe, on its
			// route, rather than a healthcheck mounted on every path.
			path := hc + ".LivenessEndpoint"
			if prefix != "" {
				path = joinPath(prefix, path)
			}
			readyPath := hc + ".ReadinessEndpoint"
			if prefix != "" {
				readyPath = joinPath(prefix, readyPath)
			}
			note := fmt.Sprintf(healthcheckVarNote, src.text(newCall.Args[0]), readyPath)
			src.replace(stmt, fmt.Sprintf("%s%s\n%s%s.Get(%s, %s)%s", lead, note, indent, recv, path, src.text(newCall), trail))
			return false
		default:
			src.noteAbove(stmt, healthcheckUseNote)
			return false
		}

		live := healthcheckRoute{endpoint: hc + ".LivenessEndpoint"}
		ready := healthcheckRoute{endpoint: hc + ".ReadinessEndpoint"}
		notes := ""
		endpoint := func(v ast.Expr, def, field string) string {
			s, ok := stringValue(v)
			if ok && s == "" {
				return def
			}
			if !ok {
				notes += fmt.Sprintf(healthcheckEndpointNote, hc, field) + "\n" + indent
			}
			return src.text(v)
		}
		if lit != nil {
			for _, e := range lit.Elts {
				kv, ok := e.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, _ := kv.Key.(*ast.Ident) //nolint:errcheck // a key that is no identifier is kept as written
				value := src.text(kv.Value)
				switch {
				case key != nil && key.Name == "LivenessEndpoint":
					live.endpoint = endpoint(kv.Value, live.endpoint, key.Name)
				case key != nil && key.Name == "ReadinessEndpoint":
					ready.endpoint = endpoint(kv.Value, ready.endpoint, key.Name)
				case key != nil && key.Name == "LivenessProbe":
					live.fields = append(live.fields, "Probe: "+value)
				case key != nil && key.Name == "ReadinessProbe":
					ready.fields = append(ready.fields, "Probe: "+value)
				default:
					live.fields = append(live.fields, src.text(kv))
					ready.fields = append(ready.fields, src.text(kv))
				}
			}
		}
		src.replace(stmt, lead+notes+live.text(recv, prefix, hc, indent)+"\n"+indent+ready.text(recv, prefix, hc, indent)+trail)
		return false
	})

	return migrateHealthcheckConfigs(src.apply())
}

// migrateHealthcheckConfigs turns a v2 config of the healthcheck that no Use above took
// apart into a config of its liveness probe, with a note: the readiness probe and the
// endpoints have no place in it.
func migrateHealthcheckConfigs(content string) string {
	// The probe is renamed in a pass of its own, before the fields that have no place in
	// the config are removed.
	content = editHealthcheckConfigs(content, func(src *sourceEdits, lit *ast.CompositeLit) {
		for _, e := range lit.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "LivenessProbe" {
					src.replace(key, "Probe")
				}
			}
		}
	})
	return editHealthcheckConfigs(content, func(src *sourceEdits, lit *ast.CompositeLit) {
		v2 := false
		src.dropElements(lit, func(i int) (bool, string) {
			if kv, ok := lit.Elts[i].(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok {
					switch key.Name {
					case "ReadinessProbe", "LivenessEndpoint", "ReadinessEndpoint":
						v2 = true
						return true, ""
					}
				}
			}
			return false, ""
		})
		if v2 {
			src.noteAbove(lit, healthcheckConfigNote)
		}
	})
}

// editHealthcheckConfigs calls edit for every config literal of the healthcheck in content.
func editHealthcheckConfigs(content string, edit func(src *sourceEdits, lit *ast.CompositeLit)) string {
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	hc := src.importName(healthcheckPath)
	if hc == "" {
		return content
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		if lit, ok := n.(*ast.CompositeLit); ok && isPkgSelector(lit.Type, hc, "Config") {
			edit(src, lit)
		}
		return true
	})
	return src.apply()
}

// healthcheckRoute is the route of one probe of a v2 healthcheck.
type healthcheckRoute struct {
	endpoint string
	fields   []string
}

// text returns the Get that registers the probe on recv.
func (r healthcheckRoute) text(recv, prefix, hc, indent string) string {
	path := r.endpoint
	if prefix != "" {
		path = joinPath(prefix, r.endpoint)
	}
	call := hc + ".New()"
	if len(r.fields) > 0 {
		multiline := false
		for _, f := range r.fields {
			multiline = multiline || strings.Contains(f, "\n")
		}
		if multiline {
			var b strings.Builder
			for _, f := range r.fields {
				b.WriteString(indent + "\t" + f + ",\n") //nolint:errcheck // strings.Builder.WriteString never fails
			}
			call = hc + ".New(" + hc + ".Config{\n" + b.String() + indent + "})"
		} else {
			call = hc + ".New(" + hc + ".Config{" + strings.Join(r.fields, ", ") + "})"
		}
	}
	return fmt.Sprintf("%s.Get(%s, %s)", recv, path, call)
}

// joinPath joins the prefix of a Use and an endpoint below it: two string literals into
// one, anything else with a +.
func joinPath(prefix, endpoint string) string {
	p, err1 := strconv.Unquote(prefix)
	e, err2 := strconv.Unquote(endpoint)
	if err1 == nil && err2 == nil {
		return strconv.Quote(strings.TrimSuffix(p, "/") + e)
	}
	return prefix + "+" + endpoint
}

// What the first argument of a Use is, as far as the file shows.
const (
	useArgUnknown = iota
	useArgPath
	useArgHandler
)

// useArgKind tells what the first argument e of a Use is: a path prefix, which is a string;
// a handler; or neither that the file shows, as a []string or a name declared elsewhere. It
// needs a file parsed with parseForEditsResolved.
func useArgKind(e ast.Expr, fiber string, depth int) int {
	if depth > 8 {
		return useArgUnknown
	}
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			return useArgPath
		}
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			return useArgPath // only strings are added in a Use
		}
	case *ast.ParenExpr:
		return useArgKind(v.X, fiber, depth+1)
	case *ast.CallExpr:
		return callUseArgKind(v, depth > 0)
	case *ast.FuncLit:
		return useArgHandler
	case *ast.Ident:
		return identUseArgKind(v, fiber, depth)
	}
	return useArgUnknown
}

// stringFuncs are functions of the standard library that give a string, which a prefix
// of a Use is often made with.
var stringFuncs = map[string]bool{
	"os.Getenv": true, "fmt.Sprintf": true, "fmt.Sprint": true, "path.Join": true,
	"strings.Join": true, "strings.TrimSuffix": true, "strings.TrimPrefix": true, "strings.ToLower": true,
}

// callUseArgKind is useArgKind of a call: a string of a function of stringFuncs, a handler
// of the New of a package. Another call is a handler when it is the argument itself, as
// the step always took it, and of a kind the file does not show when a name holds its
// result: such a name may hold a prefix as well as a handler.
func callUseArgKind(call *ast.CallExpr, held bool) int {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Obj == nil {
			if stringFuncs[pkg.Name+"."+sel.Sel.Name] {
				return useArgPath
			}
			if sel.Sel.Name == funcNew {
				return useArgHandler
			}
		}
	}
	if held {
		return useArgUnknown
	}
	return useArgHandler
}

// identUseArgKind is useArgKind of a name, by its declaration in the file.
func identUseArgKind(id *ast.Ident, fiber string, depth int) int {
	if id.Obj == nil {
		return useArgUnknown
	}
	if id.Obj.Kind == ast.Fun {
		return useArgHandler
	}
	switch d := id.Obj.Decl.(type) {
	case *ast.ValueSpec:
		if d.Type != nil {
			return typeUseArgKind(d.Type, fiber)
		}
		if len(d.Values) == len(d.Names) {
			for i, name := range d.Names {
				if name.Name == id.Name {
					return useArgKind(d.Values[i], fiber, depth+1)
				}
			}
		}
	case *ast.AssignStmt:
		if len(d.Lhs) == len(d.Rhs) {
			for i, lhs := range d.Lhs {
				if name, ok := lhs.(*ast.Ident); ok && name.Name == id.Name {
					return useArgKind(d.Rhs[i], fiber, depth+1)
				}
			}
		}
	case *ast.Field:
		return typeUseArgKind(d.Type, fiber)
	}
	return useArgUnknown
}

// typeUseArgKind is useArgKind of a value of type t.
func typeUseArgKind(t ast.Expr, fiber string) int {
	switch v := t.(type) {
	case *ast.Ident:
		if v.Name == identString {
			return useArgPath
		}
	case *ast.FuncType:
		return useArgHandler
	case *ast.SelectorExpr:
		if isPkgSelector(v, fiber, "Handler") {
			return useArgHandler
		}
	}
	return useArgUnknown
}
