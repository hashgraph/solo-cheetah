# Getting Started with Solo Cheetah

## What is Solo Cheetah?

Solo Cheetah is a fast and efficient file uploader that automatically monitors directories, processes files, and uploads them to cloud storage. It's designed for high-throughput data pipelines with features like:

- 🚀 **High Performance** - Parallel processing with configurable workers
- 🔄 **Hot Reload** - Update configuration without restarting
- 📦 **Multiple Storage** - S3, GCS, Local Directory support
- 🔍 **Smart Matching** - Flexible file pattern matching
- ⚡ **Reliable** - Built-in retry logic and error handling
- 📊 **Observable** - Comprehensive logging and monitoring

## Quick Start

### Installation

```bash
# Download the latest release
wget https://github.com/hashgraph/solo-cheetah/releases/latest/download/cheetah-linux-amd64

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
      pattern: ".log"
      interval: 30s
      batch_size: 100
    processor:
      max_processors: 2
      flush_delay: 5s
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".log"]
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
- Find files matching `*.log`
- Process them in parallel with 2 processors
- Upload to S3 bucket `my-logs-bucket`

### See It In Action

```bash
# Terminal output:
2026-01-21T10:00:00Z INFO Starting pipeline description="Upload log files to S3" pipeline=my-first-pipeline
2026-01-21T10:00:00Z INFO Pipeline started pipeline=my-first-pipeline root_dir=/var/log/myapp
2026-01-21T10:00:30Z INFO Processing batch files=12 pipeline=my-first-pipeline
2026-01-21T10:00:35Z INFO Upload complete bytes=1048576 duration=5s file=app.log
```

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
        gcs:
          enabled: true
          bucket: stream-data
```

### 3. Multi-Destination Upload

**Scenario**: Upload to both S3 and local backup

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
        s3:
          enabled: true
          bucket: primary-storage
        local_dir:
          enabled: true
          path: /backup/data
```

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

**Note**: The scanner looks for marker files (trigger files) that indicate data is ready to be processed.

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
Where files are uploaded (S3, GCS, Local Directory).

```yaml
storage:
  s3:
    enabled: true
    bucket: my-bucket
```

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

## Next Steps

1. **Read the Configuration Guide**: [CONFIGURATION.md](./CONFIGURATION.md)
2. **Explore Command Line Options**: [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md)
3. **Learn About Hot Reload**: [CONFIG_CHECK_INTERVAL.md](./CONFIG_CHECK_INTERVAL.md)
4. **Troubleshoot Issues**: [TROUBLESHOOTING.md](./TROUBLESHOOTING.md)

## Getting Help

- 📖 Documentation: [docs/](./docs/)
- 🐛 Issues: [GitHub Issues](https://github.com/hashgraph/solo-cheetah/issues)
- 💬 Discussions: [GitHub Discussions](https://github.com/hashgraph/solo-cheetah/discussions)

## Example Configurations

Check the `examples/` directory for ready-to-use configurations:
- `simple-s3.yaml` - Basic S3 upload
- `multi-pipeline.yaml` - Multiple pipelines
- `production.yaml` - Production-ready setup
- `development.yaml` - Development environment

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

## Related Documentation
- [CONFIGURATION.md](./CONFIGURATION.md) - Complete configuration reference
- [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md) - All CLI flags and options
- [CONFIG_CHECK_INTERVAL.md](./CONFIG_CHECK_INTERVAL.md) - Hot reload settings
- [TROUBLESHOOTING.md](./TROUBLESHOOTING.md) - Common issues and solutions

Happy uploading! 🚀

