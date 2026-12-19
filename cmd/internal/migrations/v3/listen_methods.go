package v3

import (
	"fmt"
	"go/ast"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	listenTLSMethods = regexp.MustCompile(`\.(ListenTLS|ListenTLSWithCertificate|ListenMutualTLS|ListenMutualTLSWithCertificate)\(`)
	cryptoTLSPath    = regexp.MustCompile(`^crypto/tls$`)
	// projectTLSMethod matches the declaration of a method named as a TLS helper of v2
	projectTLSMethod = regexp.MustCompile(`(?m)^func\s*\([^)]*\)\s*(ListenTLS|ListenTLSWithCertificate|ListenMutualTLS|ListenMutualTLSWithCertificate)\s*[\[(]`)
)

const fiberV3Path = "github.com/gofiber/fiber/v3"

// MigrateListenMethods turns the TLS helpers of v2, which v3 removed, into a Listen with
// the ListenConfig that sets up the same TLS:
//
//   - ListenTLS(addr, certFile, keyFile) sets CertFile and CertKeyFile,
//   - ListenMutualTLS(addr, certFile, keyFile, clientCertFile) also CertClientFile,
//   - ListenTLSWithCertificate(addr, cert) a TLSConfig with the certificate, and
//   - ListenMutualTLSWithCertificate(addr, cert, clientCertPool) one that also
//     requires and verifies a client certificate against the pool.
//
// The TLS configs keep the TLS 1.2 minimum that v2 set. Where the project declares a method of
// that name itself, in any of its files, a call is migrated only on a Fiber app that the file
// shows is one: a variable made by fiber.New or declared a *fiber.App, or a field of that type.
func MigrateListenMethods(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	declared, err := projectMethods(cwd, projectTLSMethod)
	if err != nil {
		return err
	}
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		return migrateListenMethodsContent(content, declared)
	})
	if err != nil {
		return fmt.Errorf("failed to migrate listen methods: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating listen methods")
	return nil
}

// projectMethods returns the names of the methods that re matches the declaration of in the Go
// files under cwd, those the migration leaves out included: they are built with the others.
func projectMethods(cwd string, re *regexp.Regexp) (map[string]bool, error) {
	names := map[string]bool{}
	err := filepath.WalkDir(cwd, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		content, err := os.ReadFile(path) // #nosec G304 -- a file of the project being migrated
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		for _, m := range re.FindAllSubmatch(content, -1) {
			names[string(m[1])] = true
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("find the methods of the project: %w", err)
	}
	return names, nil
}

// isFiberAppExpr reports whether the file shows that e is a Fiber app: a variable made by
// fiber.New or declared a *fiber.App, or a field declared of that type.
func isFiberAppExpr(content string, e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return isFiberApp(content, x.Name)
	case *ast.SelectorExpr:
		return identHasFiberType(content, x.Sel.Name, "App")
	}
	return false
}

func migrateListenMethodsContent(content string, projectDeclared map[string]bool) string {
	if !listenTLSMethods.MatchString(content) {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}

	fiber, needFiber := src.fiberName()
	tls := src.importName(cryptoTLSPath)
	needTLS := tls == ""
	if needTLS {
		tls = pkgTLS
	}

	usedFiber, usedTLS := false, false
	ast.Inspect(src.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (projectDeclared[sel.Sel.Name] && !isFiberAppExpr(content, sel.X)) {
			return true
		}
		args := make([]string, len(call.Args))
		for i, a := range call.Args {
			args[i] = src.text(a)
		}
		var cfg string
		switch {
		case sel.Sel.Name == "ListenTLS" && len(args) == 3:
			cfg = fmt.Sprintf("CertFile: %s, CertKeyFile: %s", args[1], args[2])
		case sel.Sel.Name == "ListenMutualTLS" && len(args) == 4:
			cfg = fmt.Sprintf("CertFile: %s, CertKeyFile: %s, CertClientFile: %s", args[1], args[2], args[3])
		case sel.Sel.Name == "ListenTLSWithCertificate" && len(args) == 2:
			cfg = fmt.Sprintf("TLSConfig: &%[1]s.Config{MinVersion: %[1]s.VersionTLS12, Certificates: []%[1]s.Certificate{%[2]s}}", tls, args[1])
			usedTLS = true
		case sel.Sel.Name == "ListenMutualTLSWithCertificate" && len(args) == 3:
			cfg = fmt.Sprintf("TLSConfig: &%[1]s.Config{MinVersion: %[1]s.VersionTLS12, Certificates: []%[1]s.Certificate{%[2]s}, "+
				"ClientAuth: %[1]s.RequireAndVerifyClientCert, ClientCAs: %[3]s}", tls, args[1], args[2])
			usedTLS = true
		default:
			return true
		}
		usedFiber = true
		src.replace(call, fmt.Sprintf("%s.Listen(%s, %s.ListenConfig{%s})", src.text(sel.X), args[0], fiber, cfg))
		return false
	})

	out := src.apply()
	if out == content {
		return content
	}
	if usedFiber && needFiber {
		out = addImport(out, fiberV3Path)
	}
	if usedTLS && needTLS {
		out = addImport(out, "crypto/tls")
	}
	return out
}
