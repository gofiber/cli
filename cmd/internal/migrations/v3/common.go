package v3

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	hexRe = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	b64Re = regexp.MustCompile(`^[A-Za-z0-9+/]{43}=?$`)
)

// commentRanges returns the offsets of the comments of src, a piece of Go code, from the start
// of each comment to its end.
func commentRanges(src string) [][2]int {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, []byte(src), nil, scanner.ScanComments)
	var ranges [][2]int
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return ranges
		}
		if tok == token.COMMENT {
			start := file.Offset(pos)
			ranges = append(ranges, [2]int{start, start + len(lit)})
		}
	}
}

func isIdentifierChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_'
}

// skipCommaSuffix advances the index past a comma and any trailing
// whitespace, comments, or newline characters.
func skipCommaSuffix(src string, i int) int {
	i++
	for i < len(src) {
		switch src[i] {
		case ' ', '\t':
			i++
		case '/':
			if i+1 < len(src) {
				if src[i+1] == '/' { // line comment
					i += 2
					for i < len(src) && src[i] != '\n' {
						i++
					}
					if i < len(src) {
						return i + 1
					}
					return i
				}
				if src[i+1] == '*' { // block comment
					i += 2
					for i+1 < len(src) && (src[i] != '*' || src[i+1] != '/') {
						i++
					}
					if i+1 < len(src) {
						i += 2
						continue
					}
					return i
				}
			}
			return i
		case '\n':
			return i + 1
		default:
			return i
		}
	}
	return i
}

// removeConfigField deletes a field assignment from a struct literal. It
// handles nested parentheses and braces so it can process complex values like
// multi-line function literals or function calls with arguments that contain
// commas.
func removeConfigField(src, field string) string {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(field) + `:\s*`)
	for {
		loc := re.FindStringIndex(src)
		if loc == nil {
			break
		}

		start := loc[0]
		leadComma := false
		// include any leading whitespace and comma, but keep the preceding
		// newline intact so that formatting is preserved for the previous
		// field when the target field is removed.
		for start > 0 {
			switch src[start-1] {
			case ' ', '\t':
				start--
			case ',':
				leadComma = true
				start--
				for start > 0 && (src[start-1] == ' ' || src[start-1] == '\t') {
					start--
				}
				goto leadDone
			default:
				goto leadDone
			}
		}
	leadDone:

		i := loc[1]
		depth := 0
		inString := false
		for i < len(src) {
			ch := src[i]
			if inString {
				if ch == '\\' && i+1 < len(src) {
					i += 2
					continue
				}
				if ch == '"' {
					inString = false
				}
				i++
				continue
			}

			switch ch {
			case '"':
				inString = true
			case '(', '{', '[':
				depth++
			case ')', '}', ']':
				if depth > 0 {
					depth--
					i++
					continue
				}
				if ch == '}' {
					src = src[:start] + src[i:]
					goto nextField
				}
			case ',':
				if depth > 0 {
					i++
					continue
				}
				i = skipCommaSuffix(src, i)
				if leadComma {
					// fields on both sides: keep the leading comma as separator
					start = loc[0]
				}
				src = src[:start] + src[i:]
				goto nextField
			case '\n':
				if depth > 0 {
					i++
					continue
				}
				i++
				src = src[:start] + src[i:]
				goto nextField
			default:
			}
			i++
		}
		src = src[:start]
	nextField:
	}
	return src
}

// replaceKeyLookup searches a struct literal for a KeyLookup field and invokes
// fn with the parsed components. If fn returns an empty string, the field is
// removed entirely.
func replaceKeyLookup(src string, fn func(indent, val, comma, comment, newline string) string) string {
	return replaceStringField(src, "KeyLookup", fn)
}

func replaceStringField(src, field string, fn func(indent, val, comma, comment, newline string) string) string {
	return replaceFieldImpl(src, field, true, fn)
}

func replaceField(src, field string, fn func(indent, val, comma, comment, newline string) string) string {
	return replaceFieldImpl(src, field, false, fn)
}

