---
id: migrate
title: "\U0001F501 Migration"
sidebar_position: 10
---

The `fiber migrate` command upgrades an existing Fiber project to a newer
[github.com/gofiber/fiber](https://github.com/gofiber/fiber) release.
It determines the current version from your `go.mod` file and applies any
necessary migration steps.

## Usage

```bash
fiber migrate --to 3.0.0
```

## Flags

- `-t`, `--to` – Target version to migrate to. Defaults to the latest release
- `--hash` – Commit hash for the Fiber version when migrating to a pseudo version: the version that the Go module proxy gives the commit, of the major of `--to`
- `--third-party` – Refresh third-party modules like `contrib`, `storage`, or `template`. Provide a comma-separated list (e.g. `--third-party=contrib,storage`) and append `@<commit>` to pin to a specific commit
- `-f`, `--force` – Force migration even if already on the target version
- `-s`, `--skip_go_mod` – Skip running `go mod tidy`, `go mod download`, and `go mod vendor`. Without it, `go mod vendor` runs only in modules that already have a `vendor` directory
- `-v`, `--verbose` – Enable verbose output during migration
- `--include` – Comma-separated list of files to include in the migration. Supports glob and regex patterns
- `--exclude` – Comma-separated list of files to exclude from the migration. Supports glob and regex patterns

`--include` and `--exclude` choose the files that change. The migration still reads the
other files to learn what the project holds, such as the packages that import Fiber or the
middlewares that the app registers.

A nested module moves to the new version only when the filters let at least one of its Go
files change. Directories named `vendor` or `testdata`, and those whose name starts with a
dot, are left out, as the go command leaves them out.

## Files that are left as they were

When a rewrite would leave a Go file that does not parse, `fiber migrate` keeps the
file as it was, goes on with the other files, and lists the skipped files at the end
of the run. Migrate them by hand.

## Notes left in the code

Where the code relies on a default that v3 changed, or a use cannot be migrated
safely, `fiber migrate` writes the v3 form where it can and puts a `// TODO:`
comment above the code: a redirect that answers 303 See Other where v2 answered
302 Found, or a session that ends after 30 minutes without a request where v2 kept it
for 24 hours. Find them with:

```bash
git diff -U0 | grep '^+.*// TODO'
```

## Loggers of your own

A logger made for the `AllLogger` of v2 gets the `WithContext(ctx any)` of v3, which
takes the context back where the method uses it, and a method `Logger() any` that
returns the logger. A logger whose type has a field `Logger`, such as one that embeds
the `*log.Logger` of the standard library, gets an adapter type of its name with `V3`
behind it, which has the method and stands for the logger where it is an `AllLogger`.
The logger goes in its adapter where it is given to `SetLogger`, or to a variable, a
parameter, a result or a field of the type `AllLogger` that the same file declares: a
literal, a variable or a parameter of its type, or what a function of the module that
returns one returns. A logger there that the migration cannot tell gets a `// TODO:` note
that names the adapters it may need. Where another file declares the `AllLogger` it is
given to, put such a logger in its adapter by hand.

## Examples

Upgrade to the latest Fiber version:

```bash
fiber migrate
```

Migrate to a specific release:

```bash
fiber migrate --to 3.0.0
```

Use a commit hash for unreleased versions:

```bash
fiber migrate --to 3.0.0 --hash abcdef123456
```

Refresh contrib packages to their latest versions:

```bash
fiber migrate --third-party=contrib
```

Refresh template packages to a specific commit:

```bash
fiber migrate --third-party=template@abcdef123456
```

Refresh both contrib and storage packages at once:

```bash
fiber migrate --third-party=contrib,storage
```

Force re-running migrations even if the version matches:

```bash
fiber migrate --to 3.0.0 --force
```

Skip `go mod` commands for offline environments:

```bash
fiber migrate --skip_go_mod
```

Verbose mode prints detailed progress and executed steps:

```bash
fiber migrate --verbose
```

Limit the migration to specific files:

```bash
fiber migrate --include=internal/** --exclude="*_test.go"
```
