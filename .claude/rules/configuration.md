---
paths:
  - "internal/config/**"
  - "internal/scanner/**"
  - "internal/matcher/**"
  - "cmd/cheetah/commands/**"
  - "test/config/**"
  - "docs/CONFIGURATION.md"
  - "docs/COMMAND_LINE_OPTIONS.md"
---

# Configuration, scanner and matchers

- **YAML keys are camelCase**, set by the struct's `yaml` tags: `batchSize`, `maxProcessors`, `stopOnError`, never
  `batch_size`.
- **A scanner `pattern` is a file extension** (`.rcd_sig`, `.evts_sig`), never a glob (`*.log`). The scanner rejects
  anything else with `core.IsFileExtension` (`internal/core/helpers.go`). The scanner finds **marker** files; the
  processor's `fileMatcherConfigs` find the files to upload for each marker.
- **Matcher types** register in `internal/matcher/init.go`: `basic` (same base name, listed extensions), `glob`, and
  `sequential` (`#`, `##`, `###` digit placeholders plus `{{.markerName}}`; counts from 1 and stops at the first gap).
  A new matcher registers there and gets its own `<name>_file_matcher.go` and test.
- **Credentials come from the environment.** A config value that names an environment variable (`bucket: "S3_BUCKET"`)
  is resolved by `overrideWithEnv()` (`internal/config/config.go`). The S3/GCS handler reads `S3_ACCESS_KEY` /
  `S3_SECRET_KEY` and `GCS_ACCESS_KEY` / `GCS_SECRET_KEY`, **not** `AWS_ACCESS_KEY_ID`; the blob backend uses the
  cloud SDK's own credential chain and `BLOB_URL`. Top-level keys take a `CHEETAH_` override (`CHEETAH_LOG_LEVEL`).
- **Hot reload** (`internal/config/probe.go`) compares modification time and SHA-256 every
  `--config-check-interval` (default 30s), then stops every pipeline, reloads, and restarts. A new key must be safe to
  change on reload, or be documented as needing a restart.
- **A new config key or flag** lands with: its default, validation in `internal/config/validator.go`, a test, an entry
  in `docs/CONFIGURATION.md` (or `docs/COMMAND_LINE_OPTIONS.md` for a flag), and the example configs in
  `test/config/.cheetah/` updated where it matters. Examples in docs must be correct: extensions not globs, camelCase,
  `S3_ACCESS_KEY` not `AWS_ACCESS_KEY_ID`.
