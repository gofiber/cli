package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

// jwtImportPath matches the jwt middleware of contrib, before and after its move to the
// module of v3, and the standalone jwt modules of the v2 era.
var jwtImportPath = regexp.MustCompile(`^github\.com/gofiber/(?:contrib(?:/v\d+)?/)?jwt(?:/v\d+)?$`)

// golangJWTNote is put above the import of golang-jwt v4 that becomes one of v5.
const golangJWTNote = "// TODO: the jwt of contrib for v3 gives a token of golang-jwt v5: check the changes of v5 to this code"

const (
	extractorsPath = "github.com/gofiber/fiber/v3/extractors"
	fieldExtractor = "Extractor"
	authHeaderName = "Authorization"
	todoLookup     = "// TODO: migrate TokenLookup: "
)

// The sources of a token that a TokenLookup of v2 named.
const (
	sourceHeader = "header"
	sourceQuery  = "query"
	sourceParam  = "param"
	sourceCookie = "cookie"
	sourceForm   = "form"
)

// MigrateJWTExtractor turns the TokenLookup and AuthScheme of a config of the jwt middleware
// of contrib into the Extractor of v3, which reads the same token from the request, and
// renames ErrJWTMissingOrMalformed, which v3 calls ErrMissingToken.
func MigrateJWTExtractor(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateJWTExtractorContent)
	if err != nil {
		return fmt.Errorf("failed to migrate jwt extractor config: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating jwt middleware configs")
	return nil
}

