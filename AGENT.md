# Agent Instructions for Solo Cheetah

This document provides comprehensive instructions for AI agents (GitHub Copilot, automated tools, etc.) working on the Solo Cheetah project.

## Project Overview

**Solo Cheetah** is a high-performance Go-based file uploader that:
- Monitors directories for files
- Processes files in parallel
- Uploads to cloud storage (S3, GCS, Local)
- Supports hot configuration reload
- Designed for stream processing and backup workflows

**Primary Use Case**: Hedera network node operators uploading record stream files to cloud storage.

---

## Project Structure

```
solo-cheetah/
├── cmd/cheetah/              # Main application entry point
│   ├── main.go              # Application bootstrap
│   └── commands/            # CLI commands (upload, etc.)
│       ├── root.go          # Root command with global flags
│       ├── upload.go        # Upload command implementation
│       └── upload_test.go   # Upload command tests
├── internal/                # Private application code
│   ├── config/             # Configuration management
│   │   ├── config.go       # Config loading, parsing, hot reload
│   │   ├── probe.go        # Config change detection (file hash + mod time)
│   │   └── validator.go   # Config validation
│   ├── core/               # Core interfaces and models
│   │   ├── models.go       # Data structures
│   │   └── helpers.go      # Utility functions
│   ├── matcher/            # File pattern matching
│   │   ├── basic_file_matcher.go      # Simple extension matching
│   │   ├── glob_file_matcher.go       # Glob pattern matching
│   │   └── sequential_file_matcher.go # Sequential file matching (e.g., file_##.gz)
│   ├── processor/          # File processing and upload orchestration
│   │   └── processor.go    # Parallel processing, retry logic
│   ├── scanner/            # Directory scanning
│   │   └── scanner.go      # File discovery, batch processing
│   └── storage/            # Storage backends
│       ├── handler.go      # Storage interface
│       ├── s3.go          # AWS S3 / MinIO support (deprecated)
│       ├── blob.go        # Multicloud via go-cloud (S3, GCS, Azure) ⭐ Recommended
│       ├── local_dir.go   # Local directory storage
│       └── const.go       # Storage type constants
├── pkg/                    # Public libraries (reusable)
│   ├── fsx/               # File system utilities
│   ├── logx/              # Logging wrapper (uber-go/zap)
│   └── sniff/             # File type detection
├── test/                  # Test files and configurations
│   ├── config/.cheetah/   # Example configurations
│   │   ├── cheetah-local.yaml      # Local dev with MinIO
│   │   ├── cheetah-container.yaml  # Docker deployment
│   │   └── cheetah-test.yaml       # Testing
│   ├── data/              # Test data
│   └── e2e/               # End-to-end tests
├── docs/                  # User documentation
│   ├── README.md          # Documentation index
│   ├── GETTING_STARTED.md # Quick start guide
│   ├── CONFIGURATION.md   # Config reference
│   ├── COMMAND_LINE_OPTIONS.md # CLI reference (includes hot reload)
│   ├── ARCHITECTURE.md    # System architecture
│   └── DEVELOPMENT.md     # Developer guide
├── .github/               # GitHub configuration
├── Taskfile.yaml          # Task automation (build, test, run)
├── go.mod                 # Go module dependencies
└── README.md              # Project overview
└── AGENT.md               # This file
```

---

## Key Architectural Concepts

### 1. **Pipeline Architecture**

```
Scanner → Processor → Storage
   ↓          ↓          ↓
Monitor    Process    Upload
marker     files in   to M
files      parallel   storage
           (N procs)  backends
```

**Detailed Flow:**

1. **Scanner**: 
   - Monitors directories for **marker files** with specific extension (e.g., `.rcd_sig`)
   - Configured via `scanner.pattern` (file extension only, e.g., `.rcd_sig`)
   - Collects marker files in **batches** (`scanner.batchSize`)
   - Passes batch of marker files to Processor

2. **Processor**:
   - Processes **N marker files in parallel** (`processor.maxProcessors`)
   - For **each marker file**, uses **file matchers** to find related files to upload
   - File matchers are configured via `processor.fileMatcherConfigs`
   - Uploads found files to **M storage backends in parallel**

