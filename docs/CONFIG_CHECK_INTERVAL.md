# Config Check Interval Feature

## Overview
The `--config-check-interval` flag allows users to configure how frequently the application checks for configuration file changes and automatically reloads them without restarting.

## Usage

### Basic Usage (Default 30 seconds)
```bash
cheetah upload --config config.yaml
```

### Custom Intervals
```bash
# Check every minute
cheetah upload --config config.yaml --config-check-interval 1m

# Check every 5 minutes
cheetah upload --config config.yaml --config-check-interval 5m

# Check every 10 seconds (useful for testing)
cheetah upload --config config.yaml --config-check-interval 10s

# Check every hour
cheetah upload --config config.yaml --config-check-interval 1h
```

## Supported Duration Formats
The flag accepts any valid Go duration string:
- `s` - seconds (e.g., `30s`, `45s`)
- `m` - minutes (e.g., `1m`, `5m`, `30m`)
- `h` - hours (e.g., `1h`, `2h`, `24h`)
- Combined: `1h30m`, `2m30s`

## How It Works

1. **Monitoring**: The application checks the config file at the specified interval
2. **Detection**: Changes are detected via:
   - File modification time
   - File content hash (SHA256)
3. **Reload Process**:
   - Logs: "Configuration change detected, applying changes..."
   - Stops all running pipelines gracefully
   - Logs: "All pipelines stopped because of configuration change"
   - Reloads the configuration file
   - Starts pipelines with new configuration
   - Logs: "Pipelines restarted with new configuration"
4. **No Downtime**: The application continues running throughout the reload

## Default Value
**30 seconds** - A good balance between responsiveness and system load

## Recommendations

### Production Environments
- **30s to 1m**: Good for most production workloads
- **5m to 10m**: For stable configurations that rarely change
- **Do not use < 10s**: May cause excessive file system checks

### Development/Testing
- **10s to 30s**: Fast feedback for configuration changes
- **1s to 5s**: Only for rapid testing cycles

### High-Volume Systems
- **1m to 5m**: Reduce file system overhead
- Consider using longer intervals if config changes are infrequent

## Error Handling

### Invalid Duration
```bash
cheetah upload --config config.yaml --config-check-interval invalid
# Error: invalid config-check-interval 'invalid': time: invalid duration "invalid"
```

### Zero or Negative Duration
```bash
cheetah upload --config config.yaml --config-check-interval 0s
# Error: invalid config-check-interval '0s': interval must be positive
```

## Examples

### Minimal Monitoring (Every 10 minutes)
```bash
cheetah upload --config config.yaml --config-check-interval 10m
```
**Use case**: Production systems with very stable configurations

### Standard Monitoring (Default)
```bash
cheetah upload --config config.yaml
# Checks every 30 seconds
```
**Use case**: Most production environments

### Aggressive Monitoring (Every 10 seconds)
```bash
cheetah upload --config config.yaml --config-check-interval 10s
```
**Use case**: Development environments, testing, or critical systems requiring fast updates

## Performance Impact

| Interval | File System Checks/Hour | Impact |
|----------|------------------------|---------|
| 10s      | 360                   | High    |
| 30s      | 120                   | Medium  |
| 1m       | 60                    | Low     |
| 5m       | 12                    | Very Low|

## Troubleshooting

### Config not reloading?
1. Check file permissions (must be readable)
2. Verify the file path is correct
3. Ensure changes are actually being saved
4. Check logs for "Configuration change detected" message

### Too many log messages?
- Increase the interval (e.g., from 30s to 1m or 5m)
- Adjust log level in configuration

### Missed config changes?
- Decrease the interval (e.g., from 1m to 30s)
- Ensure file system notifications are working

## Related Documentation
- [CONFIGURATION.md](./CONFIGURATION.md) - Complete configuration reference
- [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md) - All CLI flags and options
- [GETTING_STARTED.md](./GETTING_STARTED.md) - Quick start guide
- [TROUBLESHOOTING.md](./TROUBLESHOOTING.md) - Common issues and solutions