func replaceFieldImpl(src, field string, unquote bool, fn func(indent, val, comma, comment, newline string) string) string {
	re := regexp.MustCompile(regexp.QuoteMeta(field) + `:\s*`)
	comments := commentRanges(src)
	var b strings.Builder
	pos := 0

	for {
		loc := re.FindStringIndex(src[pos:])
		if loc == nil {
			break
		}
		loc[0] += pos
		loc[1] += pos
		// the name in a comment, such as the note of an earlier run, or the end of a longer
		// name is no field
		if (loc[0] > 0 && isIdentifierChar(src[loc[0]-1])) || slices.ContainsFunc(comments, func(r [2]int) bool {
			return loc[0] >= r[0] && loc[0] < r[1]
		}) {
			// past the name and its colon only: the white space behind them may hold the
			// indentation of the next field
			end := loc[0] + len(field) + 1
			b.WriteString(src[pos:end]) //nolint:errcheck // WriteString never returns an error
			pos = end
			continue
		}

		start := loc[0]
		valStart := loc[1]

		prefix := ""
		prefixStart := start
		if prefixStart > 0 && (src[prefixStart-1] == '{' || src[prefixStart-1] == ',') {
			prefix = string(src[prefixStart-1])
			prefixStart--
		}

		indentStart := prefixStart
		for indentStart > 0 && (src[indentStart-1] == ' ' || src[indentStart-1] == '\t') {
			indentStart--
		}
		indent := src[indentStart:prefixStart]

		b.WriteString(src[pos:indentStart]) //nolint:errcheck // WriteString never returns an error

		i := valStart
		depth := 0
		inString := false
		comma := ""
		newline := ""
		for i < len(src) {
			ch := src[i]
			if inString {
				if ch == '\\' && i+1 < len(src) {
					i += 2
					continue
				}
				if ch == '"' {
					inString = false
				}
				i++
				continue
			}

			switch ch {
			case '"':
				inString = true
			case '(', '{', '[':
				depth++
			case ')', ']':
				if depth > 0 {
					depth--
				}
			case '}':
				if depth == 0 {
					goto endValue
				}
				depth--
			case ',':
				if depth == 0 {
					comma = ","
					suffixStart := i
					i = skipCommaSuffix(src, i)
					if strings.Contains(src[suffixStart:i], "\n") {
						newline = "\n"
					}
					goto endValue
				}
			case '\n':
				if depth == 0 {
					newline = "\n"
					i++
					goto endValue
				}
			default:
			}
			i++
		}

	endValue:
		end := i
		val := strings.TrimSpace(src[valStart:end])
		val, comment := ExtractCommentAndValue(val)

		if strings.HasSuffix(val, ",") {
			if comma == "" {
				comma = ","
			}
			val = strings.TrimSpace(strings.TrimSuffix(val, ","))
		}

		if unquote {
			uq, err := strconv.Unquote(val)
			if err != nil {
				comment = normalizeMigrationComment(comment, false)
				replacement := fmt.Sprintf("%s%s// TODO: migrate %s: %s", prefix, indent, field, val)
				if comment != "" {
					replacement = fmt.Sprintf("%s %s", replacement, comment)
				}
				replacement += newline
				b.WriteString(replacement) //nolint:errcheck // WriteString never returns an error
				pos = end
				continue
			}
			val = uq
		}

		repl := fn(indent, val, comma, comment, newline)
		var replacement string
		if repl == "" {
			if comment != "" {
				replacement = fmt.Sprintf("%s%s%s%s", prefix, indent, comment, newline)
			} else {
				replacement = prefix + newline
			}
		} else {
			replacement = prefix + repl
		}

		b.WriteString(replacement) //nolint:errcheck // WriteString never returns an error
		pos = end
	}

	b.WriteString(src[pos:]) //nolint:errcheck // WriteString never returns an error
	return b.String()
}

func collectAliases(content string, reImport *regexp.Regexp, defaults []string) []string {
	aliases := map[string]struct{}{}
	for _, m := range reImport.FindAllStringSubmatch(content, -1) {
		alias := strings.TrimSpace(m[1])
		if alias == "" {
			for _, d := range defaults {
				aliases[d] = struct{}{}
			}
			continue
		}
		aliases[alias] = struct{}{}
	}

	result := make([]string, 0, len(aliases))
	for alias := range aliases {
		result = append(result, alias)
	}
	slices.Sort(result)
	return result
}

// splitArgs splits a comma-separated argument list into its individual arguments
// while respecting nested parentheses, brackets, and braces as well as quoted
// strings. It returns the trimmed arguments without altering inner spacing.
func splitArgs(src string) []string {
	var args []string
	depthPar, depthBrk, depthBrc := 0, 0, 0
	inStr := false
	var quote byte
	start := 0

	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inStr {
			if ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				inStr = false
			}
			continue
		}

		switch ch {
		case '"', '\'', '`':
			inStr = true
			quote = ch
		case '(':
			depthPar++
		case ')':
			if depthPar > 0 {
				depthPar--
			}
		case '[':
			depthBrk++
		case ']':
			if depthBrk > 0 {
				depthBrk--
			}
		case '{':
			depthBrc++
		case '}':
			if depthBrc > 0 {
				depthBrc--
			}
		case ',':
			if depthPar == 0 && depthBrk == 0 && depthBrc == 0 {
				args = append(args, strings.TrimSpace(src[start:i]))
				start = i + 1
			}
		default:
		}
	}

	args = append(args, strings.TrimSpace(src[start:]))
	return args
}

