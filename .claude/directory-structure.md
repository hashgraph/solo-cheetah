# Directory Structure

One Go module, `golang.hedera.com/solo-cheetah`, building one binary, `cheetah`. Update this file in the same pull
request that adds, moves or removes a package or top-level directory.

## Top level

- `CLAUDE.md`, `.claude/` — agent guidance: `instructions.md`, `build-commands.md`, `conventions.md`, this file,
  `settings.json` (allowed and denied commands, attribution off), `rules/` (area rules, each loaded with the files its
  `paths:` covers) and `skills/` (task guides, each found from its `description:`). `agents/`, `commands/` and `hooks/`
  are empty placeholders. `CLAUDE.local.md` and `.claude/settings.local.json` are per-user and gitignored.
- `AGENT.md` — a symlink to `CLAUDE.md`, so other agents read the same guidance. Edit `CLAUDE.md`, never the link.
- `docs/` — user and developer documentation: `GETTING_STARTED.md`, `CONFIGURATION.md` (every config key),
  `COMMAND_LINE_OPTIONS.md` (every flag, hot reload), `ARCHITECTURE.md`, `DEVELOPMENT.md`, `MEMORY_PROFILING.md`.
  `docs/wip/` holds working docs on a branch only (skill `docs-capture`).
- `.github/` — `CODEOWNERS`, `dependabot.yml` (daily: GitHub Actions and Go modules), `ISSUE_TEMPLATE/`,
  `pull_request_template.md`, and `workflows/`: `100-user-*` (dispatched by hand), `200-flow-*` (pull requests),
  `300-flow-*` (the Trunk merge queue), `800-call-*` (reusable). `workflows/docs/` holds `naming-standards.md` and
  `workflow-manifest.md` (every workflow and the required checks).
- `.trunk/trunk.yaml` — the Trunk merge queue's required statuses.
- `.releaserc` — semantic-release: branches, release rules, and the `task hash` / `task sign` exec steps.
- `.testcoverage.yml` — `go-test-coverage` thresholds for `task test:coverage`.
- `Taskfile.yaml` — the build entry point (`.claude/build-commands.md`). `Dockerfile` — Debian slim image that copies
  the prebuilt `bin/cheetah-linux-<arch>`, checks its `.sha256`, and runs as `cheetah` (UID/GID 2000).
  `repro-sources-list.sh` pins the Debian snapshot for reproducible image builds.
- `go.mod`, `go.sum`, and `vendor/`: the third-party code every build uses, committed exactly as `task vendor` writes
  it and checked by `task vendor:check`. `.gitattributes` marks it generated, so PR diffs collapse it. `bin/` is
  generated and gitignored.
- `recordStreams.tar.gz` — a large (≈75 MB) local sample of record streams; gitignored (`*.gz`). Never read or commit it.

## Application

- `cmd/cheetah/main.go` — entry point. `cmd/cheetah/commands/` — the cobra commands: `root.go` (global flags,
  logging), `upload.go` (the `upload` command and `uploadController`: pipeline lifecycle, signal handling, config hot
  reload, graceful shutdown) and `upload_test.go` (lifecycle and reload integration tests).
- `internal/config/` — `config.go` (load, defaults, env overrides), `validator.go`, `probe.go` (change detection by
  modification time and SHA-256 for hot reload).
- `internal/core/` — shared models and helpers (`IsFileExtension`, …).
- `internal/scanner/` — finds marker files by extension and emits them in batches.
- `internal/processor/` — the worker pool: runs the file matchers per marker and uploads each file set to every
  enabled backend, with retries.
- `internal/matcher/` — file matchers: `basic` (same base name, listed extensions), `glob`, `sequential`
  (`{{.markerName}}_##.rcd.gz`, from 1 until the first gap).
- `internal/storage/` — `handler.go` (the shared `handler` implementing `core.Storage` from per-backend `preSync` and
  `syncFile` funcs), `blob.go` (`NewBlob`, gocloud: S3, GCS, Azure; recommended), `s3.go` (`NewS3`, `NewGCSWithS3`;
  minio-go, deprecated), `local_dir.go` (`NewLocalDir`), `const.go` (storage types).
- `internal/version/` — `version.go` and the `go:generate` scripts that write the gitignored `COMMIT` and `VERSION`
  (semantic-release overwrites `VERSION` during a release).
- `pkg/fsx/` — file-system helpers. `pkg/logx/` — the zerolog wrapper (`Initialize`, `As`). `pkg/sniff/` — the profiler: the
  pprof server and the memory and CPU stats it writes (`profiling:` in the config; `docs/MEMORY_PROFILING.md`).

## Tests

- Unit tests sit beside the code (`*_test.go`).
- `test/e2e/storage/` — `blob_test.go` and `s3_test.go`, run against MinIO by `task test:e2e`.
- `test/config/.cheetah/` — example configs: `cheetah-local.yaml` (local + MinIO), `cheetah-container.yaml` (Docker),
  `cheetah-block-streams.yaml` (Hiero block streams to MinIO at the mirror node's keys), `cheetah-test.yaml`,
  `s03.yaml`. Keep them valid when the config schema changes.
- `test/scripts/` — `gen.sh` / `clean.sh` (load generation), `cheetah-local.sh`, `load.sh`,
  `setup-docker-proxy.sh`.
