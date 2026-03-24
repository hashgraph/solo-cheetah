# Command Line Options

## Table of Contents

- [Overview](#overview)
- [Basic Usage](#basic-usage)
- [Global Flags](#global-flags)
  - [`--config`, `-c` (Required)](#--config--c-required)
  - [`--config-check-interval` (Optional)](#--config-check-interval-optional)
  - [`--poll` (Optional)](#--poll-optional)
- [Command: `upload`](#command-upload)
  - [Examples](#examples)
- [Environment Variables](#environment-variables)
- [Exit Codes](#exit-codes)
- [Signal Handling](#signal-handling)
  - [SIGINT (Ctrl+C)](#sigint-ctrlc)
  - [SIGTERM](#sigterm)
- [Combining Flags](#combining-flags)
- [Version](#version)
- [Help](#help)
- [Advanced Usage](#advanced-usage)
  - [Running in Background](#running-in-background)
  - [Running with Docker](#running-with-docker)
  - [Running with Process Manager](#running-with-process-manager)
- [Troubleshooting](#troubleshooting)
- [Best Practices](#best-practices)
- [Examples by Use Case](#examples-by-use-case)
- [Related Documentation](#related-documentation)

---

## Overview
Solo Cheetah provides a command-line interface with various options to control behavior and configuration.

## Basic Usage

```bash
cheetah upload --config config.yaml
```

## Global Flags

### `--config`, `-c` (Required)
Specifies the path to the configuration file.

```bash
cheetah upload --config /etc/cheetah/config.yaml
cheetah upload -c config.yaml
```

**Format**: YAML  
**Example**: `config.yaml`, `/etc/cheetah/prod.yaml`

---

### `--config-check-interval` (Optional)
Sets how often to check for configuration file changes and automatically reload them.

```bash
cheetah upload --config config.yaml --config-check-interval 1m
```

**Default**: `30s`  
**Format**: Duration string (Go duration format)

**Supported Formats:**
- `s` - seconds (e.g., `10s`, `30s`, `45s`)
- `m` - minutes (e.g., `1m`, `5m`, `30m`)
- `h` - hours (e.g., `1h`, `2h`, `24h`)
- Combined: `1h30m`, `2m30s`

**How It Works:**
1. Checks config file at specified interval
2. Detects changes via modification time and content hash (SHA256)
3. Logs: "Configuration change detected, applying changes..."
4. Stops all pipelines gracefully
5. Reloads configuration
6. Restarts pipelines with new config
7. No application downtime

**Recommendations:**

| Environment | Interval | Reason |
|-------------|----------|---------|
| **Production** | `30s` to `1m` | Good balance of responsiveness and overhead |
| **Stable Production** | `5m` to `10m` | Rare config changes, reduce overhead |
| **Development** | `10s` to `30s` | Fast feedback for testing |
| **Testing** | `1s` to `5s` | Rapid iteration (use sparingly) |
| **High-Volume** | `1m` to `5m` | Reduce file system overhead |

**Performance Impact:**

| Interval | Checks/Hour | System Impact |
|----------|-------------|---------------|
| `10s` | 360 | High |
| `30s` | 120 | Medium (default) |
| `1m` | 60 | Low |
| `5m` | 12 | Very Low |

**Error Handling:**
```bash
# Invalid duration
cheetah upload --config config.yaml --config-check-interval invalid
# Error: invalid config-check-interval 'invalid': time: invalid duration "invalid"

# Zero or negative
cheetah upload --config config.yaml --config-check-interval 0s
# Error: invalid config-check-interval '0s': interval must be positive
```

⚠️ **Do not use intervals < 10s in production** - May cause excessive file system checks

---

### `--poll` (Optional)
Controls whether to keep polling for files or exit after one scan.

```bash
# Keep running (default)
cheetah upload --config config.yaml --poll

# Run once and exit
cheetah upload --config config.yaml --poll=false
```

**Default**: `true`  
**Use Cases**:
- `true`: Continuous monitoring (production)
- `false`: One-time batch processing

---

## Command: `upload`

Uploads files from local directories to remote storage based on configuration.

```bash
cheetah upload [flags]
```

### Examples

**Basic usage with defaults**:
```bash
cheetah upload --config config.yaml
```

**Production with slower config checks**:
```bash
cheetah upload --config /etc/cheetah/prod.yaml --config-check-interval 5m
```

**One-time processing**:
```bash
cheetah upload --config batch-job.yaml --poll=false
```

**Development with fast reloading**:
```bash
cheetah upload --config dev.yaml --config-check-interval 10s
```

---

## Environment Variables

Solo Cheetah supports two types of environment variable overrides:

### 1. General Configuration (CHEETAH_ prefix)

Viper automatically maps environment variables with `CHEETAH_` prefix to configuration keys:

```bash
export CHEETAH_LOG_LEVEL=debug      # Maps to log.level
export CHEETAH_LOG_DIRECTORY=/logs  # Maps to log.directory
export CHEETAH_LOG_FILENAME=app.log # Maps to log.filename
```

**Pattern:** `CHEETAH_<CONFIG_PATH>` where dots (`.`) in config paths are replaced with underscores (`_`).

### 2. Storage Configuration Overrides

These specific variables override storage configuration for all pipelines:

#### Direct Boolean Controls
```bash
export S3_ENABLED=true        # Enable/disable S3 storage (deprecated)
export S3_USE_SSL=false       # Enable/disable SSL for S3 (deprecated)
export GCS_ENABLED=true       # Enable/disable GCS storage (deprecated)
export GCS_USE_SSL=true       # Enable/disable SSL for GCS (deprecated)
export BLOB_ENABLED=true      # Enable/disable Blob storage (recommended)
```

#### Configuration Value Replacement
Any string value in storage configuration can be replaced by setting an environment variable with that exact name:

```bash
# S3/MinIO Configuration
export S3_BUCKET=my-s3-bucket
export S3_REGION=us-east-1
export S3_PREFIX=uploads/
export S3_ENDPOINT=s3.amazonaws.com  # or localhost:9000 for MinIO
export S3_ACCESS_KEY=your_access_key
export S3_SECRET_KEY=your_secret_key

# GCS Configuration (S3-compatible, deprecated)
export GCS_BUCKET=my-gcs-bucket
export GCS_REGION=us-central1
export GCS_PREFIX=uploads/
export GCS_ENDPOINT=storage.googleapis.com
export GCS_ACCESS_KEY=your_gcs_access_key
export GCS_SECRET_KEY=your_gcs_secret_key

# Blob Configuration (recommended - multicloud via go-cloud)
export BLOB_ENABLED=true
export BLOB_URL="s3://my-bucket?region=us-east-1"  # or gs://bucket or azblob://container
export BLOB_PREFIX=uploads/
```

### How Environment Variable Replacement Works

In your configuration file, use the environment variable name as the value:

```yaml
pipelines:
  - name: my-pipeline
    processor:
      storage:
        s3:
          enabled: true
          bucket: S3_BUCKET          # Will be replaced with $S3_BUCKET value
          accessKey: S3_ACCESS_KEY   # Will be replaced with $S3_ACCESS_KEY value
          secretKey: S3_SECRET_KEY   # Will be replaced with $S3_SECRET_KEY value
          endpoint: S3_ENDPOINT      # Will be replaced with $S3_ENDPOINT value
```

**At runtime:**
1. Configuration is loaded from YAML file
2. Boolean variables (`S3_ENABLED`, etc.) directly override config values
3. String values matching environment variable names are replaced
4. Endpoint URLs are automatically processed for SSL settings

**Note:** This system allows the same configuration file to work across different environments (dev/staging/prod) by only changing environment variables.

**Example config.yaml:**
```yaml
pipelines:
  - name: my-pipeline
    processor:
      storage:
        s3:
          enabled: true
          bucket: "S3_BUCKET"          # References env var
          accessKey: "S3_ACCESS_KEY"   # References env var
          secretKey: "S3_SECRET_KEY"   # References env var
```

**At runtime:**
```bash
export S3_BUCKET=my-bucket
export S3_ACCESS_KEY=EXAMPLE-ACCESSKEY
export S3_SECRET_KEY=eXamPle/SECRET/KEYYKE/eXamPle

cheetah upload --config config.yaml
# S3_BUCKET resolves to "my-bucket"
# S3_ACCESS_KEY resolves to actual key
# S3_SECRET_KEY resolves to actual secret
```

**Note:** The legacy GCS backend uses S3-compatible API, so it uses the same credential format as S3. For new deployments, use the `blob` storage backend which supports workload identity natively.

---

## Exit Codes

| Code | Meaning |
|------|---------|
| 0    | Success - clean exit |
| 1    | Error - configuration invalid |
| 2    | Error - pipeline failure |
| 130  | Interrupted - SIGINT (Ctrl+C) |
| 143  | Terminated - SIGTERM |

---

## Signal Handling

### SIGINT (Ctrl+C)
Gracefully stops all pipelines and exits.

```bash
# Press Ctrl+C to stop
^C
2026-01-21T10:30:00Z TRACE Received exit signal, stopping pipelines...
2026-01-21T10:30:01Z INFO All pipelines stopped
```

### SIGTERM
Gracefully stops all pipelines and exits (used by process managers).

```bash
kill -TERM <pid>
```

**Graceful Shutdown**:
1. Stops accepting new files
2. Completes in-progress uploads
3. Closes storage connections
4. Logs final statistics
5. Exits cleanly

---

## Combining Flags

Multiple flags can be combined:

```bash
cheetah upload \
  --config /etc/cheetah/prod.yaml \
  --config-check-interval 1m \
  --poll
```

---

## Version

Print version information including version number and git commit hash.

### Using the --version or -v flag

```bash
# Long form
cheetah --version

# Short form
cheetah -v
```

**Output:**
```
cheetah version 0.0.0 (commit: 35aaa2ab19ad82447bb5cc4a7060c71a6602c1f1)
```

### Using the version command

The `version` command supports multiple output formats.

**Text format (default):**
```bash
cheetah version
# or explicitly
cheetah version --format text
cheetah version --format txt
cheetah version -f text
```

**Output:**
```
cheetah version 0.0.0 (commit: 35aaa2ab19ad82447bb5cc4a7060c71a6602c1f1)
```

**JSON format:**
```bash
cheetah version --format json
# or short form
cheetah version -f json
```

**Output:**
```json
{
  "version": "0.0.0",
  "commit": "35aaa2ab19ad82447bb5cc4a7060c71a6602c1f1"
}
```

**Supported formats:**
- `text` or `txt` - Human-readable format
- `json` - JSON format for parsing

---

## Help

Get help on commands and flags:

```bash
# General help
cheetah --help

# Help for upload command
cheetah upload --help
```


---

## Advanced Usage

### Running in Background
```bash
# Using nohup
nohup cheetah upload --config config.yaml > cheetah.log 2>&1 &

# Using systemd (see docs/DEPLOYMENT.md)
systemctl start cheetah
```

### Running with Docker
```bash
docker run -v /path/to/config.yaml:/config.yaml \
           -v /data:/data \
           cheetah:latest upload --config /config.yaml
```

### Running with Process Manager
```bash
# PM2
pm2 start cheetah -- upload --config config.yaml

# Supervisor (see supervisor.conf example)
supervisorctl start cheetah
```

---

## Troubleshooting

### Config file not found
```bash
Error: failed to initialize config: open config.yaml: no such file or directory
```
**Solution**: Provide absolute path or ensure file exists
```bash
cheetah upload --config /absolute/path/to/config.yaml
```

### Invalid config-check-interval
```bash
Error: invalid config-check-interval 'invalid': time: invalid duration "invalid"
```
**Solution**: Use valid duration format
```bash
cheetah upload --config config.yaml --config-check-interval 30s
```

### Permission denied
```bash
Error: failed to scan directory: permission denied
```
**Solution**: Run with appropriate permissions or fix directory permissions
```bash
sudo cheetah upload --config config.yaml
# OR
chmod +r /data/directory
```

---

## Best Practices

### Production Deployments
✅ Use absolute paths for config files  
✅ Set `--config-check-interval` to 1m or higher  
✅ Keep `--poll=true` for continuous monitoring  
✅ Run as a system service (systemd, supervisor)  
✅ Configure log rotation  
✅ Monitor process health  

### Development
✅ Use relative paths for portability  
✅ Set `--config-check-interval` to 10s for fast feedback  
✅ Use `--poll=false` for testing single runs  
✅ Enable debug logging  

### Testing
✅ Use `--poll=false` for one-time execution  
✅ Use separate config files for test environments  
✅ Set short intervals for faster validation  

---

## Examples by Use Case

### Continuous Production Monitoring
```bash
cheetah upload \
  --config /etc/cheetah/production.yaml \
  --config-check-interval 1m
```

### One-Time Batch Job
```bash
cheetah upload \
  --config batch-process.yaml \
  --poll=false
```

### Development with Hot Reload
```bash
cheetah upload \
  --config dev-config.yaml \
  --config-check-interval 5s
```

### High-Performance Production
```bash
cheetah upload \
  --config high-volume.yaml \
  --config-check-interval 5m
```

---

## Related Documentation
- [CONFIGURATION.md](./CONFIGURATION.md) - Config file format
- [GETTING_STARTED.md](./GETTING_STARTED.md) - Quick start guide with hot reload examples
- [ARCHITECTURE.md](./ARCHITECTURE.md) - System architecture