// extractCall returns the index just after the closing parenthesis of the call
// that starts at start and the argument substring within the parentheses. It
// assumes that start points to the first character after the opening
// parenthesis.
func extractCall(src string, start int) (int, string) {
	depth := 1
	inStr := false
	var quote byte

	for i := start; i < len(src); i++ {
		ch := src[i]
		if inStr {
			if ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				inStr = false
			}
			continue
		}

		switch ch {
		case '"', '\'', '`':
			inStr = true
			quote = ch
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1, src[start:i]
			}
		default:
		}
	}
	return len(src), src[start:]
}

// extractBlock returns the index just after the closing delimiter that matches
// the opening delimiter at the start position. Start must point to the first
// character after the opening delimiter. It handles nested delimiters, quoted
// strings and comments.
func extractBlock(src string, start int, open, closeDelim byte) int {
	depth := 1
	inStr := false
	var quote byte

	for i := start; i < len(src); i++ {
		ch := src[i]
		if inStr {
			if ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				inStr = false
			}
			continue
		}

		switch ch {
		case '"', '\'', '`':
			inStr = true
			quote = ch
		case '/':
			i = commentEnd(src, i)
		case open:
			depth++
		case closeDelim:
			depth--
			if depth == 0 {
				return i + 1
			}
		default:
		}
	}
	return len(src)
}

// commentEnd returns the index of the last byte of the comment starting at i,
// or i when none starts there: its quotes and delimiters are not code.
func commentEnd(src string, i int) int {
	rest := src[i:]
	switch {
	case strings.HasPrefix(rest, "//"):
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			return i + nl
		}
	case strings.HasPrefix(rest, "/*"):
		if closing := strings.Index(rest[2:], "*/"); closing >= 0 {
			return i + closing + 3
		}
	default:
		return i
	}
	return len(src) - 1
}

// identHasTypePattern reports whether the identifier is declared with a type that the
// regular expression typ matches.
func identHasTypePattern(src, ident, typ string) bool {
	re := regexp.MustCompile(fmt.Sprintf(`\b%[1]s\s*\*?%[2]s\b`, regexp.QuoteMeta(ident), typ))
	return re.MatchString(src)
}

// middlewareImportName returns the name content gives the middleware of Fiber named mw, at
// any major version, or "" when it does not import it, or only for its side effects. A
// migration that finds the config of a middleware by its text changes only such a file, and
// the configs under that name: the app may have a package of the same name.
func parseMiddlewareImports(content string) *ast.File {
	f, err := parser.ParseFile(token.NewFileSet(), "", content, parser.ImportsOnly)
	if err != nil && (f == nil || len(f.Imports) == 0) {
		if wrapped, wrapErr := parser.ParseFile(token.NewFileSet(), "", "package p\n"+content, parser.ImportsOnly); wrapErr == nil || (wrapped != nil && len(wrapped.Imports) > 0) {
			return wrapped
		}
	}
	return f
}

func matchesFiberMiddlewareImport(importPath, mw string) bool {
	rest, ok := strings.CutPrefix(importPath, "github.com/gofiber/fiber/v")
	if !ok {
		return false
	}
	digits := 0
	for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
		digits++
	}
	return digits > 0 && rest[digits:] == "/middleware/"+mw
}

func middlewareImportName(content, mw string) string {
	f := parseMiddlewareImports(content)
	if f == nil {
		return ""
	}
	for _, spec := range f.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !matchesFiberMiddlewareImport(importPath, mw) {
			continue
		}
		if spec.Name != nil {
			if spec.Name.Name == "_" || spec.Name.Name == "." {
				continue
			}
			return spec.Name.Name
		}
		return mw
	}
	return ""
}

// reFiberImport matches the import of the package of Fiber itself, at any major version.
var reFiberImport = regexp.MustCompile(`"github\.com/gofiber/fiber/v\d+"`)

// importsFiber reports whether src imports the package of Fiber itself: a migration that
// finds a call by the name of its method, which another type may have too, changes only
// such a file.
func importsFiber(src string) bool {
	return reFiberImport.MatchString(src)
}

