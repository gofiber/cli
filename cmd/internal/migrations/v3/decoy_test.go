package v3_test

import (
	"bytes"
	"testing"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal/migrations/v3"
)

// decoySource imports no package of Fiber, and has methods and fields named like those of
// Fiber: no migration may change it.
const decoySource = `package decoy

import "time"

type Ctx struct{}

func (c *Ctx) ParamsInt(key string, d ...int) (int, error)     { return 0, nil }
func (c *Ctx) QueryInt(key string, d ...int) int               { return 0 }
func (c *Ctx) QueryBool(key string, d ...bool) bool            { return false }
func (c *Ctx) QueryFloat(key string, d ...float64) float64     { return 0 }

type App struct{}

func (a *App) Static(prefix, root string) *App      { return a }
func (a *App) Mount(prefix string, b *App) *App     { return a }
func (a *App) Test(r any, ms ...int) (any, error)   { return nil, nil }

func Run(c *Ctx, app *App) (int, error) {
	n, err := c.ParamsInt("id")
	q := c.QueryInt("q", 1)
	_ = c.QueryBool("ok")
	_ = c.QueryFloat("f", 0.5)
	app.Static("/", "./public")
	app.Mount("/sub", &App{})
	_, _ = app.Test(nil, 1000)
	_ = time.Second
	return n + q, err
}
`

// Test_Migrations_LeaveOtherCode runs the migrations that match calls by their name on a
// file that imports no package of Fiber.
func Test_Migrations_LeaveOtherCode(t *testing.T) {
	t.Parallel()

	for name, migrate := range map[string]func(*cobra.Command, string, *semver.Version, *semver.Version) error{
		"GenericHelpers": v3.MigrateGenericHelpers,
		"StaticRoutes":   v3.MigrateStaticRoutes,
		"Mount":          v3.MigrateMount,
		"AppTestConfig":  v3.MigrateAppTestConfig,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			file := writeTempFile(t, dir, decoySource)

			var buf bytes.Buffer
			require.NoError(t, migrate(newCmd(&buf), dir, nil, nil))
			assert.Equal(t, decoySource, readFile(t, file))
			assert.Empty(t, buf.String())
		})
	}
}
