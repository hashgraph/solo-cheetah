---
paths:
  - "internal/storage/**"
  - "internal/processor/**"
  - "test/e2e/**"
---

# Storage backends and the processor

- **Every backend is a `core.Storage`** (`internal/core/models.go:84`: `Initialize`, `Put`, `Close`), built by a
  `New<Name>` constructor (`NewBlob`, `NewS3`, `NewGCSWithS3`, `NewLocalDir`) over the shared `handler` in
  `internal/storage/handler.go`, which supplies the backend's `preSync` and `syncFile` funcs. The processor uploads
  each marker's file set to every enabled backend in parallel, with retries and backoff; a backend must be safe for
  concurrent use and honor the context it is given.
- **`blob.go` is the recommended backend**: gocloud.dev/blob for S3, GCS and Azure Blob, with workload identity, from
  a `BLOB_URL`. Multipart upload is disabled on purpose, to keep its memory profile on par with the S3 handler
  (commit `3554a59`); don't re-enable it without measuring (`docs/MEMORY_PROFILING.md`).
- **`s3.go` is deprecated** (minio-go; also serves GCS through its S3-compatible API). Fix bugs in it; build new
  features on `blob.go`.
- **`local_dir.go`** copies to a directory, for backups and tests.
- **e2e tests** (`test/e2e/storage/`) run against MinIO: `task run:minio-local` in one terminal, then
  `task test:e2e` (or `test:e2e:blob` / `test:e2e:s3`). Unit tests must not need network or Docker.
- **Never log credentials**, signed URLs or a `BLOB_URL` with secrets in its query string.
- A new backend: its file, constructor and test here, a storage type in `const.go`, wiring in the upload controller's
  `prepareProcessors()`, `docs/CONFIGURATION.md`, an example in `test/config/.cheetah/`, and an e2e test if it can run
  against MinIO or an emulator.
