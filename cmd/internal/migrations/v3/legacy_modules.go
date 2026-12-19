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

// legacyModule is a standalone module of the v2 era that became a middleware of Fiber in v3.
// Its package keeps its name.
type legacyModule struct {
	path   string // the import path of v2, which is the path of the module
	target string // the import path of v3
}

const fiberV3Middleware = "github.com/gofiber/fiber/v3/middleware/"

var legacyModules = []legacyModule{
	{path: "github.com/gofiber/adaptor/v2", target: fiberV3Middleware + "adaptor"},
	{path: "github.com/gofiber/helmet/v2", target: fiberV3Middleware + "helmet"},
	{path: "github.com/gofiber/keyauth/v2", target: fiberV3Middleware + "keyauth"},
	{path: "github.com/gofiber/redirect/v2", target: fiberV3Middleware + "redirect"},
	{path: "github.com/gofiber/rewrite/v2", target: fiberV3Middleware + "rewrite"},
}

// filterConfigs are the packages of v3 whose configs said Filter in the standalone modules of
// v2, where v3 says Next for the same function. No middleware of Fiber v2 had a field named
// Filter, so the field of such a config comes from v2.
var filterConfigs = map[string]bool{
	fiberV3Middleware + "helmet":   true,
	fiberV3Middleware + "keyauth":  true,
	fiberV3Middleware + "redirect": true,
	fiberV3Middleware + "rewrite":  true,
}

const fieldFilter = "Filter"

// MigrateLegacyModules moves the standalone modules of the v2 era that became middlewares of
// Fiber to those middlewares: their imports, and the Filter of their configs, which v3 calls
// Next. The requirement of such a module goes with the next go mod tidy, as nothing imports
// the module anymore.
func MigrateLegacyModules(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		return migrateFilterFields(migrateLegacyModuleImports(content))
	})
	if err != nil {
		return fmt.Errorf("failed to migrate the standalone modules of v2: %w", err)
	}
	if changed {
		cmd.Println("Migrating standalone modules")
	}
	return nil
}

// migrateLegacyModuleImports moves the imports of the standalone modules of the v2 era to
// their packages in v3. A file that imports the package of v3 already keeps that import: the
// code that names the module takes its name.
func migrateLegacyModuleImports(content string) string {
	if !strings.Contains(content, "github.com/gofiber/") {
		return content
	}
	src, ok := parseForEditsResolved(content)
	if !ok {
		return content
	}
	// the names the file gives the packages of v3, at any major version of Fiber
	names := map[string]string{}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		path = fiberMajorRe.ReplaceAllString(path, "github.com/gofiber/fiber/v3/")
		name := packageNameOf(path)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name != "_" && name != "." {
			names[path] = name
		}
	}

	renames := map[string]string{}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		for _, m := range legacyModules {
			if path != m.path {
				continue
			}
			existing, ok := names[m.target]
			if !ok {
				src.replace(spec.Path, strconv.Quote(m.target))
				continue
			}
			legacy := packageNameOf(m.path)
			if spec.Name != nil {
				legacy = spec.Name.Name
			}
			if start, end, own := src.ownsLine(spec); own {
				src.edits = append(src.edits, textEdit{start: start, end: end})
			} else {
				src.replace(spec, "")
			}
			renames[legacy] = existing
		}
	}
	if len(renames) > 0 {
		ast.Inspect(src.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Obj == nil {
				if to, ok := renames[x.Name]; ok {
					src.replace(x, to)
				}
			}
			return true
		})
	}
	return src.apply()
}

// fiberMajorRe matches the root of the import path of Fiber at any major version.
var fiberMajorRe = regexp.MustCompile(`^github\.com/gofiber/fiber/v\d+/`)

// migrateFilterFields turns the Filter of a config of filterConfigs into Next.
func migrateFilterFields(content string) string {
	if !strings.Contains(content, fieldFilter) {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	names := map[string]bool{}
	for _, spec := range src.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !filterConfigs[path] {
			continue
		}
		name := packageNameOf(path)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name != "_" && name != "." {
			names[name] = true
		}
	}
	if len(names) == 0 {
		return content
	}
	ast.Inspect(src.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != typeConfig {
			return true
		}
		if x, isIdent := sel.X.(*ast.Ident); !isIdent || !names[x.Name] {
			return true
		}
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if key, isIdent := kv.Key.(*ast.Ident); isIdent && key.Name == fieldFilter {
				src.replace(key, "Next")
			}
		}
		return true
	})
	return src.apply()
}
