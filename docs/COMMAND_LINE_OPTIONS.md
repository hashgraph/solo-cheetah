# Command Line Options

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
Sets how often to check for configuration file changes.

```bash
cheetah upload --config config.yaml --config-check-interval 1m
```

**Default**: `30s`  
**Format**: Duration string (`10s`, `30s`, `1m`, `5m`, `1h`)  
**Examples**:
- `10s` - Check every 10 seconds (testing)
- `30s` - Default, good balance
- `1m` - Check every minute (production)
- `5m` - Check every 5 minutes (stable configs)

**See**: [CONFIG_CHECK_INTERVAL.md](./CONFIG_CHECK_INTERVAL.md) for detailed guide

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

Environment variables can be used instead of or in addition to flags:

### Configuration
```bash
export CONFIG_PATH=/etc/cheetah/config.yaml
cheetah upload  # Uses CONFIG_PATH
```

### S3 Credentials
```bash
export S3_ACCESS_KEY=your_key_id
export S3_SECRET_KEY=your_secret_key
export S3_ENDPOINT=s3.amazonaws.com  # Optional, for custom endpoints
```

### Google Cloud Credentials
```bash
export GOOGLE_APPLICATION_CREDENTIALS=/path/to/service-account.json
```

### Logging
```bash
export LOG_LEVEL=debug
export LOG_FORMAT=json
```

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

## Help and Version

### Get help
```bash
cheetah --help
cheetah upload --help
```

### Check version
```bash
cheetah version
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
- [CONFIG_CHECK_INTERVAL.md](./CONFIG_CHECK_INTERVAL.md) - Hot reload details
- [GETTING_STARTED.md](./GETTING_STARTED.md) - Quick start guide
- [TROUBLESHOOTING.md](./TROUBLESHOOTING.md) - Common issues

