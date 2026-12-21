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
       │  │  - S3, GCS, Blob, Local Dir     │ │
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
- `run()` - Main entry point that handles signals, flags, and coordinates startup/shutdown
- `startPipelines()` - Initializes all configured pipelines
- `startPipelinesWithHotReload()` - Manages pipeline lifecycle with hot reload

**Control Flow:**
```go
1. Parse and validate flags (config-check-interval)
2. Load configuration and start config change probe
3. Start pipeline manager with hot reload capability
4. Listen for:
   - SIGINT/SIGTERM → graceful shutdown
   - Context cancellation → stop all
   - Config changes → hot reload pipelines
```

### 2. Scanner

**Location**: `internal/scanner/scanner.go`

**Purpose**: Discovers marker files that trigger processing

**What are Marker Files?**
Marker files are trigger files that signal "data is ready for upload." They solve the critical problem of knowing when large data files are completely written and safe to upload.

**Key Concept**: The marker file must have the **same base name** (including any dots) as its data files, just with a different extension.

**Examples:**
```
Data file:   data.log          → Marker file: data.marker
Data file:   record.stream.rcd → Marker file: record.stream.rcd_sig
Data file:   file.text.csv     → Marker file: file.text.marker
```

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
  - Runs the converters a target lists (e.g. gzip to zstd) into a staging directory
    ([Pre-upload Conversion](#pre-upload-conversion))
  - Names each file by the target's key layout, if it has one ([Object Key Layouts](#object-key-layouts))
  - Uploads found files to storage backends
  - **Deletes marker file and uploaded data files after successful upload**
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
   - If successful: delete marker and uploaded files
   - Retry on failure
3. Wait for all workers to complete
4. Report results
```

#### Pre-upload Conversion

**Location**: `internal/processor/converter.go` (the `Converter` interface, its registry, and the per-marker
conversion), `internal/processor/gzip_to_zstd_converter.go` (the first converter); configuration in
[CONFIGURATION.md](./CONFIGURATION.md#gzip-to-zstd-conversion).

A target that lists converters (`storage.<target>.converters`) receives each file a converter matches in its
converted form; for `gzipToZstd`, each `.gz` file re-compressed as zstd and stored as `<name>.zstd`. Conversion runs in
the processor, **before** upload, not inside a storage backend:

1. The processor matches the marker's files, as usual.
2. For each target (`processor.Target`), each file is converted by the first of the target's converters whose
   `Matches(path)` is true. `Convert` writes the result to a new file in
   `<conversion.stagingDir>/<processor>-<hash>/<converter ID>` and returns a `core.UploadCandidate`. A file no
   converter matches is uploaded as found.
3. A candidate carries three paths: `Src` (the file to read: the staged copy), `Name` (the path under the scanner
   directory that the destination is computed from, e.g. the original path with `.gz` replaced by `.zstd`) and
   `Origin` (the scanned file; the processor always sets it to the original path). The storage `handler` builds the
   destination from `Name` and copies `Origin` into `UploadInfo`, so the removal step deletes the original file, not
   the staged copy.
4. After every target has finished, the staged files are deleted, whether the uploads succeeded or not.

```go
type Converter interface {
    ID() string                // registered ID, as listed in storage.<target>.converters
    Matches(path string) bool
    Convert(ctx context.Context, path string) (core.UploadCandidate, error)
    Close() error
}

type ConverterFactory func(dir string, cfg *config.ConversionConfig) (Converter, error)
```

**Adding a converter.** Implement `Converter` in `internal/processor/<name>_converter.go`, register its factory with
`RegisterConverter("<id>", factory)` in an `init` function, and create staged files with `CreateStagedFile` so stale
ones are cleaned up. In `internal/config`, add the ID constant to `knownConverters`, its options struct under
`ConversionConfig` (`conversion.<id>`) with defaults, and their validation in `ValidateConversionConfig`. Document it
in the converters table in [CONFIGURATION.md](./CONFIGURATION.md#gzip-to-zstd-conversion). The processor, the upload
path and `Target` don't change. An ID must be a valid directory name (`[A-Za-z0-9][A-Za-z0-9._-]*`), as it names the
converter's staging subdirectory; `RegisterConverter` panics otherwise, or on a duplicate.

Invariants and decisions:

- **Convert once per file and converter, per marker.** Results are cached by (converter ID, path) for the marker, so
  targets that share a converter share one staged copy, and adding targets doesn't add CPU. Each processor creates
  one instance of each converter its targets list, and only its upload loop calls it, so a converter need not be
  safe for concurrent use.
- **Per target, not per pipeline.** One pipeline can keep `.gz` in one bucket and write `.zstd` to another, e.g.
  while consumers migrate.
- **First match wins; no chaining.** A file gets at most one conversion per target. Chaining (A then B) was left out:
  no converter needs it, and it raises naming (`.gz` → `.zstd` → ?) and staging-lifecycle questions.
- **One failure fails the marker for every target.** Every file must reach every target. Failing only the targets
  that use the converter would upload the marker to some targets and not others, and the removal step would then need
  per-target state.
- **A staging directory, not the scanner directory.** The node's stream directory is never written to, and a staged
  file can't be picked up by a file matcher. Validation rejects a `stagingDir` inside `scanner.directory`.
  Each converter in each processor owns its subdirectory, so the processor can safely delete stale `cheetah-*` files
  there when it starts. The processor part is the sanitized processor id plus 8 hex characters of the raw id's
  SHA-256 (`stagingSubdir`), so ids that sanitize alike (`a:b`, `a@b`) don't share one. Validation already makes
  pipeline names unique and limited to `[A-Za-z0-9._-]` (`ValidatePipelineNames`); the sanitizing and the hash are
  defense in depth.
- **The original is never treated as staged.** If a converter returns the original path as `Src`, it is not deleted
  with the staged files; `Origin` is always the original, whatever the converter returns.
- **Typed options in `internal/config`.** Each converter's options are a typed struct under `ConversionConfig`, so
  they get defaults, validation at load and hot reload, and documentation like any other key. A generic
  `map[string]any` was rejected: it would move validation to processor start-up and lose the typed defaults.
- **Rejected: re-compressing while uploading** (gunzip → zstd → `io.Pipe` → upload). The AWS SDK buffers a
  non-seekable body in 5 MB part buffers, undoing the memory fix that uploads an `*os.File` directly (commit
  `3554a59`, [MEMORY_PROFILING.md](./MEMORY_PROFILING.md)). It would also break the blob backend's
  skip-if-MD5-matches check and its post-upload size and MD5 verification, which need the bytes before upload.
- **Poison files are surfaced, not skipped.** A corrupt source fails on every retry. The processor logs it at `ERROR`
  with a stable message (`processor.ConversionFailedMessage`), with the converter and the failing file as their own
  `converter` and `file` fields, so it can be alerted on
  ([CONFIGURATION.md](./CONFIGURATION.md#alerting-on-conversion-failures)). Skipping the file was rejected: every file
  must reach every target.

`gzipToZstd`:

- **Deterministic output.** The encoder runs single-threaded (`zstd.WithEncoderConcurrency(1)`), so the same input
  and level produce the same bytes. A retried marker then matches the object already in the bucket, and the blob
  backend skips the upload. The single-threaded encoder also keeps memory bounded to one encoder per processor.
  The bytes are only reproducible within one version of `github.com/klauspost/compress`, which doesn't promise
  identical output across releases. After an upgrade, a marker still being retried is re-uploaded instead of skipped,
  overwriting the object with the same decompressed content. Markers uploaded earlier are unaffected: their originals
  are already removed.
- **Integrity.** The gzip trailer's CRC-32 and size are checked while decompressing. A corrupt source fails the whole
  marker, for every target, instead of uploading a truncated `.zstd`. The zstd frame carries its own checksum.
- **Cancellation.** The source is read through a context-aware reader, so a conversion stops on shutdown or hot
  reload, and the partial staged file is removed.

Known limits: `gzipToZstd` converts only names ending in `.gz` (case-sensitive); a converter's options apply to every
target in the pipeline that lists it; and the staging directory needs room for `maxProcessors` markers' converted
files at once.

#### Object Key Layouts

**Location**: `internal/processor/key_layout.go` (the `KeyLayout` interface and the `hieroBlockStream` layout);
configuration in [CONFIGURATION.md](./CONFIGURATION.md#hiero-block-streams).

By default a file is stored under its path relative to the scanner directory
(`core.ComputeDestinationBucketPath`). A target with a key layout (`storage.<target>.keyLayout`, on `blob` and
`localDir`) names its objects by a fixed scheme instead. The only layout, `hieroBlockStream`, stores each block file
where the Hiero mirror node's importer reads it: `<prefix>/block/<split name>` or
`<prefix>/consensus-node/<nodeId>/<split name>`, the split name being the block number zero-padded to 19 digits with a
`/` after every 4 digits (`0000/0000/0000/0000/123.blk.zstd`), as the mirror's `StreamType.toBucketFilename` does.

1. After conversion, `candidatesForTargets` asks each target's layout for the key of each candidate, from the
   candidate's `Name` (the original path with the converter's extension), and sets it on that target's copy of the
   candidate (`UploadCandidate.Key`). Targets sharing a conversion can store it under different keys.
2. The shared storage `handler` stores a candidate with a `Key` at `<prefix>/<Key>`, and any other at the path
   computed from its `Name`.

Decisions:

- **In the processor, not in a backend.** The key is computed before any upload starts, so a file the layout can't
  name fails the whole marker, for every target, exactly like a conversion failure, and is logged once as
  `Key layout failed, marker not uploaded`. Nothing is ever stored at a wrong or partial key, and the files stay for a
  person to look at.
- **Strict parsing.** Only `^[0-9]+\.blk\.zstd$` with a value that fits a signed 64-bit integer is accepted, any
  padding width: the node writes 36 digits, the mirror reads 19. Everything else, including the `.mf` marker and
  `.pnd`/`.open` files, is rejected rather than guessed at.
- **Requires `gzipToZstd`.** The layout applies after conversion and accepts only `.blk.zstd`, because the mirror
  never reads `.blk.gz`; validation refuses a target with the layout but without the converter, so the mismatch is
  caught at load, not on the first block.
- **The network folder is the prefix.** The mirror's network folder (and its `-yyyyMMddHHmm` reset suffix) is the
  target's existing `prefix`, so the layout needs no network setting of its own.
- **Not on the deprecated `s3`/`gcs` targets**, which are fixed but not extended (`blob` serves S3 and S3-compatible
  stores).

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

**Important:** Marker file must have same base name (including dots) as data files.
```
Data:   record.stream.rcd → Marker: record.stream.rcd_sig ✅
Data:   record.stream.rcd → Marker: record.rcd_sig ❌ Wrong!
```

#### b. Glob Matcher (`glob_file_matcher.go`)

**Purpose:** Flexible pattern matching using glob patterns and templates

**Algorithm:**
```
For marker file: "test_marker.rcd_sig" in directory "/data"
For each pattern:
  1. Check if pattern is a file extension (starts with ".")
     - If yes: treat like basic matcher (combine with marker name)
     - If no: treat as template pattern
  2. For template patterns:
     - Replace {{.markerName}} with marker base name
     - Construct full path from marker directory
  3. Walk directory tree and match files against glob pattern
  4. Return all matching files (deduplicated)
```

**Pattern Types:**

1. **File Extension Pattern (like basic matcher):**
   ```yaml
   patterns: [".rcd.gz", ".rcd_sig"]
   ```
   - Marker: `/data/test.rcd_sig`
   - Finds: `/data/test.rcd.gz`, `/data/test.rcd_sig`

2. **Template Pattern with Wildcards:**
   ```yaml
   patterns: ["sidecar/{{.markerName}}_*.gz"]
   ```
   - Marker: `/data/test.rcd_sig`
   - Template resolves to: `sidecar/test_*gz`
   - Finds: `sidecar/test_01.gz`, `sidecar/test_02.gz`, `sidecar/test_99.gz`, etc.
   - **Note:** Finds ALL matching files (no gap checking, unlike sequential matcher)

3. **Glob Pattern with Character Classes:**
   ```yaml
   patterns: ["sidecar/{{.markerName}}_[0-9]*.gz"]
   ```
   - Matches: `test_1.gz`, `test_99.gz`, `test_01.gz`, `test_099.gz`, etc.
   - `*` matches any sequence of characters
   - `[0-9]` matches single digit

4. **Specific Patterns:**
   ```yaml
   patterns: ["sidecar/{{.markerName}}_0*.gz"]
   ```
   - Matches: Files starting with 0 (e.g., `test_01.gz`, `test_099.gz`)
   - Does NOT match: `test_1.gz`, `test_2.gz`

**Template Variable:**
- `{{.markerName}}` - Marker filename without extension

**Key Differences from Sequential Matcher:**
- ✅ Finds ALL matching files (no stopping at gaps)
- ✅ Supports wildcards (`*`, `?`) and character classes (`[0-9]`)
- ✅ More flexible but less predictable than sequential
- ❌ Doesn't guarantee ordered sequence
- ❌ No gap detection

**Example:**
```yaml
patterns: ["{{.markerName}}.rcd.gz", "sidecar/{{.markerName}}_*.gz"]
```
- Marker: `data.rcd_sig`
- Finds: 
  - `data.rcd.gz`
  - `sidecar/data_1.gz`
  - `sidecar/data_2.gz`  
  - `sidecar/data_99.gz`
  - `sidecar/data_01.gz` (if exists)
  - All other matching files in directory tree

#### c. Sequential Matcher (`sequential_file_matcher.go`)

**Purpose:** Find sequentially numbered files with gap detection

**Algorithm:**
```
For marker file: "test_marker.rcd_sig"
For pattern: "sidecar/{{.markerName}}_##.rcd.gz"
  1. Extract marker name: "test_marker"
  2. Replace {{.markerName}}: "sidecar/test_marker_##.rcd.gz"
  3. Replace ## with format string: "sidecar/test_marker_%02d.rcd.gz"
  4. Start from sequence 1:
     - Try "sidecar/test_marker_01.rcd.gz" (i=1)
     - If exists, add to results, increment to 2
     - Try "sidecar/test_marker_02.rcd.gz" (i=2)
     - If exists, add to results, increment to 3
     - Try "sidecar/test_marker_03.rcd.gz" (i=3)
     - If doesn't exist, STOP immediately
  5. Return all found files in order
```

**Placeholder Syntax:**
- `#` - Single digit with NO padding (1-9)
  - Example: `file_#.gz` → `file_1.gz`, `file_2.gz`, ..., `file_9.gz`
- `##` - Two digits with ZERO padding (01-99)
  - Example: `file_##.gz` → `file_01.gz`, `file_02.gz`, ..., `file_99.gz`
- `###` - Three digits with ZERO padding (001-999)
  - Example: `file_###.gz` → `file_001.gz`, `file_002.gz`, ..., `file_999.gz`
- `{{.markerName}}` - Marker filename without extension

**Key Behavior - Gap Detection:**
- ✅ Stops at FIRST missing file (no gaps allowed)
- ✅ Guarantees ordered sequence
- ✅ Predictable file set
- ❌ Won't find files after a gap

**Example 1 - With Gap:**
```yaml
patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
```

Files on disk:
```
sidecar/data_01.rcd.gz  ✓ Found
sidecar/data_02.rcd.gz  ✓ Found  
sidecar/data_03.rcd.gz  ✗ MISSING - STOP HERE
sidecar/data_04.rcd.gz  ✗ Not checked
sidecar/data_05.rcd.gz  ✗ Not checked
```

Result: Only finds `data_01.rcd.gz`, `data_02.rcd.gz`

**Example 2 - No Gap:**
```yaml
patterns: ["{{.markerName}}_#.gz"]
```

Files on disk:
```
data_1.gz  ✓ Found
data_2.gz  ✓ Found
data_3.gz  ✓ Found
data_4.gz  ✗ MISSING - STOP HERE
```

Result: Finds `data_1.gz`, `data_2.gz`, `data_3.gz`

**Example 3 - Multiple Patterns:**
```yaml
patterns: 
  - "{{.markerName}}.rcd.gz"           # Non-sequential (no # placeholder)
  - "sidecar/{{.markerName}}_##.gz"    # Sequential
```

Result:
- First pattern: Checks `data.rcd.gz` once (if exists)
- Second pattern: Checks `sidecar/data_01.gz`, `sidecar/data_02.gz`, ... until gap

**When to Use:**
- ✅ Files must be in strict sequence (01, 02, 03, ...)
- ✅ Missing file indicates incomplete data
- ✅ Need predictable, ordered results
- ❌ Don't use if files might have gaps in numbering

---

#### File Matcher Comparison

| Feature | Basic | Glob | Sequential |
|---------|-------|------|------------|
| **Pattern Type** | File extensions | Glob patterns + templates | Sequential numbers |
| **Use Case** | Simple files | Flexible matching | Ordered sequences |
| **Gap Handling** | N/A | Finds all matches | Stops at first gap |
| **Wildcards** | ❌ No | ✅ Yes (`*`, `?`, `[0-9]`) | ❌ No (uses `#` placeholders) |
| **Ordering** | Unordered | Unordered | ✅ Ordered (1, 2, 3, ...) |
| **Predictability** | ✅ High | ⚠️ Medium | ✅ High |
| **Template Support** | ❌ No | ✅ Yes | ✅ Yes |
| **Performance** | ✅ Fast (single check) | ⚠️ Slower (walks tree) | ✅ Fast (checks sequentially) |

**Choosing the Right Matcher:**

**Use Basic Matcher when:**
- ✅ Files have same name, different extensions
- ✅ Example: `data.rcd.gz`, `data.rcd_sig`
- ✅ Simple, predictable file sets

**Use Glob Matcher when:**
- ✅ Need flexible pattern matching
- ✅ Files might have gaps in numbering
- ✅ Example: `data_1.gz`, `data_2.gz`, `data_99.gz` (no 3-98)
- ⚠️ Less predictable (depends on what's on disk)

**Use Sequential Matcher when:**
- ✅ Files are strictly numbered in sequence
- ✅ Gap indicates incomplete/corrupt data
- ✅ Example: `data_01.gz`, `data_02.gz`, `data_03.gz` (must be complete)
- ✅ Need ordered, predictable results

**Combining Matchers:**

You can use multiple matchers together:

```yaml
fileMatcherConfigs:
  - matcherType: basic
    patterns: [".rcd.gz", ".rcd_sig"]          # Main files
  - matcherType: sequential
    patterns: ["sidecar/{{.markerName}}_##.gz"] # Ordered sidecars
```

Result: All files found by both matchers are uploaded together.

### 5. Storage Handler

**Location**: `internal/storage/`

**Purpose**: Uploads files to configured storage backends

**Implementations:**
- **Blob** (`blob.go`) - Multicloud storage via [go-cloud](https://github.com/google/go-cloud) (S3, GCS, Azure Blob) with native workload identity support ⭐ **Recommended**
- **S3** (`s3.go`) - AWS S3 and S3-compatible (MinIO, Wasabi) ⚠️ **Deprecated** - use Blob instead
- **GCS** (`s3.go` via S3-compatible API) - Google Cloud Storage with HMAC keys ⚠️ **Deprecated** - use Blob instead
- **Local Directory** (`local_dir.go`) - Local file system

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
  │ Blob Handler│ ──> Upload via go-cloud (S3, GCS, or Azure) (parallel)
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
  ├─ Upload 5 files to S3 (parallel with other workers)
  └─ Delete marker and uploaded files after successful upload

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
// internal/core/models.go
type Storage interface {
    Info() string
    Type() string
    Initialize(ctx context.Context, maxAttempts int) error
    // Put uploads a marker's candidates; each destination is computed from the candidate's Name.
    Put(ctx context.Context, item ScannerResult, candidates []UploadCandidate, stored chan<- StorageResult)
    Close() error
}
```

### S3 Storage Implementation ⚠️ Deprecated

> **Deprecated**: Use the Blob storage handler instead for S3 support with workload identity.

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

### Blob Storage Implementation (Recommended)

**Features:**
- Unified API for AWS S3, Google Cloud Storage, and Azure Blob Storage via [go-cloud](https://github.com/google/go-cloud)
- Native workload identity support (EKS IRSA, GKE Workload Identity, Azure Managed Identity)
- No static credentials required in cloud environments
- URL-based bucket configuration

**Configuration:**
```yaml
storage:
  blob:
    enabled: true
    url: "s3://my-bucket?region=us-east-1"   # AWS S3
    # url: "gs://my-bucket"                  # Google Cloud Storage
    # url: "azblob://my-container"           # Azure Blob Storage
    prefix: streams/record-streams/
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

1. **Compression**: On-the-fly compression before upload
2. **Encryption**: Client-side encryption
3. **Metrics**: Prometheus metrics export
4. **Web UI**: Browser-based monitoring dashboard

### Extensibility Points

**Adding New Storage Backend:**
```go
1. Implement storage.Handler interface
2. Add configuration struct
3. Register in storage factory
4. Update documentation
```

**Adding New Converter:** see [Pre-upload Conversion](#pre-upload-conversion).

**Adding New Key Layout:** implement `processor.KeyLayout` in `internal/processor/`, add its options struct to
`config.KeyLayoutConfig` and its validation to `ValidateKeyLayoutConfig`, build it in `newKeyLayout`, and document it
([Object Key Layouts](#object-key-layouts)).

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
- [Command Line Options](./COMMAND_LINE_OPTIONS.md) - CLI flags and usage
- [Development](./DEVELOPMENT.md) - Developer guide

---

**Last Updated**: January 24, 2026

