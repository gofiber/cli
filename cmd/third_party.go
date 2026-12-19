package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/mod/modfile"
	modpath "golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/gofiber/cli/cmd/internal"
)

var (
	latestContribVersionFn     = latestContribVersion
	latestStorageVersionFn     = func(module, major string) string { return latestThirdPartyVersion("storage", module, major) }
	resolvableStorageVersionFn = latestStorageVersion
	latestTemplateVersionFn    = func(module, major string) string { return latestThirdPartyVersion("template", module, major) }
)

const vendorDir = "vendor"

const contribModulePrefix = "github.com/gofiber/contrib/v3/"

func refreshContrib(cmd *cobra.Command, cwd, hash string) (bool, error) {
	modules, err := findContribModules(cwd)
	if err != nil {
		return false, fmt.Errorf("find modules: %w", err)
	}
	if len(modules) == 0 {
		return false, nil
	}

	versions := make(map[string]string, len(modules))
	// a version the user typed, or a pinned commit, goes in even when older than the one required
	explicit := make(map[string]bool, len(modules))
	seenModules := make(map[string]struct{}, len(modules))
	if hash == "" {
		reader := bufio.NewReader(cmd.InOrStdin())
		for _, m := range modules {
			targetModule := internal.NormalizeContribModule(m)
			if _, ok := seenModules[targetModule]; ok {
				continue
			}
			seenModules[targetModule] = struct{}{}
			latest := latestContribVersionFn(targetModule)
			prompt := fmt.Sprintf("Version for %s%s (default %s): ", contribModulePrefix, targetModule, latest)
			cmd.Print(prompt)
			line, err := reader.ReadString('\n')
			if err != nil && err != io.EOF {
				return false, fmt.Errorf("read input: %w", err)
			}
			v := strings.TrimSpace(line)
			if v == "" {
				v = latest
			} else {
				if !strings.HasPrefix(v, "v") && semver.IsValid("v"+v) {
					v = "v" + v
				}
				explicit[targetModule] = true
			}
			if v != "" {
				versions[targetModule] = v
			}
		}
	} else {
		var unpinned []unpinnedModule
		for _, m := range modules {
			targetModule := internal.NormalizeContribModule(m)
			if _, ok := seenModules[targetModule]; ok {
				continue
			}
			seenModules[targetModule] = struct{}{}
			// the major of the latest release names the module at the commit
			latest := latestContribVersionFn(targetModule)
			if latest == "" {
				return false, fmt.Errorf("pin %s%s to commit %s: the Go module proxy gave no release of it", contribModulePrefix, targetModule, hash)
			}
			path := contribModulePrefix + targetModule + majorPath(majorFromVersion(latest))
			v, err := commitVersion(path, hash)
			var notAt notAtCommitError
			switch {
			case errors.As(err, &notAt):
				unpinned = append(unpinned, unpinnedModule{path: path, err: err})
				continue
			case err != nil:
				return false, fmt.Errorf("pin %s to commit %s: %w", path, hash, err)
			}
			versions[targetModule] = v
			explicit[targetModule] = true
		}
		if err := reportUnpinned(cmd, hash, "contrib", unpinned, len(versions)); err != nil {
			return false, err
		}
	}
	if len(versions) == 0 {
		return false, nil
	}

	re := regexp.MustCompile(`"github\.com/gofiber/contrib(?:/v\d+)?/([a-zA-Z0-9_]+)(?:/v\d+)?([^\"]*)"`)
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		return re.ReplaceAllStringFunc(content, func(s string) string {
			sub := re.FindStringSubmatch(s)
			mod := sub[1]
			targetModule := internal.NormalizeContribModule(mod)
			rest := sub[2]
			ver, ok := versions[targetModule]
			if !ok {
				return s
			}
			major := majorFromVersion(ver)
			return fmt.Sprintf("\"%s%s%s\"", contribModulePrefix+targetModule, majorPath(major), rest)
		})
	})
	if err != nil {
		return false, fmt.Errorf("refresh imports: %w", err)
	}

	contribModule := regexp.MustCompile(`^github\.com/gofiber/contrib/(?:v\d+/)?([a-zA-Z0-9_]+)(?:/v\d+)?$`)
	changedMod, err := updateGoModRequirements(cwd, func(path string) (requirementTarget, bool) {
		m := contribModule.FindStringSubmatch(path)
		if m == nil {
			return requirementTarget{}, false
		}
		mod := internal.NormalizeContribModule(m[1])
		ver, ok := versions[mod]
		if !ok {
			return requirementTarget{}, false
		}
		return requirementTarget{path: contribModulePrefix + mod + majorPath(majorFromVersion(ver)), version: ver, explicit: explicit[mod]}, true
	})
	if err != nil {
		return false, err
	}

	if changed || changedMod {
		cmd.Println("Refreshing contrib packages")
	}
	return changed || changedMod, nil
}

