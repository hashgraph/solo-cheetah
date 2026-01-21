# Solo-Cheetah

`solo-cheetah` is a Go-based project for efficient file scanning, processing, and storage management.  
It supports local and remote storage backends and provides a modular architecture for handling various file operations.

## 📚 Documentation

**Complete documentation is available in the [docs/](./docs/) directory.**

### Quick Links
- 🚀 **[Getting Started Guide](./docs/GETTING_STARTED.md)** - Start here for quick setup
- ⚙️ **[Configuration Reference](./docs/CONFIGURATION.md)** - Complete config options
- 🔧 **[Command Line Options](./docs/COMMAND_LINE_OPTIONS.md)** - All CLI flags
- 🔄 **[Hot Reload Configuration](./docs/CONFIG_CHECK_INTERVAL.md)** - Dynamic config updates
- 🔍 **[Troubleshooting Guide](./docs/TROUBLESHOOTING.md)** - Common issues and solutions

**For the full documentation index, see [docs/README.md](./docs/README.md)**

## Quick Start

```bash
# 1. Download and install
wget https://github.com/hashgraph/solo-cheetah/releases/latest/download/cheetah-linux-amd64
chmod +x cheetah-linux-amd64
sudo mv cheetah-linux-amd64 /usr/local/bin/cheetah

# 2. (Optional) Start MinIO for local S3 testing
docker run --rm -d -p 9000:9000 -p 9001:9001 --name minio \
  -e "MINIO_ROOT_USER=solo-cheetah" \
  -e "MINIO_ROOT_PASSWORD=changeme" \
  minio/minio server /data --console-address ":9001"

# 3. Create a simple config (config.yaml)
cat > config.yaml <<EOF
log:
  fileLogging: true
  level: info
  directory: ./logs
  fileName: cheetah.log
  maxSize: 100
  maxBackups: 10
  maxAge: 30
profiling:
  enabled: false
  interval: 5s
  directory: ./stats
  serverHost: 127.0.0.1
  serverPort: 6060
  enablePprofServer: false
  pprofPort: 6061
pipelines:
  - name: upload-logs
    enabled: true
    stopOnError: false
    scanner:
      directory: /var/log/myapp
      pattern: ".log"
      interval: 30s
      batchSize: 100
    processor:
      maxProcessors: 4
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".log"]
      retry:
        limit: 3
      storage:
        s3:
          enabled: true
          bucket: my-logs-bucket
          region: us-east-1
          prefix: logs/
          endpoint: localhost:9000  # For MinIO
          accessKey: S3_ACCESS_KEY
          secretKey: S3_SECRET_KEY
          useSsl: false
EOF

# 4. Set S3 credentials (MinIO credentials for local testing)
export S3_ACCESS_KEY=solo-cheetah
export S3_SECRET_KEY=changeme

# 5. Run!
cheetah upload --config config.yaml
```

**Note:** The `pattern` field accepts file extensions (e.g., `.log`, `.txt`, `.rcd_sig`), not glob patterns like `*.log`.

For detailed instructions, see the [Getting Started Guide](./docs/GETTING_STARTED.md).

## Features

- **Marker-Based Processing** - Monitors for marker files that trigger processing of related files
- **Dynamic Configuration** - Hot reload without restarts (`--config-check-interval`)
- **Multiple Storage Backends** - S3, GCS, and local directory support (parallel uploads)
- **High Performance** - Parallel processing with N configurable workers
- **Flexible File Matching** - Basic extension matching and sequential numbered file support
  - Basic matcher: Finds files by extension (e.g., `data.rcd.gz`, `data.rcd_sig`)
  - Sequential matcher: Finds numbered files (e.g., `sidecar/data_01.gz`, `sidecar/data_02.gz`, ...)
- **Production Ready** - Graceful shutdown, retry logic, comprehensive logging
- **Extensible Architecture** - Pluggable storage backends and file matchers

**Architecture**: Scanner → Processor → Storage
- Scanner finds marker files in batches
- Processor uses file matchers to find related files for each marker
- Storage uploads to multiple backends in parallel

## Using Docker Image

Below is an example to run cheetah using the published Docker image.

1. **Setup MinIO (in a separate terminal):**
   ```bash
   docker run --rm -p 9000:9000 -p 9001:9001 --name minio \
     -e "MINIO_ROOT_USER=solo-cheetah" \
     -e "MINIO_ROOT_PASSWORD=changeme" \
     minio/minio server /data --console-address ":9001"
   ```