// fiberPackages returns the directories under cwd that hold a Go file that imports Fiber
// itself: a file of such a package may use an app of Fiber that another file of it made,
// without importing Fiber. The files that the filters of the migration leave out count too.
func fiberPackages(cwd string) (map[string]bool, error) {
	dirs := map[string]bool{}
	if err := internal.ReadGoFiles(cwd, func(rel, content string) {
		if importsFiber(content) {
			dirs[filepath.Dir(rel)] = true
		}
	}); err != nil {
		return nil, fmt.Errorf("find the packages that import fiber: %w", err)
	}
	return dirs, nil
}

// reFiberImportName matches an import of Fiber under a name of its own.
var reFiberImportName = regexp.MustCompile(`(?m)^\s*(?:import\s+)?([A-Za-z_]\w*)\s+"github\.com/gofiber/fiber/v\d+"`)

// fiberQualifier returns a regular expression of the names src gives Fiber: fiber, and the
// name of an import of Fiber under another one.
func fiberQualifier(src string) string {
	names := []string{defaultFiberName}
	for _, m := range reFiberImportName.FindAllStringSubmatch(src, -1) {
		if m[1] != "_" && !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	return "(?:" + strings.Join(names, "|") + ")"
}

// identHasFiberType reports whether the identifier is declared with the type typ of Fiber,
// under any name src gives Fiber.
func identHasFiberType(src, ident, typ string) bool {
	return identHasTypePattern(src, ident, fiberQualifier(src)+`\.`+regexp.QuoteMeta(typ))
}

// identAssignedFrom reports whether the identifier is assigned from a function
// matching the provided pattern.
func identAssignedFrom(src, ident, fnPattern string) bool {
	re := regexp.MustCompile(fmt.Sprintf(`\b%[1]s\s*:?[=]\s*%[2]s`, regexp.QuoteMeta(ident), fnPattern))
	return re.MatchString(src)
}

// isFiberApp reports whether ident references a Fiber application instance.
func isFiberApp(src, ident string) bool {
	if identHasFiberType(src, ident, "App") {
		return true
	}
	return identAssignedFrom(src, ident, fiberQualifier(src)+`\.New\(`)
}

// isFiberGroup reports whether ident references a Fiber route group.
func isFiberGroup(src, ident string) bool {
	if identHasFiberType(src, ident, "Group") {
		return true
	}
	return identAssignedFrom(src, ident, "\\w+\\.Group\\(")
}

// isFiberRouter reports whether ident implements a Fiber routing interface or
// is a concrete router such as an App or Group.
func isFiberRouter(src, ident string) bool {
	if identHasFiberType(src, ident, "Router") || identHasFiberType(src, ident, "Registering") {
		return true
	}
	return isFiberApp(src, ident) || isFiberGroup(src, ident)
}

// isFiberCtx reports whether ident references a Fiber request context.
func isFiberCtx(src, ident string) bool {
	return identHasFiberType(src, ident, "Ctx")
}

func addImport(content, path string) string {
	return addImportSpec(content, "", path)
}

// addImportSpec adds an import of path, under name unless it is "", to the imports of
// content: in an import block, next to the import that shares the most leading elements of
// its path, or after the imports of the standard library for one of it, so that the import
// joins the group it belongs to.
func addImportSpec(content, name, path string) string {
	spec := strconv.Quote(path)
	raw := "`" + path + "`"
	if name != "" {
		spec = name + " " + spec
		raw = name + " " + raw
	}
	if strings.Contains(content, spec) || strings.Contains(content, raw) {
		return content
	}

	if idx := strings.Index(content, "import (\n"); idx != -1 {
		blockStart := idx + len("import (\n")
		blockLen := strings.Index(content[blockStart:], "\n)")
		if blockLen < 0 {
			return content
		}
		block := content[blockStart : blockStart+blockLen]
		lines := strings.Split(block, "\n")
		stdlib := !strings.Contains(strings.Split(path, "/")[0], ".")
		best, bestLen, lastStd := -1, 0, -1
		for i, l := range lines {
			m := importLinePath.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			if !strings.Contains(strings.Split(m[1], "/")[0], ".") {
				lastStd = i
			}
			if n := commonPathElems(m[1], path); n > 0 && n >= bestLen {
				best, bestLen = i, n
			}
		}
		var out []string
		switch {
		case best >= 0:
			out = slices.Insert(lines, best+1, "\t"+spec)
		case stdlib && lastStd >= 0:
			out = slices.Insert(lines, lastStd+1, "\t"+spec)
		case stdlib:
			out = slices.Insert(lines, 0, "\t"+spec)
		default:
			out = append(lines, "", "\t"+spec) //nolint:gocritic // a new group at the end of the block
		}
		return content[:blockStart] + strings.Join(out, "\n") + content[blockStart+blockLen:]
	}

	re := regexp.MustCompile(`(?m)^import\s+[^\(\n]+`)
	if loc := re.FindStringIndex(content); loc != nil {
		existing := strings.TrimSpace(content[loc[0]:loc[1]])
		existing = strings.TrimPrefix(existing, "import")
		block := "import (\n\t" + strings.TrimSpace(existing) + "\n\t" + spec + "\n)"
		return content[:loc[0]] + block + content[loc[1]:]
	}

	rePkg := regexp.MustCompile(`(?m)^package\s+\w+`)
	if loc := rePkg.FindStringIndex(content); loc != nil {
		insert := loc[1]
		return content[:insert] + "\n\nimport " + spec + "\n" + content[insert:]
	}

	return content
}

// importLinePath matches a line of an import block and the path it imports.
var importLinePath = regexp.MustCompile(`^\s*(?:[\w.]+\s+)?"([^"]+)"`)

// commonPathElems returns the number of leading elements two import paths share.
func commonPathElems(a, b string) int {
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	n := 0
	for n < len(as) && n < len(bs) && as[n] == bs[n] {
		n++
	}
	return n
}

// GetBaseIdent recursively resolves an expression to its base identifier.
// It handles selector expressions, call expressions, and identifiers.
// Returns nil if the expression cannot be resolved to a simple identifier.
func GetBaseIdent(expr ast.Expr) *ast.Ident {
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			return e
		case *ast.SelectorExpr:
			expr = e.X
		case *ast.CallExpr:
			expr = e.Fun
		default:
			return nil
		}
	}
}

