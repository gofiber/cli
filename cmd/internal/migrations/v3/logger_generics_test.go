package v3_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

func Test_MigrateLoggerGenerics(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mloggenericstest")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    "github.com/gofiber/fiber/v2/log"
)
var _ log.AllLogger = (*customLogger)(nil)
var _ log.ConfigurableLogger = (*customLogger)(nil)
func main() {
    logger := log.DefaultLogger()
    log.SetLogger(logger)
    _ = log.LoggerToWriter(logger, log.LevelInfo)
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "AllLogger =")
	assert.NotContains(t, content, "ConfigurableLogger =")
	assert.Contains(t, content, "AllLogger[any]")
	assert.Contains(t, content, "ConfigurableLogger[any]")
	assert.Contains(t, content, "log.DefaultLogger[any]()")
	assert.Contains(t, content, "log.SetLogger[any](")
	assert.Contains(t, content, "log.LoggerToWriter[any](")
	assert.Contains(t, buf.String(), "Migrating logger generics")
}

func Test_MigrateLoggerGenerics_Zap(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mloggenericstestzap")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    fiberlog "github.com/gofiber/fiber/v2/log"
    "go.uber.org/zap"
)
type customLogger struct{}
func (c *customLogger) Logger() *zap.Logger { return nil }
var _ fiberlog.AllLogger = (*customLogger)(nil)
var _ fiberlog.ConfigurableLogger = (*customLogger)(nil)
func main() {
    logger := &customLogger{}
    fiberlog.SetLogger(logger)
    _ = fiberlog.LoggerToWriter(logger, fiberlog.LevelInfo)
    _ = fiberlog.DefaultLogger().Logger()
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.NotContains(t, content, "AllLogger =")
	assert.NotContains(t, content, "ConfigurableLogger =")
	assert.Contains(t, content, "AllLogger[*zap.Logger]")
	assert.Contains(t, content, "ConfigurableLogger[*zap.Logger]")
	assert.Contains(t, content, "SetLogger[*zap.Logger](")
	assert.Contains(t, content, "LoggerToWriter[*zap.Logger](")
	assert.Contains(t, content, "DefaultLogger[*zap.Logger]()")
	assert.Contains(t, buf.String(), "Migrating logger generics")
}

