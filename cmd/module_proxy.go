package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	modpath "golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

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

// proxyGETWithin asks the Go module proxy for the file of the module at path, the .info of a
// version, within timeout for each request.
func proxyGETWithin(path, version, file string, timeout time.Duration) ([]byte, int, error) {
	escaped, err := modpath.EscapePath(path)
	if err != nil {
		return nil, 0, fmt.Errorf("escape %s: %w", path, err)
	}
	v, err := modpath.EscapeVersion(version)
	if err != nil {
		return nil, 0, fmt.Errorf("escape %s: %w", version, err)
	}
	url := "https://proxy.golang.org/" + escaped + "/@v/" + v + file
	// a failure that may pass is tried again
	var lastErr error
	for attempt := range proxyAttempts {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * proxyRetryDelay)
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		body, status, err := cachedGET(ctx, url, nil)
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

// proxyAttempts is how many times proxyGETWithin asks, and proxyRetryDelay how long it waits
// before it asks again, longer each time. commitLookupTimeout is the time of a request for a
// commit.
const (
	proxyAttempts       = 3
	proxyRetryDelay     = 200 * time.Millisecond
	commitLookupTimeout = time.Minute
)
