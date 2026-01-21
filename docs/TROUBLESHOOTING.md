# Troubleshooting Guide

## Common Issues and Solutions

### Configuration Issues

#### Config File Not Found
**Error:**
```
Error: failed to initialize config: open config.yaml: no such file or directory
```

**Solutions:**
1. Use absolute path:
   ```bash
   cheetah upload --config /absolute/path/to/config.yaml
   ```
2. Verify file exists:
   ```bash
   ls -la config.yaml
   ```
3. Check current directory:
   ```bash
   pwd
   ```

#### Invalid YAML Syntax
**Error:**
```
Error: yaml: line 10: mapping values are not allowed in this context
```

**Solutions:**
1. Validate YAML syntax:
   ```bash
   yamllint config.yaml
   ```
2. Check indentation (use spaces, not tabs)
3. Verify quotes around special characters
4. Use online YAML validator

#### Invalid Duration Format
**Error:**
```
Error: invalid config-check-interval 'invalid': time: invalid duration "invalid"
```

**Solutions:**
Use valid duration formats:
- ✅ `10s`, `30s`, `1m`, `5m`, `1h`
- ❌ `10`, `30 seconds`, `invalid`

```bash
cheetah upload --config config.yaml --config-check-interval 30s
```

---

### Scanner Issues

#### Directory Not Found
**Error:**
```
Error: failed to create scanner: stat /nonexistent/path: no such file or directory
```

**Solutions:**
1. Verify directory exists:
   ```bash
   ls -la /path/to/directory
   ```
2. Create directory if needed:
   ```bash
   mkdir -p /path/to/directory
   ```
3. Check path in config:
   ```yaml
   scanner:
     directory: /correct/path/to/directory
   ```

#### Permission Denied
**Error:**
```
Error: failed to scan directory: permission denied
```

**Solutions:**
1. Check directory permissions:
   ```bash
   ls -ld /path/to/directory
   ```
2. Fix permissions:
   ```bash
   chmod +rx /path/to/directory
   ```
3. Run with appropriate user:
   ```bash
   sudo cheetah upload --config config.yaml
   ```
4. Add user to appropriate group:
   ```bash
   sudo usermod -a -G datagroup cheetah
   ```

#### No Files Found
**Symptom:** Scanner runs but no files are processed

**Solutions:**
1. Verify pattern matches files:
   ```bash
   # Check if .log files exist
   ls -la /path/to/directory/*.log
   ```
2. Check pattern syntax in config:
   ```yaml
   scanner:
     pattern: ".log"  # Use file extension, not glob pattern!
   ```
   **Note**: The scanner requires file extensions like `.log`, `.csv`, `.rcd_sig`, NOT glob patterns like `*.log`
3. Enable debug logging:
   ```yaml
   # In config
   logging:
     level: debug
   ```
4. Verify files aren't being filtered by matchers

#### Files Scanned Too Frequently
**Symptom:** Same files processed multiple times

**Solutions:**
1. Increase scan interval:
   ```yaml
   scanner:
     interval: 1m  # Instead of 10s
   ```
2. Increase flush_delay:
   ```yaml
   processor:
     flush_delay: 10s  # Wait longer for file completion
   ```
3. Check file matcher configuration
4. Verify files are being moved/deleted after processing

---

### Storage Issues

#### S3 Upload Failures

**Error:**
```
Error: failed to upload to S3: NoCredentialsError: Unable to locate credentials
```

**Solutions:**
1. Set S3 credentials:
   ```bash
   export S3_ACCESS_KEY=your_key
   export S3_SECRET_KEY=your_secret
   export S3_ENDPOINT=s3.amazonaws.com  # Optional
   ```
2. Or configure in config file:
   ```yaml
   storage:
     s3:
       accessKey: S3_ACCESS_KEY  # Use env variable
       secretKey: S3_SECRET_KEY  # Use env variable
   ```
3. Verify credentials are correct and have permissions

**Error:**
```
Error: AccessDenied: Access Denied
```

**Solutions:**
1. Check bucket permissions
2. Verify IAM role/user has PutObject permission
3. Check bucket policy
4. Verify correct region specified

**Error:**
```
Error: NoSuchBucket: The specified bucket does not exist
```

**Solutions:**
1. Verify bucket name in config
2. Check bucket exists in AWS Console
3. Ensure correct region
4. Create bucket if needed

#### GCS Upload Failures

**Error:**
```
Error: failed to authenticate with GCS: could not find default credentials
```

**Solutions:**
1. Set credentials file:
   ```bash
   export GOOGLE_APPLICATION_CREDENTIALS=/path/to/service-account.json
   ```
2. Verify service account has permissions:
   - Storage Object Creator
   - Storage Object Viewer
3. Check credentials file is valid JSON

**Error:**
```
Error: storage: bucket doesn't exist
```

**Solutions:**
1. Create bucket in GCS Console
2. Verify bucket name
3. Check project ID
4. Ensure service account has access

#### Local Directory Issues

**Error:**
```
Error: failed to create directory: permission denied
```

**Solutions:**
1. Check parent directory permissions:
   ```bash
   ls -ld /backup
   ```
2. Create directory manually:
   ```bash
   mkdir -p /backup/data
   chmod 755 /backup/data
   ```
3. Update config with correct mode:
   ```yaml
   storage:
     local_dir:
       path: /backup/data
       mode: 0755
   ```

---

### Performance Issues

#### High CPU Usage
**Symptoms:** CPU at 100%, system slow

**Solutions:**
1. Reduce max_processors:
   ```yaml
   processor:
     max_processors: 2  # Down from 16
   ```
