package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	loggerPath = middlewarePath("logger")
	// loggerFormatTag matches a tag of the logger of v2 that a format string holds besides the
	// ones the migration changes, which tells a format held outside a call of the logger.
	loggerFormatTag = regexp.MustCompile(`\$\{(?:pid|time|referer|protocol|port|ip|ips|host|method|path|url|ua|latency|status|resBody|reqHeaders|queryParams|body|bytesSent|bytesReceived|route|error|(?:reqHeader|respHeader|query|form|cookie):[^}]*)\}`)
	requestIDPath   = middlewarePath("requestid")
	basicauthPath   = middlewarePath("basicauth")
)

// loggerLocalsTag is a value a middleware of v2 kept in Locals under its default key, which
// v3 keeps out of Locals and logs with a tag of its own. That tag renders only when the
// middleware was made before the logger: it registers the tag when it is made.
type loggerLocalsTag struct {
	middleware *regexp.Regexp
	locals     string
	tag        string
	note       string
}

var loggerLocalsTags = []loggerLocalsTag{
	{
		middleware: requestIDPath, locals: "${locals:requestid}", tag: "${requestid}",
		note: "// TODO: v3's requestid middleware keeps the ID out of Locals: log it with ${requestid}, and make requestid.New before logger.New",
	},
	{
		middleware: basicauthPath, locals: "${locals:username}", tag: "${username}",
		note: "// TODO: v3's basicauth middleware keeps the username out of Locals: log it with ${username}, and make basicauth.New before logger.New",
	},
}

// localsTagOrder is what the project tells of where a middleware is made against the
// logger: whether it is made at all, and in the functions that make both, whether it
// always comes first.
type localsTagOrder struct {
	used, first, after bool
}

func (o localsTagOrder) rename() bool { return o.used && o.first && !o.after }

// MigrateLoggerTags renames logger.TagHeader, which v3 dropped, to TagReqHeader, and the
// tags of a logger format that v3 spells otherwise: ${header:X} is ${reqHeader:X}, and
// v3's logger panics on a format that names a tag it does not know. ${locals:requestid}
// and ${locals:username}, which the requestid and basicauth middlewares filled in v2, are
// ${requestid} and ${username} where the project makes the middleware before the logger,
// which those tags need; elsewhere a note says so. Where the project does not use the
// middleware, the app fills the key itself, and the tag stays. A string is a format in a
// file that imports the logger, or one that holds other tags of the logger.
func MigrateLoggerTags(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	orders := make([]localsTagOrder, len(loggerLocalsTags))
	usesLogger := false
	// The first walk only looks, at the files the filters leave out too: where the
	// middlewares are made decides the formats, and a project that does not import the
	// logger of Fiber has no format of it.
	if err := internal.ReadGoFiles(cwd, func(_, content string) {
		recordLocalsTagOrder(content, orders)
		usesLogger = usesLogger || middlewareImportName(content, "logger") != ""
	}); err != nil {
		return fmt.Errorf("failed to migrate logger tags: %w", err)
	}
	if !usesLogger {
		return nil
	}

	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		return migrateLoggerTagsContent(content, orders)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate logger tags: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating logger tag constants")
	return nil
}

// recordLocalsTagOrder notes, for each middleware of loggerLocalsTags, whether the file
// makes it, and in each function that makes it and the logger, which is made first.
func recordLocalsTagOrder(content string, orders []localsTagOrder) {
	if !strings.Contains(content, "middleware/") {
		return
	}
	src, ok := parseForEdits(content)
	if !ok {
		return
	}
	lg := src.importName(loggerPath)
	for i, lt := range loggerLocalsTags {
		mw := src.importName(lt.middleware)
		if mw == "" {
			continue
		}
		for _, decl := range src.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			var made, logger []token.Pos
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					switch {
					case isPkgSelector(call.Fun, mw, funcNew):
						made = append(made, call.Pos())
					case lg != "" && isPkgSelector(call.Fun, lg, funcNew):
						logger = append(logger, call.Pos())
					}
				}
				return true
			})
			if len(made) == 0 {
				continue
			}
			orders[i].used = true
			for _, l := range logger {
				if made[0] < l {
					orders[i].first = true
				} else {
					orders[i].after = true
				}
			}
		}
	}
}

func migrateLoggerTagsContent(content string, orders []localsTagOrder) string {
	if !strings.Contains(content, "TagHeader") && !strings.Contains(content, "${header:") &&
		!strings.Contains(content, "${locals:") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	lg := src.importName(loggerPath)

	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if lg != "" && isPkgSelector(n, lg, "TagHeader") {
				src.replace(n.Sel, "TagReqHeader")
			}
		case *ast.BasicLit:
			if n.Kind != token.STRING || (lg == "" && !loggerFormatTag.MatchString(n.Value)) {
				return true
			}
			value := strings.ReplaceAll(n.Value, "${header:", "${reqHeader:")
			for i, lt := range loggerLocalsTags {
				if !strings.Contains(value, lt.locals) || !orders[i].used {
					continue
				}
				if orders[i].rename() {
					value = strings.ReplaceAll(value, lt.locals, lt.tag)
				} else {
					src.noteAbove(n, lt.note)
				}
			}
			if value != n.Value {
				src.replace(n, value)
			}
		}
		return true
	})
	return src.apply()
}
