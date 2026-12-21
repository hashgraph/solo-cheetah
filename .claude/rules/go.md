---
paths:
  - "**/*.go"
  - "go.mod"
  - "go.sum"
---

# Go

- **Format and vet.** `gofmt`-clean (`task lint:check` fails otherwise) and `go vet ./...` clean. There is no
  golangci-lint config in this repository; don't add one without asking.
- **Errors** wrap with context and `%w`: `return fmt.Errorf("open marker %s: %w", path, err)`. Don't log and return
  the same error.
- **Contexts.** Every goroutine and blocking call honors `ctx.Done()`; the upload controller's graceful shutdown and
  hot reload depend on it (`cmd/cheetah/commands/upload.go`). A pipeline that won't stop is almost always a missed
  cancellation.
- **Logging** goes through `pkg/logx`, structured: `logx.As().Info().Str("pipeline", name).Msg("Pipeline started")`.
  In a loop or hot path (more than ~1000 calls/sec) take `logger := logx.As()` once and reuse it; each `As()` copies the
  logger. Never log a credential, key or full blob URL with its query string.
- **Naming.** Exported types in PascalCase; file names in snake_case (`basic_file_matcher.go`); YAML tags camelCase
  (rule `configuration`).
- **Tests** sit beside the code in `*_test.go`, table-driven, with `require` for preconditions and `assert` for the
  rest. Use `t.TempDir()`, not fixed paths. Initialize the logger once in `TestMain`
  (`logx.Initialize(logx.LoggingConfig{ConsoleLogging: false})`); a test that reconfigures it must not run in
  parallel (`t.Setenv(...)` forces that). Run with `-race`, as CI does.
- **Coverage.** `.testcoverage.yml` sets 80% per package and in total, 60% per file (`task test:coverage`). Add tests
  with the code, in the same PR.
- **Dependencies.** `go mod tidy` after any import change, then `task vendor`, and commit `go.mod`, `go.sum` and
  `vendor/` together: builds use the committed `vendor/` (`-mod=vendor`) and CI's `task vendor:check` fails if they
  disagree. Never edit `vendor/` by hand. Explain every `go.mod` change in the PR (the template requires a repository
  manager's approval).
- **Generated files.** `internal/version/COMMIT` and `VERSION` come from `go generate` (`task generate`); don't edit
  or commit them.