3. **File Matchers** (within Processor):
   - **Multiple matchers** can be configured per pipeline
   - Each matcher runs independently to find candidate files
   - **Two matcher types:**
     
     a. **`basic`**: Matches files by extension
     ```yaml
     fileMatcherConfigs:
       - matcherType: basic
         patterns: [".rcd.gz", ".rcd_sig"]
     ```
     - For marker file `2024-01-01.rcd_sig`, finds:
       - `2024-01-01.rcd.gz` (if exists)
       - `2024-01-01.rcd_sig` (if exists)
     
     b. **`sequential`**: Matches sequentially numbered files with placeholders
     ```yaml
     fileMatcherConfigs:
       - matcherType: sequential
         patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
     ```
     - `#` = single digit (e.g., `file_1.gz`, `file_2.gz`, ..., `file_9.gz`)
     - `##` = two digits with zero padding (e.g., `file_01.gz`, `file_02.gz`, ..., `file_99.gz`)
     - `{{.markerName}}` = marker filename without extension
     - **Collects files sequentially starting from 1**
     - **Stops at first missing file** (ensures no gaps)
     - For marker `2024-01-01.rcd_sig` with pattern `sidecar/{{.markerName}}_##.rcd.gz`:
       - Finds: `sidecar/2024-01-01_01.rcd.gz`, `sidecar/2024-01-01_02.rcd.gz`, ...
       - Stops if `sidecar/2024-01-01_05.rcd.gz` is missing (won't look for _06, _07, etc.)
   
4. **Storage**:
   - Multiple backends can be enabled simultaneously (S3, GCS, Local Directory)
   - Each file set uploaded **in parallel** to all enabled backends

**Example Flow:**
```
1. Scanner finds: marker1.rcd_sig, marker2.rcd_sig (batchSize=2)
2. Processor starts 2 parallel workers (maxProcessors=2)
3. Worker 1 processes marker1.rcd_sig:
   - basic matcher finds: marker1.rcd.gz, marker1.rcd_sig
   - sequential matcher finds: sidecar/marker1_01.rcd.gz, sidecar/marker1_02.rcd.gz
   - All 4 files uploaded to S3 (and GCS if enabled) in parallel
4. Worker 2 processes marker2.rcd_sig simultaneously
```

### 2. **Upload Controller**

**Location**: `cmd/cheetah/commands/upload.go`

**Type**: `uploadController`

**Purpose**: Manages the lifecycle of upload pipelines

**Responsibilities:**
- Manages pipeline lifecycle (start, stop, restart)
- Monitors configuration changes
- Handles graceful shutdown
- Coordinates hot reload

**Future Extensibility**: The naming pattern allows for future controller types:
- `uploadController` - Current implementation for upload pipelines
- `downloadController` - Future: manage download operations
- `syncController` - Future: handle bidirectional synchronization
- `migrationController` - Future: data migration workflows

**Key Methods:**
- `newUploadController()` - Create new upload controller instance
- `run()` - Main entry point that handles signals, flags, and coordinates lifecycle
- `startPipelinesWithHotReload()` - Manages pipeline lifecycle with hot reload capability
- `startPipelines()` - Initializes all configured pipelines
- `prepareProcessors()` - Sets up processors with storage backends
- `startPipeline()` - Runs individual pipeline with scanner and processors

### 3. **Configuration Hot Reload**

**Implementation**: `internal/config/probe.go`

- Polls config file at regular intervals (default: 30s, configurable via `--config-check-interval`)
- Detects changes using: file modification time + SHA256 hash
- On change detected:
  1. Logs: "Configuration change detected, applying changes..."
  2. Stops all pipelines gracefully
  3. Logs: "All pipelines stopped because of configuration change"
  4. Reloads configuration
  5. Restarts pipelines
  6. Logs: "Pipelines restarted with new configuration"

**Key Files**:
- `internal/config/probe.go` - `ProbeChanges()` function
- `cmd/cheetah/commands/upload.go` - `uploadController` manages reload lifecycle

### 4. **File Pattern Matching**

**IMPORTANT**: Scanner pattern field accepts **file extensions only**, NOT glob patterns!

- ✅ Correct: `.log`, `.csv`, `.rcd_sig`
- ❌ Wrong: `*.log`, `*.csv`, `data-*.log`

**Scanner Pattern** (`scanner.pattern`):
- Defines which marker files to look for
- Must be a file extension (e.g., `.rcd_sig`)

**File Matchers** (`processor.fileMatcherConfigs`):
- Configured within the processor
- Used to find files related to each marker file
- Multiple matchers can be specified

**Matcher Types**:

1. **`basic`**: Extension-based matching
   - Matches files with same base name + specified extensions
   - Example: For marker `data.rcd_sig` with patterns `[".rcd.gz", ".rcd_sig"]`
     - Finds: `data.rcd.gz`, `data.rcd_sig`

2. **`sequential`**: Sequential numbered file matching
   - Uses placeholder patterns with `#` for digits
   - `#` = single digit (1-9)
   - `##` = two digits with zero padding (01-99)
   - `###` = three digits with zero padding (001-999)
   - `{{.markerName}}` = marker filename without extension
   - **Starts from 1 and stops at first gap**
   - Example: For marker `data.rcd_sig` with pattern `sidecar/{{.markerName}}_##.rcd.gz`
     - Finds: `sidecar/data_01.rcd.gz`, `sidecar/data_02.rcd.gz`, ...
     - Stops if `sidecar/data_05.rcd.gz` doesn't exist

**Configuration Example**:
```yaml
pipelines:
  - name: my-pipeline
    scanner:
      pattern: ".rcd_sig"  # Scanner looks for marker files
    processor:
      fileMatcherConfigs:  # Processor uses these to find related files
        - matcherType: basic
          patterns: [".rcd.gz", ".rcd_sig"]
        - matcherType: sequential
          patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
```

### 5. **Environment Variables**

The application supports environment variables for configuration override:

**Top-Level Configuration** (with CHEETAH_ prefix):
- `CHEETAH_LOG_LEVEL` - Log level (maps to `log.level`)
- `CHEETAH_LOG_DIRECTORY` - Log directory (maps to `log.directory`)
- Pattern: `CHEETAH_<CONFIG_KEY>` where dots become underscores

**S3 Storage** (pipeline-specific):
- `S3_ENABLED` - Enable/disable S3 storage
- `S3_USE_SSL` - Use SSL for S3 connections
- `S3_BUCKET` - S3 bucket name
- `S3_REGION` - S3 region
- `S3_PREFIX` - S3 key prefix
- `S3_ENDPOINT` - S3 endpoint (for custom endpoints like MinIO)
- `S3_ACCESS_KEY` (NOT `AWS_ACCESS_KEY_ID`)
- `S3_SECRET_KEY` (NOT `AWS_SECRET_ACCESS_KEY`)

**GCS Storage** (pipeline-specific, uses S3-compatible API):
- `GCS_ENABLED` - Enable/disable GCS storage
- `GCS_USE_SSL` - Use SSL for GCS connections
- `GCS_BUCKET` - GCS bucket name
- `GCS_REGION` - GCS region
- `GCS_PREFIX` - GCS key prefix
- `GCS_ENDPOINT` - GCS endpoint
- `GCS_ACCESS_KEY`
- `GCS_SECRET_KEY`

**Note:** Environment variables are referenced in the config file (e.g., `bucket: "S3_BUCKET"`) and resolved at runtime via `overrideWithEnv()` function.

---

## Code Style and Conventions

### Go Conventions

1. **Naming**:
   - Use camelCase for YAML fields: `batchSize`, `maxProcessors`, `stopOnError`
   - Use PascalCase for exported Go types: `Scanner`, `Processor`, `Pipeline`
   - Use snake_case for file names: `basic_file_matcher.go`

2. **Error Handling**:
   ```go
   if err != nil {
       return fmt.Errorf("descriptive context: %w", err)
   }
   ```

3. **Logging**:
   
   **Standard Usage (Low-Frequency)**: Use `logx.As()` directly for most logging:
   ```go
   // ✅ Default pattern - use for normal logging (< 1000 calls/sec)
   logx.As().Info().
       Str("pipeline", pipelineName).
       Msg("Pipeline started")
   
   logx.As().Debug().
       Str("file", filename).
       Int("size", fileSize).
       Msg("Processing file")
   ```
   
   **High-Frequency Logging (Hot Paths)**: Store logger to avoid repeated allocations:
   ```go
   // ✅ Store logger for loops or high-frequency operations (> 1000 calls/sec)
   func processLargeDataset(records []Record) {
       logger := logx.As()  // Allocate once (~100 bytes)
       
       for _, record := range records {
           logger.Debug().
               Str("id", record.ID).
               Msg("processing record")  // 0 bytes per iteration
       }
   }
   ```
   
   **Performance Considerations**:
   - Each `logx.As()` call allocates ~100 bytes (shallow copy of logger struct)
   - For low-frequency logging (HTTP handlers, startup/shutdown): overhead is negligible
   - For high-frequency logging (tight loops, stream processing): store logger once
   - Actual log I/O (~1-10ms) dominates the copy cost (~10ns), so don't over-optimize
   
   **When to Store Logger**:
   - ✅ Inside loops processing > 1000 iterations
   - ✅ Stream processing functions called frequently
   - ✅ Performance-critical hot paths with many log statements
   - ❌ HTTP request handlers (1-1000 req/sec is fine with direct `As()`)
   - ❌ Initialization/setup code
   - ❌ Error handling paths

4. **Testing**:
   - Unit tests in `*_test.go` files alongside source
   - Use `require` for critical checks, `assert` for non-critical
   - Table-driven tests preferred
   - Mock external dependencies

### Configuration Field Names

**YAML uses camelCase** (enforced by yaml tags):
```yaml
scanner:
  directory: /data
  pattern: ".log"
  interval: 30s
  batchSize: 100     # camelCase!
processor:
  maxProcessors: 4   # camelCase!
```

**Common mistakes to avoid**:
- ❌ `batch_size` → ✅ `batchSize`
- ❌ `max_processors` → ✅ `maxProcessors`
- ❌ `stop_on_error` → ✅ `stopOnError`

---

## Important Implementation Details

### 1. Scanner Pattern Validation

**Location**: `internal/scanner/scanner.go`

```go
// Pattern must be a file extension like ".log", not a glob like "*.log"
if !core.IsFileExtension(pattern) {
    return nil, fmt.Errorf("invalid file extension '%s'. use file extension without * or regex characters; i.e. '.rcd.gz'", pattern)
}
```

### 2. Graceful Shutdown

**Location**: `cmd/cheetah/commands/upload.go`

- Listens for `SIGINT` and `SIGTERM`
- Cancels context to stop all goroutines
- Waits for pipelines to finish processing current files
- Exits cleanly with proper cleanup

### 3. Parallel Processing

**Location**: `internal/processor/processor.go`

- Uses worker pool pattern with semaphore
- Configurable via `maxProcessors` (default: 4)
- Each file processed independently
- Retry logic with exponential backoff

### 4. Storage Backends

**Interface**: `internal/storage/handler.go`

All storage backends implement:
```go
type Handler interface {
    Upload(ctx context.Context, files []core.File) error
    Close() error
}
```

**Implementations**:
- `blob.go` - Multicloud via go-cloud (S3, GCS, Azure Blob) with workload identity ⭐ **Recommended**
- `s3.go` - AWS S3 and S3-compatible (MinIO, Wasabi, etc.) ⚠️ **Deprecated**
- `local_dir.go` - Local directory (for backup/testing)

> **Note**: The `s3.go` handler (also used for GCS via S3-compatible API) is deprecated. New integrations should use `blob.go`.

### 5. Logging Implementation

**Location**: `pkg/logx/logger.go`

**Architecture**:
- Global logger with `sync.RWMutex` protection for thread-safe reconfiguration
- Based on `rs/zerolog` for high-performance structured logging
- Supports console and file logging (via `lumberjack` for log rotation)

**Key Functions**:

```go
// Initialize - Configure logger (call once at startup, or in tests)
func Initialize(cfg *LoggingConfig) error

// As - Returns a shallow copy of the logger
// Thread-safe: protected by RWMutex
// Returns independent pointer but shares underlying writer
func As() *zerolog.Logger
```

**Logger Copy Behavior**:
- `As()` creates a **shallow copy** (~100 bytes) of the logger struct
- Underlying writer, hooks, and context are **shared** (pointers copied)
- All loggers write to the **same destination** (file/console)
- Copy is **heap-allocated** when pointer escapes function scope

**Thread Safety**:
- `Initialize()` acquires **write lock** (exclusive access)
- `As()` acquires **read lock** (allows concurrent reads)
- Multiple goroutines can safely call `As()` concurrently
- Safe to reconfigure logger in tests with proper serialization

**Test Configuration**:
```go
// In TestMain - initialize once for all tests
func TestMain(m *testing.M) {
    logx.Initialize(&logx.LoggingConfig{
        Level:          "debug",
        ConsoleLogging: false,  // Silent in tests
    })
    os.Exit(m.Run())
}

// For specific tests needing file logging
func TestIntegration(t *testing.T) {
    t.Setenv("FORCE_SEQUENTIAL", "true")  // Serialize test
    
    logx.Initialize(&logx.LoggingConfig{
        Level:       "info",
        FileLogging: true,
        Directory:   t.TempDir(),
        Filename:    "test.log",
    })
    // ... test code
}
```

**Performance Characteristics**:
- Each `As()` call: ~10ns CPU + ~100 bytes allocation
- Read lock overhead: ~5ns
- Negligible compared to actual log I/O (~1-10ms)
- For high-frequency logging (>1000/sec): store logger once to eliminate overhead

---

## Common Development Tasks

### Building

```bash
# Build all platforms
task build

# Build specific platform
GOOS=linux GOARCH=amd64 go build -o bin/cheetah-linux-amd64 ./cmd/cheetah
```

### Running Tests

```bash
# All tests
task test

# Specific package
go test -v ./internal/scanner

# With coverage
go test -v -coverprofile=cover.out ./...
```

### Running Locally

```bash
# Start MinIO (optional)
task run:minio-local

# Set environment variables
export S3_ACCESS_KEY=solo-cheetah
export S3_SECRET_KEY=changeme
export S3_ENDPOINT=0.0.0.0:9000

# Run with example config
task run -- upload --config test/config/.cheetah/cheetah-local.yaml

# Or run directly
go run ./cmd/cheetah upload --config test/config/.cheetah/cheetah-local.yaml
```

### Adding a New Feature

1. **Add to appropriate package**:
   - Scanner feature → `internal/scanner/`
   - Processor feature → `internal/processor/`
   - Storage backend → `internal/storage/`

2. **Write tests**:
   ```go
   func TestNewFeature(t *testing.T) {
       // Arrange
       // Act
       // Assert
   }
   ```

3. **Update documentation**:
   - User-facing: `docs/CONFIGURATION.md` or `docs/GETTING_STARTED.md`
   - Developer: `docs/DEVELOPMENT.md`
   - This file: `.github/AGENT_INSTRUCTIONS.md`

4. **Update example configs** in `test/config/.cheetah/`

---

## Documentation Guidelines

### When to Update Documentation

**Always update docs when**:
- Adding new configuration options
- Changing CLI flags
- Adding new features
- Fixing bugs that affect user behavior
- Changing environment variables

### Documentation Locations

| Type | Location | Purpose |
|------|----------|---------|
| User guide | `docs/GETTING_STARTED.md` | Quick start for new users |
| Config reference | `docs/CONFIGURATION.md` | Complete config documentation |
| CLI reference | `docs/COMMAND_LINE_OPTIONS.md` | All command-line flags |
| Architecture | `docs/ARCHITECTURE.md` | System design and components |
| Developer guide | `docs/DEVELOPMENT.md` | Building, testing, contributing |
| API/Agent guide | `AGENT.md` | This file |

### Documentation Standards

1. **Examples must be correct**:
   - Use `.log` not `*.log` for scanner patterns
   - Use `batchSize` not `batch_size`
   - Use `S3_ACCESS_KEY` not `AWS_ACCESS_KEY_ID`

2. **Cross-reference related docs**:
   - Add "Related Documentation" section at end
   - Link to relevant guides

3. **Keep examples working**:
   - Test example configurations periodically
   - Update when implementation changes

---

## Testing Strategy

### Unit Tests

**Coverage**: Each package should have >70% coverage

**Example**: `internal/scanner/scanner_test.go`
```go
func TestScanner_Scan(t *testing.T) {
    tests := []struct {
        name    string
        setup   func(*testing.T) string
        want    int
        wantErr bool
    }{
        // test cases
    }
    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            // test implementation
        })
    }
}
```

### Integration Tests

**Location**: `cmd/cheetah/commands/upload_test.go`

**Coverage**:
- Pipeline lifecycle (start, stop, reload)
- Signal handling (SIGINT, SIGTERM)
- Config hot reload
- Graceful shutdown

### End-to-End Tests

**Location**: `test/e2e/`

**Coverage**:
- Full workflow with real storage backends
- MinIO integration
- Multiple pipelines

---

## Common Pitfalls and Solutions

### 1. Scanner Pattern Issues

**Problem**: Users try to use `*.log` in scanner pattern
**Solution**: Document clearly that only extensions like `.log` are supported

### 2. Environment Variable Confusion

**Problem**: Users use AWS SDK env vars (`AWS_ACCESS_KEY_ID`)
**Solution**: Always document `S3_ACCESS_KEY` and `S3_SECRET_KEY`

### 3. Configuration Field Names

**Problem**: Using `batch_size` instead of `batchSize`
**Solution**: All examples use camelCase, validate in tests

### 4. Hot Reload Not Working

**Problem**: Config changes not detected
**Solution**: 
- Check `--config-check-interval` flag
- Verify file is actually saved (mod time changed)
- Check logs for detection messages

### 5. Pipeline Won't Stop

**Problem**: Context cancellation not propagated
**Solution**: Ensure all goroutines respect context cancellation

### 6. Logger Performance Issues in Hot Paths

**Problem**: Excessive memory allocation from repeated `logx.As()` calls in tight loops
**Symptoms**: 
- High GC pressure
- Memory usage grows during processing
- Slow performance in data processing loops

**Solution**: Store logger once for high-frequency operations
```go
// ❌ BAD: Allocates 100 bytes per iteration
for i := 0; i < 1_000_000; i++ {
    logx.As().Debug().Int("i", i).Msg("processing")  // 100MB total!
}

// ✅ GOOD: Allocates once
logger := logx.As()
for i := 0; i < 1_000_000; i++ {
    logger.Debug().Int("i", i).Msg("processing")  // ~100 bytes total
}
```

**When to worry about this**:
- ✅ Loops with >1000 iterations
- ✅ Stream processing (continuous data flow)
- ✅ File processing with many small files
- ❌ HTTP handlers (typically < 1000 req/sec)
- ❌ Startup/shutdown code
- ❌ Error paths

### 7. Logger Initialization Race Conditions in Tests

**Problem**: Parallel tests calling `logx.Initialize()` cause data races
**Solution**: 
- Use `TestMain` to initialize logger once for all tests
- For tests needing file logging, use `t.Setenv()` to force sequential execution
```go
func TestMain(m *testing.M) {
    logx.Initialize(&logx.LoggingConfig{ConsoleLogging: false})
    os.Exit(m.Run())
}

func TestWithFileLogging(t *testing.T) {
    t.Setenv("FORCE_SEQUENTIAL", "true")  // Prevents parallel execution
    logx.Initialize(fileCfg)
}
```

---

## Debugging Tips

### Enable Debug Logging

```yaml
log:
  level: debug
  fileLogging: true
  directory: ./logs
```

### Check Config Validation

```bash
# Add validation logging in config.go
logx.As().Debug().Interface("config", cfg).Msg("Loaded configuration")
```

### Trace Pipeline Lifecycle

Key log messages to look for:
- "Pipeline started"
- "Processing batch"
- "Configuration change detected"
- "All pipelines stopped"
- "Pipelines restarted"

### Use Profiling

```yaml
profiling:
  enabled: true
  enablePprofServer: true
  pprofPort: 6061
```

Then: `go tool pprof http://localhost:6061/debug/pprof/heap`

---

## Code Review Checklist

Before submitting changes:

- [ ] Tests pass: `task test`
- [ ] Linting passes: `task lint`
- [ ] Documentation updated
- [ ] Example configs updated if needed
- [ ] No hardcoded credentials
- [ ] Proper error handling with context
- [ ] Context cancellation respected
- [ ] Logging uses structured logging (logx)
- [ ] High-frequency logging (>1000/sec) stores logger once
- [ ] Test logger initialization uses `TestMain` or `t.Setenv()`
- [ ] Configuration uses camelCase field names
- [ ] Scanner patterns use extensions, not globs

---

## Dependencies

### Core Dependencies

- **spf13/cobra** - CLI framework
- **spf13/viper** - Configuration management
- **uber-go/zap** - Structured logging
- **aws/aws-sdk-go** - S3 integration (deprecated path)
- **minio/minio-go** - MinIO client (deprecated path)
- **gocloud.dev** - Multicloud blob storage (S3, GCS, Azure)
- **stretchr/testify** - Testing assertions

### Dependency Management

```bash
# Add new dependency
go get github.com/example/package

# Tidy dependencies
go mod tidy

# Vendor dependencies (if needed)
go mod vendor
```

---

## Release Process

1. **Update version**: `internal/version/VERSION`
2. **Update changelog** (if exists)
3. **Tag release**: `git tag v0.x.x`
4. **Push tag**: `git push origin v0.x.x`
5. **GitHub Actions** builds and publishes artifacts

### Version Format

`v<major>.<minor>.<patch>-<yyyymmdd>`

Example: `v0.1.0-20260121`

---

## Contact and Resources

- **Repository**: https://github.com/hashgraph/solo-cheetah
- **Issues**: https://github.com/hashgraph/solo-cheetah/issues
- **Discussions**: https://github.com/hashgraph/solo-cheetah/discussions
- **Documentation**: `docs/README.md`

---

## Quick Reference

### Essential Files for Common Tasks

| Task | Files to Check |
|------|---------------|
| Add CLI flag | `cmd/cheetah/commands/root.go` |
| Change config structure | `internal/config/config.go`, `docs/CONFIGURATION.md` |
| Add storage backend | `internal/storage/*.go` |
| Fix scanner issue | `internal/scanner/scanner.go` |
| Update hot reload | `internal/config/probe.go`, `cmd/cheetah/commands/upload.go` |
| Add matcher type | `internal/matcher/*.go` |

### Key Functions

- **Config reload detection**: `internal/config/probe.go::ProbeConfigChanges()`
- **Pipeline start**: `cmd/cheetah/commands/upload.go::startPipelines()`
- **Scanner**: `internal/scanner/scanner.go::Scan()`
- **Processor**: `internal/processor/processor.go::Process()`
- **Storage upload**: `internal/storage/s3.go::Upload()`

---

## Related Documentation

- **[docs/ARCHITECTURE.md](./docs/ARCHITECTURE.md)** - Comprehensive architecture guide
- **[docs/GETTING_STARTED.md](./docs/GETTING_STARTED.md)** - User quick start
- **[docs/CONFIGURATION.md](./docs/CONFIGURATION.md)** - Configuration reference
- **[docs/COMMAND_LINE_OPTIONS.md](./docs/COMMAND_LINE_OPTIONS.md)** - CLI flags reference
- **[docs/DEVELOPMENT.md](./docs/DEVELOPMENT.md)** - Development guide

---

## Last Updated

January 24, 2026

**Note to Agents**: This document is the source of truth for project structure and conventions. Always consult this file when unsure about implementation details, coding standards, or project organization.