// ExtractCommentAndValue separates a value from its trailing comment.
// It handles both line comments (//) and block comments (/* */).
// Returns the value (trimmed) and the comment (with original delimiters).
func ExtractCommentAndValue(line string) (value, comment string) {
	value = line
	if idx := strings.Index(line, "//"); idx >= 0 {
		comment = strings.TrimSpace(line[idx:])
		value = strings.TrimSpace(line[:idx])
	} else if idx := strings.Index(line, "/*"); idx >= 0 {
		comment = strings.TrimSpace(line[idx:])
		value = strings.TrimSpace(line[:idx])
	}
	return value, comment
}

// FormatFieldWithComment formats a field assignment with consistent spacing
// for indentation, value, comma, comment, and newline.
func FormatFieldWithComment(indent, fieldName, value, comma, comment, newline string) string {
	comment = normalizeMigrationComment(comment, strings.Contains(fieldName, "TODO: migrate"))
	if comment != "" {
		comment = " " + comment
	}
	return fmt.Sprintf("%s%s: %s%s%s%s", indent, fieldName, value, comma, comment, newline)
}

func normalizeMigrationComment(comment string, hasMigrationMarker bool) string {
	if comment == "" {
		return comment
	}
	if strings.Contains(comment, "TODO: migrate") && hasMigrationMarker {
		return ""
	}
	return comment
}

// IterateConfigBlocks finds all occurrences matching the given regex pattern,
// extracts their config blocks using braces, processes each block with the
// provided function, and reconstructs the content.
func IterateConfigBlocks(content string, pattern *regexp.Regexp, processor func(string) string) string {
	matches := pattern.FindAllStringIndex(content, -1)
	if len(matches) == 0 {
		return content
	}

	var b strings.Builder
	last := 0
	for _, m := range matches {
		if m[0] < last {
			// Skip matches that fall inside a block we've already processed.
			continue
		}
		b.WriteString(content[last:m[0]]) //nolint:errcheck // WriteString never returns an error
		start := m[0]
		end := extractBlock(content, m[1], '{', '}')
		cfg := content[start:end]

		// Process the config block
		cfg = processor(cfg)

		b.WriteString(cfg) //nolint:errcheck // WriteString never returns an error
		last = end
	}
	b.WriteString(content[last:]) //nolint:errcheck // WriteString never returns an error
	return b.String()
}

// BuildExtractorChain builds an extractor expression from a slice of extractors.
// Returns a single extractor for one element, Chain() for multiple, or empty for none.
func BuildExtractorChain(extractors []string) string {
	switch len(extractors) {
	case 0:
		return ""
	case 1:
		return extractors[0]
	default:
		return fmt.Sprintf("extractors.Chain(%s)", strings.Join(extractors, ", "))
	}
}
