package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gofiber/cli/cmd/internal"
)

func Test_New_Run(t *testing.T) {
	resetNewState(t)
	at := assert.New(t)

	t.Run("new project", func(t *testing.T) {
		defer func() {
			require.NoError(t, os.Chdir("../"))
			require.NoError(t, os.RemoveAll("normal"))
		}()

		setupCmd()
		defer teardownCmd()

		out, err := runCobraCmd(newCmd, "normal")

		require.NoError(t, err)
		at.Contains(out, "Done")
	})

	t.Run("custom mod name", func(t *testing.T) {
		defer func() {
			require.NoError(t, os.Chdir("../"))
			require.NoError(t, os.RemoveAll("custom_mod_name"))
		}()

		setupCmd()
		defer teardownCmd()

		out, err := runCobraCmd(newCmd, "custom_mod_name", "name")

		require.NoError(t, err)
		at.Contains(out, "name")
	})

	t.Run("create complex project", func(t *testing.T) {
		defer func() {
			require.NoError(t, os.Chdir("../"))
			require.NoError(t, os.RemoveAll("complex"))
		}()

		setupCmd()
		defer teardownCmd()

		out, err := runCobraCmd(newCmd, "complex", "-t=complex")
		require.NoError(t, err)
		at.Contains(out, "Done")
	})

	t.Run("failed to create complex project", func(t *testing.T) {
		defer func() {
			require.NoError(t, os.Chdir("../"))
			require.NoError(t, os.RemoveAll("complex_failed"))
		}()

		setupCmd(errFlag)
		defer teardownCmd()

		out, err := runCobraCmd(newCmd, "complex_failed", "-t=complex")

		require.Error(t, err)
		at.Contains(out, "failed to run")
	})

	t.Run("invalid project name", func(t *testing.T) {
		out, err := runCobraCmd(newCmd, ".")

		require.Error(t, err)
		at.Contains(out, ".")
	})
}

func Test_New_CreateBasic(t *testing.T) {
	require.Error(t, createBasic(" ", "name", defaultMiddlewares))
}

func Test_New_CreateComplex(t *testing.T) {
	t.Run("look path error", func(t *testing.T) {
		setupLookPath(errFlag)
		defer teardownLookPath()

		require.Error(t, createComplex(" ", "name"))
	})

	t.Run("failed to replace pattern", func(t *testing.T) {
		setupLookPath()
		defer teardownLookPath()
		setupCmd(errFlag)
		defer teardownCmd()

		repo = "git@any.provider.com:id/repo.git"

		require.Error(t, createComplex(" ", "name"))
	})
}

func Test_New_CreateBasicInitsAndTidiesInProjectDir(t *testing.T) {
	dir := t.TempDir()
	var cmds []*exec.Cmd
	execCommand = func(name string, args ...string) *exec.Cmd {
		c := fakeExecCommand(name, args...)
		cmds = append(cmds, c)
		return c
	}
	defer teardownCmd()

	require.NoError(t, createBasic(dir, "demo", defaultMiddlewares))

	require.Len(t, cmds, 2)
	assert.Equal(t, []string{"go", "mod", "init", "demo"}, cmds[0].Args[len(cmds[0].Args)-4:])
	assert.Equal(t, []string{"go", "mod", "tidy"}, cmds[1].Args[len(cmds[1].Args)-3:])
	for _, c := range cmds {
		assert.Equal(t, dir, c.Dir)
	}
}

func resetNewState(t *testing.T) {
	t.Helper()
	interactive, selectFn := isInteractive, selectMiddlewares
	isInteractive = func() bool { return false }
	t.Cleanup(func() {
		templateType, repo, middlewares = basicTemplateType, defaultRepo, nil
		for _, name := range []string{"template", "repo", "middleware"} {
			newCmd.Flags().Lookup(name).Changed = false
		}
		isInteractive, selectMiddlewares = interactive, selectFn
	})
}

func Test_New_BasicTemplate(t *testing.T) {
	t.Run("logger keeps the previous template", func(t *testing.T) {
		src, err := basicTemplate([]string{"logger"})
		require.NoError(t, err)
		assert.Equal(t, `package main

import (
	"log"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/logger"
)

func main() {
	app := fiber.New()
	app.Use(logger.New())

	app.Get("/", func(c fiber.Ctx) error {
		return c.SendString("Hello, World!")
	})

	log.Fatal(app.Listen(":3000"))
}
`, string(src))
	})

	t.Run("no middleware", func(t *testing.T) {
		src, err := basicTemplate(nil)
		require.NoError(t, err)
		assert.NotContains(t, string(src), "middleware")
		assert.NotContains(t, string(src), "app.Use")
		assert.Contains(t, string(src), "app := fiber.New()\n\n\tapp.Get(")
	})

	t.Run("canonical order and recover alias", func(t *testing.T) {
		src, err := basicTemplate([]string{"compress", "logger", "requestid", "cors", "recover", "limiter", "helmet"})
		require.NoError(t, err)
		assert.Contains(t, string(src), `recoverer "github.com/gofiber/fiber/v3/middleware/recover"`)
		assert.Contains(t, string(src), "\tapp.Use(recoverer.New())\n"+
			"\tapp.Use(requestid.New())\n"+
			"\tapp.Use(logger.New())\n"+
			"\tapp.Use(helmet.New())\n"+
			"\tapp.Use(cors.New())\n"+
			"\tapp.Use(limiter.New())\n"+
			"\tapp.Use(compress.New())\n\n")
		for _, m := range middlewareCatalog {
			assert.Contains(t, string(src), `"github.com/gofiber/fiber/v3/middleware/`+m.name+`"`)
		}
	})
}

