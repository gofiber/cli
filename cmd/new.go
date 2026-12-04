package cmd

import (
	"errors"
	"fmt"
	"go/format"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	templateType string
	repo         string
	middlewares  []string
)

type middleware struct {
	name, alias string
}

const basicTemplateType = "basic"

var (
	middlewareCatalog = []middleware{
		{name: "recover", alias: "recoverer"},
		{name: "requestid"},
		{name: "logger"},
		{name: "helmet"},
		{name: "cors"},
		{name: "limiter"},
		{name: "compress"},
	}
	defaultMiddlewares = []string{"logger"}

	isInteractive = func() bool {
		return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
	}
	selectMiddlewares = func(options, preselected []string) ([]string, error) {
		return internal.NewMultiSelect("Select middlewares:", options, preselected...).Selected()
	}
)

func middlewareNames() []string {
	names := make([]string, len(middlewareCatalog))
	for i, m := range middlewareCatalog {
		names[i] = m.name
	}
	return names
}

func init() {
	newCmd.Flags().StringVarP(&templateType, "template", "t", basicTemplateType, "basic|complex")
	newCmd.Flags().StringVarP(&repo, "repo", "r", defaultRepo, "complex boilerplate repo name in github or other repo url")
	newCmd.Flags().StringSliceVar(&middlewares, "middleware", nil,
		"middlewares for the basic template, comma separated (empty for none): "+strings.Join(middlewareNames(), ","))
}

var newCmd = &cobra.Command{
	Use:     "new PROJECT [module name]",
	Aliases: []string{"n"},
	Short:   "Generate a new fiber project",
	Example: newExamples,
	Args:    cobra.MinimumNArgs(1),
	RunE:    newRunE,
}

func newRunE(cmd *cobra.Command, args []string) (err error) {
	start := time.Now()

	projectName := args[0]
	modName := projectName
	if len(args) > 1 {
		modName = args[1]
	}

	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getwd: %w", err)
	}
	projectPath := fmt.Sprintf("%s%c%s", wd, os.PathSeparator, projectName)

	selected, err := chooseMiddlewares(cmd)
	if err != nil {
		return err
	}

	if err := createProject(projectPath); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if rmErr := os.RemoveAll(projectPath); rmErr != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "failed to remove project dir: %v", rmErr)
			}
		}
	}()

	defer func() {
		if err == nil {
			cmd.Printf(newSuccessTemplate,
				projectPath, modName, projectName, formatLatency(time.Since(start)))
		}
	}()

	if templateType != basicTemplateType {
		return createComplex(projectPath, modName)
	}
	return createBasic(projectPath, modName, selected)
}

func chooseMiddlewares(cmd *cobra.Command) ([]string, error) {
	if cmd.Flags().Changed("middleware") {
		if templateType != basicTemplateType {
			return nil, errors.New("--middleware applies to the basic template only")
		}
		return parseMiddlewares(middlewares)
	}
	if templateType != basicTemplateType || !isInteractive() {
		return defaultMiddlewares, nil
	}
	selected, err := selectMiddlewares(middlewareNames(), defaultMiddlewares)
	if err != nil {
		return nil, fmt.Errorf("select middlewares: %w", err)
	}
	return selected, nil
}

func parseMiddlewares(names []string) ([]string, error) {
	known := middlewareNames()
	var selected []string
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" || slices.Contains(selected, name) {
			continue
		}
		if !slices.Contains(known, name) {
			return nil, fmt.Errorf("unknown middleware %q, choose from: %s", name, strings.Join(known, ", "))
		}
		selected = append(selected, name)
	}
	return selected, nil
}

func basicTemplate(selected []string) ([]byte, error) {
	var imports, uses strings.Builder
	for _, m := range middlewareCatalog {
		if !slices.Contains(selected, m.name) {
			continue
		}
		ident := m.name
		if m.alias != "" {
			ident = m.alias
			fmt.Fprintf(&imports, "%s ", m.alias)
		}
		fmt.Fprintf(&imports, "%q\n", "github.com/gofiber/fiber/v3/middleware/"+m.name)
		fmt.Fprintf(&uses, "app.Use(%s.New())\n", ident)
	}

	src := fmt.Sprintf(newBasicTemplate, imports.String(), uses.String())
	formatted, err := format.Source([]byte(src))
	if err != nil {
		return nil, fmt.Errorf("format main.go: %w", err)
	}
	return formatted, nil
}

func createProject(projectPath string) error {
	if err := os.Mkdir(projectPath, 0o750); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}

	if err := os.Chdir(projectPath); err != nil {
		return fmt.Errorf("change directory: %w", err)
	}

	return nil
}

func createBasic(projectPath, modName string, selected []string) error {
	mainGo, err := basicTemplate(selected)
	if err != nil {
		return err
	}
	if err := createFile(fmt.Sprintf("%s%cmain.go", projectPath, os.PathSeparator), string(mainGo)); err != nil {
		return err
	}

	// tidy resolves the template's imports, so the project builds right away
	for _, args := range [][]string{{"mod", "init", modName}, {"mod", "tidy"}} {
		cmd := execCommand("go", args...)
		cmd.Dir = projectPath
		if err := runCmd(cmd); err != nil {
			return err
		}
	}

	return nil
}

const (
	githubPrefix = "https://github.com/"
	defaultRepo  = "gofiber/boilerplate"
)

var fullPathRegex = regexp.MustCompile(`^(http|https|git)`)

func createComplex(projectPath, modName string) error {
	git, err := execLookPath("git")
	if err != nil {
		return err
	}

	toClone := githubPrefix + repo
	if isFullPath := fullPathRegex.MatchString(repo); isFullPath {
		toClone = repo
	}

	if err := runCmd(execCommand(git, "clone", toClone, projectPath)); err != nil {
		return err
	}

	if repo == defaultRepo {
		if err := replace(projectPath, "go.mod", "boilerplate", modName); err != nil {
			return err
		}

		if err := replace(projectPath, "*.go", "boilerplate", modName); err != nil {
			return err
		}
	}
	return nil
}

var (
	newExamples = `  fiber new fiber-demo
  Generates a project with go module name fiber-demo

  fiber new fiber-demo your.own/module/name
  Specific the go module name

  fiber new fiber-demo --middleware recover,logger,cors
  Generate a basic project with the chosen middlewares (asked interactively in a terminal)

  fiber new fiber-demo -t=complex
  Generate a complex project

  fiber new fiber-demo -t complex -r githubId/repo
  Generate project based on Github repo

  fiber new fiber-demo -t complex -r https://anyProvider.com/username/repo.git
  Generate project based on repo outside Github with https

  fiber new fiber-demo -t complex -r git@anyProvider.com:id/repo.git
  Generate project based on repo outside Github with ssh`

	newBasicTemplate = `package main

import (
	"log"

	"github.com/gofiber/fiber/v3"
	%s)

func main() {
	app := fiber.New()
	%s
	app.Get("/", func(c fiber.Ctx) error {
		return c.SendString("Hello, World!")
	})

	log.Fatal(app.Listen(":3000"))
}`

	newSuccessTemplate = `
Scaffolding project in %s (module %s)

  Done. Now run:

  cd %s
  fiber dev

✨  Done in %s.
`
)