func findContribModules(cwd string) ([]string, error) {
	modules := make(map[string]struct{})
	re := regexp.MustCompile(`(?:^|[^\w])github\.com/gofiber/contrib/(?:v\d+/)?([a-zA-Z0-9_]+)\b`) // capture module name, anchored to avoid partial matches
	err := filepath.WalkDir(cwd, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("walk path: %w", err)
		}
		if d.IsDir() {
			if d.Name() == vendorDir {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		b, err := os.ReadFile(path) // #nosec G304
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		matches := re.FindAllStringSubmatch(string(b), -1)
		for _, m := range matches {
			modules[m[1]] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", cwd, err)
	}
	res := make([]string, 0, len(modules))
	for m := range modules {
		res = append(res, m)
	}
	slices.Sort(res)
	return res, nil
}

func latestContribVersion(module string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := fmt.Sprintf("https://proxy.golang.org/%s%s/@latest", contribModulePrefix, module)
	b, status, err := cachedGET(ctx, url)
	if err != nil || status != 200 {
		return ""
	}
	var data struct {
		Version string `json:"Version"` //nolint:tagliatelle // field name defined by proxy
	}
	if err := json.Unmarshal(b, &data); err != nil {
		return ""
	}
	return data.Version
}

func majorFromVersion(v string) string {
	v = strings.TrimPrefix(v, "v")
	idx := strings.IndexAny(v, ".-")
	if idx >= 0 {
		v = v[:idx]
	}
	return "v" + v
}

func majorPath(major string) string {
	if major == "" || major == "v0" || major == "v1" {
		return ""
	}
	return "/" + major
}

// refreshThirdParty moves the modules of a repository of gofiber that the project uses, at the
// majors it uses, to their latest releases: those of resolvableFn, which also returns lines that
// tell of the newer releases it skipped, when there is one, or else those of latestFn. A pinned
// commit goes in as it is, as the version that the Go module proxy gives it.
func refreshThirdParty(cmd *cobra.Command, cwd, hash, repo, label string,
	latestFn func(string, string) string, resolvableFn func(string, string) (string, []string),
) (bool, error) {
	modules, err := findThirdPartyModules(cwd, repo)
	if err != nil {
		return false, fmt.Errorf("find modules: %w", err)
	}
	if len(modules) == 0 {
		return false, nil
	}

	versions := make(map[string]string, len(modules))
	var unpinned []unpinnedModule
	for _, mod := range slices.Sorted(maps.Keys(modules)) {
		major := modules[mod]
		if hash != "" {
			path := "github.com/gofiber/" + repo + "/" + mod
			if major != "" {
				path += "/" + major
			}
			v, err := commitVersion(path, hash)
			var notAt notAtCommitError
			switch {
			case errors.As(err, &notAt):
				unpinned = append(unpinned, unpinnedModule{path: path, err: err})
				continue
			case err != nil:
				return false, fmt.Errorf("pin %s to commit %s: %w", path, hash, err)
			}
			versions[mod] = v
			continue
		}

		var latest string
		var skipped []string
		if resolvableFn != nil {
			latest, skipped = resolvableFn(mod, major)
		} else {
			latest = latestFn(mod, major)
		}
		for _, line := range skipped {
			cmd.Println(line)
		}
		if latest != "" {
			versions[mod] = latest
		}
	}
	if hash != "" {
		if err := reportUnpinned(cmd, hash, repo, unpinned, len(versions)); err != nil {
			return false, err
		}
	}
	if len(versions) == 0 {
		return false, nil
	}

	re := regexp.MustCompile(fmt.Sprintf(`"github\.com/gofiber/%s/([a-zA-Z0-9_]+)(?:/v\d+)?([^\"]*)"`, regexp.QuoteMeta(repo)))
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		return re.ReplaceAllStringFunc(content, func(s string) string {
			sub := re.FindStringSubmatch(s)
			mod := sub[1]
			rest := sub[2]
			ver, ok := versions[mod]
			if !ok {
				return s
			}
			major := majorFromVersion(ver)
			return fmt.Sprintf("\"github.com/gofiber/%s/%s%s%s\"", repo, mod, majorPath(major), rest)
		})
	})
	if err != nil {
		return false, fmt.Errorf("refresh imports: %w", err)
	}

	reModule := regexp.MustCompile(fmt.Sprintf(`^github\.com/gofiber/%s/([a-zA-Z0-9_]+)(?:/v\d+)?$`, regexp.QuoteMeta(repo)))
	changedMod, err := updateGoModRequirements(cwd, func(path string) (requirementTarget, bool) {
		m := reModule.FindStringSubmatch(path)
		if m == nil {
			return requirementTarget{}, false
		}
		ver, ok := versions[m[1]]
		if !ok {
			return requirementTarget{}, false
		}
		newPath := fmt.Sprintf("github.com/gofiber/%s/%s%s", repo, m[1], majorPath(majorFromVersion(ver)))
		return requirementTarget{path: newPath, version: ver, explicit: hash != ""}, true
	})
	if err != nil {
		return false, err
	}

	if changed || changedMod {
		cmd.Printf("Refreshing %s packages\n", label)
	}
	return changed || changedMod, nil
}