func Test_New_ParseMiddlewares(t *testing.T) {
	selected, err := parseMiddlewares([]string{" CORS ", "logger", "cors", ""})
	require.NoError(t, err)
	assert.Equal(t, []string{"cors", "logger"}, selected)

	selected, err = parseMiddlewares(nil)
	require.NoError(t, err)
	assert.Empty(t, selected)

	_, err = parseMiddlewares([]string{"logger", "csrf"})
	require.EqualError(t, err, `unknown middleware "csrf", choose from: recover, requestid, logger, helmet, cors, limiter, compress`)
}

func Test_New_ChooseMiddlewares(t *testing.T) {
	newFlags := func(t *testing.T, args ...string) *cobra.Command {
		t.Helper()
		resetNewState(t)
		selectMiddlewares = func([]string, []string) ([]string, error) {
			t.Fatal("unexpected prompt")
			return nil, nil
		}
		require.NoError(t, newCmd.ParseFlags(args))
		return newCmd
	}

	t.Run("flag", func(t *testing.T) {
		selected, err := chooseMiddlewares(newFlags(t, "--middleware", "cors,recover"))
		require.NoError(t, err)
		assert.Equal(t, []string{"cors", "recover"}, selected)
	})

	t.Run("empty flag selects none", func(t *testing.T) {
		selected, err := chooseMiddlewares(newFlags(t, "--middleware="))
		require.NoError(t, err)
		assert.Empty(t, selected)
	})

	t.Run("flag with complex template", func(t *testing.T) {
		_, err := chooseMiddlewares(newFlags(t, "-t", "complex", "--middleware", "cors"))
		require.EqualError(t, err, "--middleware applies to the basic template only")
	})

	t.Run("no terminal keeps the default", func(t *testing.T) {
		selected, err := chooseMiddlewares(newFlags(t))
		require.NoError(t, err)
		assert.Equal(t, defaultMiddlewares, selected)
	})

	t.Run("complex template does not prompt", func(t *testing.T) {
		cmd := newFlags(t, "-t", "complex")
		isInteractive = func() bool { return true }
		selected, err := chooseMiddlewares(cmd)
		require.NoError(t, err)
		assert.Equal(t, defaultMiddlewares, selected)
	})

	t.Run("terminal prompts with logger preselected", func(t *testing.T) {
		cmd := newFlags(t)
		isInteractive = func() bool { return true }
		selectMiddlewares = func(options, preselected []string) ([]string, error) {
			assert.Equal(t, middlewareNames(), options)
			assert.Equal(t, []string{"logger"}, preselected)
			return []string{"recover", "logger"}, nil
		}
		selected, err := chooseMiddlewares(cmd)
		require.NoError(t, err)
		assert.Equal(t, []string{"recover", "logger"}, selected)
	})

	t.Run("canceled prompt", func(t *testing.T) {
		cmd := newFlags(t)
		isInteractive = func() bool { return true }
		selectMiddlewares = func([]string, []string) ([]string, error) {
			return nil, internal.ErrSelectionCanceled
		}
		_, err := chooseMiddlewares(cmd)
		require.ErrorIs(t, err, internal.ErrSelectionCanceled)
	})
}

func Test_New_Run_Middleware(t *testing.T) {
	t.Run("writes the chosen middlewares", func(t *testing.T) {
		resetNewState(t)
		defer func() {
			require.NoError(t, os.Chdir("../"))
			require.NoError(t, os.RemoveAll("with_middleware"))
		}()
		setupCmd()
		defer teardownCmd()

		out, err := runCobraCmd(newCmd, "with_middleware", "--middleware", "cors,recover")
		require.NoError(t, err)
		assert.Contains(t, out, "Done")

		mainGo, err := os.ReadFile("main.go")
		require.NoError(t, err)
		assert.Contains(t, string(mainGo), "app.Use(recoverer.New())\n\tapp.Use(cors.New())\n")
		assert.NotContains(t, string(mainGo), "logger")
	})

	t.Run("unknown middleware creates nothing", func(t *testing.T) {
		resetNewState(t)
		setupCmd()
		defer teardownCmd()
		wd, err := os.Getwd()
		require.NoError(t, err)

		out, err := runCobraCmd(newCmd, "unknown_middleware", "--middleware", "nope")
		require.Error(t, err)
		assert.Contains(t, out, `unknown middleware "nope"`)
		// createProject chdirs into the new directory, so check from where the run started
		assert.NoDirExists(t, filepath.Join(wd, "unknown_middleware"))
		got, err := os.Getwd()
		require.NoError(t, err)
		assert.Equal(t, wd, got)
	})
}
