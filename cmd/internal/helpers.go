package internal

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/containerd/console"
	"github.com/muesli/termenv"
	"golang.org/x/tools/imports"
)

const vendorDir = "vendor"

var term = termenv.ColorProfile()

type finishedError struct{ error }

func checkConsole() (size console.WinSize, err error) {
	defer func() {
		if e := recover(); e != nil {
			err = fmt.Errorf("%v", e)
		}
	}()

	size, err = console.Current().Size()
	if err != nil {
		return size, fmt.Errorf("get console size: %w", err)
	}
	return size, nil
}

// FileProcessor processes the file content and returns the modified content.
type FileProcessor func(content string) string

var (
	fileIncludePatterns []string
	fileExcludePatterns []string
	fileFilterMu        sync.RWMutex
)

// SetFileFilters sets the include and exclude patterns used by ChangeFileContent.
func SetFileFilters(include, exclude []string) {
	fileFilterMu.Lock()
	fileIncludePatterns = include
	fileExcludePatterns = exclude
	fileFilterMu.Unlock()
}

// FileIncluded reports whether the include and exclude filters let a migration change the
// file at rel, relative to the migrated directory.
func FileIncluded(rel string) bool {
	fileFilterMu.RLock()
	include := fileIncludePatterns
	exclude := fileExcludePatterns
	fileFilterMu.RUnlock()
	if len(include) > 0 && !matchPatternList(rel, include) {
		return false
	}
	return len(exclude) == 0 || !matchPatternList(rel, exclude)
}

// SkipDir reports whether a migration of root leaves out the directory at path: vendor and,
// as the go command does, testdata and those whose name starts with . or _.
func SkipDir(root, path, name string) bool {
	if name == vendorDir {
		return true
	}
	return path != root && (name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_"))
}

// SkippedFile is a Go file that ChangeFileContent left as it was, because the
// rewrite of it produced code that does not parse.
type SkippedFile struct {
	// File is relative to the migrated directory.
	File string
	// Reason is the first error of the parser, which starts with File.
	Reason string
}

var (
	skippedMu sync.Mutex
	// skipped are keyed by the cleaned migration root, so concurrent runs on
	// different directories (for example parallel tests) never see each other's
	// files.
	skipped = map[string][]SkippedFile{}
)

// recordSkippedFile remembers that the rewrite of rel was not kept. A file that
// several migrations skip is listed once, with the reason of the first.
func recordSkippedFile(root, rel, path string, err error) {
	reason, _, _ := strings.Cut(strings.ReplaceAll(err.Error(), path, rel), "\n")
	if !strings.HasPrefix(reason, rel) {
		reason = rel + ": " + reason
	}
	key := filepath.Clean(root)

	skippedMu.Lock()
	defer skippedMu.Unlock()

	for _, f := range skipped[key] {
		if f.File == rel {
			return
		}
	}
	skipped[key] = append(skipped[key], SkippedFile{File: rel, Reason: reason})
}

// DrainSkippedFiles returns the files that ChangeFileContent left as they were
// for the migration running in root, and forgets them.
func DrainSkippedFiles(root string) []SkippedFile {
	key := filepath.Clean(root)

	skippedMu.Lock()
	defer skippedMu.Unlock()

	drained := skipped[key]
	delete(skipped, key)
	return drained
}

// ChangeFileContent walks through cwd and applies the processorFn to every Go
// file found. Files in a vendor directory are skipped. It returns true if any
// file content was modified.
//
// A rewrite that produces code that does not parse is not written: the file stays
// as it was, the walk goes on with the other files, and DrainSkippedFiles names
// the file.
func ChangeFileContent(cwd string, processorFn FileProcessor) (bool, error) {
	return ChangeFileContentWithPath(cwd, func(_, content string) string { return processorFn(content) })
}

// ChangeFileContentWithPath is ChangeFileContent for a processor that also needs to know
// which file it is given: the path of the file relative to cwd.
func ChangeFileContentWithPath(cwd string, processorFn func(rel, content string) string) (bool, error) {
	changed := false
	err := filepath.Walk(cwd, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if info.IsDir() && SkipDir(cwd, path, info.Name()) {
			return filepath.SkipDir
		}

		// Check if the file is a Go file (ending with ".go")
		if info.IsDir() || !strings.HasSuffix(info.Name(), ".go") {
			return nil
		}

		rel, err := filepath.Rel(cwd, path)
		if err != nil {
			rel = path
		}
		if !FileIncluded(rel) {
			return nil
		}
		fileContent, err := os.ReadFile(path) // #nosec G304
		if err != nil {
			return fmt.Errorf("read file %s: %w", path, err)
		}

		processed := processorFn(rel, string(fileContent))
		if processed != string(fileContent) {
			fixed, err := imports.Process(path, []byte(processed), nil)
			if err != nil {
				recordSkippedFile(cwd, rel, path, err)
				return nil
			}
			processed = string(fixed)
			if err2 := os.WriteFile(path, []byte(processed), 0o600); err2 != nil {
				return fmt.Errorf("write file %s: %w", path, err2)
			}
			changed = true
		}

		return nil
	})
	if err != nil {
		return false, fmt.Errorf("error while traversing the directory tree: %w", err)
	}

	return changed, nil
}

// ReadGoFiles calls fn with the path relative to cwd and the content of every Go file
// under cwd outside a vendor directory, whatever the include and exclude filters say: the
// filters choose the files a migration changes, and a step that learns what the project
// holds reads the files they leave out too.
func ReadGoFiles(cwd string, fn func(rel, content string)) error {
	err := filepath.Walk(cwd, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && SkipDir(cwd, path, info.Name()) {
			return filepath.SkipDir
		}
		if info.IsDir() || !strings.HasSuffix(info.Name(), ".go") {
			return nil
		}
		rel, err := filepath.Rel(cwd, path)
		if err != nil {
			rel = path
		}
		content, err := os.ReadFile(path) // #nosec G304
		if err != nil {
			return fmt.Errorf("read file %s: %w", path, err)
		}
		fn(rel, string(content))
		return nil
	})
	if err != nil {
		return fmt.Errorf("error while traversing the directory tree: %w", err)
	}
	return nil
}

func matchPatternList(name string, patterns []string) bool {
	for _, p := range patterns {
		if matchPattern(name, p) {
			return true
		}
	}
	return false
}

func matchPattern(name, pattern string) bool {
	if ok, err := filepath.Match(pattern, name); err == nil {
		if ok {
			return true
		}
		if !isRegexPattern(pattern) {
			return false
		}
	}
	if re, err := regexp.Compile(pattern); err == nil {
		return re.MatchString(name)
	}
	return name == pattern
}

func isRegexPattern(p string) bool {
	return strings.ContainsAny(p, "^$[]()|+?\\")
}
