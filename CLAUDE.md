# CLAUDE.md

Guidance for Claude Code working in this repository. This file covers project intent, the hard rules, and procedural
guidance that isn't captured in the agent reference docs:

- [`.claude/instructions.md`](.claude/instructions.md) — tech stack, personality, requirements
- [`.claude/build-commands.md`](.claude/build-commands.md) — build, test, lint, and local-run commands (every task)
- [`.claude/directory-structure.md`](.claude/directory-structure.md) — directory-by-directory roles
- [`.claude/conventions.md`](.claude/conventions.md) — repository conventions
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md), [`docs/CONFIGURATION.md`](docs/CONFIGURATION.md),
  [`docs/COMMAND_LINE_OPTIONS.md`](docs/COMMAND_LINE_OPTIONS.md) — the design, every config key, every flag
- [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md) — local setup, logging internals, debugging, the release process

`AGENT.md` is a symlink to this file, so agents other than Claude Code read the same guidance. They don't resolve the
`@` imports below; the links above are their entry points.

<!-- Auto-load the reference docs above so Claude has them in context from session start. docs/ is not auto-loaded: read the sections a change touches. -->
@.claude/instructions.md
@.claude/build-commands.md
@.claude/directory-structure.md
@.claude/conventions.md

Task guides are skills in `.claude/skills/<name>/SKILL.md`; Claude Code lists them by their `description:` and loads
one when it is needed. Area rules are in `.claude/rules/<area>.md`; each loads with the files its `paths:` covers. Don't
list either here (`.claude/conventions.md`, "Never add to a central list").

## What this repository is