func migrateJWTExtractorContent(content string) string {
	if !strings.Contains(content, "jwt") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	name := src.importNameAs(jwtImportPath, legacyJWTName)
	if name == "" {
		return content
	}

	// the jwt of contrib for v3 gives a token of golang-jwt v5
	for _, spec := range src.file.Imports {
		if spec.Path.Value == `"github.com/golang-jwt/jwt/v4"` {
			src.replace(spec.Path, `"github.com/golang-jwt/jwt/v5"`)
			src.noteAbove(spec, golangJWTNote)
		}
	}

	parents := src.parents()
	needExtractors := false
	ast.Inspect(src.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			x, ok := n.X.(*ast.Ident)
			if !ok || x.Name != name || n.Sel.Name != "ErrJWTMissingOrMalformed" {
				return true
			}
			// v3 passes the error of the Extractor to the ErrorHandler for a missing
			// token; ErrMissingToken only holds the message its default ErrorHandler sends
			if comparedError(parents, n) {
				src.replace(n, "extractors.ErrNotFound")
				needExtractors = true
			} else {
				src.replace(n.Sel, "ErrMissingToken")
			}
		case *ast.CompositeLit:
			if isPkgSelector(n.Type, name, typeConfig) && migrateJWTConfig(src, n, name) {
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

// configFields returns the index in lit of each field that its elements set.
func configFields(lit *ast.CompositeLit) map[string]int {
	fields := map[string]int{}
	for i, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); ok {
			fields[key.Name] = i
		}
	}
	return fields
}

// fieldValue returns the value the element at i of lit sets.
func fieldValue(lit *ast.CompositeLit, i int) ast.Expr {
	return lit.Elts[i].(*ast.KeyValueExpr).Value //nolint:errcheck,forcetypeassert // configFields found it
}

// stringValue returns the string a literal holds.
func stringValue(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	return v, err == nil
}

// comparedError reports whether the error e names is compared with another, itself or its
// message: with == or !=, in a case of a switch, or by errors.Is.
func comparedError(parents map[ast.Node]ast.Node, e ast.Expr) bool {
	var n ast.Node = e
	if sel, ok := parents[n].(*ast.SelectorExpr); ok && sel.Sel.Name == "Error" {
		if call, ok := parents[sel].(*ast.CallExpr); ok && call.Fun == sel {
			n = call
		}
	}
	switch p := parents[n].(type) {
	case *ast.BinaryExpr:
		return p.Op == token.EQL || p.Op == token.NEQ
	case *ast.CaseClause:
		return true
	case *ast.CallExpr:
		fn, ok := p.Fun.(*ast.SelectorExpr)
		if !ok || fn.Sel.Name != "Is" {
			return false
		}
		x, ok := fn.X.(*ast.Ident)
		return ok && x.Name == "errors"
	}
	return false
}

// migrateJWTConfig replaces the TokenLookup and the AuthScheme of a config by its Extractor,
// or by a note where the migration cannot tell what they read, and puts a note above its
// ErrorHandler. It reports whether it wrote an Extractor.
func migrateJWTConfig(src *sourceEdits, lit *ast.CompositeLit, name string) bool {
	fields := configFields(lit)
	if i, ok := fields[fieldFilter]; ok {
		// Filter skipped the middleware when it returned true, as Next does
		src.replace(lit.Elts[i].(*ast.KeyValueExpr).Key, "Next") //nolint:errcheck,forcetypeassert // configFields found it
	}
	if i, ok := fields["ErrorHandler"]; ok {
		src.noteAbove(lit.Elts[i], fmt.Sprintf("// TODO: v3 passes extractors.ErrNotFound to the ErrorHandler when the request has no token, where v2 passed %s.ErrJWTMissingOrMalformed", name))
	}
	return migrateLookupFields(src, lit, "TokenLookup", "AuthScheme", legacyJWTFields(src, lit, name))
}

// legacyJWTFields returns the changes to the fields of a config of the standalone jwt
// module of the v2 era, which took the key and its method apart where the jwt of contrib
// takes a SigningKey that holds both, and its key sets as KeySetURL and KeySetURLs. A
// SigningKey is of that module when the config has a SigningMethod, or when it is a []byte.
func legacyJWTFields(src *sourceEdits, lit *ast.CompositeLit, name string) map[int]elementEdit {
	fields := configFields(lit)
	more := map[int]elementEdit{}
	methodIdx, hasMethod := fields["SigningMethod"]
	if i, ok := fields["SigningKey"]; ok {
		v := fieldValue(lit, i)
		if !isPkgSelector(compositeType(v), name, "SigningKey") && (hasMethod || isByteSlice(v)) {
			inner := "Key: " + src.text(v)
			if hasMethod {
				inner = "JWTAlg: " + src.text(fieldValue(lit, methodIdx)) + ", " + inner
				more[methodIdx] = elementEdit{drop: true}
			}
			more[i] = elementEdit{text: "SigningKey: " + name + ".SigningKey{" + inner + "}"}
		}
	}
	if i, ok := fields["KeySetURL"]; ok {
		more[i] = elementEdit{text: "JWKSetURLs: []string{" + src.text(fieldValue(lit, i)) + "}"}
	}
	if i, ok := fields["KeySetURLs"]; ok {
		more[i] = elementEdit{text: "JWKSetURLs: " + src.text(fieldValue(lit, i))}
	}
	return more
}

// compositeType returns the type of the literal e, or of the literal e points at; nil for
// another expression.
func compositeType(e ast.Expr) ast.Expr {
	if u, ok := e.(*ast.UnaryExpr); ok {
		e = u.X
	}
	if lit, ok := e.(*ast.CompositeLit); ok {
		return lit.Type
	}
	return nil
}

// isByteSlice reports whether e is a []byte: a conversion to one, or a literal of one.
func isByteSlice(e ast.Expr) bool {
	var t ast.Expr
	switch v := e.(type) {
	case *ast.CallExpr:
		t = v.Fun
	case *ast.CompositeLit:
		t = v.Type
	}
	arr, ok := t.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return false
	}
	id, ok := arr.Elt.(*ast.Ident)
	return ok && id.Name == "byte"
}

// migrateLookupFields replaces the lookup and the scheme fields of a config of v2, such as
// the TokenLookup and the AuthScheme of jwt or the KeyLookup and the AuthScheme of keyauth,
// by the Extractor that reads the same token, or by a note where the migration cannot tell
// what they read. It reports whether it wrote an Extractor.
func migrateLookupFields(src *sourceEdits, lit *ast.CompositeLit, lookupField, schemeField string, more map[int]elementEdit) bool {
	fields := configFields(lit)
	lookupIdx, hasLookup := fields[lookupField]
	schemeIdx, hasScheme := fields[schemeField]
	if !hasLookup && !hasScheme {
		if len(more) > 0 {
			src.editElements(lit, func(i int) elementEdit { return more[i] })
		}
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
		return more[i]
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
