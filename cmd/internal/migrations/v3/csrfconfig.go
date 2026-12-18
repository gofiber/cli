package v3

import (
	"fmt"
	"regexp"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"

	"github.com/gofiber/cli/cmd/internal"
)

func MigrateCSRFConfig(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	reSession := regexp.MustCompile(`(?m)\s*SessionKey:\s*[^,\n]+,?\s*(//[^\n]*)?\n`)
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		name := middlewareImportName(content, mwCSRF)
		if name == "" {
			return content
		}
		reConfig := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\.Config{`)
		updated := IterateConfigBlocks(content, reConfig, func(cfg string) string {
			cfg = strings.ReplaceAll(cfg, "Expiration:", "IdleTimeout:")
			cfg = reSession.ReplaceAllString(cfg, "")

			return replaceKeyLookup(cfg, func(indent, val, comma, comment, newline string) string {
				var extractor string
				switch {
				case strings.HasPrefix(val, "header:"):
					extractor = fmt.Sprintf("extractors.FromHeader(%q)", strings.TrimPrefix(val, "header:"))
				case strings.HasPrefix(val, "form:"):
					extractor = fmt.Sprintf("extractors.FromForm(%q)", strings.TrimPrefix(val, "form:"))
				case strings.HasPrefix(val, "query:"):
					extractor = fmt.Sprintf("extractors.FromQuery(%q)", strings.TrimPrefix(val, "query:"))
				default:
					return FormatFieldWithComment(indent, "// TODO: migrate KeyLookup", val, "", comment, newline)
				}

				return FormatFieldWithComment(indent, "Extractor", extractor, comma, comment, newline)
			})
		})

		if updated != content {
			updated = addImport(updated, "github.com/gofiber/fiber/v3/extractors")
		}
		return updated
	})
	if err != nil {
		return fmt.Errorf("failed to migrate CSRF configs: %w", err)
	}
	if !changed {
		return nil
	}

	cmd.Println("Migrating CSRF middleware configs")
	return nil
}