func refreshStorage(cmd *cobra.Command, cwd, hash string) (bool, error) {
	return refreshThirdParty(cmd, cwd, hash, "storage", "storage", latestStorageVersionFn, resolvableStorageVersionFn)
}

func refreshTemplates(cmd *cobra.Command, cwd, hash string) (bool, error) {
	return refreshThirdParty(cmd, cwd, hash, "template", "template", latestTemplateVersionFn, nil)
}

// requirementTarget is the module and the release that a requirement moves to. An explicit
// release, which the user chose, goes in even when the project requires a newer one.
type requirementTarget struct {
	path     string
	version  string
	explicit bool
}

// updateGoModRequirements rewrites the requirements of the go.mod of cwd that target maps to a
// module and a release. Only the require directives change: a line of a replace or an exclude
// block reads the same, which is why the go.mod parser finds them. A requirement of a newer
// release of the same module stays, unless the release is explicit, and a second requirement of
// a module goes.
func updateGoModRequirements(cwd string, target func(path string) (requirementTarget, bool)) (bool, error) {
	modFile := filepath.Join(cwd, "go.mod")
	b, err := os.ReadFile(modFile) // #nosec G304
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read go.mod: %w", err)
	}
	content := string(b)
	file, err := modfile.ParseLax(modFile, b, nil)
	if err != nil {
		return false, fmt.Errorf("parse go.mod: %w", err)
	}

	type edit struct {
		text       string
		start, end int
	}
	var edits []edit
	required := map[string]bool{}
	for _, req := range file.Require {
		t, ok := target(req.Mod.Path)
		if !ok {
			continue
		}
		newPath, version := t.path, t.version
		if required[newPath] {
			start := strings.LastIndexByte(content[:req.Syntax.Start.Byte], '\n') + 1
			end := len(content)
			if i := strings.IndexByte(content[req.Syntax.End.Byte:], '\n'); i >= 0 {
				end = req.Syntax.End.Byte + i + 1
			}
			edits = append(edits, edit{start: start, end: end})
			continue
		}
		required[newPath] = true
		if newPath == req.Mod.Path && (req.Mod.Version == version || !t.explicit && semver.Compare(req.Mod.Version, version) > 0) {
			continue
		}
		verb := ""
		if !req.Syntax.InBlock {
			verb = "require "
		}
		edits = append(edits, edit{start: req.Syntax.Start.Byte, end: req.Syntax.End.Byte, text: verb + newPath + " " + version})
	}
	if len(edits) == 0 {
		return false, nil
	}
	// from the last edit to the first, so that the offsets of the others hold
	for _, e := range slices.Backward(edits) {
		content = content[:e.start] + e.text + content[e.end:]
	}
	if err := os.WriteFile(modFile, []byte(content), 0o600); err != nil {
		return false, fmt.Errorf("write go.mod: %w", err)
	}
	return true, nil
}

// maxStorageReleases bounds the releases of a module of gofiber/storage that the refresh reads
// the go.mod of.
const maxStorageReleases = 50

