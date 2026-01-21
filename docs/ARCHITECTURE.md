# Architecture Guide

This document provides a detailed explanation of Solo Cheetah's architecture, components, and data flow.

## Table of Contents

- [Overview](#overview)
- [System Architecture](#system-architecture)
- [Core Components](#core-components)
- [Data Flow](#data-flow)
- [File Matching System](#file-matching-system)
- [Storage Architecture](#storage-architecture)
- [Configuration Hot Reload](#configuration-hot-reload)
- [Concurrency Model](#concurrency-model)
- [Error Handling](#error-handling)
- [Performance Considerations](#performance-considerations)

---

## Overview

Solo Cheetah is a high-performance, marker-based file uploader designed for stream processing and backup workflows. It follows a pipeline architecture where files are discovered, matched, processed, and uploaded to multiple storage backends.

**Key Design Principles:**
- **Marker-based triggering**: Uses marker files to trigger processing
- **Parallel processing**: N workers process files simultaneously
- **Multiple storage backends**: Upload to M destinations in parallel
- **Hot reload**: Update configuration without restart
- **Reliability**: Retry logic with exponential backoff
- **Observability**: Comprehensive logging and profiling

---

## System Architecture

### High-Level Architecture

```
┌─────────────────────────────────────────────────────────────┐
│                        Configuration                         │
│                    (Hot Reload Enabled)                      │
└──────────────────────────┬──────────────────────────────────┘
                           │
                           ▼
              ┌────────────────────────┐
              │   Upload Controller    │
              │  (Manages Pipelines)   │
              └────────┬───────────────┘
                       │
                       │ Manages N Pipelines
                       ▼
       ┌───────────────────────────────────────┐
       │          Pipeline                     │
       │  ┌─────────────────────────────────┐ │
       │  │         Scanner                 │ │
       │  │  - Monitors directory          │ │
       │  │  - Finds marker files          │ │
       │  │  - Batches: batchSize          │ │
       │  └──────────┬──────────────────────┘ │
       │             │ Marker files            │
       │             ▼                         │
       │  ┌─────────────────────────────────┐ │
       │  │       Processor                 │ │
       │  │  - N parallel workers           │ │
       │  │  - File matchers                │ │
       │  │  - Retry logic                  │ │
       │  └──────────┬──────────────────────┘ │
       │             │ Matched files           │
       │             ▼                         │
       │  ┌─────────────────────────────────┐ │
       │  │       Storage Handler           │ │
       │  │  - M storage backends           │ │
       │  │  - Parallel uploads             │ │
       │  │  - S3, GCS, Local Dir           │ │
       │  └─────────────────────────────────┘ │
       └───────────────────────────────────────┘
```

### Architecture Flow

```
Scanner → Processor → Storage
   ↓          ↓          ↓
Monitor    Process    Upload
marker     files in   to M
files      parallel   storage
           (N procs)  backends
```

---

## Core Components

### 1. Upload Controller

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

**Key Functions:**
- `startController()` - Main control loop
- `startPipelines()` - Initializes all configured pipelines
- `startPipelinesAndWatch()` - Monitors for config changes

**Control Flow:**
```go
1. Load configuration
2. Start config change probe (every 30s default)
3. Start all enabled pipelines
4. Listen for:
   - Config changes → reload pipelines
   - SIGINT/SIGTERM → graceful shutdown
   - Context cancellation → stop all
```

### 2. Scanner

**Location**: `internal/scanner/scanner.go`

**Purpose**: Discovers marker files that trigger processing

**Responsibilities:**
- Monitors configured directory recursively
- Finds files matching configured extension pattern
- Collects marker files in batches
- Streams results to processor

**Configuration:**
```yaml
scanner:
  directory: /data/streams     # Root directory
  pattern: ".rcd_sig"          # Marker file extension
  interval: 30s                # Scan frequency
  batchSize: 100               # Markers per batch
```

**Key Algorithm:**
```
1. Walk directory tree recursively
2. For each file:
   - Check if extension matches pattern
   - If match, add to batch
3. When batch full (batchSize):
   - Send batch to channel
   - Continue scanning
4. Repeat every interval
```

**Important**: Scanner only accepts file extensions (e.g., `.rcd_sig`), NOT glob patterns (e.g., `*.rcd_sig`).

### 3. Processor

**Location**: `internal/processor/processor.go`

**Purpose**: Processes marker files in parallel using file matchers

**Responsibilities:**
- Manages worker pool (N parallel workers)
- For each marker file:
  - Uses file matchers to find related files
  - Uploads found files to storage backends
- Implements retry logic with exponential backoff
- Tracks processing statistics

**Configuration:**
```yaml
processor:
  maxProcessors: 10            # Number of parallel workers
  flushDelay: 5s              # Wait before processing
  fileMatcherConfigs:         # File matching rules
    - matcherType: basic
      patterns: [".rcd.gz", ".rcd_sig"]
    - matcherType: sequential
      patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
  retry:
    limit: 5                  # Max retry attempts
```

**Worker Pool Pattern:**
```go
1. Receive batch of marker files
2. For each marker (up to maxProcessors in parallel):
   - Run file matchers
   - Collect all matched files
   - Upload to storage backends
   - Retry on failure
3. Wait for all workers to complete
4. Report results
```

### 4. File Matchers

**Location**: `internal/matcher/`

**Purpose**: Find files related to each marker file

**Types:**

#### a. Basic Matcher (`basic_file_matcher.go`)

**Algorithm:**
```
For marker file: "2024-01-01_12-00-00.rcd_sig"
For each pattern in [".rcd.gz", ".rcd_sig"]:
  1. Extract base name: "2024-01-01_12-00-00"
  2. Append pattern: "2024-01-01_12-00-00.rcd.gz"
  3. Check if file exists
  4. If exists, add to results
```

**Example:**
```yaml
patterns: [".rcd.gz", ".rcd_sig"]
```
- Marker: `data.rcd_sig`
- Finds: `data.rcd.gz`, `data.rcd_sig` (if they exist)

#### b. Sequential Matcher (`sequential_file_matcher.go`)

**Algorithm:**
```
For marker file: "2024-01-01_12-00-00.rcd_sig"
For pattern: "sidecar/{{.markerName}}_##.rcd.gz"
  1. Extract marker name: "2024-01-01_12-00-00"
  2. Replace {{.markerName}}: "sidecar/2024-01-01_12-00-00_##.rcd.gz"
  3. Start from sequence 1:
     - Try "sidecar/2024-01-01_12-00-00_01.rcd.gz"
     - If exists, add to results, try 02
     - If doesn't exist, STOP (no gap checking)
  4. Return all found files
```

**Placeholder Syntax:**
- `#` - Single digit (1-9)
- `##` - Two digits with zero padding (01-99)
- `###` - Three digits with zero padding (001-999)
- `{{.markerName}}` - Marker filename without extension

**Example:**
```yaml
patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
```
- Marker: `data.rcd_sig`
- Finds: `sidecar/data_01.rcd.gz`, `sidecar/data_02.rcd.gz`, ...
- Stops at first missing file (no gaps allowed)

### 5. Storage Handler

**Location**: `internal/storage/`

**Purpose**: Uploads files to configured storage backends

**Implementations:**
- **S3** (`s3.go`) - AWS S3 and S3-compatible (MinIO, Wasabi)
- **Local Directory** (`local_dir.go`) - Local file system
- **GCS** (future) - Google Cloud Storage

**Interface:**
```go
type Handler interface {
    Upload(ctx context.Context, files []core.File) error
    Close() error
}
```

**Parallel Upload:**
```
For file set [file1, file2, file3]:
  ┌─────────────┐
  │ S3 Handler  │ ──> Upload all files to S3 bucket
  └─────────────┘
  ┌─────────────┐
  │ GCS Handler │ ──> Upload all files to GCS bucket (parallel)
  └─────────────┘
  ┌─────────────┐
  │ Local Dir   │ ──> Copy all files to local directory (parallel)
  └─────────────┘
```

---

## Data Flow

### Complete Flow Example

```
Time: T0
Scanner scans /data/streams
Finds: [marker1.rcd_sig, marker2.rcd_sig, ..., marker100.rcd_sig]
Sends batch of 100 markers to Processor

Time: T1
Processor receives batch
Starts 10 workers (maxProcessors=10)

Worker 1: marker1.rcd_sig
  ├─ Basic matcher finds:
  │  ├─ marker1.rcd.gz
  │  └─ marker1.rcd_sig
  ├─ Sequential matcher finds:
  │  ├─ sidecar/marker1_01.rcd.gz
  │  ├─ sidecar/marker1_02.rcd.gz
  │  └─ sidecar/marker1_03.rcd.gz
  └─ Upload 5 files to S3 (parallel with other workers)

Worker 2: marker2.rcd_sig (simultaneously)
  └─ ... same process ...

Worker 3-10: marker3-10.rcd_sig (simultaneously)
  └─ ... same process ...

Time: T2
First 10 workers complete
Processor starts next 10 markers (11-20)
Repeat until all 100 markers processed

Time: T3
All markers processed
Scanner waits for next interval (30s)
Repeat from T0
```

### State Transitions

```
┌─────────┐
│ Stopped │
└────┬────┘
     │ Start
     ▼
┌─────────┐
│ Running │ ◄──┐
└────┬────┘    │
     │         │ Config
     │ Config  │ Reload
     │ Change  │ Complete
     ▼         │
┌─────────┐   │
│Reloading│───┘
└────┬────┘
     │ Stop
     ▼
┌─────────┐
│ Stopped │
└─────────┘
```

---

## File Matching System

### Matcher Execution

For each marker file, **all configured matchers run independently**:

```
Marker: data.rcd_sig

Matcher 1 (basic):
  Input: [".rcd.gz", ".rcd_sig"]
  Output: [data.rcd.gz, data.rcd_sig]

Matcher 2 (sequential):
  Input: ["sidecar/{{.markerName}}_##.rcd.gz"]
  Output: [sidecar/data_01.rcd.gz, sidecar/data_02.rcd.gz, ...]

Combined Output: [data.rcd.gz, data.rcd_sig, sidecar/data_01.rcd.gz, ...]
```

### Sequential Matcher Details

**Zero Padding:**
- `#` → 1, 2, 3, ..., 9 (no padding)
- `##` → 01, 02, 03, ..., 99 (2 digits)
- `###` → 001, 002, 003, ..., 999 (3 digits)

**Gap Handling:**
```
Files on disk:
  sidecar/data_01.rcd.gz ✓
  sidecar/data_02.rcd.gz ✓
  sidecar/data_03.rcd.gz ✓
  sidecar/data_04.rcd.gz ✗ (missing!)
  sidecar/data_05.rcd.gz ✓ (exists but won't be found)

Matcher stops at first gap:
  Found: [data_01.rcd.gz, data_02.rcd.gz, data_03.rcd.gz]
  Not found: [data_05.rcd.gz] (even though it exists)
```

**Template Variables:**
- `{{.markerName}}` - Marker filename without extension
- Future: `{{.date}}`, `{{.time}}`, etc.

---

## Storage Architecture

### Storage Handler Interface

```go
type Handler interface {
    // Upload files to storage
    Upload(ctx context.Context, files []core.File) error
    
    // Close connections
    Close() error
}
```

### S3 Storage Implementation

**Features:**
- Supports AWS S3 and S3-compatible services (MinIO, Wasabi, DigitalOcean Spaces)
- Custom endpoint support
- Configurable prefix (folder structure)
- SSL/TLS optional
- Concurrent uploads within batch

**Configuration:**
```yaml
storage:
  s3:
    enabled: true
    bucket: my-bucket
    region: us-east-1
    prefix: streams/record-streams/
    endpoint: s3.amazonaws.com      # Or localhost:9000 for MinIO
    accessKey: S3_ACCESS_KEY        # Env variable reference
    secretKey: S3_SECRET_KEY        # Env variable reference
    useSsl: true
```

**Upload Process:**
```
For each file in batch:
  1. Read file from disk
  2. Calculate content hash (optional)
  3. Upload to S3 with prefix
     - Source: /data/streams/2024-01-01.rcd.gz
     - Destination: s3://bucket/streams/record-streams/2024-01-01.rcd.gz
  4. Verify upload (ETag check)
  5. Log success/failure
```

### Local Directory Storage

**Use Cases:**
- Local backup before cloud upload
- Development/testing
- Air-gapped environments

**Configuration:**
```yaml
storage:
  local_dir:
    enabled: true
    path: /backup/streams
    mode: 0755                      # Directory permissions
```

---

## Configuration Hot Reload

### Mechanism

**Probe Process** (`internal/config/probe.go`):

```
Every 30s (configurable):
  1. Check file modification time
  2. If modified, calculate SHA256 hash
  3. Compare with previous hash
  4. If different:
     - Signal configuration change
     - Controller receives signal
     - Stop all pipelines gracefully
     - Reload configuration
     - Start pipelines with new config
```

### Reload Process

```
┌─────────────────────────────────────────┐
│ Config file changed                      │
└──────────────┬──────────────────────────┘
               │
               ▼
┌─────────────────────────────────────────┐
│ ProbeConfigChanges detects change        │
│ (mod time + hash verification)           │
└──────────────┬──────────────────────────┘
               │
               ▼
┌─────────────────────────────────────────┐
│ Controller receives signal               │
│ Log: "Configuration change detected"     │
└──────────────┬──────────────────────────┘
               │
               ▼
┌─────────────────────────────────────────┐
│ Stop all pipelines gracefully            │
│ - Cancel contexts                        │
│ - Wait for workers to finish             │
│ Log: "All pipelines stopped"             │
└──────────────┬──────────────────────────┘
               │
               ▼
┌─────────────────────────────────────────┐
│ Reload configuration from file           │
│ - Parse YAML                             │
│ - Validate structure                     │
└──────────────┬──────────────────────────┘
               │
               ▼
┌─────────────────────────────────────────┐
│ Start pipelines with new config          │
│ Log: "Pipelines restarted"               │
└─────────────────────────────────────────┘
```

### What Can Be Hot Reloaded?

**✅ Can be hot reloaded:**
- Pipeline enable/disable
- Scanner configuration (directory, pattern, interval, batchSize)
- Processor settings (maxProcessors, fileMatcherConfigs, retry)
- Storage backend configuration (buckets, paths, credentials)
- Number of pipelines

**❌ Requires restart:**
- Command-line flags (`--config-check-interval`)
- Log configuration
- Profiling settings

---

## Concurrency Model

### Pipeline-Level Concurrency

```
Multiple pipelines run independently:

Pipeline 1 (logs):
  Scanner 1 → Processor 1 → Storage 1

Pipeline 2 (data):
  Scanner 2 → Processor 2 → Storage 2

Pipeline 3 (metrics):
  Scanner 3 → Processor 3 → Storage 3
```

### Worker Pool Pattern

**Processor Worker Pool:**
```go
// Semaphore pattern for N workers
workerSem := make(chan struct{}, maxProcessors)

for _, marker := range markers {
    workerSem <- struct{}{}  // Acquire
    
    go func(m Marker) {
        defer func() { <-workerSem }()  // Release
        
        // Process marker
        files := runMatchers(m)
        uploadToStorage(files)
    }(marker)
}

// Wait for all workers
for i := 0; i < maxProcessors; i++ {
    workerSem <- struct{}{}
}
```

### Channel Communication

```
Scanner:
  markerChannel := make(chan []Marker, 10)  // Buffered
  
  go func() {
      for batch := range markerChannel {
          processor.Process(batch)
      }
  }()
  
  // Scanner sends batches
  markerChannel <- markers
```

---

## Error Handling

### Retry Logic

**Exponential Backoff:**
```
Attempt 1: Immediate
Attempt 2: Wait 1s
Attempt 3: Wait 2s
Attempt 4: Wait 4s
Attempt 5: Wait 8s (max: 30s)
```

**Configuration:**
```yaml
processor:
  retry:
    limit: 5                    # Max attempts
    initialDelay: 1s           # First retry delay
    maxDelay: 30s              # Maximum delay
    multiplier: 2.0            # Backoff multiplier
```

### Error Propagation

```
Storage Error:
  └─> Processor catches
      ├─> Retry with backoff
      ├─> If max retries exceeded:
      │   └─> Log error with context
      └─> Continue to next marker (don't stop pipeline)
```

### Graceful Degradation

**Behavior:**
- Individual file upload failures don't stop the pipeline
- Pipeline continues processing other markers
- Failed files logged with full context
- Retry logic handles transient failures
- `stopOnError: false` (default) for resilience

---

## Performance Considerations

### Tuning Parameters

**Scanner:**
- `batchSize`: 100-1000 (larger for many small files)
- `interval`: 10s-5m (balance responsiveness vs. load)

**Processor:**
- `maxProcessors`: 4-32 (match CPU cores for I/O-bound workloads)
- `flushDelay`: 1s-10s (ensure files completely written)

**Storage:**
- Parallel backends: Upload to multiple destinations simultaneously
- Connection pooling: Reuse HTTP connections

### Memory Management

**Batch Processing:**
```
Instead of:
  - Load all marker files into memory
  
Use:
  - Process in batches (batchSize)
  - Stream results through channels
  - Release memory after each batch
```

### I/O Optimization

**Concurrent Uploads:**
```
For batch of 100 markers with 10 workers:
  - 10 markers processed simultaneously
  - Each marker's files uploaded to all backends in parallel
  - Effective parallelism: 10 markers × M storage backends
```

---

## Monitoring and Observability

### Logging

**Structured Logging** (using uber-go/zap):
```go
logx.As().Info().
    Str("pipeline", name).
    Str("marker", markerFile).
    Int("files", fileCount).
    Msg("Processing marker")
```

**Key Log Points:**
- Pipeline start/stop
- Configuration reload
- Marker processing
- File uploads
- Errors with full context

### Profiling

**CPU and Memory Profiling:**
```yaml
profiling:
  enabled: true
  enablePprofServer: true
  pprofPort: 6061
```

**Access:**
- Heap: `http://localhost:6061/debug/pprof/heap`
- Goroutines: `http://localhost:6061/debug/pprof/goroutine`
- CPU: `http://localhost:6061/debug/pprof/profile`

---

## Design Decisions

### Why Marker Files?

**Problem**: How to know when a set of related files is ready to upload?

**Solution**: Use marker files as triggers:
- Writer process creates data files first
- Writer creates marker file last (atomic signal)
- Solo Cheetah scans for marker files only
- Finding marker = all related files are ready

### Why Stop at First Gap?

**Problem**: Sequential files might have gaps due to errors or missing data

**Solution**: Sequential matcher stops at first missing file:
- Ensures no partial uploads
- Prevents uploading incomplete data sets
- Clear indication of where sequence ends
- Predictable behavior

### Why Multiple File Matchers?

**Problem**: Different file types need different matching strategies

**Solution**: Multiple matchers run independently:
- Basic matcher: Simple files (data + signature)
- Sequential matcher: Numbered sidecar files
- Each finds its subset of files
- Combined result uploaded together

---

## Future Enhancements

### Planned Features

1. **Glob Matcher**: Advanced pattern matching
2. **GCS Storage**: Google Cloud Storage support
3. **Azure Blob**: Azure storage backend
4. **Compression**: On-the-fly compression before upload
5. **Encryption**: Client-side encryption
6. **Metrics**: Prometheus metrics export
7. **Web UI**: Browser-based monitoring dashboard

### Extensibility Points

**Adding New Storage Backend:**
```go
1. Implement storage.Handler interface
2. Add configuration struct
3. Register in storage factory
4. Update documentation
```

**Adding New Matcher Type:**
```go
1. Implement matcher.FileMatcher interface
2. Add to matcher factory
3. Update configuration schema
4. Update documentation
```

---

## Related Documentation

- [Getting Started](./GETTING_STARTED.md) - Quick start guide
- [Configuration](./CONFIGURATION.md) - Configuration reference
- [Development](./DEVELOPMENT.md) - Developer guide
- [Troubleshooting](./TROUBLESHOOTING.md) - Common issues

---

**Last Updated**: January 21, 2026