func Test_MigrateLoggerGenerics_SkipNonFiber(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "mloggenericstestskip")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()

	file := writeTempFile(t, dir, `package main
import (
    otherlog "example.com/other/log"
)
var _ otherlog.AllLogger = (*customLogger)(nil)
var _ otherlog.ConfigurableLogger = (*customLogger)(nil)
func main() {
    logger := otherlog.DefaultLogger()
    otherlog.SetLogger(logger)
    _ = otherlog.LoggerToWriter(logger, otherlog.LevelInfo)
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "otherlog.DefaultLogger()")
	assert.NotContains(t, content, "AllLogger[")
	assert.NotContains(t, content, "ConfigurableLogger[")
	assert.NotContains(t, buf.String(), "Migrating logger generics")
}

// v3 has no ControlLogger, and its ConfigurableLogger also asks for a method Logger: a
// ControlLogger is the interface of its two methods, which a type of the app that has only
// them implements too.
func Test_MigrateLoggerGenerics_ControlLogger(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"io"

	"github.com/gofiber/fiber/v3/log"
)

type quiet struct{}

func (quiet) SetLevel(log.Level)  {}
func (quiet) SetOutput(io.Writer) {}

func main() {
	var cl log.ControlLogger = log.DefaultLogger()
	cl.SetLevel(log.LevelInfo)
	var q log.ControlLogger = quiet{}
	_ = q
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	assert.Equal(t, `package main

import (
	"io"

	"github.com/gofiber/fiber/v3/log"
)

type quiet struct{}

func (quiet) SetLevel(log.Level)  {}
func (quiet) SetOutput(io.Writer) {}

func main() {
	var cl interface {
		SetLevel(log.Level)
		SetOutput(io.Writer)
	} = log.DefaultLogger[any]()
	cl.SetLevel(log.LevelInfo)
	var q interface {
		SetLevel(log.Level)
		SetOutput(io.Writer)
	} = quiet{}
	_ = q
}
`, readFile(t, file))
	assert.Contains(t, buf.String(), "Migrating logger generics")
}

// A logger of the app made for the AllLogger of v2 does not implement the one of v3, which
// takes an any in WithContext and has a method Logger. Its WithContext takes an any, and it gets
// a method Logger that returns the logger itself.
func Test_MigrateLoggerGenerics_CustomLogger(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"context"

	"github.com/gofiber/fiber/v3/log"
)

type myLogger struct{ log.CommonLogger }

func (l *myLogger) WithContext(ctx context.Context) log.CommonLogger { return l } // the same logger

var _ log.AllLogger = &myLogger{}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "func (l *myLogger) WithContext(ctx any) log.CommonLogger { return l } // the same logger\n\n"+
		"// Logger returns the logger, for the AllLogger of v3.\n"+
		"func (l *myLogger) Logger() any { return l }\n")
	assert.Contains(t, content, "var _ log.AllLogger[any] = &myLogger{}\n")
	assert.NotContains(t, content, "context")
	assert.NotContains(t, content, "TODO")

	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// A WithContext that uses its context gets it from the any of v3, so that its body stays.
func Test_MigrateLoggerGenerics_CustomLoggerUsesContext(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"context"

	"github.com/gofiber/fiber/v3/log"
)

type ctxLogger struct {
	log.CommonLogger
	ctx context.Context
}

func (c ctxLogger) WithContext(ctx context.Context) log.CommonLogger {
	c.ctx = ctx
	return c
}

func (ctxLogger) Fields(ctx context.Context) []any { return nil }

type valueLogger struct{ log.CommonLogger }

func (*valueLogger) WithContext(ctx context.Context) log.CommonLogger {
	return &valueLogger{CommonLogger: log.WithContext(ctx)}
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `func (c ctxLogger) WithContext(v any) log.CommonLogger {
	ctx, _ := v.(context.Context)
	c.ctx = ctx
	return c
}

// Logger returns the logger, for the AllLogger of v3.
func (c ctxLogger) Logger() any { return c }
`)
	assert.Contains(t, content, "func (ctxLogger) Fields(ctx context.Context) []any { return nil }\n")
	assert.Contains(t, content, `func (*valueLogger) WithContext(v any) log.CommonLogger {
	ctx, _ := v.(context.Context)
	return &valueLogger{CommonLogger: log.WithContext(ctx)}
}

// Logger returns the logger, for the AllLogger of v3.
func (l *valueLogger) Logger() any { return l }
`)
	assert.NotContains(t, content, "TODO")

	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// A WithContext on one line that uses its context gets the assertion on a line of its own.
func Test_MigrateLoggerGenerics_CustomLoggerOneLineUsesContext(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"context"

	"github.com/gofiber/fiber/v3/log"
)

type T struct {
	log.CommonLogger
	ctx context.Context
}

func (l *T) WithContext(ctx context.Context) log.CommonLogger { return &T{ctx: ctx} }

var _ log.AllLogger = &T{}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `func (l *T) WithContext(v any) log.CommonLogger {
	ctx, _ := v.(context.Context)
	return &T{ctx: ctx}
}

// Logger returns the logger, for the AllLogger of v3.
func (l *T) Logger() any { return l }
`)
	assert.Contains(t, content, "var _ log.AllLogger[any] = &T{}\n")

	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// A logger whose type has a field named Logger, as one that embeds the *log.Logger of the
// standard library, in any file of its package, cannot have the method Logger: an adapter that
// embeds it has the method, and stands for it where it is an AllLogger.
func Test_MigrateLoggerGenerics_CustomLoggerLoggerField(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "types.go"), []byte(`package main

import stdlog "log"

type myLogger struct {
	*stdlog.Logger
}
`), 0o600))
	file := writeTempFile(t, dir, `package main

import (
	"context"
	stdlog "log"

	"github.com/gofiber/fiber/v3/log"
)

func (l *myLogger) WithContext(ctx context.Context) log.CommonLogger { return nil }

func setup() {
	var l log.AllLogger = &myLogger{stdlog.Default()}
	log.SetLogger(l)
	log.SetLogger(&myLogger{stdlog.Default()})
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, `func (l *myLogger) WithContext(ctx any) log.CommonLogger { return nil }

// myLoggerV3 is a myLogger as an AllLogger of v3, whose method Logger the field Logger of myLogger rules out.
type myLoggerV3 struct{ *myLogger }

// Logger returns the logger, for the AllLogger of v3.
func (l myLoggerV3) Logger() any { return l.myLogger }
`)
	assert.Contains(t, content, "\tvar l log.AllLogger[any] = myLoggerV3{myLogger: &myLogger{stdlog.Default()}}\n")
	assert.Contains(t, content, "\tlog.SetLogger[any](myLoggerV3{myLogger: &myLogger{stdlog.Default()}})\n")
	assert.NotContains(t, content, "TODO")

	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// A logger whose field Logger rules out the method Logger goes in its adapter wherever the step
// can tell it is one: a literal, a variable or a parameter of its type, or what a function of the
// module that returns one returns, in the package or in another package of the module. Where it
// cannot tell, a note names the adapters a logger of the app may need.
func Test_MigrateLoggerGenerics_CustomLoggerAdapterUses(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.25\n",
		"logx/logx.go": `package logx

import (
	"context"
	stdlog "log"

	"github.com/gofiber/fiber/v3/log"
)

type MyLogger struct {
	*stdlog.Logger
}

func New() *MyLogger { return &MyLogger{stdlog.Default()} }

func (l *MyLogger) WithContext(ctx context.Context) log.CommonLogger { return nil }
`,
		"main_ctx.go": `package main

import (
	"context"

	"github.com/gofiber/fiber/v3/log"
)

func (l *local) WithContext(ctx context.Context) log.CommonLogger { return nil }
`,
		"main.go": `package main

import (
	stdlog "log"

	"github.com/gofiber/fiber/v3/log"

	"example.com/app/logx"
)

type local struct {
	*stdlog.Logger
}

func newLocal() *local { return &local{stdlog.Default()} }

func setup(p *local, loggers []*local) {
	l := &local{stdlog.Default()}
	v := local{stdlog.Default()}
	log.SetLogger(l)
	log.SetLogger(p)
	log.SetLogger(&v)
	log.SetLogger(&logx.MyLogger{Logger: stdlog.Default()})
	log.SetLogger(newLocal())
	log.SetLogger(logx.New())
	log.SetLogger(loggers[0])
}
`,
		"other/other.go": `package other

import "github.com/gofiber/fiber/v3/log"

func build() log.AllLogger { return nil }

func setup() {
	log.SetLogger(build())
}
`,
	})

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, filepath.Join(dir, "main.go"))
	assert.Contains(t, content, `	log.SetLogger[any](localV3{local: l})
	log.SetLogger[any](localV3{local: p})
	log.SetLogger[any](localV3{local: &v})
	log.SetLogger[any](logx.MyLoggerV3{MyLogger: &logx.MyLogger{Logger: stdlog.Default()}})
	log.SetLogger[any](localV3{local: newLocal()})
	log.SetLogger[any](logx.MyLoggerV3{MyLogger: logx.New()})
	// TODO: if this logger is a *local, wrap it in localV3 (localV3{local: logger}): its field Logger rules out the method Logger of the AllLogger of v3
	// TODO: if this logger is a *logx.MyLogger, wrap it in logx.MyLoggerV3 (logx.MyLoggerV3{MyLogger: logger}): its field Logger rules out the method Logger of the AllLogger of v3
	log.SetLogger[any](loggers[0])
`)
	assert.Contains(t, readFile(t, filepath.Join(dir, "logx", "logx.go")), "type MyLoggerV3 struct{ *MyLogger }\n")
	assert.NotContains(t, readFile(t, filepath.Join(dir, "other", "other.go")), "TODO")

	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, filepath.Join(dir, "main.go")))
}

