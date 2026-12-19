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

func MigrateCSRFConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	reSession := regexp.MustCompile(`(?m)\s*SessionKey:\s*[^,\n]+,?\s*(//[^\n]*)?\n`)
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		name := middlewareImportName(content, mwCSRF)
		if name == "" {
			return content
		}
		reConfig := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\.Config{`)
		updated := IterateConfigBlocks(content, reConfig, func(cfg string) string {
			cfg = strings.ReplaceAll(cfg, "Expiration:", "IdleTimeout:")
			cfg = reSession.ReplaceAllString(cfg, "")

			return replaceKeyLookup(cfg, func(indent, val, comma, comment, newline string) string {
				var extractor string
				switch {
				case strings.HasPrefix(val, "header:"):
					extractor = fmt.Sprintf("extractors.FromHeader(%q)", strings.TrimPrefix(val, "header:"))
				case strings.HasPrefix(val, "form:"):
					extractor = fmt.Sprintf("extractors.FromForm(%q)", strings.TrimPrefix(val, "form:"))
				case strings.HasPrefix(val, "query:"):
					extractor = fmt.Sprintf("extractors.FromQuery(%q)", strings.TrimPrefix(val, "query:"))
				default:
					return FormatFieldWithComment(indent, "// TODO: migrate KeyLookup", val, "", comment, newline)
				}

				return FormatFieldWithComment(indent, "Extractor", extractor, comma, comment, newline)
			})
		})

		updated = migrateCSRFIdentifiers(updated, name)
		if updated != content && strings.Contains(updated, "extractors.") {
			updated = addImport(updated, extractorsPath)
		}
		return updated
	})
	if err != nil {
		return fmt.Errorf("failed to migrate CSRF configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating CSRF middleware configs")
	return nil
}

// csrfExtractors are the extractors of the csrf middleware of v2, and those of the extractors
// package of v3 that read the same token.
var csrfExtractors = map[string]string{
	"CsrfFromHeader": "FromHeader",
	"CsrfFromQuery":  "FromQuery",
	"CsrfFromParam":  "FromParam",
	"CsrfFromForm":   "FromForm",
	"CsrfFromCookie": "FromCookie",
}

// csrfErrTokenNotFound is the error of the csrf middleware of v3 for a missing token.
const csrfErrTokenNotFound = "ErrTokenNotFound"

// csrfErrors are the errors of the csrf middleware of v2 that v3 spells otherwise: v3
// reports a missing token as ErrTokenNotFound, where v2 passed the error of its extractor.
var csrfErrors = map[string]string{
	"ErrMissingHeader": csrfErrTokenNotFound,
	"ErrMissingQuery":  csrfErrTokenNotFound,
	"ErrMissingParam":  csrfErrTokenNotFound,
	"ErrMissingForm":   csrfErrTokenNotFound,
	"ErrMissingCookie": csrfErrTokenNotFound,
	"ErrNoReferer":     "ErrRefererNotFound",
	"ErrBadReferer":    "ErrRefererNoMatch",
}

// The notes put above the uses of the csrf middleware that v3 changed.
const (
	csrfRefererNote = "// TODO: v3 reports a referer it cannot parse as ErrRefererInvalid and one of another host as ErrRefererNoMatch, where v2 reported both as ErrBadReferer"
	csrfCookieNote  = "// TODO: v3 refuses an Extractor that reads the cookie of the CSRF token itself"
)

// migrateCSRFIdentifiers turns the extractors of the csrf middleware of v2 into those of the
// extractors package, and its errors into those of v3.
func migrateCSRFIdentifiers(content, name string) string {
	if !strings.Contains(content, "CsrfFrom") && !strings.Contains(content, name+".Err") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	parents := src.parents()
	note := func(n ast.Node, text string) {
		for p := parents[n]; p != nil; p = parents[p] {
			switch p.(type) {
			case ast.Stmt, ast.Spec, ast.Decl:
				src.noteAbove(p, text)
				return
			}
		}
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, ok := sel.X.(*ast.Ident)
		if !ok || x.Name != name {
			return true
		}
		if to, ok := csrfExtractors[sel.Sel.Name]; ok {
			src.replace(sel, "extractors."+to)
			if sel.Sel.Name == "CsrfFromCookie" {
				note(sel, csrfCookieNote)
			}
		}
		if to, ok := csrfErrors[sel.Sel.Name]; ok {
			src.replace(sel.Sel, to)
			if sel.Sel.Name == "ErrBadReferer" {
				note(sel, csrfRefererNote)
			}
		}
		return true
	})
	return src.apply()
}