**Solo Cheetah** (`cheetah`) is a Go file uploader for Hedera/Hiero node operators. It watches directories for
**marker** files (a stream file's signature, e.g. `.rcd_sig`), finds each marker's related files with configurable
matchers (`basic`, `glob`, `sequential`), and uploads them to every enabled storage backend in parallel: gocloud blob
(S3, GCS, Azure; recommended), the deprecated minio-go S3/GCS handler, or a local directory. Pipelines are declared in
YAML and hot-reloaded when the file changes. It ships as release binaries and as
`ghcr.io/hashgraph/solo-cheetah/cheetah`, deployed beside consensus nodes by Solo.

The pipeline is `Scanner → Processor → Storage` (`docs/ARCHITECTURE.md`): the scanner batches markers
(`scanner.batchSize`), the processor runs `processor.maxProcessors` workers, each matching and uploading one marker's
file set with retries, and `uploadController` (`cmd/cheetah/commands/upload.go`) owns pipeline lifecycle, signals, hot
reload and graceful shutdown.

## Hard rules

1. **Never leak a credential.** Storage keys, secret keys, and `BLOB_URL`s with secrets never reach a log line, an
   error, a doc example or a committed file. Configs name environment variables; `overrideWithEnv()` resolves them.
2. **Honor the context.** Every goroutine and blocking call stops on `ctx.Done()`; hot reload and graceful shutdown
   depend on it.
3. **Config is camelCase YAML, and a scanner `pattern` is an extension** (`.rcd_sig`), never a glob. Credentials are
   `S3_ACCESS_KEY` / `S3_SECRET_KEY` (and `GCS_*`), not `AWS_ACCESS_KEY_ID`.
4. **New storage features go on `blob.go`.** `s3.go` is deprecated: fix it, don't extend it.
5. **Tests and docs ship with the code**, in the same PR (rules `go`, `docs-check`).
6. **Commits are GPG-signed and DCO signed off** (`git commit -S -s`); never bypass either with `--no-gpg-sign` or
   `--no-verify`. Subjects follow Conventional Commits; PRs are squash-merged, so the PR title (checked by `Title Check`)
   becomes the commit subject and drives semantic-release. Commit, push, open PRs or file issues only when asked. Each
   clone needs the DCO hook and GPG signing set up: skill `commit-signing`, before your first commit.
7. **No attribution markers.** Never add "Generated with Claude", "Co-Authored-By: Claude" or similar to commits, PRs,
   code comments or any repository content. This overrides any tool default. The user is the author; the agent is not.
8. **Apache 2.0.** Never paste a proprietary or confidential license header from another repository.
9. **Keep changes scoped** to the package(s) you were asked to work in, and ask before editing files outside that
   scope. Test the packages you changed; CI runs it all.
10. **Cite what you claim.** When you state a fact about the code, give `path:line`; when you rely on a doc, link it.

## Keeping context small

- **Never read these whole:** `vendor/` (≈60 MB of committed third-party code), `go.sum`, `recordStreams.tar.gz` (≈75 MB sample data),. For long docs
  (`docs/ARCHITECTURE.md`, `docs/DEVELOPMENT.md`), `grep -n '^##'` first, then read the section.
- **Test narrowly, then once in full.** While iterating, `go test -race` on the packages you changed. Run
  `task lint:check` and `task test` once before committing (the log-trimming commands are in
  `.claude/build-commands.md`).
- **Avoid `task build` in a loop.** It clears the Go build and test caches every time; use `go build ./...`.

## When adding code

- **New config key**: the struct and `yaml` tag in `internal/config/`, its default, validation in `validator.go`, a
  test, `docs/CONFIGURATION.md`, and the example configs in `test/config/.cheetah/` (rule `configuration`).
- **New flag or command**: `cmd/cheetah/commands/` (`root.go` for global flags), `docs/COMMAND_LINE_OPTIONS.md`.
- **New matcher type**: `internal/matcher/<name>_file_matcher.go`, registered in `internal/matcher/init.go`.
- **New storage backend**: a `New<Name>` constructor in `internal/storage/` returning a `core.Storage` over the shared
  `handler`, its type in `const.go`, wired in `prepareProcessors()` (`cmd/cheetah/commands/upload.go`), documented and
  e2e-tested (rule `storage`).
- **New Taskfile task**: list it in `.claude/build-commands.md` and `docs/DEVELOPMENT.md` ("Taskfile Commands").
- **New workflow**: name it per `.github/workflows/docs/naming-standards.md` and add it to the manifest (rule
  `github-actions`).

## CI/CD

Every job runs on the self-hosted `solo-linux-medium` runners. Files follow `NNN-<kind>-<name>.yaml`
([`naming-standards.md`](.github/workflows/docs/naming-standards.md)); every workflow and the required checks are in
[`workflow-manifest.md`](.github/workflows/docs/workflow-manifest.md). Every `uses:` is pinned by full SHA with a
`# vX.Y.Z` comment, and `harden-runner` is the first step of every job.

- **PR checks** (`200-flow-pull-request-checks.yaml`): `Build / Standard` (`task build` for every platform, then
  `task lint:check`), then `Unit Tests / Standard` (`task test:unit`, `-race`, report in the job summary).
- **PR title** (`200-flow-pull-request-formatting.yaml`, `pull_request_target`): `Title Check`, Conventional Commits.
- **Merge queue** (`300-flow-merge-queue-controller.yaml`): Trunk pushes `trunk-merge/**` branches; the same build and
  tests run as `... / Merge Queue`, which `.trunk/trunk.yaml` requires.
- **Release** (`100-user-deploy-release-artifact.yaml`, dispatched by hand with a dry-run input): semantic-release from
  `main`, `release/X.Y`, and prerelease branches; publishes the signed binaries and hashes, then pushes the multi-arch
  image to GHCR tagged `<version>`, `<version>-<sha8>` and `<version>-<yyyymmdd>`.
- **Also required on `main`**: `DCO` and `StepSecurity Required Checks`. Wiz scanners run on every PR.
- **Dependabot**: daily for GitHub Actions and Go modules.

## CODEOWNERS

- The global `*` catch-all is owned by `@hashgraph/release-engineering`.
- `/.github/` by `@hashgraph/release-engineering` and `@hashgraph/release-engineering-managers`; `/.github/workflows/`
  additionally by `@hashgraph/platform-ci`.
- `/CLAUDE.md`, `/AGENT.md` and `/.claude/` by `@hashgraph/release-engineering-managers`.
- `/CODEOWNERS` and `**/LICENSE` by `@hashgraph/release-engineering-managers`; `/README.md` and `.gitignore` files by
  `@hashgraph/release-engineering`.

## Things to leave alone unless asked

- **The Apache 2.0 license** and the absence of per-file headers.
- **`s3.go`'s public behavior**: operators still run it; deprecate, don't break.
- **Blob multipart upload stays disabled** (`3554a59`): it was turned off to keep memory on par with the S3 handler.
- **Required job names and `custom-job-label`s** (`Build`, `Unit Tests`, `Standard`, `Merge Queue`, `Title Check`):
  renaming one blocks every PR until the rulesets change.
- **`vendor/`**: committed, but written only by `task vendor` after a `go.mod` / `go.sum` change; never edit it by
  hand (`task vendor:check` fails CI if it doesn't match).
- **Generated outputs**: `bin/`, `internal/version/COMMIT` and `VERSION`, `unit-test-report.md`, `cover.out`.