// A logger whose field Logger rules out the method Logger goes in its adapter where the file has
// it be an AllLogger otherwise too: given to a parameter, returned as a result, assigned to a
// variable, or given to a field of that type.
func Test_MigrateLoggerGenerics_CustomLoggerAdapterHolders(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"context"
	stdlog "log"

	"github.com/gofiber/fiber/v3/log"
)

type local struct {
	*stdlog.Logger
}

func (l *local) WithContext(ctx context.Context) log.CommonLogger { return nil }

type config struct {
	logger log.AllLogger
}

func use(l log.AllLogger) { log.SetLogger(l) }

func build() log.AllLogger {
	return &local{stdlog.Default()}
}

func setup() config {
	use(&local{stdlog.Default()})
	var l log.AllLogger
	l = &local{stdlog.Default()}
	use(l)
	return config{logger: &local{stdlog.Default()}}
}
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\treturn localV3{local: &local{stdlog.Default()}}\n")
	assert.Contains(t, content, "\tuse(localV3{local: &local{stdlog.Default()}})\n")
	assert.Contains(t, content, "\tl = localV3{local: &local{stdlog.Default()}}\n")
	assert.Contains(t, content, "\treturn config{logger: localV3{local: &local{stdlog.Default()}}}\n")
	assert.NotContains(t, content, "TODO")

	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))
	assert.Equal(t, content, readFile(t, file))
}

// A logger that has a method Logger already keeps it.
func Test_MigrateLoggerGenerics_CustomLoggerWithLoggerMethod(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"context"
	stdlog "log"

	"github.com/gofiber/fiber/v3/log"
)

