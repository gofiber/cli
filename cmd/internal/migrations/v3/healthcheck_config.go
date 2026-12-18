package v3

import (
	"fmt"
	"go/ast"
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
	"register the readiness probe with app.Get(%s.ReadinessEndpoint, healthcheck.New(...))"

// healthcheckConfigNote is put above a v2 config of the healthcheck that is not used where the
// migration can split it: it keeps the liveness probe only.
const healthcheckConfigNote = "// TODO: v3 serves one probe per route: this config keeps the liveness probe; " +
	"give the readiness probe a config of its own and register each with app.Get(path, healthcheck.New(cfg))"

// MigrateHealthcheckConfig turns the healthcheck of v2, which one Use mounted for both of
// its probes, into the routes of v3: a Get for the liveness and one for the readiness
// probe, each with a config whose Probe is that probe and whose path is the endpoint of
// v2, below the prefix of the Use. A config that is not a literal is left with a note, and
// a literal used elsewhere keeps its liveness probe, with a note.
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
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	hc := src.importName(healthcheckPath)
	if hc == "" {
		return content
	}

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
		newCall, ok := use.Args[len(use.Args)-1].(*ast.CallExpr)
		if !ok || !isPkgSelector(newCall.Fun, hc, funcNew) {
			return true
		}
		// The arguments in front of the healthcheck: a path prefix first, if it is a
		// string, a name or a sum, then the middleware that ran in front of it.
		before := use.Args[:len(use.Args)-1]
		prefix := ""
		if len(before) > 0 {
			switch before[0].(type) {
			case *ast.BasicLit, *ast.Ident, *ast.SelectorExpr, *ast.BinaryExpr:
				prefix = src.text(before[0])
				before = before[1:]
			}
		}
		recv := src.text(sel.X)
		indent := src.lineIndent(stmt)
		lead := ""
		if len(before) > 0 {
			args := make([]string, 0, len(before)+1)
			if prefix != "" {
				args = append(args, prefix)
			}
			for _, a := range before {
				args = append(args, src.text(a))
			}
			lead = fmt.Sprintf("%s.Use(%s)\n%s", recv, strings.Join(args, ", "), indent)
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
			note := fmt.Sprintf(healthcheckVarNote, src.text(newCall.Args[0]), hc)
			src.replace(stmt, fmt.Sprintf("%s%s\n%s%s.Get(%s, %s)", lead, note, indent, recv, path, src.text(newCall)))
			return false
		default:
			src.noteAbove(stmt, healthcheckUseNote)
			return false
		}

		live := healthcheckRoute{endpoint: hc + ".LivenessEndpoint"}
		ready := healthcheckRoute{endpoint: hc + ".ReadinessEndpoint"}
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
					live.endpoint = value
				case key != nil && key.Name == "ReadinessEndpoint":
					ready.endpoint = value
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
		src.replace(stmt, lead+live.text(recv, prefix, hc, indent)+"\n"+indent+ready.text(recv, prefix, hc, indent))
		return false
	})

	return migrateHealthcheckConfigs(src.apply())
}

// migrateHealthcheckConfigs turns a v2 config of the healthcheck that no Use above took
// apart into a config of its liveness probe, with a note: the readiness probe and the
// endpoints have no place in it.
func migrateHealthcheckConfigs(content string) string {
	// The probe is renamed first, so that a literal written on one line, which is
	// written anew when its other fields are removed, keeps the new name.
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
