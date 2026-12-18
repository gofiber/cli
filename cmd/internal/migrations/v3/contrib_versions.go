package v3

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	semver "github.com/Masterminds/semver/v3"
	"golang.org/x/mod/modfile"
	"golang.org/x/sync/singleflight"
)

// contribV3ProxyPrefix is where the module proxy serves the modules of contrib for v3.
var contribV3ProxyPrefix = "https://proxy.golang.org/github.com/gofiber/contrib/v3/"

var (
	contribV3VersionMu      sync.Mutex
	contribV3VersionCache   = make(map[string]string)
	contribV3VersionFetcher = fetchContribV3Version
	contribV3VersionGroup   singleflight.Group
	contribHTTPClient       = &http.Client{}
)

// contribV3Version returns the release of a module of contrib for v3 to require: the newest
// that requires no newer Fiber than target, or the latest when target is nil.
func contribV3Version(module string, target *semver.Version) (string, error) {
	key := module
	if target != nil {
		key += "@" + target.String()
	}
	contribV3VersionMu.Lock()
	if v, ok := contribV3VersionCache[key]; ok {
		contribV3VersionMu.Unlock()
		return v, nil
	}
	fetcher := contribV3VersionFetcher
	contribV3VersionMu.Unlock()

	res, err, _ := contribV3VersionGroup.Do(key, func() (any, error) {
		v, fetchErr := fetcher(module, target)
		if fetchErr != nil {
			return "", fetchErr
		}

		contribV3VersionMu.Lock()
		contribV3VersionCache[key] = v
		contribV3VersionMu.Unlock()
		return v, nil
	})
	if err != nil {
		return "", fmt.Errorf("fetch contrib version: %w", err)
	}

	v, ok := res.(string)
	if !ok {
		return "", fmt.Errorf("unexpected contrib version type %T", res)
	}

	return v, nil
}

// fetchContribV3Version returns the newest release of a module of contrib for v3 whose
// go.mod requires no newer Fiber than target: a release requires the release of Fiber it was
// built with, and go mod tidy would take the newer Fiber the latest may require. Without a
// target, or without a release that fits it, it is the latest.
func fetchContribV3Version(module string, target *semver.Version) (string, error) {
	latest, err := fetchContribLatest(module)
	if err != nil || target == nil {
		return latest, err
	}
	if fits, err := contribFits(module, latest, target); err == nil && fits {
		return latest, nil
	}

	list, err := contribGet(module + "/@v/list")
	if err != nil {
		return latest, nil //nolint:nilerr // without the list, the latest is the best there is
	}
	var versions []*semver.Version
	for line := range strings.FieldsSeq(string(list)) {
		if v, err := semver.NewVersion(line); err == nil && v.Prerelease() == "" {
			versions = append(versions, v)
		}
	}
	slices.SortFunc(versions, func(a, b *semver.Version) int { return b.Compare(a) })
	for _, v := range versions {
		if v.Original() == latest {
			continue
		}
		if fits, err := contribFits(module, v.Original(), target); err == nil && fits {
			return v.Original(), nil
		}
	}
	return latest, nil
}

// contribFits reports whether the release of a module requires no newer Fiber than target.
func contribFits(module, version string, target *semver.Version) (bool, error) {
	mod, err := contribGet(module + "/@v/" + version + ".mod")
	if err != nil {
		return false, err
	}
	file, err := modfile.ParseLax("go.mod", mod, nil)
	if err != nil {
		return false, fmt.Errorf("parse go.mod of %s %s: %w", module, version, err)
	}
	for _, req := range file.Require {
		if req.Mod.Path != fiberV3Path {
			continue
		}
		v, err := semver.NewVersion(req.Mod.Version)
		if err != nil {
			return false, fmt.Errorf("parse fiber version of %s %s: %w", module, version, err)
		}
		return !v.GreaterThan(target), nil
	}
	return true, nil
}

func fetchContribLatest(module string) (string, error) {
	body, err := contribGet(module + "/@latest")
	if err != nil {
		return "", fmt.Errorf("fetch latest version: %w", err)
	}

	var data struct {
		Version string `json:"Version"` //nolint:tagliatelle // field name defined by proxy
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return "", fmt.Errorf("parse latest version: %w", err)
	}
	if data.Version == "" {
		return "", fmt.Errorf("latest version not found for %s", module)
	}

	return data.Version, nil
}

// contribGet returns the body of a path of the module proxy under contribV3ProxyPrefix.
func contribGet(path string) (body []byte, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, contribV3ProxyPrefix+path, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	res, err := contribHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", path, err)
	}
	defer func() {
		if cerr := res.Body.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get %s: unexpected status %d", path, res.StatusCode)
	}
	body, err = io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return body, nil
}

// SetContribV3VersionFetcher overrides the function used to fetch contrib module versions.
// It resets the cached versions and returns a restore function to revert the change.
func SetContribV3VersionFetcher(fn func(string) (string, error)) func() {
	contribV3VersionMu.Lock()
	prev := contribV3VersionFetcher
	contribV3VersionFetcher = func(module string, _ *semver.Version) (string, error) { return fn(module) }
	contribV3VersionCache = make(map[string]string)
	contribV3VersionMu.Unlock()
	return func() {
		contribV3VersionMu.Lock()
		contribV3VersionFetcher = prev
		contribV3VersionCache = make(map[string]string)
		contribV3VersionMu.Unlock()
	}
}
