package internal

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
)

// ExecCommand is used to run external commands. It can be replaced in tests.
var ExecCommand = exec.Command

// RunGoMod executes `go mod tidy` and `go mod download` inside every directory
// under root that contains a go.mod file referencing github.com/gofiber/fiber,
// and `go mod vendor` in those of them that already vendor their dependencies.
// The directories SkipDir names are skipped.
func RunGoMod(root string) error {
	dirs, err := fiberModuleDirs(root)
	if err != nil {
		return fmt.Errorf("find modules: %w", err)
	}
	for _, dir := range dirs {
		subs := []string{"tidy", "download"}
		// A module that does not vendor is not made to: that would add a copy of
		// every dependency to the project.
		if info, err := os.Stat(filepath.Join(dir, vendorDir)); err == nil && info.IsDir() {
			subs = append(subs, "vendor")
		}
		for _, sub := range subs {
			cmd := ExecCommand("go", "mod", sub) // #nosec G204 -- commands are controlled
			setGoWorkOffEnv(cmd)
			cmd.Dir = dir
			if err := runCmd(cmd); err != nil {
				return fmt.Errorf("in %s: %w", dir, err)
			}
		}
	}
	return nil
}

func setGoWorkOffEnv(cmd *exec.Cmd) {
	env := append([]string{}, os.Environ()...)
	if len(cmd.Env) > 0 {
		env = append(env, cmd.Env...)
	}
	filtered := make([]string, 0, len(env)+1)
	for _, e := range env {
		if !strings.HasPrefix(e, "GOWORK=") {
			filtered = append(filtered, e)
		}
	}
	filtered = append(filtered, "GOWORK=off")
	cmd.Env = filtered
}

// fiberModuleDirs returns directories under root containing a go.mod file that
// requires github.com/gofiber/fiber, outside the directories SkipDir names.
func fiberModuleDirs(root string) ([]string, error) {
	var dirs []string
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && SkipDir(root, path, d.Name()) {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "go.mod" {
			b, err := os.ReadFile(path) // #nosec G304 -- reading module file
			if err != nil {
				return fmt.Errorf("read %s: %w", path, err)
			}
			mf, err := modfile.Parse(path, b, nil)
			if err != nil {
				return fmt.Errorf("parse %s: %w", path, err)
			}
			for _, r := range mf.Require {
				if strings.HasPrefix(r.Mod.Path, "github.com/gofiber/fiber") {
					dirs = append(dirs, filepath.Dir(path))
					break
				}
			}
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("walk %s: %w", root, walkErr)
	}
	return dirs, nil
}

func runCmd(cmd *exec.Cmd) error {
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to run %s: %w", cmd.String(), err)
	}
	return nil
}
