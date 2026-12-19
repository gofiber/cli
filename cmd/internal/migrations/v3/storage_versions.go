package v3

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/spf13/cobra"
	"golang.org/x/mod/modfile"
	modsemver "golang.org/x/mod/semver"

	"github.com/gofiber/cli/cmd/internal"
)

// reStorageImport matches storage imports with or without version suffix.
// Examples:
//
//	"github.com/gofiber/storage/sqlite3"
//	"github.com/gofiber/storage/redis/v2"
//	"github.com/gofiber/storage/postgres/v3"
var reStorageImport = regexp.MustCompile(`"github\.com/gofiber/storage/([a-zA-Z0-9_-]+)(?:/v(\d+))?"`)

// storageMinimumVersions maps storage package names to their minimum required major version
// for Fiber v3 compatibility. These represent the target versions that storage packages
// should be migrated to based on their latest stable releases in the gofiber/storage repository.
var storageMinimumVersions = map[string]string{
	// v3 adapters (minimum required major version)
	"postgres": "v3", // Latest: v3.3.1
	"redis":    "v3", // Latest: v3.4.2

	// v2 adapters (minimum required major version)
	"arangodb":  "v2", // Latest: v2.2.2
	"azureblob": "v2", // Latest: v2.2.2
	"badger":    "v2", // Latest: v2.1.2
	"bbolt":     "v2", // Latest: v2.1.2
	"couchbase": "v2", // Latest: v2.2.2
	"dynamodb":  "v2", // Latest: v2.2.2
	"etcd":      "v2", // Latest: v2.2.0
	"memcache":  "v2", // Latest: v2.1.1
	"memory":    "v2", // Latest: v2.1.1
	"mongodb":   "v2", // Latest: v2.2.1
	"mssql":     "v2", // Latest: v2.1.2
	"mysql":     "v2", // Latest: v2.3.0
	"pebble":    "v2", // Latest: v2.1.1
	"ristretto": "v2", // Latest: v2.1.1
	"s3":        "v2", // Latest: v2.4.2
	"sqlite3":   "v2", // Latest: v2.2.2

	// Note: v1/unversioned adapters are intentionally excluded as they don't
	// require migration. These packages remain on v0.x or v1.x versions:
	// aerospike, cassandra, clickhouse, cloudflarekv, coherence, leveldb,
	// minio, mockstorage, nats, neo4j, rueidis, scylladb, surrealdb, valkey
}

// storageContextVersions are the first releases of the storage modules whose Storage has the
// methods with a context that the Storage of Fiber v3 asks for, keyed by the path of the
// module after github.com/gofiber/storage/. An older release does not compile as a Storage
// of v3. A release whose tests need a release of the test helpers of the storage repository
// that does not exist is skipped, because go mod tidy cannot resolve it: redis/v3 v3.3.0 and
// v3.4.0, rueidis v1.3.0 and v1.3.1, valkey v0.2.0, and mysql/v2 from v2.3.0.
//
//nolint:goconst // each module's first release with a context is its own
var storageContextVersions = map[string]string{
	"arangodb/v2":  "v2.2.0",
	"azureblob/v2": "v2.2.0",
	"badger/v2":    "v2.1.0",
	"bbolt/v2":     "v2.1.0",
	"couchbase/v2": "v2.2.0",
	"dynamodb/v2":  "v2.2.0",
	"etcd/v2":      "v2.1.0",
	"memcache/v2":  "v2.1.0",
	"memory/v2":    "v2.1.0",
	"mongodb/v2":   "v2.2.0",
	"mongodb/v3":   "v3.0.0",
	"mssql/v2":     "v2.1.0",
	"mysql/v2":     "v2.2.0",
	"pebble/v2":    "v2.1.0",
	"postgres/v3":  "v3.3.0",
	"redis/v3":     "v3.4.1",
	"ristretto/v2": "v2.1.0",
	"s3/v2":        "v2.4.0",
	"sqlite3/v2":   "v2.2.0",
	"aerospike":    "v0.2.0",
	"cassandra":    "v0.2.0",
	"clickhouse":   "v0.3.0",
	"cloudflarekv": "v0.2.0",
	"coherence":    "v1.4.0",
	"leveldb":      "v0.2.0",
	"minio":        "v0.4.0",
	"mockstorage":  "v1.1.0",
	"nats":         "v1.3.0",
	"neo4j":        "v0.3.0",
	"rueidis":      "v1.3.2",
	"scylladb":     "v0.2.0",
	"surrealdb":    "v0.2.0",
	"valkey":       "v0.2.1",
}

const storagePrefix = "github.com/gofiber/storage/"

// storageMajor returns the major version a "vN" suffix names, 1 for none.
func storageMajor(suffix string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(suffix, "v"))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

