package v3

import (
	"fmt"
	"go/ast"
	"regexp"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	contribI18nPath    = regexp.MustCompile(`^github\.com/gofiber/contrib/(?:v3/i18n|fiberi18n(?:/v\d+)?)$`)
	contribZerologPath = regexp.MustCompile(`^github\.com/gofiber/contrib/(?:v3/zerolog|fiberzerolog(?:/v\d+)?)$`)
	contribSentryPath  = regexp.MustCompile(`^github\.com/gofiber/contrib/(?:v3/sentry|fibersentry(?:/v\d+)?)$`)
	sentryGoPath       = regexp.MustCompile(`^github\.com/getsentry/sentry-go$`)
	slicesPath         = regexp.MustCompile(`^slices$`)
)

// The notes put above the uses of the modules of contrib whose API v3 changed.
const (
	contribI18nNote    = "// TODO: the i18n of contrib for v3 is no middleware: New makes a translator, which Localize and MustLocalize are methods of"
	contribZerologNote = "// TODO: the zerolog of contrib for v3 has no SkipURIs: skip these paths in Next"
	contribSentryNote  = "// TODO: the sentry of contrib for v3 needs sentry-go v0.46 or later, which has no Scope.SetExtra: use SetAttributes"
)

// MigrateContribAPI migrates the uses of the modules of contrib whose API v3 changed past a
// rename: the SkipURIs of the zerolog middleware, which skipped the middleware for those
// paths, is its Next; and the i18n middleware is a translator, which takes some
// restructuring, so its New, Localize and MustLocalize get a note. The sentry middleware
// needs a sentry-go that has no Scope.SetExtra, whose calls get a note.
func MigrateContribAPI(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateContribAPIContent)
	if err != nil {
		return fmt.Errorf("failed to migrate the APIs of contrib: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating the APIs of contrib that v3 changed")
	return nil
}

func migrateContribAPIContent(content string) string {
	if !strings.Contains(content, "gofiber/contrib") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	i18n := src.importNameAs(contribI18nPath, "fiberi18n")
	zerolog := src.importNameAs(contribZerologPath, "fiberzerolog")
	// the extras of a scope of sentry-go, which the sentry of contrib for v3 is too new for
	sentryExtras := src.importNameAs(contribSentryPath, "fibersentry") != "" && src.importName(sentryGoPath) != ""
	if i18n == "" && zerolog == "" && !sentryExtras {
		return content
	}
	fiber, addFiber := src.fiberName()
	slicesName := src.importName(slicesPath)
	needFiber, needSlices := false, false
	parents := src.parents()
	note := func(n ast.Node, text string) {
		for p := parents[n]; p != nil; p = parents[p] {
			if stmt, ok := p.(ast.Stmt); ok {
				src.noteAbove(stmt, text)
				return
			}
		}
	}

	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sentryExtras {
				switch sel.Sel.Name {
				case "SetExtra", "SetExtras", "RemoveExtra":
					note(n, contribSentryNote)
				}
			}
			if i18n == "" {
				return true
			}
			for _, fn := range []string{funcNew, "Localize", "MustLocalize"} {
				if isPkgSelector(n.Fun, i18n, fn) {
					note(n, contribI18nNote)
				}
			}
		case *ast.CompositeLit:
			if zerolog == "" || !isPkgSelector(n.Type, zerolog, typeConfig) {
				return true
			}
			fields := configFields(n)
			i, ok := fields["SkipURIs"]
			if !ok {
				return true
			}
			if _, hasNext := fields["Next"]; hasNext {
				src.noteAbove(n.Elts[i], contribZerologNote)
				return true
			}
			if slicesName == "" {
				slicesName, needSlices = "slices", true
			}
			needFiber = true
			paths := src.text(fieldValue(n, i))
			c := unusedName(paths, "c", "ctx", "fc")
			src.replace(n.Elts[i], fmt.Sprintf("Next: func(%[1]s %[2]s.Ctx) bool { return %[3]s.Contains(%[4]s, %[1]s.Path()) }",
				c, fiber, slicesName, paths))
		}
		return true
	})

	out := src.apply()
	if needSlices && out != content {
		out = addImport(out, "slices")
	}
	if needFiber && addFiber && out != content {
		out = addImport(out, fiberV3Path)
	}
	return out
}
