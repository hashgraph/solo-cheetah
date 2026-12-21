# Getting Started with Solo Cheetah

**Welcome!** This guide will take you from installation to running your first pipeline in minutes.

## Table of Contents

- [Understanding Marker Files](#understanding-marker-files)
- [Quick Start](#quick-start)
  - [Installation](#installation)
  - [Your First Pipeline](#your-first-pipeline)
  - [See It In Action](#see-it-in-action)
- [Understanding the Workflow](#understanding-the-workflow)
- [Key Concepts](#key-concepts)
  - [Pipelines](#pipelines)
  - [Scanner](#scanner)
  - [Processor](#processor)
  - [Storage](#storage)
- [Common Use Cases](#common-use-cases)
  - [Backup Local Files to Cloud](#1-backup-local-files-to-cloud)
  - [Stream Processing](#2-stream-processing)
  - [Multi-Destination Upload](#3-multi-destination-upload)
- [Configuration Hot Reload](#configuration-hot-reload)
- [Monitoring and Logs](#monitoring-and-logs)
- [Performance Tuning](#performance-tuning)
- [Docker Deployment](#docker-deployment)
- [Next Steps](#next-steps)

---

## Understanding Marker Files

Before diving into the Quick Start, it's important to understand the **marker file concept** - the core mechanism that makes Cheetah safe and reliable.

### What is a Marker File?

A **marker file** is a small trigger file that signals "data is ready for upload." It solves a critical problem: **How do you know when large data files are completely written and safe to upload?**

**Naming Convention:** A marker file must have the **same base name** as its data files, just with a different extension.

**Examples:**
```
Data file:   data.log          → Marker file: data.marker
Data file:   record.stream.rcd → Marker file: record.stream.rcd_sig
Data file:   file.text.csv     → Marker file: file.text.marker
```

The base name can contain dots - the marker preserves the entire name and only changes the extension.

### The Problem Cheetah Solves

When systems write large data files:
1. Writing may take seconds or minutes
2. Multiple related files may need to be written
3. Starting upload too early can capture incomplete data
4. Incomplete uploads cause data corruption

**Without marker files:**
```
System starts writing data.log (5GB)
    ↓
Cheetah sees data.log and starts uploading
    ↓
❌ Upload captures incomplete file!
```

**With marker files:**
```
System writes data.log (5GB)
    ↓
System writes data_01.log (3GB)
    ↓
System writes data_02.log (2GB)
    ↓
All data files complete
    ↓
System writes data.log.marker (trigger)
    ↓
Cheetah sees marker, knows data is ready
    ↓
✅ Uploads all complete files safely
```

### How It Works

#### Step 1: System Writes Data Files
Your application writes data files to disk:
```bash
/data/
  ├── record_2024-01-24.rcd.gz      # Data file 1 (large)
  ├── record_2024-01-24_01.rcd.gz   # Data file 2 (related)
  └── record_2024-01-24_02.rcd.gz   # Data file 3 (related)
```

#### Step 2: System Writes Marker File
After all data files are flushed, system writes a marker file:
```bash
/data/
  ├── record_2024-01-24.rcd.gz
  ├── record_2024-01-24_01.rcd.gz
  ├── record_2024-01-24_02.rcd.gz
  └── record_2024-01-24.rcd_sig     # ← Marker file (trigger)
```

#### Step 3: Cheetah Detects Marker
Cheetah scans for marker files (`.rcd_sig` in this example):
```yaml
scanner:
  directory: /data
  pattern: ".rcd_sig"    # Look for marker files only
```

#### Step 4: Cheetah Finds Related Files
Using file matchers, Cheetah finds files related to the marker:
```yaml
fileMatcherConfigs:
  - matcherType: basic
    patterns: [".rcd.gz", ".rcd_sig"]      # Files with same name
  - matcherType: sequential
    patterns: ["{{.markerName}}_##.rcd.gz"]  # Numbered files
```

Result: Cheetah finds all 4 files (3 data + 1 marker)

#### Step 5: Cheetah Uploads All Files
All related files uploaded to storage (S3, GCS, etc.)

#### Step 6: Cheetah Cleans Up
After successful upload, Cheetah deletes:
- ✅ The marker file
- ✅ All uploaded data files

Your disk is clean and ready for the next batch!

### File Naming Patterns

Cheetah supports two file matcher types:

**1. Basic Matcher** - Same name, different extensions
```
Marker:     data.rcd_sig
Candidates: data.rcd.gz, data.rcd_sig

Or with dots in name:
Marker:     record.stream.rcd_sig
Candidates: record.stream.rcd.gz, record.stream.rcd_sig
```

**2. Sequential Matcher** - Numbered files
```
Marker:     data.rcd_sig
Candidates: data_01.rcd.gz, data_02.rcd.gz, data_03.rcd.gz, ...

Or with dots in name:
Marker:     record.stream.rcd_sig
Candidates: record.stream_01.rcd.gz, record.stream_02.rcd.gz, ...
```

**Important:** The marker file must have the same base name (including any dots) as the data files, just with a different extension.

You can use both matchers together to handle complex scenarios!

### Key Benefits

✅ **Safety** - Never upload incomplete files  
✅ **Atomicity** - All related files uploaded together  
✅ **Cleanup** - Automatic deletion after upload  
✅ **Flexibility** - Works with any file naming pattern  
✅ **Reliability** - System decides when data is ready  

### Real-World Example

**Scenario:** Blockchain node writes record stream files

```bash
# Node writes record files (takes 30 seconds)
2024-01-24T10:00:00  Writing 2024-01-24T10_00_00.123456Z.rcd (5GB)
2024-01-24T10:00:15  Writing sidecar files _01.rcd.gz, _02.rcd.gz...
2024-01-24T10:00:30  All files written and flushed

# Node writes marker to signal completion
2024-01-24T10:00:31  Writing 2024-01-24T10_00_00.123456Z.rcd_sig (0 bytes)

# Cheetah detects marker and uploads everything
2024-01-24T10:00:32  Cheetah: Found marker, uploading 5 files
2024-01-24T10:00:45  Cheetah: Upload complete, cleaning up
```

**Result:** Perfect synchronization between data writer and uploader!

---

## Quick Start

### Installation

```bash
# Download the latest release
wget https://github.com/hashgraph/solo-cheetah/releases/latest/download/cheetah-linux-amd64

# Optional: verify its Sigstore signature (see docs/DEVELOPMENT.md, "Verifying a Release")
wget https://github.com/hashgraph/solo-cheetah/releases/latest/download/cheetah-linux-amd64.sigstore.json
cosign verify-blob cheetah-linux-amd64 --bundle cheetah-linux-amd64.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/hashgraph/solo-cheetah/\.github/workflows/100-user-deploy-release-artifact\.yaml@refs/heads/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

# Make it executable
chmod +x cheetah-linux-amd64
sudo mv cheetah-linux-amd64 /usr/local/bin/cheetah

# Verify installation
cheetah version
```

### Your First Pipeline

1. **Create a configuration file** (`config.yaml`):

```yaml
pipelines:
  - name: my-first-pipeline
    enabled: true
    description: Upload log files to S3
    scanner:
      directory: /var/log/myapp
      pattern: ".marker"
      interval: 30s
      batch_size: 100
    processor:
      max_processors: 2
      flush_delay: 5s
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".log", ".csv", ".txt", ".marker"]
      storage:
        s3:
          enabled: true
          bucket: my-logs-bucket
          region: us-east-1
          prefix: application-logs/
```

**Important Note about Pattern Field:**
- The `pattern` field requires a **file extension** (e.g., `.log`, `.csv`, `.txt`, `.rcd_sig`)
- Do NOT use glob patterns like `*.log` - this will cause an error
- The scanner matches files by their extension only

2. **Set up S3 credentials**:

```bash
export S3_ACCESS_KEY=your_access_key
export S3_SECRET_KEY=your_secret_key
export S3_ENDPOINT=s3.amazonaws.com  # Optional, for custom S3 endpoints
```

3. **Run Cheetah**:

```bash
cheetah upload --config config.yaml
```

That's it! Cheetah will now:
- Scan `/var/log/myapp` every 30 seconds
- Find files matching `.marker`
- Process them in parallel with 2 processors
- Upload all candidate files (`.log`, `.csv`, `.txt`, `.maker`) to S3 bucket `my-logs-bucket`

### See It In Action

```bash
# Terminal output:
2026-01-21T10:00:00Z INFO Starting pipeline description="Upload log files to S3" pipeline=my-first-pipeline
2026-01-21T10:00:00Z INFO Pipeline started pipeline=my-first-pipeline root_dir=/var/log/myapp
2026-01-21T10:00:30Z INFO Processing batch files=12 pipeline=my-first-pipeline
2026-01-21T10:00:35Z INFO Upload complete bytes=1048576 duration=5s file=app.log
```

---

## Understanding the Workflow

```
┌─────────────┐
│   Scanner   │ ──> Monitors directory for marker files (e.g., .rcd_sig)
└──────┬──────┘
       │ Finds batch of marker files
       ▼
┌─────────────┐
│  Processor  │ ──> Processes N marker files in parallel
│             │     For each marker, uses file matchers to find:
│ File        │       • basic matcher: files by extension
│ Matchers    │       • sequential matcher: numbered files
└──────┬──────┘
       │ All matched files
       ▼
┌─────────────┐
│   Storage   │ ──> Uploads to M storage backends in parallel
│             │     (S3, GCS, Local Directory)
└─────────────┘
```

---

## Key Concepts

### Pipelines
A pipeline is an end-to-end data flow. You can run multiple pipelines simultaneously.

```yaml
pipelines:
  - name: logs-pipeline     # Pipeline 1
    # ... configuration
  - name: data-pipeline     # Pipeline 2
    # ... configuration
```

### Scanner
Monitors directories and finds **marker files** based on extension.

```yaml
scanner:
  directory: /data          # Where to scan
  pattern: ".rcd_sig"      # Marker file extension to find
  interval: 30s            # How often to scan
  batchSize: 100           # Marker files per batch
```

**How it works:**
- The scanner looks for **marker files** (trigger files) that signal data is ready for upload
- See [Understanding Marker Files](#understanding-marker-files) for the complete concept
- Once a marker is found, the processor uses file matchers to find related data files
- All related files are uploaded together, then the marker and data files are deleted

### Processor
Handles file processing with parallel workers and file matchers.

```yaml
processor:
  maxProcessors: 4         # 4 parallel workers
  fileMatcherConfigs:      # Find files related to each marker
    - matcherType: basic
      patterns: [".rcd.gz", ".rcd_sig"]
    - matcherType: sequential
      patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
```

**File Matchers**: For each marker file, the processor uses configured matchers to find related files:
- **basic**: Matches by extension (e.g., `data.rcd.gz`, `data.rcd_sig`)
- **sequential**: Matches numbered files (e.g., `sidecar/data_01.rcd.gz`, `sidecar/data_02.rcd.gz`, ...)

### Storage
Where files are uploaded. The recommended backend is **Blob** which supports S3, GCS, and Azure with workload identity.

```yaml
storage:
  blob:
    enabled: true
    url: "s3://my-bucket?region=us-east-1"
```

> **Note**: The legacy `s3` and `gcs` storage backends are deprecated. Use `blob` instead for multicloud support and workload identity.

---

## Common Use Cases

### 1. Backup Local Files to Cloud

**Scenario**: Backup application logs to S3 every hour

```yaml
pipelines:
  - name: hourly-backup
    scanner:
      directory: /var/log/app
      pattern: ".log"
      interval: 1h
      batch_size: 1000
    processor:
      max_processors: 4
      storage:
        s3:
          enabled: true
          bucket: backup-bucket
          prefix: logs/{{.Year}}/{{.Month}}/{{.Day}}/
```

### 2. Stream Processing

**Scenario**: Process real-time data streams

```yaml
pipelines:
  - name: stream-processor
    scanner:
      directory: /data/stream
      pattern: ".rcd_sig"  # Marker files
      interval: 10s
      batch_size: 200
    processor:
      max_processors: 8
      fileMatcherConfigs:
        - matcherType: sequential
          patterns: ["data_##.rcd.gz"]
      storage:
        blob:
          enabled: true
          url: "gs://stream-data"
          prefix: streams/
```

### 3. Multi-Destination Upload

**Scenario**: Upload to both cloud and local backup

```yaml
pipelines:
  - name: dual-upload
    scanner:
      directory: /critical/data
      pattern: ".csv"
      interval: 5m
      batch_size: 50
    processor:
      max_processors: 2
      storage:
        blob:
          enabled: true
          url: "s3://primary-storage?region=us-east-1"
        local_dir:
          enabled: true
          path: /backup/data
```

---

## Configuration Hot Reload

**Update configuration without restarting!**

1. Edit your `config.yaml`
2. Save the file
3. Cheetah detects the change automatically (within 30 seconds by default)
4. Pipelines restart with new configuration

```bash
# While Cheetah is running:
# Edit config.yaml
vim config.yaml

# Logs show:
2026-01-21T10:05:00Z INFO Configuration change detected, applying changes...
2026-01-21T10:05:01Z INFO All pipelines stopped because of configuration change
2026-01-21T10:05:02Z INFO Pipelines restarted with new configuration
```

Adjust check interval:
```bash
cheetah upload --config config.yaml --config-check-interval 10s
```

## Monitoring and Logs

### Log Levels
- `trace` - Extremely detailed (development only)
- `debug` - Detailed debugging information
- `info` - General information (default)
- `warn` - Warnings and potential issues
- `error` - Errors that need attention

### Important Log Messages

**Pipeline Started**:
```
INFO Pipeline started pipeline=my-pipeline root_dir=/data
```

**Files Processed**:
```
INFO Processing batch files=50 pipeline=my-pipeline
```

**Upload Complete**:
```
INFO Upload complete bytes=1048576 file=data.log storage=s3
```

**Configuration Reloaded**:
```
INFO Configuration change detected, applying changes...
INFO Pipelines restarted with new configuration
```

**Errors**:
```
ERROR Upload failed error="connection timeout" file=data.log
ERROR Stopping all pipelines because of error
```

## Performance Tuning

### For Many Small Files
```yaml
processor:
  max_processors: 8       # More workers
  batch_size: 200         # Larger batches
  interval: 10s           # Scan more frequently
```

### For Large Files
```yaml
processor:
  max_processors: 2       # Fewer workers
  batch_size: 10          # Smaller batches
  flush_delay: 10s        # Wait for complete writes
```

### For High Throughput
```yaml
processor:
  max_processors: 16      # Many workers (match CPU cores)
  batch_size: 500         # Large batches
  interval: 5s            # Frequent scans
```

## Example Configurations

Check the `test/config/.cheetah/` directory for configuration examples.

## Quick Reference

```bash
# Start with config
cheetah upload --config config.yaml

# Fast hot reload (10s)
cheetah upload --config config.yaml --config-check-interval 10s

# One-time batch processing
cheetah upload --config config.yaml --poll=false

# Get help
cheetah --help
cheetah upload --help
```

---

## Docker Deployment

### Running Cheetah with Docker

**Prerequisites:**
- Docker installed and running
- 2 terminal windows

#### Quick Docker Setup

**Terminal 1 - Start MinIO:**
```bash
docker network create cheetah
docker run --rm --network=cheetah --name minio \
  -p 9000:9000 -p 9001:9001 \
  -e "MINIO_ROOT_USER=solo-cheetah" \
  -e "MINIO_ROOT_PASSWORD=changeme" \
  minio/minio server /data --console-address ":9001"
```

**Terminal 2 - Run Cheetah:**
```bash
# Prepare directories and test files
mkdir -p /tmp/solo-cheetah/data/recordStreams /tmp/solo-cheetah/logs
echo "test" > /tmp/solo-cheetah/data/recordStreams/test.rcd
echo "test" > /tmp/solo-cheetah/data/recordStreams/test.rcd_sig

# Download config (or create your own)
curl -o cheetah.yaml https://raw.githubusercontent.com/hashgraph/solo-cheetah/main/test/config/.cheetah/cheetah-container.yaml

# Run Cheetah container
export CHEETAH_VERSION=0.1.0-20260124
docker run -it --rm --network=cheetah \
  -e S3_ENDPOINT=minio:9000 \
  -e S3_ACCESS_KEY=solo-cheetah \
  -e S3_SECRET_KEY=changeme \
  -v $(pwd)/cheetah.yaml:/app/config/cheetah.yaml \
  -v /tmp/solo-cheetah/data:/app/data \
  -v /tmp/solo-cheetah/logs:/app/logs \
  ghcr.io/hashgraph/solo-cheetah/cheetah:${CHEETAH_VERSION} \
  upload --config /app/config/cheetah.yaml
```

**Verify:** Check http://localhost:9001 (MinIO Console) - login: `solo-cheetah` / `changeme`

**More details:** See [README.md - Using Docker Image](../README.md#using-docker-image) section for complete Docker setup with verification steps and troubleshooting.

---

## Related Documentation
- [CONFIGURATION.md](./CONFIGURATION.md) - Complete configuration reference
- [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md) - All CLI flags including hot reload
- [ARCHITECTURE.md](./ARCHITECTURE.md) - System architecture and design

Happy uploading! 🚀

