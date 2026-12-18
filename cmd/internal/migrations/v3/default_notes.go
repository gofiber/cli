package v3

import (
	"fmt"
	"go/ast"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// defaultNote is put above a constructor of a middleware whose config sets none of fields,
// where v3 changed the default that the code of v2 relied on.
type defaultNote struct {
	mw     string // the name of the middleware's package
	fn     string // the constructor
	note   string
	fields []string
}

// The names of the middlewares and the fields that more than one migration names.
const (
	mwCache         = "cache"
	mwCSRF          = "csrf"
	mwSession       = "session"
	mwRequestID     = "requestid"
	fieldExpiration = "Expiration"
)

var defaultNotes = []defaultNote{
	{
		mw: mwSession, fn: "NewStore", fields: []string{"IdleTimeout", fieldExpiration},
		note: "// TODO: v3 ends a session after 30 minutes without a request, where v2 kept it for 24 hours: set IdleTimeout to keep it longer",
	},
	{
		mw: mwCSRF, fn: funcNew, fields: []string{"IdleTimeout", fieldExpiration},
		note: "// TODO: v3 ends a CSRF token after 30 minutes without a request, where v2 kept it for 1 hour: set IdleTimeout to keep it longer",
	},
	{
		mw: mwCache, fn: funcNew, fields: []string{fieldExpiration, "ExpirationGenerator"},
		note: "// TODO: v3 caches a response for 5 minutes by default, where v2 cached it for 1 minute: set Expiration to keep 1 minute",
	},
	{
		mw: mwCache, fn: funcNew, fields: []string{"KeyGenerator"},
		note: "// TODO: v3 keys the cache by the path, the query and the Accept headers by default, where v2 keyed it by the path alone",
	},
	{
		mw: mwCache, fn: funcNew, fields: []string{"DisableCacheControl", "CacheControl"},
		note: "// TODO: v3 sends a Cache-Control header with a cached response by default, where v2 sent none: set DisableCacheControl to keep it out",
	},
	{
		mw: "logger", fn: funcNew, fields: []string{"Format"},
		note: `// TODO: v3 logs "[${time}] ${ip} ${status} - ${latency} ${method} ${path} ${error}" by default, ` +
			`where v2 logged "${time} | ${status} | ${latency} | ${ip} | ${method} | ${path} | ${error}": set Format to keep it`,
	},
	{
		mw: "envvar", fn: funcNew, fields: []string{"ExportVars"},
		note: "// TODO: v3 exports only the variables of ExportVars, where v2 exported every variable: set ExportVars to keep them",
	},
	{
		// no config keeps the cookies of v2
		mw: "encryptcookie", fn: funcNew,
		note: "// TODO: v3 binds an encrypted cookie to its name: the cookies that v2 encrypted do not decrypt",
	},
	{
		mw: mwRequestID, fn: funcNew, fields: []string{"Generator"},
		note: "// TODO: v3 makes a request ID with utils.SecureToken by default, where v2 made a UUID: set Generator to keep UUIDs",
	},
}

// MigrateDefaultNotes puts a note above the constructor of a middleware that relies on a
// default v3 changed: the lifetime of a session and of a CSRF token, the expiration and the
// key of the cache, the format of the logger and the request IDs. A config that sets the
// field keeps what it set, and a config the migration cannot see into is left alone.
func MigrateDefaultNotes(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, noteDefaultsContent)
	if err != nil {
		return fmt.Errorf("failed to note the defaults that v3 changed: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Noting the defaults that v3 changed")
	return nil
}

func noteDefaultsContent(content string) string {
	if !strings.Contains(content, "middleware/") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	names := make([]string, len(defaultNotes))
	found := false
	for i, dn := range defaultNotes {
		names[i] = src.importName(middlewarePath(dn.mw))
		found = found || names[i] != ""
	}
	if !found {
		return content
	}

	parents := src.parents()
	ast.Inspect(src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		for i, dn := range defaultNotes {
			if names[i] == "" || x.Name != names[i] || sel.Sel.Name != dn.fn || !leavesDefault(call, dn.fields) {
				continue
			}
			for p := parents[call]; p != nil; p = parents[p] {
				switch p.(type) {
				case ast.Stmt, ast.Spec, ast.Decl:
					src.noteAbove(p, dn.note)
				default:
					continue
				}
				break
			}
		}
		return true
	})
	return src.apply()
}

// leavesDefault reports whether the call passes no config, or a literal one that sets none
// of fields.
func leavesDefault(call *ast.CallExpr, fields []string) bool {
	switch len(call.Args) {
	case 0:
		return true
	case 1:
		arg := call.Args[0]
		if u, ok := arg.(*ast.UnaryExpr); ok {
			arg = u.X
		}
		lit, ok := arg.(*ast.CompositeLit)
		if !ok {
			return false
		}
		set := configFields(lit)
		for _, field := range fields {
			if _, ok := set[field]; ok {
				return false
			}
		}
		return true
	}
	return false
}