// latestStorageVersion returns the newest release of a module of gofiber/storage, at the major
// the project uses, that go mod tidy can resolve, and lines that tell of the newer releases it
// skipped. Releases of gofiber/storage require modules of the repository, such as its
// testhelpers, at versions that were never published: go mod tidy cannot resolve them. A
// release the Go module proxy gives no answer for is one it cannot vouch for: it returns no
// release then, and the module stays as the project requires it.
func latestStorageVersion(module, major string) (string, []string) {
	path := "github.com/gofiber/storage/" + module
	if major != "" {
		path += "/" + major
	}
	releases, err := moduleReleases(path)
	if err != nil {
		return "", []string{fmt.Sprintf("Could not list the releases of %s: %v; it stays as the project requires it", path, err)}
	}
	if len(releases) == 0 {
		return latestThirdPartyVersion("storage", module, major), nil
	}

	published := map[string]bool{}
	skippedFor := map[string][]string{}
	var missing []string
	skippedLines := func() []string {
		lines := make([]string, 0, len(missing)+1)
		for _, req := range missing {
			vs := skippedFor[req] // from the newest to the oldest
			if len(vs) == 1 {
				lines = append(lines, fmt.Sprintf("Skipping %s %s: it requires %s, which the Go module proxy does not have", path, vs[0], req))
				continue
			}
			lines = append(lines, fmt.Sprintf("Skipping %d releases of %s, %s to %s: they require %s, which the Go module proxy does not have",
				len(vs), path, vs[len(vs)-1], vs[0], req))
		}
		return lines
	}
	for i, v := range releases {
		if i == maxStorageReleases {
			break
		}
		req, err := unpublishedStorageRequirement(path, v, published)
		if err != nil {
			return "", append(skippedLines(), fmt.Sprintf("Could not check %s %s: %v; it stays as the project requires it", path, v, err))
		}
		if req == "" {
			return v, skippedLines()
		}
		if _, ok := skippedFor[req]; !ok {
			missing = append(missing, req)
		}
		skippedFor[req] = append(skippedFor[req], v)
	}
	lines := skippedLines()
	if len(lines) > 0 {
		lines = append(lines, fmt.Sprintf("No release of %s resolves: it stays as the project requires it", path))
	}
	return "", lines
}

// unpublishedStorageRequirement returns the first requirement of release version of the module
// at path, among the modules of gofiber/storage, that the Go module proxy does not have, as
// "path version", or "" if there is none. published remembers what the proxy answered. It
// reports an error when the proxy gives no answer it can go by.
func unpublishedStorageRequirement(path, version string, published map[string]bool) (string, error) {
	b, status, err := proxyGET(path, version, ".mod")
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("the go.mod of the release: %s", http.StatusText(status))
	}
	file, err := modfile.ParseLax("go.mod", b, nil)
	if err != nil {
		return "", fmt.Errorf("parse the go.mod of the release: %w", err)
	}
	for _, req := range file.Require {
		if req.Mod.Path != "github.com/gofiber/storage" && !strings.HasPrefix(req.Mod.Path, "github.com/gofiber/storage/") {
			continue
		}
		key := req.Mod.Path + " " + req.Mod.Version
		ok, known := published[key]
		if !known {
			_, status, err := proxyGET(req.Mod.Path, req.Mod.Version, ".info")
			switch {
			case err != nil:
				return "", err
			case status == http.StatusOK:
				ok = true
			case status == http.StatusNotFound || status == http.StatusGone:
				ok = false
			default:
				return "", fmt.Errorf("%s: %s", key, http.StatusText(status))
			}
			published[key] = ok
		}
		if !ok {
			return key, nil
		}
	}
	return "", nil
}

// moduleReleases returns the releases of the module at path that the Go module proxy lists,
// from the newest to the oldest, without pre-releases.
func moduleReleases(path string) ([]string, error) {
	b, status, err := proxyGET(path, "", "list")
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound || status == http.StatusGone {
		return nil, nil
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("the list of releases: %s", http.StatusText(status))
	}
	var releases []string
	for v := range strings.FieldsSeq(string(b)) {
		if semver.IsValid(v) && semver.Prerelease(v) == "" && semver.Build(v) == "" {
			releases = append(releases, v)
		}
	}
	slices.SortFunc(releases, func(a, b string) int { return semver.Compare(b, a) })
	return releases, nil
}

// commitVersion returns the version that the Go module proxy gives commit hash of the module at
// path: the release the commit is, or the pseudo-version that go writes for it, which builds on
// the newest release that the commit follows. A pseudo-version built on a release that the commit
// does not follow is one go refuses.
func commitVersion(path, hash string) (string, error) {
	// the proxy fetches a commit it has not seen from its repository, which takes a while
	b, status, err := proxyGETWithin(path, hash, ".info", commitLookupTimeout)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		msg := strings.TrimSpace(string(b))
		if msg == "" {
			msg = http.StatusText(status)
		}
		if status == http.StatusNotFound || status == http.StatusGone {
			return "", notAtCommitError(msg)
		}
		return "", errors.New(msg)
	}
	var info struct {
		Version string `json:"Version"` //nolint:tagliatelle // field name defined by proxy
	}
	if err := json.Unmarshal(b, &info); err != nil {
		return "", fmt.Errorf("decode the version: %w", err)
	}
	if !semver.IsValid(info.Version) {
		return "", errors.New("the Go module proxy gave no version")
	}
	return info.Version, nil
}

