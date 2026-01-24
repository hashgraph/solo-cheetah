# Solo-Cheetah

`solo-cheetah` is a Go-based tool for efficient file scanning, processing, and storage management.  
It supports local and remote storage backends and provides a modular architecture for handling various file operations.

## Features

- **Marker-Based Processing** - Monitors for marker files that trigger processing of related files
- **Dynamic Configuration** - Hot reload without restarts (`--config-check-interval`)
- **Multiple Storage Backends** - S3, GCS, and local directory support (parallel uploads)
- **High Performance** - Parallel processing with N configurable workers
- **Flexible File Matching** - Basic extension matching and sequential numbered file support
    - Basic matcher: Finds files by extension (e.g., `data.rcd.gz`, `data.rcd_sig`)
    - Sequential matcher: Finds numbered files (e.g., `sidecar/data_01.gz`, `sidecar/data_02.gz`, ...)
- **Graceful** - Graceful shutdown, retry logic, comprehensive logging
- **Extensible Architecture** - Pluggable storage backends and file matchers

**Architecture**: Scanner → Processor → Storage
- Scanner finds marker files in batches
- Processor uses file matchers to find related files for each marker
- Storage uploads to multiple backends in parallel

## Quick Start

Get Cheetah running in 5 minutes with this step-by-step guide.

### Prerequisites

- Linux or macOS system
- Docker (for MinIO storage backend)
- Terminal access

---

### Step 1: Install Cheetah

**For Linux:**
```bash
wget https://github.com/hashgraph/solo-cheetah/releases/latest/download/cheetah-linux-amd64
chmod +x cheetah-linux-amd64
sudo mv cheetah-linux-amd64 /usr/local/bin/cheetah
```

**For macOS:**
```bash
wget https://github.com/hashgraph/solo-cheetah/releases/latest/download/cheetah-darwin-arm64
chmod +x cheetah-darwin-arm64
sudo mv cheetah-darwin-arm64 /usr/local/bin/cheetah
```

**Verify installation:**
```bash
cheetah --version
# Should show: Cheetah version X.X.X
```

---

### Step 2: Start MinIO (Local S3 Storage)

Start MinIO for local testing (runs in background):

```bash
docker run --rm -d -p 9000:9000 -p 9001:9001 --name minio \
  -e "MINIO_ROOT_USER=solo-cheetah" \
  -e "MINIO_ROOT_PASSWORD=changeme" \
  minio/minio server /data --console-address ":9001"
```

**Verify MinIO is running:**
```bash
docker ps | grep minio
# Should show running minio container

# Open MinIO Console: http://localhost:9001
# Login: solo-cheetah / changeme
```

---

### Step 3: Create Test Directories

Create directories for testing:

```bash
mkdir -p ~/cheetah-test/input
mkdir -p ~/cheetah-test/logs
```

---

### Step 4: Create Configuration File

Create a minimal configuration file:

```bash
cat > ~/cheetah-test/config.yaml <<'EOF'
log:
  level: info
  fileLogging: true
  directory: ./logs
  fileName: cheetah.log
  maxSize: 100
  maxBackups: 10
  maxAge: 30

pipelines:
  - name: upload-logs
    enabled: true
    stopOnError: false
    scanner:
      directory: ~/cheetah-test/input
      pattern: ".log"
      interval: 5s
      batchSize: 100
    processor:
      maxProcessors: 2
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".log"]
      retry:
        limit: 3
      storage:
        s3:
          enabled: true
          bucket: test-bucket
          region: us-east-1
          prefix: logs/
          endpoint: localhost:9000
          accessKey: S3_ACCESS_KEY
          secretKey: S3_SECRET_KEY
          useSsl: false
EOF
```

**Note:** The `pattern` field accepts file extensions (e.g., `.log`, `.txt`, `.rcd_sig`), not glob patterns like `*.log`.

---

### Step 5: Set S3 Credentials

Export MinIO credentials as environment variables:

```bash
export S3_ACCESS_KEY=solo-cheetah
export S3_SECRET_KEY=changeme
```

---

### Step 6: Run Cheetah