This starts MinIO on `localhost:9000` and the console on `localhost:9001`.

2. **Create directories to mount:**
   ```bash
   mkdir -p /tmp/solo-cheetah/data
   mkdir -p /tmp/solo-cheetah/logs
   mkdir -p /tmp/solo-cheetah/stats
   ```

3. **Get a copy of `test/config/.cheetah/cheetah-container.yaml` from the repository.**  
   Modify as needed for your environment.

4. **Start the application:**
   ```bash
   export CHEETAH_VERSION=0.1.0-20250520 # Set the desired version
   docker run -it \
       -e S3_ENDPOINT=host.docker.internal:9000 \
       -e S3_ACCESS_KEY=solo-cheetah \
       -e S3_SECRET_KEY=changeme \
       -v $(PWD)/test/config:/app/config \
       -v /tmp/solo-cheetah/data:/app/data \
       -v /tmp/solo-cheetah/logs:/app/logs \
       -v /tmp/solo-cheetah/stats:/app/stats \
       ghcr.io/hashgraph/solo-cheetah/cheetah:"${CHEETAH_VERSION}" upload --config cheetah-container.yaml
   ```

5. **Generate test file pairs (.rcd and .rcd_sig) in `/tmp/solo-cheetah/data/hgcapp/recordStreams`:**
   ```bash
   mkdir -p /tmp/solo-cheetah/data/hgcapp/recordStreams
   echo "test" > /tmp/solo-cheetah/data/hgcapp/recordStreams/test.rcd
   echo "test" > /tmp/solo-cheetah/data/hgcapp/recordStreams/test.rcd_sig
   ```

---

# Development

**For developers:** See the comprehensive [Development Guide](./docs/DEVELOPMENT.md) for:
- Building from source
- Running locally
- Testing and linting
- Profiling and debugging
- Docker development
- Contributing guidelines

---

## Configuration

Solo Cheetah uses YAML configuration files to define pipelines, storage backends, and processing behavior.

**📖 Complete configuration guide:** [docs/CONFIGURATION.md](./docs/CONFIGURATION.md)

### Configuration File Location

Specify your configuration with the `--config` flag:

```bash
cheetah upload --config /path/to/config.yaml
```

### Example Configurations

The repository includes working examples in `test/config/.cheetah/`:
- **`cheetah-local.yaml`** - Local development with MinIO
- **`cheetah-container.yaml`** - Docker container deployment

See [docs/CONFIGURATION.md](./docs/CONFIGURATION.md) for complete documentation of all configuration options including:
- Pipeline configuration
- Scanner settings (directory, pattern, interval)
- Processor options (workers, matchers, retry)
- Storage backends (S3, GCS, Local Directory)
- Logging and profiling

---

## Resources

### Documentation
- 📚 **[Complete Documentation](./docs/README.md)** - Full documentation index
- 🚀 **[Getting Started](./docs/GETTING_STARTED.md)** - Quick start guide
- ⚙️ **[Configuration Guide](./docs/CONFIGURATION.md)** - All configuration options
- 🏗️ **[Architecture Guide](./docs/ARCHITECTURE.md)** - Detailed system architecture
- 🔧 **[CLI Reference](./docs/COMMAND_LINE_OPTIONS.md)** - Command-line flags
- 🔄 **[Hot Reload Guide](./docs/CONFIG_CHECK_INTERVAL.md)** - Dynamic configuration
- 🔍 **[Troubleshooting](./docs/TROUBLESHOOTING.md)** - Common issues
- 🏗️ **[Development Guide](./docs/DEVELOPMENT.md)** - Developer documentation

### Community & Support
- 🐛 **[Report Issues](https://github.com/hashgraph/solo-cheetah/issues)** - Bug reports and feature requests
- 💬 **[Discussions](https://github.com/hashgraph/solo-cheetah/discussions)** - Questions and community help
- 📖 **[Wiki](https://github.com/hashgraph/solo-cheetah/wiki)** - Additional guides and tips

### Development
- 🏗️ **[Contributing Guide](./CONTRIBUTING.md)** - How to contribute
- 📋 **[Releases](https://github.com/hashgraph/solo-cheetah/releases)** - Download binaries

---

## License

This project is licensed under the Apache License 2.0. See the [LICENSE](./LICENSE) file for details.
