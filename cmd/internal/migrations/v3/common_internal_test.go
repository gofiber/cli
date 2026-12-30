package v3

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMiddlewareImportName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		content string
		mw      string
		want    string
	}{
		{
			name:    "double quoted",
			content: "package main\nimport \"github.com/gofiber/fiber/v2/middleware/session\"\n",
			mw:      "session",
			want:    "session",
		},
		{
			name:    "raw string backtick",
			content: "package main\nimport `github.com/gofiber/fiber/v2/middleware/session`\n",
			mw:      "session",
			want:    "session",
		},
		{
			name:    "aliased raw string backtick",
			content: "package main\nimport (\n\tsess `github.com/gofiber/fiber/v2/middleware/session`\n)\n",
			mw:      "session",
			want:    "sess",
		},
		{
			name:    "blank import only",
			content: "package main\nimport _ `github.com/gofiber/fiber/v2/middleware/session`\n",
			mw:      "session",
			want:    "",
		},
		{
			name:    "dot import only",
			content: "package main\nimport . \"github.com/gofiber/fiber/v2/middleware/session\"\n",
			mw:      "session",
			want:    "",
		},
		{
			name:    "blank import then named import",
			content: "package main\nimport (\n\t_ \"github.com/gofiber/fiber/v2/middleware/session\"\n\tsess `github.com/gofiber/fiber/v2/middleware/session`\n)\n",
			mw:      "session",
			want:    "sess",
		},
		{
			name:    "commented out import",
			content: "package main\n// import \"github.com/gofiber/fiber/v2/middleware/session\"\n",
			mw:      "session",
			want:    "",
		},
		{
			name:    "non ascii alias",
			content: "package main\nimport sés `github.com/gofiber/fiber/v2/middleware/session`\n",
			mw:      "session",
			want:    "sés",
		},
		{
			name:    "subpackage must not match",
			content: "package main\nimport \"github.com/gofiber/fiber/v2/middleware/session/extra\"\n",
			mw:      "session",
			want:    "",
		},
		{
			name:    "non digit version must not match",
			content: "package main\nimport \"github.com/gofiber/fiber/vx/middleware/session\"\n",
			mw:      "session",
			want:    "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, middlewareImportName(tc.content, tc.mw))
		})
	}
}

func TestAddImportSpec_RawStringExisting(t *testing.T) {
	t.Parallel()

	unnamed := "package main\nimport (\n\t`github.com/gofiber/fiber/v3/extractors`\n)\n"
	assert.Equal(t, unnamed, addImportSpec(unnamed, "", "github.com/gofiber/fiber/v3/extractors"))

	aliased := "package main\nimport (\n\text `github.com/gofiber/fiber/v3/extractors`\n)\n"
	assert.Equal(t, aliased, addImportSpec(aliased, "ext", "github.com/gofiber/fiber/v3/extractors"))

	// An import under another name does not serve code that uses the package name.
	for _, quoted := range []string{"`github.com/gofiber/fiber/v3/extractors`", `"github.com/gofiber/fiber/v3/extractors"`} {
		content := "package main\nimport (\n\text " + quoted + "\n)\n"
		assert.Contains(t, addImportSpec(content, "", "github.com/gofiber/fiber/v3/extractors"), "\n\t\"github.com/gofiber/fiber/v3/extractors\"")
	}
}
