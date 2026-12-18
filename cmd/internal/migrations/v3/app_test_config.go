package v3

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var timePath = regexp.MustCompile(`^time$`)

// MigrateAppTestConfig turns the timeout in milliseconds that app.Test took in v2 into the
// fiber.TestConfig it takes in v3. A timeout of -1, which v2 read as none, is a TestConfig
// without one; any other keeps failing the test when the app answers too late, as v2 did.
func MigrateAppTestConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	dirs, err := fiberPackages(cwd)
	if err != nil {
		return err
	}
	changed, err := internal.ChangeFileContentWithPath(cwd, func(rel, content string) string {
		// a test of an app is in a package of Fiber, or imports httptest for its requests;
		// another type may have a method Test too
		if !dirs[filepath.Dir(rel)] && !strings.Contains(content, `"net/http/httptest"`) {
			return content
		}
		return migrateAppTestContent(content)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate app.Test calls: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating app.Test usages")
	return nil
}

func migrateAppTestContent(content string) string {
	if !strings.Contains(content, ".Test(") {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}
	fiber, needFiber := src.fiberName()
	timeName := src.importName(timePath)
	needTime := timeName == ""
	if needTime {
		timeName = "time"
	}
	imported := map[string]bool{}
	for _, spec := range src.file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil {
			imported[packageNameOf(path)] = true
		}
		if spec.Name != nil {
			imported[spec.Name.Name] = true
		}
	}

	usedTime := false
	ast.Inspect(src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Test" {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && imported[id.Name] {
			return true // a function of a package
		}
		arg := call.Args[1]
		switch a := arg.(type) {
		case *ast.CompositeLit, *ast.FuncLit:
			return true // a TestConfig already, or not a timeout
		case *ast.BasicLit:
			if a.Kind != token.INT {
				return true
			}
		}
		if u, ok := arg.(*ast.UnaryExpr); ok && u.Op == token.SUB {
			if lit, ok := u.X.(*ast.BasicLit); ok && lit.Value == "1" {
				src.replace(arg, fiber+".TestConfig{Timeout: 0, FailOnTimeout: false}")
				return true
			}
		}
		src.replace(arg, fmt.Sprintf("%s.TestConfig{Timeout: %[2]s.Duration(%[3]s) * %[2]s.Millisecond, FailOnTimeout: true}",
			fiber, timeName, src.text(arg)))
		usedTime = true
		return true
	})

	out := src.apply()
	if out == content {
		return content
	}
	if needFiber {
		out = addImport(out, fiberV3Path)
	}
	if usedTime && needTime {
		out = addImport(out, "time")
	}
	return out
}