2. Increase scan interval:
   ```yaml
   scanner:
     interval: 1m  # Up from 10s
   ```
3. Reduce batch_size:
   ```yaml
   scanner:
     batch_size: 50  # Down from 500
   ```
4. Check for infinite loops in logs

#### High Memory Usage
**Symptoms:** Memory grows continuously, OOM errors

**Solutions:**
1. Reduce batch_size:
   ```yaml
   scanner:
     batch_size: 50  # Process fewer files at once
   ```
2. Reduce max_processors:
   ```yaml
   processor:
     max_processors: 2
   ```
3. Increase flush_delay (prevents premature processing):
   ```yaml
   processor:
     flush_delay: 10s
   ```
4. Check for memory leaks (report to developers)

#### Slow Upload Speed
**Symptoms:** Uploads take much longer than expected

**Solutions:**
1. Increase max_processors:
   ```yaml
   processor:
     max_processors: 8
   ```
2. Check network bandwidth
3. Use region closer to data source
4. Enable parallel uploads (if supported by storage)
5. Check for rate limiting

---

### Pipeline Issues

#### Pipeline Not Starting
**Symptom:** No log messages, nothing happens

**Solutions:**
1. Check pipeline is enabled:
   ```yaml
   pipelines:
     - name: my-pipeline
       enabled: true  # Must be true!
   ```
2. Check for configuration errors in logs
3. Verify scanner directory exists
4. Check storage credentials are valid

#### Pipeline Stops Unexpectedly
**Symptoms:** Pipeline runs briefly then stops

**Solutions:**
1. Check logs for errors:
   ```bash
   tail -f /var/log/cheetah.log
   ```
2. Disable stop_on_error:
   ```yaml
   pipelines:
     - stop_on_error: false
   ```
3. Check storage connectivity
4. Verify sufficient disk space
5. Check file permissions

#### Config Hot Reload Not Working
**Symptoms:** Config changes don't take effect

**Solutions:**
1. Check config file is saved:
   ```bash
   stat config.yaml
   ```
2. Verify config-check-interval:
   ```bash
   cheetah upload --config config.yaml --config-check-interval 10s
   ```
3. Check logs for "Configuration change detected" message
4. Verify YAML syntax is valid
5. Restart if needed (as last resort)

---

### Network Issues

#### Connection Timeouts
**Error:**
```
Error: connection timeout after 30s
```

**Solutions:**
1. Check network connectivity:
   ```bash
   ping storage-endpoint.com
   ```
2. Verify firewall rules allow outbound connections
3. Check proxy settings if behind corporate firewall
4. Increase retry attempts:
   ```yaml
   processor:
     retry:
       max_attempts: 5
       max_delay: 60s
   ```

#### SSL/TLS Errors
**Error:**
```
Error: x509: certificate signed by unknown authority
```

**Solutions:**
1. Update CA certificates:
   ```bash
   sudo update-ca-certificates
   ```
2. Check system clock is correct
3. Verify custom endpoint SSL certificate
4. Use force_path_style for S3-compatible storage

---

### Debugging Techniques

#### Enable Debug Logging
Add to config:
```yaml
logging:
  level: debug
  console: true
  file: true
  path: /var/log/cheetah-debug.log
```

#### Check Process Status
```bash
# Is it running?
ps aux | grep cheetah

# Check resource usage
top -p $(pgrep cheetah)

# Check open files
lsof -p $(pgrep cheetah)
```

#### Validate Configuration
```bash
# Syntax check
yamllint config.yaml

# Dry run (doesn't exist yet, but useful pattern)
cheetah validate --config config.yaml
```

#### Monitor File System
```bash
# Watch directory for changes
watch -n 1 ls -la /data/directory

# Monitor disk space
df -h /data

# Check inode usage
df -i /data
```

#### Test Storage Connectivity
```bash
# Test S3
aws s3 ls s3://my-bucket

# Test GCS
gsutil ls gs://my-bucket

# Test local directory
touch /backup/test.txt && rm /backup/test.txt
```

---

## Getting More Help

### Check Logs
```bash
# View recent logs
tail -f /var/log/cheetah.log

# Search for errors
grep ERROR /var/log/cheetah.log

# Search for specific pipeline
grep "pipeline=my-pipeline" /var/log/cheetah.log
```

### Report Issues
When reporting issues, include:
1. Cheetah version (`cheetah version`)
2. Operating system and version
3. Full error message
4. Relevant config (sanitize credentials!)
5. Steps to reproduce
6. Log excerpts

### Community Resources
- 📖 Documentation: [GitHub Wiki](https://github.com/hashgraph/solo-cheetah/wiki)
- 🐛 Bug Reports: [GitHub Issues](https://github.com/hashgraph/solo-cheetah/issues)
- 💬 Questions: [GitHub Discussions](https://github.com/hashgraph/solo-cheetah/discussions)

---

## Quick Diagnostic Checklist

When something isn't working:

- [ ] Config file exists and is readable
- [ ] YAML syntax is valid
- [ ] Pipeline is enabled
- [ ] Scanner directory exists and is readable
- [ ] Storage credentials are set
- [ ] Storage bucket/destination exists
- [ ] Network connectivity is working
- [ ] Sufficient disk space
- [ ] Correct file permissions
- [ ] Logs show meaningful errors
- [ ] Pattern matches expected files

---

## Related Documentation
- [CONFIGURATION.md](./CONFIGURATION.md) - Configuration reference
- [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md) - CLI flags
- [CONFIG_CHECK_INTERVAL.md](./CONFIG_CHECK_INTERVAL.md) - Hot reload settings
- [GETTING_STARTED.md](./GETTING_STARTED.md) - Quick start guide

