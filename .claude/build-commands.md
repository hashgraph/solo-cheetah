# Key Build Commands

Everything goes through the Taskfile; CI runs the same tasks (`800-call-code-compiles.yaml`, `800-call-unit-test.yaml`).
Needs Go and [Task](https://taskfile.dev); the e2e tests and the image need Docker. List every task you add here.

## Iterating (fast)

```bash
go build ./...                                   # compile everything, no clean, no cross-compile
go vet ./...
go test -race ./internal/scanner/...             # the packages you changed
go test -race -run TestBlob ./internal/storage/  # one test
gofmt -l cmd internal pkg test                   # must print nothing
```

Run the full tasks once before committing, keeping the exit status and the failures:

```bash
task lint:check >"$TMPDIR/lint.log" 2>&1; echo "exit $?"; tail -20 "$TMPDIR/lint.log"
task test >"$TMPDIR/test.log" 2>&1; echo "exit $?"; grep -nE '"Action":"fail"|FAIL|panic:' "$TMPDIR/test.log" | head -40
```

## Every task, from `Taskfile.yaml`

- `task build` — `clean` (removes `bin/` **and runs `go clean -cache -testcache`**, so the next build
  and test start cold), `generate`, and cross-compiles `bin/cheetah-<os>-<arch>` for linux/darwin × amd64/arm64
  from the committed `vendor/` (`-mod=vendor`, `-trimpath`, `-ldflags "-w -s"`). Prefer `go build ./...` while iterating. Internal helpers:
  `build:cheetah:all`, `build:cheetah:all:os`, `build:cheetah:all:arch`, `build:cheetah`.
- `task generate` — `go generate ./...`: writes the gitignored `internal/version/COMMIT` and `VERSION`
  (`internal/version/generate_version_unix.sh`). `build` and the test tasks run it first.
- `task vendor` — `go mod vendor`. `vendor/` is committed: run it after any `go.mod` / `go.sum` change and commit
  the result in the same commit.
- `task vendor:check` — `go mod tidy -diff`, `go mod verify`, then `go mod vendor` and fails if `vendor/`, `go.mod`
  or `go.sum` changed. CI runs it before `task build` (`800-call-code-compiles.yaml`).
- `task clean` — removes `bin/` and `unit-test-report.md`, and clears the Go build and test caches.
- `task lint` — `go fmt -x ./...`: **rewrites** files. `task lint:check` is the read-only check CI runs.
- `task test` / `task test:unit` — `generate`, then `go test -race -cover -json` over `./internal/... ./pkg/...
  ./cmd/...`, piped through `go-testreport` (installed on each run, pinned by commit) into `unit-test-report.md`.
- `task test:coverage` — the same tests with `-coverprofile=cover.out -coverpkg=./...`, then `go-test-coverage` against
  `.testcoverage.yml` (80% package and total, 60% file). Not run in CI today.
- `task test:e2e` — `test:e2e:blob` (`TestBlob`, through gocloud, `BLOB_URL` on MinIO) and `test:e2e:s3`
  (`TestS3|TestGCS`, the deprecated handler) in `test/e2e/storage/`. Needs MinIO: start it with `task run:minio-local`
  (foreground, ports 9000/9001, Docker network `cheetah`) in another terminal; `setup:minio` creates the buckets.
- `task run -- <args>` (`run:cheetah`) — builds, then runs `bin/cheetah-<os>-<arch> <args>`, e.g.
  `task run -- upload --config test/config/.cheetah/cheetah-local.yaml`. `run:cheetah:skipdl` does the same with
  `CHEETAH_LOG_LEVEL=Debug`.
- `task hash` / `task sign` — `bin/cheetah-<os>-<arch>.sha256` per binary, then GPG-sign the hash and the binary
  (`hash:cheetah:all`, `sign:cheetah:all` and their internal `:os`/`:arch` fan-outs). Run by semantic-release in the
  release workflow; don't run `sign` locally.
- `task sbom` — an SPDX SBOM per binary, `bin/cheetah-<os>-<arch>.spdx.json`, from the module list Go embeds in the
  binary (syft; `SYFT` overrides the command). `task sign:sigstore` — keyless Sigstore bundles
  (`<file>.sigstore.json`) for each binary and each SBOM (cosign; `COSIGN` overrides the command); it needs an OIDC
  identity, so it runs only in the release workflow. Both run in semantic-release's `prepare` step after `task sign`.
- `task build:image` — `hash`, then `docker build` as `solo-cheetah`. `task run:image` runs it on the `cheetah` network
  with `test/config/.cheetah/cheetah-container.yaml`, data and logs under `/tmp/solo-cheetah`, pprof on 6060.
- `task load` — tags the local image `ghcr.io/hashgraph/solo-cheetah/cheetah:local` and loads it into the kind cluster
  `$SOLO_CLUSTER_NAME` (default `kind-solo`).
- `task run:gen-record-streams`, `run:gen-events-streams`, `run:cleanup-record-streams`,
  `run:cleanup-events-streams` — load-test helpers (`test/scripts/gen.sh`, `clean.sh`) that generate or prune stream
  files under `/tmp/solo-cheetah`. The record-stream generator writes about 600K files.
- `task install:go` — Linux only, uses `sudo` to install Go into `/usr/local/go`. Never run it from an agent
  (denied in `.claude/settings.json`).

The Taskfile's `GO_VERSION` var (used only by `install:go`) matches `go.mod`'s `go` line. CI installs that exact
version through `actions/setup-go` (the `go-version` default in `800-call-code-compiles.yaml`,
`800-call-unit-test.yaml` and `100-user-deploy-release-artifact.yaml`), so checks and releases build with the same Go.
Bump all five together.

## Profiling

`docs/MEMORY_PROFILING.md` and `docs/DEVELOPMENT.md#profiling`. With `profiling.enablePprofServer: true`:
`go tool pprof http://localhost:6061/debug/pprof/heap` (6060 in the container).

## Inspecting state (read-only)

Always allowed:

- `task --list-all`, `task lint:check`, `task test`, `go build ./...`, `go vet ./...`.
- `gh issue view`, `gh issue list`, `gh pr view`, `gh pr list`, `gh pr checks`, `gh run list`, `gh run view` against
  `hashgraph/solo-cheetah`.
- `git status`, `git diff`, `git log`, `git show`.

The release (`100-user-deploy-release-artifact.yaml`) is dispatched by a human; `gh workflow run`, `gh release create`
and `docker push` are denied.
