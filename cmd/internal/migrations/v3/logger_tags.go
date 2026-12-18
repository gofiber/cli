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
	// loggerTagRenames are the tags of v2 that are spelled otherwise in v3: the header tag,
	// and the values that the requestid and basicauth middlewares kept in Locals under
	// their default keys, which are tags of their own in v3.
	loggerTagRenames = strings.NewReplacer(
		"${header:", "${reqHeader:",
		"${locals:requestid}", "${requestid}",
		"${locals:username}", "${username}",
	)
)

// MigrateLoggerTags renames logger.TagHeader, which v3 dropped, to TagReqHeader, and the
// tags of a logger format that v3 spells otherwise: ${header:X} is ${reqHeader:X}, and
// v3's logger panics on a format that names a tag it does not know. A string is a format
// in a file that imports the logger, or one that holds other tags of the logger.
func MigrateLoggerTags(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateLoggerTagsContent)
	if err != nil {
		return fmt.Errorf("failed to migrate logger tags: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating logger tag constants")
	return nil
}

func migrateLoggerTagsContent(content string) string {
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
			if renamed := loggerTagRenames.Replace(n.Value); renamed != n.Value {
				src.replace(n, renamed)
			}
		}
		return true
	})
	return src.apply()
}
