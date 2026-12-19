package v3

import (
	"fmt"
	"go/ast"
	"regexp"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// pasetoImportPath matches the paseto middleware of contrib, before and after its move to the
// module of v3.
var pasetoImportPath = regexp.MustCompile(`^github\.com/gofiber/contrib/(?:v\d+/)?paseto(?:/v\d+)?$`)

// pasetoName is the name of the package of the paseto middleware.
const pasetoName = "pasetoware"

// pasetoLookups are the constants of v2 that named the source of a token.
var pasetoLookups = map[string]string{
	"LookupHeader": sourceHeader,
	"LookupQuery":  sourceQuery,
	"LookupParam":  sourceParam,
	"LookupCookie": sourceCookie,
}

// MigratePasetoExtractor turns the TokenLookup and TokenPrefix of a config of the paseto
// middleware of contrib into the Extractor of v3, which reads the same token from the
// request, and renames ErrIncorrectTokenPrefix: v3 reports a missing prefix as
// ErrMissingToken.
func MigratePasetoExtractor(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migratePasetoExtractorContent)
	if err != nil {
		return fmt.Errorf("failed to migrate paseto extractor config: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating paseto middleware configs")
	return nil
}

func migratePasetoExtractorContent(content string) string {
	if !strings.Contains(content, "paseto") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	name := src.importNameAs(pasetoImportPath, pasetoName)
	if name == "" {
		return content
	}

	needExtractors := false
	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && x.Name == name && n.Sel.Name == "ErrIncorrectTokenPrefix" {
				src.replace(n.Sel, "ErrMissingToken")
			}
		case *ast.CompositeLit:
			if isPkgSelector(n.Type, name, typeConfig) && migratePasetoConfig(src, n, name) {
				needExtractors = true
			}
		}
		return true
	})

	out := src.apply()
	if needExtractors {
		out = addImport(out, extractorsPath)
	}
	return out
}

// migratePasetoConfig replaces the TokenLookup and the TokenPrefix of a config by its
// Extractor, or by a note where the migration cannot tell what they read. v2 read the whole
// Authorization header by default, where v3 reads a Bearer token, so a config that set
// neither gets the Extractor that reads the whole header. It reports whether it wrote an
// Extractor.
func migratePasetoConfig(src *sourceEdits, lit *ast.CompositeLit, name string) bool {
	fields := configFields(lit)
	if _, ok := fields[fieldExtractor]; ok {
		return false // a config of v3
	}
	lookupIdx, hasLookup := fields["TokenLookup"]
	prefixIdx, hasPrefix := fields["TokenPrefix"]
	if !hasLookup && !hasPrefix {
		if hasLookupNote(src, lit) {
			return false // the note of an earlier run stands for the TokenLookup it could not read
		}
		src.appendElement(lit, fieldExtractor+`: extractors.FromAuthHeader("")`)
		return true
	}

	var lookup, prefix ast.Expr
	if hasLookup {
		lookup = fieldValue(lit, lookupIdx)
	}
	if hasPrefix {
		prefix = fieldValue(lit, prefixIdx)
	}
	extractor, note := pasetoExtractor(src, name, lookup, prefix)

	host := prefixIdx
	if hasLookup {
		host = lookupIdx
	}
	src.editElements(lit, func(i int) elementEdit {
		switch {
		case i == host && extractor != "":
			return elementEdit{text: fieldExtractor + ": " + extractor}
		case i == host:
			return elementEdit{drop: true, note: note}
		case (hasLookup && i == lookupIdx) || (hasPrefix && i == prefixIdx):
			return elementEdit{drop: true}
		}
		return elementEdit{}
	})
	return extractor != ""
}

// hasLookupNote reports whether lit holds the note that the migration of a TokenLookup it
// could not read left in its place.
func hasLookupNote(src *sourceEdits, lit *ast.CompositeLit) bool {
	for _, group := range src.file.Comments {
		if group.Pos() < lit.Lbrace || group.End() > lit.Rbrace {
			continue
		}
		for _, c := range group.List {
			if strings.HasPrefix(c.Text, todoLookup) {
				return true
			}
		}
	}
	return false
}

// pasetoExtractor returns the Extractor that reads what the TokenLookup and the TokenPrefix
// of v2 read, either of which may be nil, or a note when it cannot tell. v2 cut the prefix
// from the token wherever it came from; only the extractor of the Authorization header of v3
// cuts one.
func pasetoExtractor(src *sourceEdits, name string, lookup, prefix ast.Expr) (extractor, note string) {
	source, key := sourceHeader, authHeaderName
	if lookup != nil {
		arr, ok := lookup.(*ast.CompositeLit)
		if !ok || len(arr.Elts) != 2 {
			return "", todoLookup + src.text(lookup)
		}
		s, ok := pasetoSource(arr.Elts[0], name)
		if !ok {
			return "", todoLookup + src.text(lookup)
		}
		k, ok := stringValue(arr.Elts[1])
		if !ok {
			return "", todoLookup + src.text(lookup)
		}
		if s != "" {
			source = s
		}
		if k != "" {
			key = k
		}
	}

	prefixArg := `""`
	if prefix != nil {
		if v, ok := stringValue(prefix); !ok {
			prefixArg = src.text(prefix)
		} else if v != "" {
			prefixArg = strconv.Quote(v)
		}
	}

	var fn string
	switch source {
	case sourceHeader:
		if strings.EqualFold(key, authHeaderName) {
			return "extractors.FromAuthHeader(" + prefixArg + ")", ""
		}
		fn = "FromHeader"
	case sourceQuery:
		fn = "FromQuery"
	case sourceParam:
		fn = "FromParam"
	case sourceCookie:
		fn = "FromCookie"
	default:
		return "", todoLookup + src.text(lookup)
	}
	if prefixArg != `""` {
		lookupText := "the default TokenLookup"
		if lookup != nil {
			lookupText = src.text(lookup)
		}
		return "", fmt.Sprintf("%s%s with TokenPrefix %s: v2 cut the prefix from the token, which extractors.%s does not",
			todoLookup, lookupText, prefixArg, fn)
	}
	return "extractors." + fn + "(" + strconv.Quote(key) + ")", ""
}

// pasetoSource returns the source of a token that e names, a literal or a constant of v2,
// "" for the default.
func pasetoSource(e ast.Expr, name string) (string, bool) {
	if v, ok := stringValue(e); ok {
		return v, true
	}
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok || x.Name != name {
		return "", false
	}
	source, ok := pasetoLookups[sel.Sel.Name]
	return source, ok
}
