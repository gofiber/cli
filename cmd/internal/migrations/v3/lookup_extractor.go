package v3

import (
	"fmt"
	"go/ast"
	"strconv"
	"strings"
)

const (
	extractorsPath = "github.com/gofiber/fiber/v3/extractors"
	fieldExtractor = "Extractor"
	authHeaderName = "Authorization"
)

// The sources of a token that a lookup of v2, such as the KeyLookup of keyauth, named.
const (
	sourceHeader = "header"
	sourceQuery  = "query"
	sourceParam  = "param"
	sourceCookie = "cookie"
	sourceForm   = "form"
)

// migrateLookupFields replaces the lookup and the scheme fields of a config of v2, such as
// the TokenLookup and the AuthScheme of jwt or the KeyLookup and the AuthScheme of keyauth,
// by the Extractor that reads the same token, or by a note where the migration cannot tell
// what they read. It reports whether it wrote an Extractor.
func migrateLookupFields(src *sourceEdits, lit *ast.CompositeLit, lookupField, schemeField string) bool {
	fields := configFields(lit)
	lookupIdx, hasLookup := fields[lookupField]
	schemeIdx, hasScheme := fields[schemeField]
	if !hasLookup && !hasScheme {
		return false
	}

	var lookup, scheme ast.Expr
	if hasLookup {
		lookup = fieldValue(lit, lookupIdx)
	}
	if hasScheme {
		scheme = fieldValue(lit, schemeIdx)
	}
	extractor, note := lookupExtractor(src, lookupField, lookup, scheme)

	host := schemeIdx
	if hasLookup {
		host = lookupIdx
	}
	src.editElements(lit, func(i int) elementEdit {
		switch {
		case i == host && extractor != "":
			return elementEdit{text: fieldExtractor + ": " + extractor}
		case i == host:
			return elementEdit{drop: true, note: note}
		case (hasLookup && i == lookupIdx) || (hasScheme && i == schemeIdx):
			return elementEdit{drop: true}
		}
		return elementEdit{}
	})
	return extractor != ""
}

// lookupExtractor returns the Extractor that reads what a lookup and a scheme of v2 read,
// either of which may be nil, or a note when it cannot tell. v2 cut the AuthScheme from a
// header, and took Bearer for the scheme only when the config set neither a scheme nor a
// lookup; so a lookup without a scheme read the whole header.
func lookupExtractor(src *sourceEdits, lookupField string, lookup, scheme ast.Expr) (extractor, note string) {
	todoLookup := "// TODO: migrate " + lookupField + ": "
	lookupText := ""
	if lookup != nil {
		v, ok := stringValue(lookup)
		if !ok {
			return "", todoLookup + src.text(lookup)
		}
		lookupText = v
	}
	defaultLookup := lookupText == ""
	if defaultLookup {
		lookupText = sourceHeader + ":" + authHeaderName
	}

	schemeArg := `""`
	if scheme != nil {
		if v, ok := stringValue(scheme); !ok {
			schemeArg = src.text(scheme)
		} else if v != "" {
			schemeArg = strconv.Quote(v)
		}
	}
	if schemeArg == `""` && defaultLookup {
		schemeArg = `"Bearer"`
	}

	var parts []string
	for part := range strings.SplitSeq(lookupText, ",") {
		source, key, found := strings.Cut(strings.TrimSpace(part), ":")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return "", todoLookup + src.text(lookup)
		}
		switch source {
		case sourceHeader:
			switch {
			case strings.EqualFold(key, authHeaderName):
				parts = append(parts, "extractors.FromAuthHeader("+schemeArg+")")
			case schemeArg != `""`:
				return "", fmt.Sprintf("%s%s with AuthScheme %s: v2 cut the scheme from the header, which extractors.FromHeader does not",
					todoLookup, src.text(lookup), schemeArg)
			default:
				parts = append(parts, "extractors.FromHeader("+strconv.Quote(key)+")")
			}
		case sourceQuery:
			parts = append(parts, "extractors.FromQuery("+strconv.Quote(key)+")")
		case sourceParam:
			parts = append(parts, "extractors.FromParam("+strconv.Quote(key)+")")
		case sourceCookie:
			parts = append(parts, "extractors.FromCookie("+strconv.Quote(key)+")")
		case sourceForm:
			parts = append(parts, "extractors.FromForm("+strconv.Quote(key)+")")
		default:
			return "", todoLookup + src.text(lookup)
		}
	}
	if len(parts) == 1 {
		return parts[0], ""
	}
	return "extractors.Chain(" + strings.Join(parts, ", ") + ")", ""
}