Start Cheetah (runs in foreground):

```bash
cd ~/cheetah-test
cheetah upload --config config.yaml
```

**What to expect:**
```
Pipeline started pipeline=upload-logs
Scanning for files...
```

Leave this terminal running.

---

### Step 7: Test with Sample Files

Open a **new terminal** and create test files:

```bash
# Create a test log file
echo "Log entry 1" > ~/cheetah-test/input/test.log

# Wait a few seconds, then check if it was uploaded
```

**Verify upload in original terminal:**
```
Scanner found marker file path=~/cheetah-test/input/test.log
Processing complete
```

**Verify in MinIO Console:**
1. Open http://localhost:9001
2. Login with `solo-cheetah` / `changeme`
3. Look for bucket `test-bucket`
4. Check `logs/` folder for your file

---

### What Just Happened?

1. ✅ **Cheetah scanned** `~/cheetah-test/input` for `.log` files
2. ✅ **Found** `test.log` 
3. ✅ **Uploaded** to MinIO S3 bucket `test-bucket/logs/`
4. ✅ **Logged** activity to `~/cheetah-test/logs/cheetah.log`

---

### Cleanup

When done testing:

```bash
# Stop Cheetah (Ctrl+C in the terminal running cheetah)

# Stop and remove MinIO
docker stop minio

# Remove test files
rm -rf ~/cheetah-test
```

---

### Next Steps

- 📖 **Full guide:** [Getting Started Guide](./docs/GETTING_STARTED.md)
- ⚙️ **More config options:** [Configuration Reference](./docs/CONFIGURATION.md)
- 🐳 **Docker deployment:** See "Using Docker Image" section below
- 🔍 **Issues?** Check [Troubleshooting Guide](./docs/TROUBLESHOOTING.md)

## Using Docker Image

This section shows how to run Cheetah using the published Docker image with MinIO for local S3 testing.

### Prerequisites

- Docker installed and running
- At least 2 terminal windows

### Step-by-Step Setup

#### Step 1: Create Docker Network

Create a shared network for MinIO and Cheetah to communicate:

```bash
docker network create cheetah
```

**Note:** If the network already exists, you'll see an error - you can safely ignore it.

---

#### Step 2: Start MinIO (Terminal 1)

Start MinIO on the `cheetah` network:

```bash
docker run --rm \
  --network=cheetah \
  --name minio \
  -p 9000:9000 \
  -p 9001:9001 \
  -e "MINIO_ROOT_USER=solo-cheetah" \
  -e "MINIO_ROOT_PASSWORD=changeme" \
  minio/minio server /data --console-address ":9001"
```

**What this does:**
- Starts MinIO container on the `cheetah` network
- API available at `localhost:9000`
- Web console at `http://localhost:9001`
- Credentials: `solo-cheetah` / `changeme`

**Leave this terminal running.** MinIO must stay running for Cheetah to work.

---

#### Step 3: Prepare Directories and Files (Terminal 2)

Create the required directories:

```bash
mkdir -p /tmp/solo-cheetah/data/recordStreams
mkdir -p /tmp/solo-cheetah/logs
mkdir -p /tmp/solo-cheetah/stats
```

Create test files for Cheetah to process:

```bash
# Generate a pair of test files (.rcd and .rcd_sig)
echo "test data" > /tmp/solo-cheetah/data/recordStreams/test.rcd
echo "test signature" > /tmp/solo-cheetah/data/recordStreams/test.rcd_sig
```

**Note:** The `.rcd_sig` file is the marker file that triggers processing.

---

#### Step 4: Get Configuration File

**Option A - From repository:**
```bash
# Download from GitHub
curl -o cheetah-container.yaml https://raw.githubusercontent.com/hashgraph/solo-cheetah/main/test/config/.cheetah/cheetah-container.yaml
```

