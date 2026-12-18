package v3

import (
	"net/http"
	"net/http/httptest"
	"testing"

	semver "github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A release of contrib requires the release of Fiber it was built with. The migration takes
// the newest release of a module that requires no newer Fiber than the target: the latest
// may require a newer one, which go mod tidy would then take.
func Test_fetchContribV3Version_Target(t *testing.T) {
	mods := map[string]string{
		"v1.1.0": "module github.com/gofiber/contrib/v3/zap\n\ngo 1.26\n\nrequire github.com/gofiber/fiber/v3 v3.9.0\n",
		"v1.0.1": "module github.com/gofiber/contrib/v3/zap\n\ngo 1.26\n\nrequire github.com/gofiber/fiber/v3 v3.8.0\n",
		"v1.0.0": "module github.com/gofiber/contrib/v3/zap\n\ngo 1.25\n\nrequire github.com/gofiber/fiber/v3 v3.7.0\n",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := ""
		switch r.URL.Path {
		case "/zap/@latest":
			body = `{"Version":"v1.1.0"}`
		case "/zap/@v/list":
			body = "v1.0.0\nv1.1.0\nv1.0.1\nv1.2.0-rc.1\n"
		default:
			for v, mod := range mods {
				if r.URL.Path == "/zap/@v/"+v+".mod" {
					body = mod
				}
			}
		}
		if body == "" {
			http.NotFound(w, r)
			return
		}
		_, err := w.Write([]byte(body))
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)

	prev := contribV3ProxyPrefix
	contribV3ProxyPrefix = srv.URL + "/"
	t.Cleanup(func() { contribV3ProxyPrefix = prev })

	for _, tt := range []struct {
		target, want string
	}{
		{"", "v1.1.0"},
		{"3.10.0", "v1.1.0"},
		{"3.9.0", "v1.1.0"},
		{"3.8.0", "v1.0.1"},
		{"3.7.5", "v1.0.0"},
		{"3.6.0", "v1.1.0"}, // no release fits: the latest
	} {
		var target *semver.Version
		if tt.target != "" {
			target = semver.MustParse(tt.target)
		}
		got, err := fetchContribV3Version("zap", target)
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, "target %q", tt.target)
	}
}