// MigrateStorageVersions updates storage package imports to use the correct latest version.
// This migration handles storage packages from github.com/gofiber/storage/*.
func MigrateStorageVersions(cmd *cobra.Command, cwd string, _, _ *semver.Version) error {
	changed, err := internal.ChangeFileContent(cwd, func(content string) string {
		// Replace storage imports to add or update the version suffix
		return reStorageImport.ReplaceAllStringFunc(content, func(match string) string {
			// Extract the storage package name and current version
			submatches := reStorageImport.FindStringSubmatch(match)
			if len(submatches) < 2 {
				return match
			}
			storagePkg := submatches[1]
			currentVersion := ""
			if len(submatches) > 2 && submatches[2] != "" {
				currentVersion = "v" + submatches[2]
			}

			// Get the minimum required version for this storage package
			minVersion, ok := storageMinimumVersions[storagePkg]
			if !ok {
				// Unknown package - leave unchanged
				return match
			}

			// A major at or above the minimum stays: a newer major is not taken back.
			if storageMajor(currentVersion) >= storageMajor(minVersion) {
				return match
			}

			// Return the updated import with the correct version
			return fmt.Sprintf(`"github.com/gofiber/storage/%s/%s"`, storagePkg, minVersion)
		})
	})
	if err != nil {
		return fmt.Errorf("failed to migrate storage versions: %w", err)
	}

	modChanged, err := migrateStorageModules(cwd)
	if err != nil {
		return err
	}
	if !changed && !modChanged {
		return nil
	}

	cmd.Println("Migrated storage package versions")
	return nil
}

// migrateStorageModules moves the requirements of the storage modules to releases whose
// Storage is one of v3: a requirement of an older major moves to the major the imports moved
// to, unless the go.mod requires that one already, and a release without the methods with a
// context moves up to the first with them, unless a replace of the module says where it
// comes from. The release is the first that is enough, so that go mod tidy does not look for
// the latest, which for mysql/v2 cannot be tidied.
func migrateStorageModules(cwd string) (bool, error) {
	modChanged := false
	walkErr := filepath.WalkDir(cwd, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == vendorDirName {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != goModFileName {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat %s: %w", path, err)
		}
		b, err := os.ReadFile(path) // #nosec G304 -- reading module file
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		content := string(b)
		updated := updateStorageRequirements(content)
		if updated == content {
			return nil
		}
		if err := os.WriteFile(path, []byte(updated), info.Mode().Perm()); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
		modChanged = true
		return nil
	})
	if walkErr != nil {
		return false, fmt.Errorf("failed to migrate storage modules: %w", walkErr)
	}
	return modChanged, nil
}

func updateStorageRequirements(goMod string) string {
	// ParseLax skips the replace directives, which the strict parser reads, but the strict
	// one refuses some files that go can still use: without the replaces, no release moves.
	file, err := modfile.Parse("go.mod", []byte(goMod), nil)
	strict := err == nil
	if !strict {
		if file, err = modfile.ParseLax("go.mod", []byte(goMod), nil); err != nil {
			return goMod
		}
	}
	required := map[string]bool{}
	for _, req := range file.Require {
		required[req.Mod.Path] = true
	}
	replaced := map[string]bool{}
	for _, rep := range file.Replace {
		replaced[rep.Old.Path] = true
	}

	type move struct{ from, to, version string }
	var moves, notes []move
	for _, req := range file.Require {
		rest, ok := strings.CutPrefix(req.Mod.Path, storagePrefix)
		if !ok {
			continue
		}
		name, suffix, _ := strings.Cut(rest, "/")
		if suffix != "" && storageMajor(suffix) == 1 {
			continue // a package below the module, not a module
		}
		major := storageMajor(suffix)
		target := rest
		if minMajor, ok := storageMinimumVersions[name]; ok && major < storageMajor(minMajor) {
			target = name + "/" + minMajor
			notes = append(notes, move{from: req.Mod.Path, to: storagePrefix + target})
			if required[storagePrefix+target] {
				continue // the requirement of the old major goes with go mod tidy
			}
		}
		minVersion, ok := storageContextVersions[target]
		if !ok {
			continue
		}
		// a replace says where a module comes from, which a newer release would not
		if target == rest && (!strict || replaced[req.Mod.Path] || modsemver.Compare(req.Mod.Version, minVersion) >= 0) {
			continue
		}
		moves = append(moves, move{from: req.Mod.Path, to: storagePrefix + target, version: minVersion})
	}
	for _, m := range moves {
		goMod = moveRequirement(goMod, m.from, m.to, m.version)
	}
	// the replaces of an old major stay, with a note: they do not apply to the new major
	for _, m := range notes {
		goMod = noteMovedReplaces(goMod, m.from, m.to)
	}
	return goMod
}