**Option B - Create a basic config:**
```bash
cat > cheetah-container.yaml <<'EOF'
log:
  level: info
  fileLogging: true
  directory: /app/logs
  fileName: cheetah.log
  maxSize: 100
  maxBackups: 10
  maxAge: 30

pipelines:
  - name: record-stream-uploader
    enabled: true
    stopOnError: false
    scanner:
      directory: /app/data/recordStreams
      pattern: ".rcd_sig"
      interval: 5s
      batchSize: 100
    processor:
      maxProcessors: 2
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".rcd", ".rcd_sig"]
      retry:
        limit: 3
      storage:
        s3:
          enabled: true
          bucket: cheetah
          region: us-east-1
          prefix: data/
          endpoint: S3_ENDPOINT
          accessKey: S3_ACCESS_KEY
          secretKey: S3_SECRET_KEY
          useSsl: false
EOF
```

---

#### Step 5: Run Cheetah Container

Start Cheetah container on the same network:

```bash
export CHEETAH_VERSION=0.1.0-20260124  # Use latest version

docker run -it --rm \
  --network=cheetah \
  -e S3_ENDPOINT=minio:9000 \
  -e S3_ACCESS_KEY=solo-cheetah \
  -e S3_SECRET_KEY=changeme \
  -v $(pwd)/cheetah-container.yaml:/app/config/cheetah.yaml \
  -v /tmp/solo-cheetah/data:/app/data \
  -v /tmp/solo-cheetah/logs:/app/logs \
  -v /tmp/solo-cheetah/stats:/app/stats \
  ghcr.io/hashgraph/solo-cheetah/cheetah:${CHEETAH_VERSION} \
  upload --config /app/config/cheetah.yaml
```

**Key differences from previous instructions:**
- ✅ Uses `--network=cheetah` to share network with MinIO
- ✅ Uses `minio:9000` as endpoint (container name on shared network)
- ✅ Paths match the config file (`/app/data/recordStreams`)

---

### Verify It's Working

#### 1. Check Cheetah Logs

In the terminal running Cheetah, you should see:

```log
Scanner found marker file path=/app/data/recordStreams/test.rcd_sig
Processor processing marker file candidates="[/app/data/recordStreams/test.rcd ...]"
```

#### 2. Check MinIO Console

1. Open http://localhost:9001 in your browser
2. Login with `solo-cheetah` / `changeme`
3. Navigate to **Buckets** → **cheetah** (will be auto-created)
4. You should see your uploaded files in `data/` prefix

#### 3. Check Logs Directory

```bash
ls -la /tmp/solo-cheetah/logs/
# Should show cheetah.log file
```

---

### Adding More Test Files

To continuously test with more files:

```bash
# Generate multiple test files
for i in {1..10}; do
  uuid=$(uuidgen)
  echo "data $i" > /tmp/solo-cheetah/data/recordStreams/${uuid}.rcd
  echo "sig $i" > /tmp/solo-cheetah/data/recordStreams/${uuid}.rcd_sig
  sleep 1
done
```

Watch the Cheetah logs to see files being processed in real-time.

---

### Stopping and Cleanup

**Stop Cheetah:** Press `Ctrl+C` in the Cheetah terminal (Terminal 2)

**Stop MinIO:** Press `Ctrl+C` in the MinIO terminal (Terminal 1)

**Clean up test data:**
```bash
rm -rf /tmp/solo-cheetah/data/*
rm -rf /tmp/solo-cheetah/logs/*
rm -rf /tmp/solo-cheetah/stats/*
```

**Remove Docker network (optional):**
```bash
docker network rm cheetah
```

---

### Troubleshooting

**Issue: "Cannot connect to MinIO"**
- ✅ Ensure both containers are on the same network: `docker network inspect cheetah`
- ✅ Use `minio:9000` as endpoint (not `localhost` or `host.docker.internal`)

**Issue: "No files being processed"**
- ✅ Check the scanner directory path matches: `/app/data/recordStreams`
- ✅ Ensure you created both `.rcd` and `.rcd_sig` files
- ✅ Check logs for scanner messages

**Issue: "Image not found"**
- ✅ Check available versions: https://github.com/hashgraph/solo-cheetah/pkgs/container/solo-cheetah%2Fcheetah
- ✅ Update `CHEETAH_VERSION` to a published version

For more help, see the [Troubleshooting Guide](./docs/TROUBLESHOOTING.md).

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
