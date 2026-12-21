# Configuration Guide

## Table of Contents

- [Overview](#overview)
- [Quick Start](#quick-start)
  - [Basic Configuration](#basic-configuration)
- [Configuration Structure](#configuration-structure)
  - [Pipelines](#pipelines)
  - [Scanner Configuration](#scanner-configuration)
  - [Processor Configuration](#processor-configuration)
  - [Gzip to Zstd Conversion](#gzip-to-zstd-conversion)
  - [Hiero Block Streams](#hiero-block-streams)
  - [Storage Configuration](#storage-configuration)
  - [Multiple Pipelines](#multiple-pipelines)
  - [Logging](#logging)
- [Best Practices](#best-practices)
  - [Performance Tuning](#performance-tuning)
  - [Resource Management](#resource-management)
  - [Error Handling](#error-handling)
  - [Security](#security)
- [Environment Variables](#environment-variables)
- [Configuration Hot Reload](#configuration-hot-reload)
- [Validation](#validation)
- [Troubleshooting](#troubleshooting)
- [Examples](#examples)
- [Related Documentation](#related-documentation)

---

## Overview
Solo Cheetah uses a YAML configuration file to define pipelines, scanners, processors, and storage backends. This guide explains all configuration options and best practices.

**⚠️ Important: Pattern Field**
The `pattern` field in scanner configuration requires a **file extension** (e.g., `.log`, `.csv`, `.rcd_sig`), NOT glob patterns like `*.log`. Using glob patterns will result in an error.

## Quick Start

### Basic Configuration
```yaml
pipelines:
  - name: my-pipeline
    enabled: true
    description: Upload log files to S3
    scanner:
      directory: /data/logs
      pattern: ".log"
      interval: 30s
      batch_size: 100
    processor:
      max_processors: 4
      flush_delay: 5s
      stop_on_error: false
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".log"]
      storage:
        s3:
          enabled: true
          bucket: my-bucket
          region: us-east-1
```

## Configuration Structure

### Pipelines
A pipeline defines a complete data flow from scanning to storage.

```yaml
pipelines:
  - name: string              # Pipeline identifier (required, unique; see the naming rule below)
    enabled: boolean          # Enable/disable pipeline (default: false)
    description: string       # Human-readable description
    stopOnError: boolean      # Stop pipeline on first error (default: false)
    scanner:                  # File scanning configuration
      # ... see Scanner section
    processor:                # File processing configuration
      # ... see Processor section
```

#### Pipeline Properties
- **name**: Unique identifier for the pipeline. It is used in component IDs (`scanner-<name>`,
  `processor-<n>-<name>`, `s3-<n>-<name>`, ...), in log fields, and in the processor's staging directory, so it must
  be safe as a path segment:
  - Required and at most 63 characters.
  - Matches `^[A-Za-z0-9][A-Za-z0-9._-]*$`: ASCII letters, digits, `.`, `_` and `-` only, starting with a letter or a
    digit. No `/`, spaces, `:`, `@` or other punctuation; no leading `.`, `-` or `_`.
  - Must not contain `..`.
  - Unique across all pipelines in the file, enabled and disabled alike, so enabling a pipeline later cannot introduce
    a collision. The comparison is case-sensitive: `uploader` and `Uploader` are different names.

  Valid: `record-stream-uploader`, `mainnet.node_1`, `Logs2S3`. Invalid: `mainnet/node 1`, `a:b`, `.hidden`,
  `-flag`, `a..b`. A config with an invalid name fails to load with an error naming the pipeline, for example
  `pipeline[1].name "a:b": pipeline name may only contain letters, digits, '.', '_' and '-'`. The same check runs on
  hot reload: an invalid name is rejected and the running configuration is kept.
- **enabled**: Set to `true` to run the pipeline; set to `false` (the default) to disable it without removing its
  configuration
- **description**: Helps document pipeline purpose
- **stopOnError**: If `true`, pipeline stops on first error; if `false`, continues processing

### Scanner Configuration
Scans directories for files matching patterns.

```yaml
scanner:
  directory: string           # Root directory to scan (required)
  pattern: string            # File extension to match (required, e.g., ".log", ".csv")
  interval: duration         # Scan interval (e.g., "30s", "1m")
  batch_size: integer        # Files per batch (default: 100)
```

#### Scanner Properties
- **directory**: Absolute or relative path to scan
- **pattern**: File extension to match (e.g., `".log"`, `".csv"`, `".rcd_sig"`)
  - **Note**: Use file extensions like `.log`, NOT glob patterns like `*.log`
- **interval**: How often to scan (supports: `10s`, `30s`, `1m`, `5m`, etc.)
- **batch_size**: Number of files to process in parallel

#### Scanner Examples
```yaml
# Scan every 30 seconds for .log files
scanner:
  directory: /var/log/app
  pattern: ".log"
  interval: 30s
  batch_size: 50

# Scan for CSV files
scanner:
  directory: /data/exports
  pattern: ".csv"
  interval: 1m
  batch_size: 100

# Scan with marker file pattern
scanner:
  directory: /stream/data
  pattern: ".rcd_sig"
  interval: 10s
  batch_size: 200
```

### Processor Configuration
Processes scanned files and sends to storage.

```yaml
processor:
  max_processors: integer          # Number of parallel processors (default: 4)
  flush_delay: duration           # Delay before processing (default: 5s)
  fileMatcherConfigs:             # File matching rules
    - matcherType: string         # Matcher type: basic, glob, sequential
      patterns: [string]          # Patterns to match
  retry:                          # Retry configuration
    max_attempts: integer         # Max retry attempts (default: 3)
    initial_delay: duration       # Initial retry delay (default: 1s)
    max_delay: duration          # Max retry delay (default: 30s)
    multiplier: float            # Backoff multiplier (default: 2.0)
  storage:                        # Storage backends
    # ... see Storage section
```

#### Processor Properties
- **max_processors**: Number of concurrent file processors (1-32 recommended)
- **flush_delay**: Wait time before processing to ensure file is complete
- **fileMatcherConfigs**: Rules for matching related files

#### File Matcher Types

File matchers are used by the processor to find files related to each marker file.

**1. Basic Matcher**
Matches files with the same base name but different extensions.

```yaml
fileMatcherConfigs:
  - matcherType: basic
    patterns: [".rcd.gz", ".rcd_sig"]
```

**How it works:**
- For marker file: `2024-01-01_12-00-00.rcd_sig`
- Finds files: `2024-01-01_12-00-00.rcd.gz`, `2024-01-01_12-00-00.rcd_sig`
- Only finds files that exist in the same directory

**2. Sequential Matcher**
Matches sequentially numbered files with digit placeholders.

```yaml
fileMatcherConfigs:
  - matcherType: sequential
    patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
```

**How it works:**
- `{{.markerName}}` = marker filename without extension
- `#` = single digit (1-9)
- `##` = two digits with zero padding (01-99)
- `###` = three digits with zero padding (001-999)

**Example:**
- For marker file: `2024-01-01_12-00-00.rcd_sig`
- With pattern: `sidecar/{{.markerName}}_##.rcd.gz`
- Finds:
  - `sidecar/2024-01-01_12-00-00_01.rcd.gz`
  - `sidecar/2024-01-01_12-00-00_02.rcd.gz`
  - `sidecar/2024-01-01_12-00-00_03.rcd.gz`
  - ...
- **Stops at first missing file** (e.g., if `_05.rcd.gz` doesn't exist, won't check for `_06.rcd.gz`)
- Always starts from 1

**Multiple Matchers:**
You can configure multiple matchers that run independently:
```yaml
fileMatcherConfigs:
  - matcherType: basic
    patterns: [".rcd.gz", ".rcd_sig"]
  - matcherType: sequential
    patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
```
This will find both the basic files AND the sequential sidecar files.

### Gzip to Zstd Conversion

A storage target can receive gzip files re-compressed as zstd. Conversion is **disabled by default** and is turned on
per target by listing a converter in the target's `converters`, so one pipeline can send `.rcd.gz` to one target and
`.rcd.zstd` to another. `gzipToZstd` is the only converter today.

```yaml
processor:
  conversion:                          # Used only when a target lists a converter
    stagingDir: /var/lib/cheetah/staging   # Default: cheetah-staging under $TMPDIR (or /tmp)
    gzipToZstd:                        # Options of the gzipToZstd converter
      level: default                   # fastest | default | better | best (default: default)
  storage:
    blob:
      enabled: true
      url: BLOB_URL
      converters: [gzipToZstd]         # This target receives .zstd
    localDir:
      enabled: true
      path: /backup/recordStreams      # No converters (the default): this target receives the original .gz
```

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `storage.<target>.converters` | list of strings | `[]` | On `s3`, `gcs`, `blob` or `localDir`. The IDs of the converters applied to files before they are uploaded to this target. Each file is converted by the first converter in the list that matches it, and uploaded as found if none does. Converters don't chain. An unknown ID, or one listed twice, fails validation, even on a disabled target. |
| `conversion.stagingDir` | string | `$TMPDIR/cheetah-staging` | Where converted files are written before upload. Must be **outside** `scanner.directory`. Each converter in each processor uses its own subdirectory, `<stagingDir>/processor-<n>-<pipeline>-<hash>/<converter>`: the processor's name with characters outside `[A-Za-z0-9._-]` replaced by `_`, plus 8 hex characters of its SHA-256, then the converter ID. |
| `conversion.gzipToZstd.level` | string | `default` | zstd encoder level: `fastest`, `default`, `better` or `best` (case-insensitive). |

Converters:

| ID | Converts | Stored as | Options |
|----|----------|-----------|---------|
| `gzipToZstd` | Each file whose name ends in `.gz` (case-sensitive) | `<name>.zstd`, e.g. `2026-12-17T00_00_00Z.rcd.gz` is stored as `2026-12-17T00_00_00Z.rcd.zstd` | `conversion.gzipToZstd` |

How it works:

- A file no converter matches goes to the target unchanged: marker files and other matched files (e.g. `.rcd_sig`)
  reach every target as found.
- Each file is converted once per marker and converter, before any upload starts, however many targets use it.
- The source `.gz` file is never modified. After every target has uploaded successfully, it is removed along with the
  marker, as without conversion. The staged `.zstd` copies are deleted once the uploads finish, whether they succeeded
  or not.
- A corrupt or truncated gzip file (bad header, CRC-32 or size) fails the marker for **every** target, including
  targets that don't convert. Nothing is uploaded, and the marker is retried on the next scan. This is by design: no
  file is skipped. See [Alerting on Conversion Failures](#alerting-on-conversion-failures).
- Size the staging directory for `maxProcessors` × the largest marker's converted files. Staged files left by a crash
  are removed when the processor next starts.
- `conversion.stagingDir` is validated only when an enabled target lists a converter, and a converter's options
  (`conversion.<id>`) only when an enabled target lists that converter.
- Converted bytes are reproducible only within one version of the compression library
  (`github.com/klauspost/compress`). After it is upgraded, a marker still being retried is re-uploaded rather than
  skipped by the blob backend's MD5 check. The object is overwritten with the same decompressed content.

#### Alerting on Conversion Failures

**Set an alert on this log message.** A file that can't be converted fails the same way on every retry (a "poison
file"), so it blocks its marker until someone repairs or removes it. Each failure is logged at `ERROR`:

```text
Failed to convert file before upload; marker will be retried
```

with the fields `processor`, `marker`, `trace_id`, `converter` (e.g. `gzipToZstd`), `file` (the file that failed) and
`error`. Alert on that exact
message rather than on every `ERROR`. The pipeline also logs the same error as `Error occurred in pipeline`, which
matches every kind of failure.

While the file is there:

- The marker and its files stay in the scanner directory and are retried on every scan. No target receives them.
- With `stopOnError: true`, the first scan that hits the file stops **every** pipeline, not only this one (logged as
  `Stopping all pipelines because of error`), the same as any other pipeline error. With `stopOnError: false`, the
  pipeline keeps running and the other markers are uploaded.
- Clear it by repairing or replacing the `.gz` file, or by removing the marker and its files once they are safely
  stored elsewhere.

A conversion stopped by shutdown or hot reload is not a failure: it is logged at `DEBUG` as
`Conversion stopped by context cancellation`.

### Hiero Block Streams

A consensus node with `blockStream.writerMode: FILE_AND_GRPC` (and `streamMode: BLOCKS`) writes each block to
`<blockStream.blockFileDir>/block-<shard>.<realm>.<accountNum>/` (by default
`/opt/hgcapp/blockStreams/block-0.0.3` for account `0.0.3`) as `<block number, zero-padded to 36 digits>.blk.gz`,
followed by an empty `<same>.mf` marker once the gzip stream is closed. The
[Hiero mirror node](https://github.com/hiero-ledger/hiero-mirror-node)'s importer can read blocks from an S3 bucket
(for example as its fallback from the block node), but only as zstd, at these keys (importer v0.169.1):

| Folder | Object key for block 123 | Read |
|---|---|---|
| canonical | `<network>/block/0000/0000/0000/0000/123.blk.zstd` | first |
| per node | `<network>/consensus-node/<nodeId>/0000/0000/0000/0000/123.blk.zstd` | then, each node in turn |

The name is the block number zero-padded to **19** digits, then `.blk.zstd`, with a `/` after every 4 digits: block 0
is `0000/0000/0000/0000/000.blk.zstd`, block 1234567890123 is `0000/0012/3456/7890/123.blk.zstd`. A target with the
`hieroBlockStream` key layout stores each converted block there instead of under its path in the scanner directory.

A complete pipeline, uploading node `0.0.3`'s blocks to an S3-compatible store (MinIO, RustFS) for the mirror node:

```yaml
pipelines:
  - name: block-streams
    enabled: true
    stopOnError: false
    scanner:
      directory: /opt/hgcapp/blockStreams/block-0.0.3  # the node's own folder: the sibling buffer/ is never scanned
      pattern: .mf                                      # the marker the node writes after each completed block
      interval: 1s
      batchSize: 100
    processor:
      maxProcessors: 4
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [.blk.gz]                           # upload the block only; the marker is removed, not uploaded
      conversion:
        stagingDir: /tmp/cheetah-staging                # outside the scanner directory
        gzipToZstd:
          level: default
      storage:
        blob:
          enabled: true
          url: "s3://<bucket>?region=us-east-1&endpoint=http://<host>:<port>&use_path_style=true&disable_https=true"
          prefix: <network>                             # the mirror node's network folder, e.g. testnet
          converters: [gzipToZstd]                      # required: the mirror reads only .blk.zstd
          keyLayout:
            hieroBlockStream:
              folder: block                             # or consensusNode, with nodeId
```

| Key | Type | Default | Description |
|---|---|---|---|
| `storage.<target>.keyLayout` | object | not set | On `blob` and `localDir` (not on the deprecated `s3` and `gcs`). Names the target's objects by a layout instead of by their path under the scanner directory. Exactly one layout must be set; `hieroBlockStream` is the only one. |
| `storage.<target>.keyLayout.hieroBlockStream.folder` | string | `block` | `block`: `<prefix>/block/…`, the canonical folder the mirror reads first. `consensusNode`: `<prefix>/consensus-node/<nodeId>/…`, the per-node folder it falls back to. |
| `storage.<target>.keyLayout.hieroBlockStream.nodeId` | integer | not set | The consensus node's numeric **node ID** (not its account ID: account `0.0.3` is usually node `0`). Required, and at least `0`, with `folder: consensusNode`; must not be set with `folder: block`. |

- **The prefix is the network folder.** Set `prefix` to the mirror node's network name, lowercase (`mainnet`,
  `testnet`, or your network's name). For a network the mirror treats as resettable, the folder may carry a
  `-yyyyMMddHHmm` UTC suffix (`mynet-202612210000`), and the importer reads the lexicographically largest folder that
  matches its network: after a re-genesis, point `prefix` at a new suffix.
- **The target must list `gzipToZstd`.** The layout names converted files, `<digits>.blk.zstd`; a target with the
  layout but without the converter fails validation, since the mirror never reads `.blk.gz`.
- **Strict names.** A block number with any padding is accepted, as long as its value fits a signed 64-bit integer
  (19 digits). Any other file (a `.mf` marker, a `.pnd` or `.open` file, a misconfigured matcher's match) fails the
  whole marker before anything is uploaded, to any target: nothing is stored at a wrong key, and the files are kept.
  It is logged at `ERROR` as **`Key layout failed, marker not uploaded`**, with `key_layout` and `file` fields; set an
  alert on it. Every retry fails the same way until the file is removed or the matcher fixed, and with
  `stopOnError: true` it stops every pipeline, as a conversion failure does.
- **Files the node leaves.** `.pnd.gz` and `.pnd.json` (written at freeze) and `.open.gz` (after a catastrophic
  failure) never get a `.mf` marker, so they are never matched, uploaded or removed.
- **Cheetah keeps the volume bounded.** The node never deletes its `.blk.gz` or `.mf` files; Cheetah removes both once
  every enabled target has stored the block. If uploads keep failing, the folder grows: alert on the error above and
  on disk usage.
- **Several nodes, one bucket.** Nodes uploading to `folder: block` under the same prefix write the same keys, and the
  last upload of a block wins. Use `folder: consensusNode`, one `nodeId` per node, to keep each node's copy.
- **Credentials for an S3-compatible store** come from the AWS SDK chain, for example `AWS_ACCESS_KEY_ID` and
  `AWS_SECRET_ACCESS_KEY` (see [Blob Storage](#blob-storage-multicloud-via-go-cloud)). `use_path_style=true` is
  needed by MinIO and RustFS, and `disable_https=true` for a plain-HTTP endpoint. If the store
  rejects the AWS SDK's default request checksums, set `AWS_REQUEST_CHECKSUM_CALCULATION=when_required`.
- **Local testing.** `localDir` takes the same `keyLayout`, storing blocks at `<path>/block/…`.

Changing `keyLayout` is picked up by [hot reload](#configuration-hot-reload). Blocks already uploaded stay where they
are; only blocks uploaded after the reload use the new keys.

### Storage Configuration
Define where files are uploaded.

#### Local Directory Storage
```yaml
storage:
  local_dir:
    enabled: true
    path: /backup/data        # Destination directory
    mode: 0755               # Directory permissions (octal)
```

#### Amazon S3 Storage ⚠️ Deprecated

> **Deprecated**: Use [Blob Storage](#blob-storage-multicloud-via-go-cloud) instead for S3 support with workload identity.

```yaml
storage:
  s3:
    enabled: true
    bucket: my-bucket         # S3 bucket name
    region: us-east-1        # AWS region
    prefix: logs/            # Optional key prefix
    endpoint: ""             # Optional custom endpoint
    force_path_style: false  # Use path-style URLs
```

**S3 Authentication**:
- Uses environment variables for credentials
- Set: `S3_ACCESS_KEY`, `S3_SECRET_KEY`, `S3_ENDPOINT`
- Or configure in the config file with `accessKey` and `secretKey` fields

#### Google Cloud Storage (GCS) ⚠️ Deprecated

> **Deprecated**: Use [Blob Storage](#blob-storage-multicloud-via-go-cloud) instead for GCS support with workload identity.

```yaml
storage:
  gcs:
    enabled: true
    bucket: my-gcs-bucket
    prefix: data/
    credentials_file: /path/to/service-account.json
```

**GCS Authentication**:
- Provide service account JSON file
- Or use application default credentials

#### Blob Storage (Multicloud via go-cloud)

The `blob` backend uses [go-cloud](https://github.com/google/go-cloud) to provide a unified interface for AWS S3, Google Cloud Storage, and Azure Blob Storage with native workload identity support (EKS IRSA, GKE Workload Identity, Azure Managed Identity).

```yaml
storage:
  blob:
    enabled: true
    url: "s3://my-bucket?region=us-east-1"   # AWS S3
    # url: "gs://my-bucket"                  # Google Cloud Storage
    # url: "azblob://my-container"           # Azure Blob Storage
    prefix: data/
```

**URL Schemes:**
- `s3://bucket?region=us-east-1` — AWS S3
- `gs://bucket` — Google Cloud Storage
- `azblob://container` — Azure Blob Storage

**S3 URL Parameters:**

Region, endpoint, and other S3 options are passed as URL query parameters:

| Parameter | Description | Example |
|-----------|-------------|---------|
| `region` | AWS region | `s3://bucket?region=us-west-2` |
| `endpoint` | Custom endpoint (MinIO, etc.) | `s3://bucket?endpoint=http://localhost:9000&hostname_immutable=true` |
| `profile` | AWS shared config profile | `s3://bucket?profile=staging` |
| `hostname_immutable` | Fix endpoint hostname | `s3://bucket?endpoint=http://minio:9000&hostname_immutable=true` |
| `use_path_style` | Path-style URLs (required for MinIO) | `s3://bucket?use_path_style=true` |
| `disable_https` | Disable HTTPS | `s3://bucket?disable_https=true` |
| `dualstack` | Enable IPv4+IPv6 | `s3://bucket?dualstack=true` |
| `fips` | Use FIPS endpoints | `s3://bucket?fips=true` |

**Azure URL Parameters:**

| Parameter | Description | Example |
|-----------|-------------|---------|
| `storage_account` | Storage account name | `azblob://container?storage_account=myaccount` |

**Authentication:**

Credentials are resolved automatically via each provider's default chain — no `accessKey`/`secretKey` fields needed:

| Provider | Credential Chain |
|----------|------------------|
| **AWS** | IRSA → EC2 instance profile → `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY` → `~/.aws/credentials` |
| **GCP** | Workload Identity → `GOOGLE_APPLICATION_CREDENTIALS` → `gcloud auth application-default login` |
| **Azure** | Managed Identity → `AZURE_STORAGE_KEY` → `AZURE_STORAGE_SAS_TOKEN` → DefaultAzureCredential |

**Environment Variable Override:**

The `url` and `prefix` fields support the same env var substitution as other config values:

```yaml
storage:
  blob:
    enabled: true
    url: BLOB_URL       # Resolved from $BLOB_URL env var at runtime
    prefix: BLOB_PREFIX # Resolved from $BLOB_PREFIX env var at runtime
```

```bash
export BLOB_ENABLED=true
export BLOB_URL="s3://my-bucket?region=us-east-1"
export BLOB_PREFIX="streams/record-streams"
```

### Multiple Pipelines
Run multiple pipelines simultaneously.

```yaml
pipelines:
  # Pipeline 1: Log files to S3
  - name: logs-to-s3
    enabled: true
    scanner:
      directory: /var/log
      pattern: ".log"
      interval: 1m
      batch_size: 50
    processor:
      max_processors: 2
      storage:
        s3:
          enabled: true
          bucket: logs-bucket

  # Pipeline 2: Data files to GCS
  - name: data-to-gcs
    enabled: true
    scanner:
      directory: /data/exports
      pattern: ".csv"
      interval: 5m
      batch_size: 100
    processor:
      max_processors: 4
      storage:
        gcs:
          enabled: true
          bucket: data-bucket

  # Pipeline 3: Disabled for maintenance
  - name: backup-pipeline
    enabled: false
    # ... configuration preserved
```

### Logging
The top-level `log` block sets where log events go and how they look (`logx.LoggingConfig`, `pkg/logx/logger.go`).

```yaml
log:
  level: info              # trace, debug, info, warn, error (default: Info)
  consoleLogging: true     # write to stdout (default: true)
  consoleFormat: text      # text or json (default: text)
  fileLogging: false       # also write to a rotating file (default: false)
  directory: /app/logs     # the log file's directory
  fileName: cheetah.log    # the log file's name
  maxSize: 100             # MB before the file is rotated (default: 100)
  maxBackups: 10           # rotated files to keep (default: 0, keep all)
  maxAge: 30               # days to keep rotated files (default: 0, keep all)
  compress: false          # gzip rotated files (default: false)
```

| Key | Type | Default | Description |
|---|---|---|---|
| `level` | string | `Info` | The lowest level logged; not case-sensitive. |
| `consoleLogging` | boolean | `true` | Write log events to stdout. `false` writes nothing to stdout. |
| `consoleFormat` | string | `text` | `text`: colored, human-readable lines. `json`: one JSON event per line, the same fields as the log file. Not case-sensitive; any other value fails validation. |
| `fileLogging` | boolean | `false` | Also write JSON lines to a file rotated by size (lumberjack). |
| `directory`, `fileName` | string | none | The log file is `<directory>/<fileName>`. With neither set, lumberjack writes `cheetah-lumberjack.log` in the system temp directory. |
| `maxSize`, `maxBackups`, `maxAge`, `compress` | | `100`, `0`, `0`, `false` | Rotation: size in MB, files kept, days kept (`0` keeps all), and gzip of rotated files. |

In a container, where only stdout is collected, use `consoleFormat: json` so a log collector can filter on `level`,
`pipeline`, `marker`, `file` and the other fields:

```yaml
log:
  level: info
  consoleFormat: json
```

```json
{"level":"info","pid":1,"pipeline":"record-streams","time":"2026-12-21T12:00:00Z","message":"Pipeline started"}
```

With `consoleLogging: false` and `fileLogging: false`, Cheetah logs nothing. Leaving `consoleLogging` and
`consoleFormat` out keeps the console on, as text.

## Best Practices

### Performance Tuning
- **max_processors**: Set to number of CPU cores for I/O-bound workloads
- **batch_size**: Larger batches for many small files, smaller for large files
- **interval**: Balance responsiveness vs. system load

### Resource Management
- Start with conservative settings (low processors, longer intervals)
- Monitor system resources and adjust
- Use `enabled: false` to disable pipelines without losing configuration

### Error Handling
- Set `stopOnError: false` for production reliability
- Enable retries for transient failures
- Monitor logs for error patterns

### Security
- Store credentials in environment variables, not config files
- Use IAM roles when running in cloud environments
- Set appropriate directory permissions

## Environment Variables

Solo Cheetah supports environment variable overrides for storage configuration. The system works in two ways:

### 1. Direct Environment Variable Names

Set these specific environment variables to override storage settings for all pipelines:

```bash
# S3/MinIO Storage Control
export S3_ENABLED=true        # Enable/disable S3 storage
export S3_USE_SSL=false       # Enable/disable SSL for S3

# Google Cloud Storage Control  
export GCS_ENABLED=true       # Enable/disable GCS storage
export GCS_USE_SSL=true       # Enable/disable SSL for GCS
```

### 2. Configuration Value as Environment Variable Name

Any string value in storage configuration can be replaced by setting an environment variable with that exact name:

**In your configuration:**
```yaml
pipelines:
  - name: default
    processor:
      storage:
        s3:
          bucket: MY_S3_BUCKET          # Will use env var MY_S3_BUCKET if set
          accessKey: S3_ACCESS_KEY      # Will use env var S3_ACCESS_KEY if set  
          secretKey: S3_SECRET_KEY      # Will use env var S3_SECRET_KEY if set
          endpoint: S3_ENDPOINT         # Will use env var S3_ENDPOINT if set
          region: S3_REGION             # Will use env var S3_REGION if set
          prefix: S3_PREFIX             # Will use env var S3_PREFIX if set
        gcs:
          bucket: GCS_BUCKET            # Will use env var GCS_BUCKET if set
          accessKey: GCS_ACCESS_KEY     # Will use env var GCS_ACCESS_KEY if set
          secretKey: GCS_SECRET_KEY     # Will use env var GCS_SECRET_KEY if set
```

**Set the environment variables:**
```bash
# S3/MinIO Credentials and Settings
export S3_ACCESS_KEY=your_actual_access_key
export S3_SECRET_KEY=your_actual_secret_key  
export S3_ENDPOINT=s3.amazonaws.com
export S3_REGION=us-west-2
export S3_BUCKET=my-backup-bucket
export S3_PREFIX=data/backups

# Google Cloud Storage Credentials  
export GCS_ACCESS_KEY=your_gcs_access_key
export GCS_SECRET_KEY=your_gcs_secret_key
export GCS_BUCKET=my-gcs-bucket

# Application settings
export CONFIG_PATH=/etc/cheetah/config.yaml
```

### Environment Variable Processing

1. **Boolean variables** (`S3_ENABLED`, `S3_USE_SSL`, `GCS_ENABLED`, `GCS_USE_SSL`) directly override config values
2. **String variables** replace any config value that matches the environment variable name
3. **Endpoint URLs** are automatically processed:
   - `https://` prefix sets `useSsl: true` and removes the protocol
   - `http://` prefix sets `useSsl: false` and removes the protocol
4. **All pipelines** are affected by environment variable overrides

### Benefits

- **Security**: Keep credentials out of configuration files
- **Environment-specific configs**: Same config file works across dev/staging/prod
- **Container deployment**: Easy configuration via Docker/Kubernetes environment variables
- **CI/CD integration**: Override settings without modifying files

## Configuration Hot Reload

Changes to the configuration file are automatically detected and applied without restart. See [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md) (`--config-check-interval` flag) for details.

### What Can Be Reloaded?
✅ Pipeline settings (enabled, intervals, batch sizes)  
✅ Storage configuration (buckets, paths, credentials)  
✅ Processor settings (max processors, matchers, `conversion`, each target's `converters` and `keyLayout`)  
✅ Scanner patterns and directories  
✅ Log settings (`log`), re-applied after the pipelines stop (`cmd/cheetah/commands/upload.go`)  

### What Requires Restart?
- Command-line flags
- Profiling settings

## Validation

Use the built-in validation before deploying:
```bash
# Dry run to validate configuration
cheetah upload --config config.yaml --help

# Check configuration syntax
yamllint config.yaml
```

## Troubleshooting

### Pipeline Not Starting
- Check `enabled: true` is set
- Verify directory paths exist and are readable
- Check logs for initialization errors

### Files Not Being Processed
- Verify pattern matches your files
- Check scanner directory permissions
- Ensure interval is appropriate
- Review file matcher configuration

### Gzip to Zstd Conversion Failures
- Search the logs for `Failed to convert file before upload`; the `file` field names the `.gz` file
- Check that the file is valid gzip: `gzip -t <file>`
- See [Alerting on Conversion Failures](#alerting-on-conversion-failures)

### Hiero Block Stream Key Layout Failures
- Search the logs for `Key layout failed, marker not uploaded`; the `file` field names the file that isn't a block
- Check the matcher patterns are only `[.blk.gz]` and the target lists `gzipToZstd`
- See [Hiero Block Streams](#hiero-block-streams)

### Logs Missing or Not JSON
- Nothing on stdout: check `log.consoleLogging` is not `false`
- Colored text instead of JSON on stdout: set `log.consoleFormat: json` (see [Logging](#logging))

### Storage Upload Failures
- Verify credentials are correct
- Check network connectivity
- Review bucket/path permissions
- Check retry configuration

## Examples

See the `test/config/.cheetah/` directory for configuration examples:
- `cheetah-container.yaml` - Configuration for running cheetah inside a container with paths pointing to mounted volumes
- `cheetah-local.yaml` - Configuration for running cheetah in the terminal with paths pointing to local directories 

## Related Documentation
- [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md) - CLI flags including `--config-check-interval`
- [GETTING_STARTED.md](./GETTING_STARTED.md) - Quick start guide with hot reload
- [ARCHITECTURE.md](./ARCHITECTURE.md) - System architecture