// unpinnedModule is a module that a pinned commit does not hold, and the answer of the proxy.
type unpinnedModule struct {
	err  error
	path string
}

// reportUnpinned tells of the modules that a pinned commit does not hold, which stay as the
// project requires them, given that it pinned others. A commit that pins no module is an error:
// a mistyped one, or one of another repository.
func reportUnpinned(cmd *cobra.Command, hash, repo string, unpinned []unpinnedModule, pinned int) error {
	if len(unpinned) == 0 {
		return nil
	}
	if pinned == 0 {
		reasons := make([]string, 0, len(unpinned))
		for _, u := range unpinned {
			reasons = append(reasons, u.path+": "+u.err.Error())
		}
		return fmt.Errorf("commit %s pins no module of %s: %s", hash, repo, strings.Join(reasons, "; "))
	}
	for _, u := range unpinned {
		cmd.Printf("Could not pin %s to commit %s: %v; it stays as the project requires it\n", u.path, hash, u.err)
	}
	return nil
}

// notAtCommitError is the answer of the Go module proxy that a commit does not hold a module, at
// least not under the path asked: no such commit, or a module that moved to another major.
type notAtCommitError string

func (e notAtCommitError) Error() string { return string(e) }

// proxyGET asks the Go module proxy for the file of the module at path: the list of its
// versions, with an empty version, or the .info or .mod of a version.
func proxyGET(path, version, file string) ([]byte, int, error) {
	return proxyGETWithin(path, version, file, proxyTimeout)
}

// proxyGETWithin is proxyGET with the time each request has.
func proxyGETWithin(path, version, file string, timeout time.Duration) ([]byte, int, error) {
	escaped, err := modpath.EscapePath(path)
	if err != nil {
		return nil, 0, fmt.Errorf("escape %s: %w", path, err)
	}
	url := "https://proxy.golang.org/" + escaped + "/@v/"
	if version == "" {
		url += file
	} else {
		v, err := modpath.EscapeVersion(version)
		if err != nil {
			return nil, 0, fmt.Errorf("escape %s: %w", version, err)
		}
		url += v + file
	}
	// a failure that may pass is tried again
	var lastErr error
	for attempt := range proxyAttempts {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * proxyRetryDelay)
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		body, status, err := cachedGET(ctx, url)
		cancel()
		switch {
		case err != nil:
			lastErr = err
		case status == http.StatusTooManyRequests || status >= http.StatusInternalServerError:
			lastErr = errors.New(http.StatusText(status))
		default:
			return body, status, nil
		}
	}
	return nil, 0, fmt.Errorf("ask the Go module proxy for %s: %w", url, lastErr)
}

// proxyAttempts is how many times proxyGET asks, and proxyRetryDelay how long it waits before
// it asks again, longer each time. proxyTimeout is the time a request has, and
// commitLookupTimeout the time of one for a commit.
const (
	proxyAttempts       = 3
	proxyRetryDelay     = 200 * time.Millisecond
	proxyTimeout        = 10 * time.Second
	commitLookupTimeout = time.Minute
)

func findThirdPartyModules(cwd, repo string) (map[string]string, error) {
	modules := make(map[string]string)
	re := regexp.MustCompile(fmt.Sprintf(`(?:^|[^\w])github\.com/gofiber/%s/([a-zA-Z0-9_]+)(?:/(v\d+))?\b`, regexp.QuoteMeta(repo)))
	err := filepath.WalkDir(cwd, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("walk path: %w", err)
		}
		if d.IsDir() {
			if d.Name() == vendorDir {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		b, err := os.ReadFile(path) // #nosec G304
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		matches := re.FindAllStringSubmatch(string(b), -1)
		for _, m := range matches {
			modules[m[1]] = m[2]
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", cwd, err)
	}
	return modules, nil
}

func latestThirdPartyVersion(repo, module, major string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := fmt.Sprintf("https://proxy.golang.org/github.com/gofiber/%s/%s", repo, module)
	if major != "" {
		url += "/" + major
	}
	url += "/@latest"
	b, status, err := cachedGET(ctx, url)
	if err != nil || status != 200 {
		return ""
	}
	var data struct {
		Version string `json:"Version"` //nolint:tagliatelle // field name defined by proxy
	}
	if err := json.Unmarshal(b, &data); err != nil {
		return ""
	}
	return data.Version
}
