# Development Guide

This guide is for developers who want to contribute to or modify Solo Cheetah.

## Table of Contents

- [Prerequisites](#prerequisites)
- [Building the Project](#building-the-project)
  - [Vendored Dependencies](#vendored-dependencies)
- [Development Configuration Files](#development-configuration-files)
- [Running Cheetah Locally](#running-cheetah-locally)
  - [Prerequisites](#prerequisites-1)
  - [Setup Overview](#setup-overview)
  - [Step-by-Step Setup](#step-by-step-setup)
  - [Verify Everything is Working](#verify-everything-is-working)
  - [Stopping the System](#stopping-the-system)
  - [Cleaning Up](#cleaning-up)
- [Testing Config Hot Reload](#testing-config-hot-reload)
  - [Prerequisites](#prerequisites-2)
  - [Step-by-Step Hot Reload Test](#step-by-step-hot-reload-test)
- [Testing](#testing)
  - [Run Unit Tests](#run-unit-tests)
  - [Run End-to-End Tests](#run-end-to-end-tests)
  - [Run Specific Tests](#run-specific-tests)
  - [Run Tests with Coverage](#run-tests-with-coverage)
- [Linting](#linting)
- [Profiling](#profiling)
  - [Configuration](#configuration)
  - [Accessing Profiling Data](#accessing-profiling-data)
  - [Heap Profile](#heap-profile)
  - [Goroutine Profile](#goroutine-profile)
  - [CPU and Memory Snapshot](#cpu-and-memory-snapshot)
- [Docker Development](#docker-development)
  - [Build Docker Image](#build-docker-image)
  - [Run Docker Container](#run-docker-container)
  - [Load into Local Kubernetes Cluster](#load-into-local-kubernetes-cluster)
- [Using a Local Docker Registry Proxy](#using-a-local-docker-registry-proxy)
  - [Start the Proxy Server](#start-the-proxy-server)
  - [Configure Your Kind Cluster](#configure-your-kind-cluster)
- [Taskfile Commands](#taskfile-commands)
  - [Common Task Patterns](#common-task-patterns)
- [Project Structure](#project-structure)
- [Code Style and Guidelines](#code-style-and-guidelines)
  - [Go Best Practices](#go-best-practices)
  - [Logging](#logging)
  - [Commit Messages](#commit-messages)
- [Debugging](#debugging)
  - [Enable Debug Logging](#enable-debug-logging)
  - [Trace the Pipeline Lifecycle](#trace-the-pipeline-lifecycle)
  - [Use Delve Debugger](#use-delve-debugger)
  - [Common Debugging Commands](#common-debugging-commands)
- [Troubleshooting Development Issues](#troubleshooting-development-issues)
  - [Build Failures](#build-failures)
  - [Test Failures](#test-failures)
  - [Docker Issues](#docker-issues)
- [Performance Optimization Tips](#performance-optimization-tips)
  - [For Development](#for-development)
  - [For Testing](#for-testing)
- [Contributing](#contributing)
  - [Before Submitting a PR](#before-submitting-a-pr)
  - [PR Guidelines](#pr-guidelines)
- [Release Process](#release-process)
  - [Verifying a Release](#verifying-a-release)
- [Related Documentation](#related-documentation)
- [Getting Help](#getting-help)

---

## Prerequisites

- **Go**: v1.27.5 or later
- **Task**: Install [Task](https://taskfile.dev/) for automation

---

## Building the Project

1. Clone the repository:
   ```bash
   git clone https://github.com/hashgraph/solo-cheetah.git
   cd solo-cheetah
   ```

2. Build the executables:
   ```bash
   task build
   ```

This will create platform-specific binaries in the `bin/` directory.

### Vendored Dependencies

Every third-party package the build uses is committed in `vendor/`, exactly as `go mod vendor` writes it, so a
release is built from code that is in the repository and was reviewed in a pull request, not fetched from the module
proxy at build time. `task build` compiles with `-mod=vendor`.

- **Changing a dependency:** `go get <module>@<version>`, `go mod tidy`, then `task vendor`, and commit `go.mod`,
  `go.sum` and `vendor/` together. Never edit files under `vendor/` by hand.
- **CI check:** `task vendor:check` (run before the build in `800-call-code-compiles.yaml`) fails if `go.mod` isn't
  tidy, if the module cache doesn't match `go.sum`, or if `go mod vendor` would change anything in `vendor/`.
- **Ignore rules:** the last block of `.gitignore` re-includes `vendor/**`, because broader rules (`*.org`, `tags`)
  would otherwise drop vendored files, and then ignores `.DS_Store` again. Keep it last.
- **Reviewing:** `.gitattributes` marks `vendor/**` as generated, so pull request diffs collapse it; expand it to
  review a dependency change.

---
## Development Configuration Files

The repository includes several example configurations in `test/config/.cheetah/`:

- **`cheetah-local.yaml`** - For local development with MinIO
- **`cheetah-container.yaml`** - For Docker container deployment
- **`cheetah-test.yaml`** - For testing scenarios (used for e2e tests in CI)


## Running Cheetah Locally

This section guides you through running Cheetah locally for development and testing.

### Prerequisites

Before starting, ensure you have:
- ✅ Built the project: `task build`
- ✅ Docker running (for MinIO)
- ✅ At least 4 terminal windows/tabs available

### Setup Overview

You'll need **4 terminals** for a complete local development setup:
1. **Terminal 1** - MinIO server (storage backend)
2. **Terminal 2** - Cheetah application
3. **Terminal 3** - Test file generator
4. **Terminal 4** - Monitoring and verification

### Step-by-Step Setup

#### Terminal 1: Start MinIO

MinIO provides a local S3-compatible storage for testing.

```bash
# Start MinIO container
task run:minio-local
```

**What to expect:**
- MinIO starts on ports 9000 (API) and 9001 (Console)
- Console accessible at: http://localhost:9001
- Credentials: `solo-cheetah` / `changeme`

**Note:** Leave this terminal running. Press `Ctrl+C` to stop MinIO when done.

---

#### Terminal 2: Run Cheetah

1. **Set environment variables** (required for S3/GCS endpoints):
   ```bash
   export S3_ENDPOINT=localhost:9000
   export S3_ACCESS_KEY=solo-cheetah
   export S3_SECRET_KEY=changeme
   export GCS_ENDPOINT=localhost:9000
   export GCS_ACCESS_KEY=solo-cheetah
   export GCS_SECRET_KEY=changeme
   ```

2. **Create required directories** (if they don't exist):
   ```bash
   mkdir -p /tmp/solo-cheetah/data/hgcapp/recordStreams
   mkdir -p /tmp/solo-cheetah/data/backup/recordStreams
   ```

3. **Run Cheetah** with the local configuration:
   ```bash
   task run -- upload -c test/config/.cheetah/cheetah-local.yaml
   ```

**What to expect:**
- Cheetah starts and begins monitoring `/tmp/solo-cheetah/data/hgcapp/recordStreams`
- Logs appear showing pipeline startup
- Application waits for files to process

**Note:** Leave this terminal running to see processing logs.

---

#### Terminal 3: Generate Test Files

Start generating test record stream files.

```bash
# Generate test files continuously
task run:gen-record-streams
```

**What happens:**
- Creates `.rcd.gz` (data files) and `.rcd_sig` (marker files)
- Files are created in batches in `/tmp/solo-cheetah/data/hgcapp/recordStreams`
- Continues until you stop it

**Stop generation:** Press `Ctrl+C` when you have enough files.

---

#### Terminal 4: Monitor and Verify

Use this terminal to check the system is working.

1. **Check files are being generated:**
   ```bash
   # Count files in input directory (should increase)
   find /tmp/solo-cheetah/data/hgcapp/recordStreams -type f | wc -l
   
   # Watch file count in real-time
   watch -n 1 'find /tmp/solo-cheetah/data/hgcapp/recordStreams -type f | wc -l'
   ```

2. **Check files are being backed up locally:**
   ```bash
   # Count files in backup directory (should increase)
   find /tmp/solo-cheetah/data/backup/recordStreams -type f | wc -l
   ```

3. **List recent files:**
   ```bash
   ls -lht /tmp/solo-cheetah/data/hgcapp/recordStreams | head -10
   ```

---

### Verify Everything is Working

#### 1. Check Cheetah Logs (Terminal 2)

Look for these key log messages indicating successful processing:

```log
Scanner found marker file ext=.rcd_sig path=/tmp/solo-cheetah/data/hgcapp/recordStreams/XXX.rcd_sig
Processor processing marker file candidates="[...XXX.rcd.gz XXX.rcd_sig]"
```

**Track a specific file** by filtering with its `trace_id`:
```bash
# In the logs, find a trace_id like:
# trace_id=scanner-record-stream-uploader-0001-949e1798-34b4-4e59-923f-fe5e2d22ea03

# You can grep for it in a separate terminal to follow that file's journey
```

#### 2. Check MinIO Console (Web Browser)

1. Open http://localhost:9001 in your browser
2. Login with credentials:
   - **Username:** `solo-cheetah`
   - **Password:** `changeme`
3. Navigate to **Buckets** → **cheetah**
4. You should see files in:
   - `s3/record-streams/` - Files uploaded via S3 storage
   - `gcs/record-streams/` - Files uploaded via GCS storage

**What to look for:**
- Both `.rcd.gz` and `.rcd_sig` files
- File count should match what was generated
- Timestamps should be recent

#### 3. Check Local Backup Directory (Terminal 4)

Verify files are copied to the local backup storage:

```bash
# Count files in backup directory
find /tmp/solo-cheetah/data/backup/recordStreams -type f | wc -l

# List recent backup files
ls -lht /tmp/solo-cheetah/data/backup/recordStreams | head -20
```

**Expected result:** File count in backup should match input (after processing).

---

### Stopping the System

When you're done testing:

1. **Terminal 3:** Press `Ctrl+C` to stop file generation
2. **Terminal 2:** Press `Ctrl+C` to stop Cheetah (waits for current processing to complete)
3. **Terminal 1:** Press `Ctrl+C` to stop MinIO

### Cleaning Up

To clean up test data:

```bash
# Remove generated files
rm -rf /tmp/solo-cheetah/data/hgcapp/recordStreams/*

# Remove backup files
rm -rf /tmp/solo-cheetah/data/backup/recordStreams/*

# Or use the cleanup script
task run:clean
```

---

## Testing Config Hot Reload

Cheetah supports hot reloading of configuration changes without restarting the application.

### Prerequisites

Before testing hot reload:
1. ✅ Stop file generation (Terminal 3: press `Ctrl+C`)
2. ✅ Wait for all files to be processed (check logs in Terminal 2)
3. ✅ Note the current file count in backup directory

### Step-by-Step Hot Reload Test

#### 1. Restart Cheetah with Fast Config Check

In **Terminal 2**, stop Cheetah (`Ctrl+C`) and restart with a short config check interval:

```bash
task run -- upload -c test/config/.cheetah/cheetah-local.yaml --config-check-interval 1s
```

**Note:** Default interval is 30 seconds. We use 1 second for faster testing.

#### 2. Get Baseline File Count

In **Terminal 4**, count files in backup directory:

```bash
# Count current files and save the number
find /tmp/solo-cheetah/data/backup/recordStreams -type f | wc -l
```

Wait until file count stabilizes (no more files being processed).

#### 3. Modify Configuration

In **Terminal 4** or a text editor:

```bash
# Open the config file
nano test/config/.cheetah/cheetah-local.yaml

# OR use sed to disable local storage
sed -i.bak 's/enabled: true  # localDir/enabled: false  # localDir/g' test/config/.cheetah/cheetah-local.yaml
```

**Change to make:**
```yaml
# In the localDir section, change:
localDir:
  enabled: true   # ← Change this to false
  path: /tmp/solo-cheetah/data/backup/recordStreams
```

Save the file.

#### 4. Wait for Config Reload

In **Terminal 2** (Cheetah logs), wait up to 1 second and look for:

```log
Configuration change detected, applying changes...
All pipelines stopped because of configuration change
Pipelines restarted with new configuration
```

**This confirms** the config was reloaded successfully.

#### 5. Generate More Files

In **Terminal 3**, generate more test files:

```bash
task run:gen-record-streams
```

Let it run for 10-20 seconds, then stop (`Ctrl+C`).

#### 6. Verify Local Storage is Disabled

In **Terminal 4**, check the backup directory:

```bash
# Count files - should be the SAME as before
find /tmp/solo-cheetah/data/backup/recordStreams -type f | wc -l
```

**Expected result:** File count remains unchanged because local storage is disabled.

#### 7. Verify S3/GCS Still Working

Check MinIO console (http://localhost:9001):
- New files **should appear** in `s3/record-streams/` and `gcs/record-streams/`
- This confirms only local storage was disabled

#### 8. Restore Configuration

```bash
# Restore original config
mv test/config/.cheetah/cheetah-local.yaml.bak test/config/.cheetah/cheetah-local.yaml

# OR manually change enabled: false back to enabled: true
```

Wait 1 second and verify logs show config reload again.

---

## Testing

### Run Unit Tests

```bash
task test
```

### Run End-to-End Tests

E2E tests run against a local MinIO instance. Start MinIO first in a separate terminal:

```bash
# Terminal 1: Start MinIO
task run:minio-local
```

Then run e2e tests (bucket creation is handled automatically via `setup:minio`):

```bash
# Run all e2e storage tests (blob + legacy S3/GCS)
task test:e2e

# Run only blob e2e tests (recommended)
task test:e2e:blob

# Run only legacy S3/GCS e2e tests (deprecated)
task test:e2e:s3
```

The `setup:minio` task runs automatically as a dependency — it creates the required buckets (`cheetah`, `cheetah-s3`, `cheetah-gcs`) using the `minio/mc` Docker image, so no local MinIO client installation is needed.

### Run Specific Tests

**Run tests in a specific package:**

```bash
go test -v ./internal/scanner
```

**Run a specific test by name pattern:**

```bash
# Run all tests matching the pattern "TestScan"
go test -v ./internal/scanner -run TestScan

# Run a specific test function
go test -v ./internal/processor -run TestProcess_Upload_Success

# Run tests matching a pattern across all packages
go test -v ./... -run TestInitialize
```

**Run a specific sub-test:**

```bash
# Run a specific sub-test within a test
go test -v ./cmd/cheetah/commands -run TestUploadRunner_Run/exits_on_SIGINT_signal
```

**Run tests with race detection:**

```bash
# Run specific package tests with race detector
go test -race -v ./internal/scanner

# Run specific test with race detector
go test -race -v ./pkg/logx -run TestAs_ThreadSafety
```

**Run tests with timeout:**

```bash
# Set timeout for long-running tests (default is 10m)
go test -v -timeout 5s ./internal/processor -run TestProcess_Upload_Success
```

**Run tests in parallel:**

```bash
# Run tests with parallel execution (default is GOMAXPROCS)
go test -v -parallel 4 ./internal/...
```

**Common test patterns:**

```bash
# Test a single package with verbose output
go test -v ./pkg/logx

# Test multiple specific packages
go test -v ./internal/scanner ./internal/processor

# Run all tests in cmd and internal
go test -v ./cmd/... ./internal/...

# Run tests and show only failures
go test ./...

# Run tests with short mode (skip long-running tests)
go test -short ./...
```

### Run Tests with Coverage

```bash
go test -v -coverprofile=cover.out ./...
go tool cover -html=cover.out
```

---

## Linting

```bash
task lint
```

This runs `golangci-lint` with the project's linting rules.

---

## Profiling

If profiling is enabled in the config, you can access performance profiling tools.

### Configuration

```yaml
profiling:
  enabled: true
  interval: 5s
  directory: ./stats
  serverHost: 127.0.0.1
  serverPort: 6060
  enablePprofServer: true
  pprofPort: 6061
  maxSize: 100
```

### Accessing Profiling Data

**Pprof Server**: `http://localhost:6061/debug/pprof/`  
**Snapshot Profile**: `http://localhost:6060/v1/last-snapshot`

### Heap Profile

```bash
go tool pprof -http=localhost:8081 http://localhost:6061/debug/pprof/heap
```

### Goroutine Profile

```bash
go tool pprof -http=localhost:8082 http://localhost:6061/debug/pprof/goroutine
```

### CPU and Memory Snapshot

```bash
curl -s -v http://localhost:6060/v1/last-snapshot
```

---

## Docker Development

### Build Docker Image

```bash
task build:image
```

This builds a Docker image with tag `ghcr.io/hashgraph/solo-cheetah/cheetah:local`.

### Run Docker Container

```bash
task run:image
```

### Load into Local Kubernetes Cluster

To load the application into a local Kubernetes cluster:

```bash
task build:image
SOLO_CLUSTER_NAME=solo task load
```

This loads the image with tag `ghcr.io/hashgraph/solo-cheetah/cheetah:local`.

---

## Using a Local Docker Registry Proxy

It's recommended to use a local Docker registry proxy to speed up image pulls and cache images inside k8s cluster if you
are testing it in a solo deployed network.

### Start the Proxy Server

**Note:** This doesn't yet work for gcr.io

```bash
export DOCKER_REGISTRY_PROXY=localhost:3128
export DOCKER_MIRROR_CACHE=$HOME/docker_mirror_cache
export DOCKER_MIRROR_CERTS=$HOME/docker_mirror_certs

mkdir -p $DOCKER_MIRROR_CACHE $DOCKER_MIRROR_CERTS

docker run --rm --name docker_registry_proxy -it \
       --net kind --hostname docker-registry-proxy \
       -p 0.0.0.0:3128:3128 -e ENABLE_MANIFEST_CACHE=true \
       -e REGISTRIES="docker.io registry.k8s.io quay.io ghcr.io" \
       -v $DOCKER_MIRROR_CACHE:/docker_mirror_cache \
       -v $DOCKER_MIRROR_CERTS:/ca \
       rpardini/docker-registry-proxy:0.6.5
```

### Configure Your Kind Cluster

1. Create your cluster if not already created (e.g., `solo-e2e`)

2. Set docker proxy for your kind cluster:
   ```bash
   export SOLO_CLUSTER_NAME=solo-e2e
   ./test/scripts/setup-docker-proxy.sh "${SOLO_CLUSTER_NAME}"
   ```

---

## Taskfile Commands

Solo Cheetah uses [Task](https://taskfile.dev/) for common development tasks:

| Command                | Description                                          |
|------------------------|------------------------------------------------------|
| `task build`           | Build executables for all platforms                  |
| `task vendor`          | Write `vendor/` from `go.mod` and `go.sum`           |
| `task vendor:check`    | Check `vendor/` matches `go.mod` and `go.sum`        |
| `task run`             | Run cheetah locally                                  |
| `task test`            | Run unit tests                                       |
| `task test:e2e`        | Run all e2e storage tests (blob + legacy S3/GCS)     |
| `task test:e2e:blob`   | Run blob e2e tests against MinIO                     |
| `task test:e2e:s3`     | Run legacy S3/GCS e2e tests against MinIO (deprecated) |
| `task lint`            | Run linters                                          |
| `task build:image`     | Build Docker image                                   |
| `task sbom`            | Write an SPDX SBOM per binary (needs syft)           |
| `task sign:sigstore`   | Sigstore-sign binaries and SBOMs (release workflow)  |
| `task run:image`       | Run Docker container                                 |
| `task run:minio-local` | Start MinIO for local testing                        |
| `task setup:minio`     | Create MinIO buckets for e2e tests                   |

### Common Task Patterns

**Run with custom config:**

```bash
task run -- upload --config path/to/config.yaml
```

**Run with custom flags:**

```bash
task run -- upload --config config.yaml --config-check-interval 10s
```

---

## Project Structure

```
solo-cheetah/
├── cmd/
│   └── cheetah/          # Main application entry point
│       ├── main.go
│       └── commands/     # CLI commands (upload, etc.)
├── internal/
│   ├── config/          # Configuration management
│   ├── core/            # Core models and interfaces
│   ├── matcher/         # File matching logic
│   ├── processor/       # File processing
│   ├── scanner/         # Directory scanning
│   ├── storage/         # Storage backends (S3, Blob, local)
│   └── utils/           # Utility functions
├── pkg/
│   ├── fsx/             # File system extensions
│   ├── logx/            # Logging utilities
│   └── sniff/           # File type detection
├── test/
│   ├── config/          # Test configurations
│   ├── data/            # Test data
│   └── e2e/             # End-to-end tests
├── docs/                # Documentation
└── vendor/              # Vendored dependencies (committed; task vendor)
```

---

## Code Style and Guidelines

### Go Best Practices

- Follow standard Go conventions
- Use `gofmt` for formatting (`task lint:check` fails CI otherwise)
- Run `go vet ./...` before committing
- Wrap errors with context: `fmt.Errorf("open marker %s: %w", path, err)`
- Honor context cancellation in every goroutine and blocking call; hot reload and graceful shutdown depend on it
- Write tests for new features
- Document exported functions

### Logging

Log through `pkg/logx` (`pkg/logx/logger.go`), a wrapper around `rs/zerolog` with console and file output (file
rotation by `lumberjack`). The console is colored text or JSON lines (`log.consoleFormat`), and is off with
`log.consoleLogging: false`; the file is always JSON lines. The keys are in
[CONFIGURATION.md](CONFIGURATION.md#logging).

```go
logx.As().Info().
    Str("pipeline", pipelineName).
    Msg("Pipeline started")
```

- `Initialize(cfg LoggingConfig) error` configures the global logger under a write lock (`sync.RWMutex`); `As()`
  takes a read lock and returns a shallow copy of the logger (about 100 bytes). The copies share the writer, hooks and
  context, so they all write to the same destination, and any number of goroutines may call `As()` concurrently.
- In a loop or hot path (more than ~1000 calls/sec), take `logger := logx.As()` once and reuse it. Elsewhere (startup,
  shutdown, error paths) call `logx.As()` directly; the copy costs nanoseconds against milliseconds of log I/O.
- Never log credentials, signed URLs, or a `BLOB_URL` with secrets in its query string.

In tests, initialize the logger once in `TestMain`. A test that reconfigures it (for example, to log to a file) must
not run in parallel with others; calling `t.Setenv` marks it so:

```go
func TestMain(m *testing.M) {
    _ = logx.Initialize(logx.LoggingConfig{Level: "debug", ConsoleLogging: false})
    os.Exit(m.Run())
}

func TestWithFileLogging(t *testing.T) {
    t.Setenv("FORCE_SEQUENTIAL", "true") // t.Setenv forbids t.Parallel
    _ = logx.Initialize(logx.LoggingConfig{Level: "info", FileLogging: true, Directory: t.TempDir(), Filename: "test.log"})
    // ...
}
```

### Commit Messages

```
<type>: <subject>

<body>

<footer>
```

**Types:**

- `feat`: New feature
- `fix`: Bug fix
- `docs`: Documentation changes
- `refactor`: Code refactoring
- `test`: Test updates
- `chore`: Build/tooling changes

**Example:**

```
feat: add config hot reload support

Implement configuration change detection using file hash and 
modification time. Pipelines automatically restart when config 
changes are detected.

Closes #123
```

---

## Debugging

### Enable Debug Logging

Set log level to `debug` in configuration:

```yaml
log:
  level: debug
  fileLogging: true
  directory: ./logs
  fileName: cheetah.log
```

The console shows readable text, or JSON lines with `consoleFormat: json`. The log file has one JSON object per line,
with `level`, `pid`, `time`, `message` and the event's own fields at the top level, so it can be filtered with `jq` or
shipped to a log system as is:

```bash
jq -c 'select(.level == "error") | {time, message, error}' ./logs/cheetah.log
```

### Trace the Pipeline Lifecycle

The upload controller (`cmd/cheetah/commands/upload.go`) logs each lifecycle step; search for these messages:

- `Starting pipeline` and `Pipeline started`, per pipeline; `Uploader pipelines started successfully` once all are up
- `Configuration change detected, applying changes...`, then
  `Reloaded configuration change, attempting to restart pipelines with new config` and
  `Uploader pipelines restarted successfully` on a hot reload
- `Uploader pipelines paused; waiting for configuration changes...` when no pipeline could start
- `Received exit signal, stopping pipelines...` and
  `All pipelines stopped, upload controller shutdown complete` on shutdown
- `Error occurred in pipeline` and `Stopping all pipelines because of error`

### Use Delve Debugger

```bash
go install github.com/go-delve/delve/cmd/dlv@latest
dlv debug ./cmd/cheetah -- upload --config config.yaml
```

### Common Debugging Commands

- `break main.main` - Set breakpoint
- `continue` - Continue execution
- `next` - Step over
- `step` - Step into
- `print var` - Print variable
- `locals` - Show local variables

---

## Troubleshooting Development Issues

### Build Failures

**Issue:** `cannot find package` or `inconsistent vendoring`

```bash
go mod tidy
task vendor   # then commit go.mod, go.sum and vendor/
```

**Issue:** Version conflicts

```bash
go clean -modcache
go mod tidy
```

### Test Failures

**Issue:** Tests fail due to missing MinIO

```bash
# Terminal 1: Start MinIO
task run:minio-local

# Terminal 2: Create buckets and run tests
task test:e2e
```

**Issue:** Port already in use

```bash
# Find process using port
lsof -i :9000
# Kill if needed
kill -9 <PID>
```

### Docker Issues

**Issue:** Permission denied

```bash
sudo usermod -aG docker $USER
newgrp docker
```

---

## Performance Optimization Tips

### For Development

- Use smaller `batchSize` (10-50) for faster iteration
- Reduce `maxProcessors` (1-2) for easier debugging
- Enable profiling to identify bottlenecks

### For Testing

- Generate stream files with `task run:gen-record-streams` / `run:gen-events-streams`
- Mock S3 with MinIO
- Use short scan intervals (100ms-1s)

---

## Contributing

### Before Submitting a PR

1. ✅ Run tests: `task test`
2. ✅ Check formatting: `task lint:check` (or `task lint` to fix it), and `go vet ./...`
3. ✅ Update documentation and the example configs in `test/config/.cheetah/`
4. ✅ Add tests for new features
5. ✅ No hardcoded credentials; errors wrapped with context; context cancellation respected
6. ✅ Logging through `logx`, with the logger stored once in hot paths, and test loggers set up in `TestMain`
7. ✅ Config keys in camelCase; scanner patterns are extensions (`.rcd_sig`), not globs
8. ✅ Commits GPG-signed and DCO signed off (`git commit -S -s`)

### PR Guidelines

- Keep PRs focused on a single feature/fix
- Include tests and documentation
- Reference related issues
- Ensure CI passes
- Use a Conventional Commits PR title (`feat(storage): ...`): PRs are squash-merged and the title becomes the
  commit subject that drives the release

---

## Release Process

Releases are cut by [semantic-release](https://semantic-release.gitbook.io) from the squashed Conventional Commits
subjects on the branch (`.releaserc`). Don't tag or edit `internal/version/VERSION` by hand.

1. **Merge** the PRs. `feat:` bumps the minor version, `fix:` and `perf:` the patch; a breaking change (`feat!:`) is
   configured to bump the minor while the project is pre-1.0. Other types release nothing.
2. **Dispatch** `100: [USER] Deploy Release` (`.github/workflows/100-user-deploy-release-artifact.yaml`) on `main` or
   a `release/X.Y` branch, optionally as a dry run. `alpha/*`, `beta/*`, `rc/*` and `ci/*` branches cut prereleases.
3. semantic-release computes the version, writes `internal/version/VERSION`, runs `task hash` and `task sign` (GPG),
   `task sbom` (an SPDX SBOM per binary, by syft) and `task sign:sigstore` (keyless cosign bundles for each binary and
   each SBOM), tags `vX.Y.Z`, and publishes the GitHub release with everything in `bin/`.
4. The workflow attests the released binaries: SLSA build provenance (`actions/attest-build-provenance`) and each
   binary's SBOM (`actions/attest` with `sbom-path`).
5. It builds the multi-arch image with BuildKit's SBOM and provenance attestations for each platform, pushes it to
   `ghcr.io/hashgraph/solo-cheetah/cheetah`, tagged `<version>`, `<version>-<sha8>` and `<version>-<yyyymmdd>` (the
   commit date), signs the index and every platform manifest by digest with cosign, and pushes a GitHub build
   provenance attestation for it to GHCR.

Signing is keyless: cosign and the attest actions get a short-lived Sigstore certificate for the workflow's GitHub
OIDC identity (`id-token: write`), and each signature is recorded in the public Rekor transparency log. There is no
signing key to store or rotate; the identity checked at verification is the release workflow on this repository.
The GPG signatures stay for consumers that already check them.

### Verifying a Release

Each release (from the first one cut with this workflow) carries, per binary `cheetah-<os>-<arch>`:

| Asset | What it is |
|---|---|
| `cheetah-<os>-<arch>.sha256`, `.asc`, `.sha256.asc` | SHA-256 hash and GPG signatures of the binary and the hash |
| `cheetah-<os>-<arch>.spdx.json` | SPDX SBOM: every module linked into the binary, with its version |
| `cheetah-<os>-<arch>.sigstore.json` | Sigstore bundle for the binary (signature, certificate, transparency log entry) |
| `cheetah-<os>-<arch>.spdx.json.sigstore.json` | Sigstore bundle for the SBOM |

Verify a binary and its SBOM with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (works
offline, from the bundle):

```bash
ID='^https://github\.com/hashgraph/solo-cheetah/\.github/workflows/100-user-deploy-release-artifact\.yaml@refs/heads/'
ISSUER='https://token.actions.githubusercontent.com'

cosign verify-blob cheetah-linux-amd64 --bundle cheetah-linux-amd64.sigstore.json \
  --certificate-identity-regexp "${ID}" --certificate-oidc-issuer "${ISSUER}"
cosign verify-blob cheetah-linux-amd64.spdx.json --bundle cheetah-linux-amd64.spdx.json.sigstore.json \
  --certificate-identity-regexp "${ID}" --certificate-oidc-issuer "${ISSUER}"
```

Or check the GitHub attestations with the [GitHub CLI](https://cli.github.com/):

```bash
gh attestation verify cheetah-linux-amd64 --repo hashgraph/solo-cheetah                    # build provenance
gh attestation verify cheetah-linux-amd64 --repo hashgraph/solo-cheetah \
  --predicate-type https://spdx.dev/Document/v2.3                                          # SBOM
```

Verify the image, and read its SBOM:

```bash
IMAGE=ghcr.io/hashgraph/solo-cheetah/cheetah:<version>
cosign verify "${IMAGE}" --certificate-identity-regexp "${ID}" --certificate-oidc-issuer "${ISSUER}"
gh attestation verify "oci://${IMAGE}" --repo hashgraph/solo-cheetah
docker buildx imagetools inspect "${IMAGE}" --format '{{ json (index .SBOM "linux/amd64").SPDX }}'
```

---

## Related Documentation

- [Getting Started](./GETTING_STARTED.md) - Quick start for end users
- [Configuration](./CONFIGURATION.md) - Configuration reference
- [Command Line Options](./COMMAND_LINE_OPTIONS.md) - CLI flags
- [Architecture](./ARCHITECTURE.md) - System architecture
- [Memory Profiling](./MEMORY_PROFILING.md) - Memory measurements
- [Workflow Naming Standards](../.github/workflows/docs/naming-standards.md) and [Workflow Manifest](../.github/workflows/docs/workflow-manifest.md)

---

## Getting Help

- 📖 **[Documentation](./)** - All guides
- 🐛 **[Issues](https://github.com/hashgraph/solo-cheetah/issues)** - Report bugs

