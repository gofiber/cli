package v3

import (
	"fmt"
	"go/ast"
	"regexp"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	listenTLSMethods = regexp.MustCompile(`\.(ListenTLS|ListenTLSWithCertificate|ListenMutualTLS|ListenMutualTLSWithCertificate)\(`)
	cryptoTLSPath    = regexp.MustCompile(`^crypto/tls$`)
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
// The TLS configs keep the TLS 1.2 minimum that v2 set. A call of a method of that name
// that the file declares itself is left alone.
func MigrateListenMethods(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, migrateListenMethodsContent)
	if err != nil {
		return fmt.Errorf("failed to migrate listen methods: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating listen methods")
	return nil
}

func migrateListenMethodsContent(content string) string {
	if !listenTLSMethods.MatchString(content) {
		return content
	}
	src, ok := parseForEdits(content)
	if !ok {
		return content
	}

	declared := map[string]bool{}
	for _, decl := range src.file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv != nil {
			declared[fn.Name.Name] = true
		}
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
		if !ok || declared[sel.Sel.Name] {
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