type wrapped struct {
	log.CommonLogger
	std *stdlog.Logger
}

func (w *wrapped) Logger() *stdlog.Logger { return w.std }

func (w *wrapped) WithContext(ctx context.Context) log.CommonLogger { return w }
`)

	var buf bytes.Buffer
	cmd := newCmd(&buf)
	require.NoError(t, v3.MigrateLoggerGenerics(cmd, dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "func (w *wrapped) WithContext(ctx any) log.CommonLogger { return w }\n")
	assert.Equal(t, 1, strings.Count(content, ") Logger()"))
	assert.NotContains(t, content, "TODO")
}

// Only a selector on the import of Fiber's log is a ControlLogger: the ControlLogger of a
// package whose name ends like it, such as catalog, stays.
func Test_MigrateLoggerGenerics_ControlLoggerOfOtherPackage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"example.com/app/catalog"

	"github.com/gofiber/fiber/v3/log"
)

var (
	_ catalog.ControlLogger
	_ log.ControlLogger = log.DefaultLogger()
)
`)

	var buf bytes.Buffer
	require.NoError(t, v3.MigrateLoggerGenerics(newCmd(&buf), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t_ catalog.ControlLogger\n")
	assert.Contains(t, content, "\t_ interface {\n\t\tSetLevel(log.Level)\n\t\tSetOutput(io.Writer)\n\t} = log.DefaultLogger[any]()\n")
}

// An interface literal cannot be embedded in a struct: an embedded ControlLogger stays, with a note.
func Test_MigrateLoggerGenerics_EmbeddedControlLogger(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import "github.com/gofiber/fiber/v2/log"

type service struct {
	log.ControlLogger
	name string
}

var _ log.ControlLogger = service{}
`)

	for range 2 {
		require.NoError(t, v3.MigrateLoggerGenerics(newCmd(&bytes.Buffer{}), dir, nil, nil))
	}

	note := "// TODO: v3 has no ControlLogger: embed a type of your own with SetLevel(log.Level) and SetOutput(io.Writer)"
	content := readFile(t, file)
	assert.Equal(t, 1, strings.Count(content, note))
	assert.Contains(t, content, "\t"+note+"\n\tlog.ControlLogger\n")
	assert.Contains(t, content, "var _ interface {\n")
}

// Only selectors on the Fiber log import are rewritten: package names that end
// with the same suffix, such as catalog, stay untouched.
func Test_MigrateLoggerGenerics_OtherPackagePrefix(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import (
	"example.com/app/catalog"

	"github.com/gofiber/fiber/v2/log"
)

var (
	_ catalog.AllLogger
	_ catalog.ConfigurableLogger
	_ log.AllLogger
	_ log.ConfigurableLogger
)

func main() {
	_ = catalog.DefaultLogger()
	catalog.SetLogger(nil)
	_ = catalog.LoggerToWriter(nil, 0)

	logger := log.DefaultLogger()
	log.SetLogger(logger)
	_ = log.LoggerToWriter(logger, log.LevelInfo)
}
`)

	require.NoError(t, v3.MigrateLoggerGenerics(newCmd(&bytes.Buffer{}), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t_ catalog.AllLogger\n")
	assert.Contains(t, content, "\t_ catalog.ConfigurableLogger\n")
	assert.Contains(t, content, "\t_ = catalog.DefaultLogger()\n")
	assert.Contains(t, content, "\tcatalog.SetLogger(nil)\n")
	assert.Contains(t, content, "\t_ = catalog.LoggerToWriter(nil, 0)\n")
	assert.Contains(t, content, "\t_ log.AllLogger[any]\n")
	assert.Contains(t, content, "\t_ log.ConfigurableLogger[any]\n")
	assert.Contains(t, content, "\tlogger := log.DefaultLogger[any]()\n")
	assert.Contains(t, content, "\tlog.SetLogger[any](logger)\n")
	assert.Contains(t, content, "\t_ = log.LoggerToWriter[any](logger, log.LevelInfo)\n")
}

func Test_MigrateLoggerGenerics_UnicodeAlias(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := writeTempFile(t, dir, `package main

import 日志 "github.com/gofiber/fiber/v2/log"

var (
	_ 日志.AllLogger
	_ 日志.ControlLogger
)
`)

	require.NoError(t, v3.MigrateLoggerGenerics(newCmd(&bytes.Buffer{}), dir, nil, nil))

	content := readFile(t, file)
	assert.Contains(t, content, "\t_ 日志.AllLogger[any]\n")
	assert.NotContains(t, content, "日志.ControlLogger")
}
