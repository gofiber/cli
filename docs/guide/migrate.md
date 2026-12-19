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

## Files that are left as they were

When a rewrite would leave a Go file that does not parse, `fiber migrate` keeps the
file as it was, goes on with the other files, and lists the skipped files at the end
of the run. Migrate them by hand.

## Notes left in the code

Where the code relies on a default that v3 changed, or a use cannot be migrated
safely, `fiber migrate` writes the v3 form where it can and puts a `// TODO:`
comment above the code: a redirect that answers 303 See Other where v2 answered
302 Found, a session that ends after 30 minutes without a request where v2 kept it
for 24 hours, or a use of the client of v2 that it could not translate. Find them
with:

```bash
git diff -U0 | grep '^+.*// TODO'
```

## The HTTP client

An agent of v2, made with `fiber.Get` and the functions of the other methods, with
`fiber.AcquireAgent`, or by a `fiber.Client`, becomes a request of the client package of
v3, and each call of `Bytes`, `String` or `Struct` becomes a function that sends it and
returns the three values of v2. Its options become the setters of v3 that do the same: a
stream given with `BodyStream` is sent as a stream, a `RetryIf` condition goes to the
fasthttp client of v3, and `Debug` writes what v2 wrote. Where v3 sends something else,
such as an `Accept` header with a JSON body, a `// TODO:` note says so.

Two differences have no note, as nothing in the code shows them:

- The fasthttp of v2 retried a POST, PUT, PATCH or DELETE when the server closed the
  connection before answering, even when `RetryIf`, or the default that retries only
  idempotent requests, said not to. The fasthttp of v3 retries such a request only when a
  `RetryIf` condition says so, and otherwise returns the error, so that a request the
  server may have handled is not sent twice.
- `SendFile` of v2 read the file when it was called. v3 reads it when the request is sent,
  so a file changed in between is sent as it is then.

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

## Third-party modules

When migrating to v3, each module of
[gofiber/contrib](https://github.com/gofiber/contrib) moves to the newest release of
its module for v3 whose `go.mod` requires no newer Fiber than the target of `--to`.
Each module of [gofiber/storage](https://github.com/gofiber/storage) moves to the
first release that implements the `fiber.Storage` of v3 and that `go mod tidy` can
resolve; a newer release, or a newer major, that the project requires already stays.
`--third-party` refreshes them to their latest releases afterwards, and a latest release
never moves a module to an older release than the project requires. For gofiber/storage,
the latest release is the newest one whose `go.mod` requires no module of gofiber/storage
that the Go module proxy lacks: some releases require a version of its `testhelpers` that
was never published, which `go mod tidy` cannot resolve. The run lists the releases it
skipped. A version typed at the prompt for contrib goes in as it is, and so does a commit
pinned with `@<commit>`, as the version that the Go module proxy gives it. A module that
the commit does not hold at the major the project uses stays as it is, with a line that
says why.

The standalone jwt middleware of v2, `github.com/gofiber/jwt`, moves to the jwt middleware
of contrib, which gives a token of golang-jwt v5 where the standalone one gave one of v4. In
each Go module that used it, every import of `github.com/golang-jwt/jwt/v4` moves to v5,
with a `// TODO:` note above it.

The i18n middleware of contrib for v3 is a translator. A package whose one i18n
middleware is a handler of a `Use` of its own gets a translator in a variable of the
package, and its calls of `Localize` and `MustLocalize` become methods of the
translator; other uses get a `// TODO:` note. The sentry middleware of contrib for v3
brings a sentry-go without `Scope.SetExtra`: each extra of its module becomes a context
of its own, which Sentry shows under Contexts, with a note.

A `replace` of a module that moves to a new path stays in `go.mod` as it was, with a
`// TODO:` note above it that names the new path: it points at a copy or a fork of the
module for v2, which does not stand in for the module for v3. Port the copy to v3 and
replace the new path, or drop the `replace`.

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
