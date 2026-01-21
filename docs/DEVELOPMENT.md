# Development Guide

This guide is for developers who want to contribute to or modify Solo Cheetah.

## Prerequisites

- **Go**: v1.25 or later
- **Task**: Install [Task](https://taskfile.dev/) for automation

---

## Building the Project

1. Clone the repository:
   ```bash
   git clone https://github.com/hashgraph/solo-cheetah.git
   cd solo-cheetah
   ```

2. Build the executables:
   ```bash
   task build
   ```

This will create platform-specific binaries in the `bin/` directory.

---

## Running Cheetah Locally

### Quick Start for Development

1. Start MinIO (optional, for local S3 testing):
   ```bash
   task run:minio-local
   ```

2. Set environment variables:
   ```bash
   export S3_ENDPOINT=0.0.0.0:9000
   export S3_ACCESS_KEY=solo-cheetah
   export S3_SECRET_KEY=changeme
   export GCS_ENDPOINT=0.0.0.0:9000
   export GCS_ACCESS_KEY=solo-cheetah
   export GCS_SECRET_KEY=changeme
   ```

3. Run cheetah with example configuration:
   ```bash
   task run -- upload --config test/config/.cheetah/cheetah-local.yaml
   ```

### Development Configuration Files

The repository includes several example configurations in `test/config/.cheetah/`:

- **`cheetah-local.yaml`** - For local development with MinIO
- **`cheetah-container.yaml`** - For Docker container deployment
- **`cheetah-test.yaml`** - For testing scenarios

---

## Testing

### Run Unit Tests

```bash
task test
```

### Run Specific Tests

```bash
go test -v ./internal/scanner -run TestScanner
```

### Run Tests with Coverage

```bash
go test -v -coverprofile=cover.out ./...
go tool cover -html=cover.out
```

---

## Linting

```bash
task lint
```

This runs `golangci-lint` with the project's linting rules.

---

## Profiling

If profiling is enabled in the config, you can access performance profiling tools.

### Configuration

```yaml
profiling:
  enabled: true
  interval: 5s
  directory: ./stats
  serverHost: 127.0.0.1
  serverPort: 6060
  enablePprofServer: true
  pprofPort: 6061
  maxSize: 100
```

### Accessing Profiling Data

**Pprof Server**: `http://localhost:6061/debug/pprof/`  
**Snapshot Profile**: `http://localhost:6060/v1/last-snapshot`

### Heap Profile

```bash
go tool pprof -http=localhost:8081 http://localhost:6061/debug/pprof/heap
```

### Goroutine Profile

```bash
go tool pprof -http=localhost:8082 http://localhost:6061/debug/pprof/goroutine
```

### CPU and Memory Snapshot

```bash
curl -s -v http://localhost:6060/v1/last-snapshot
```

---

## Docker Development

### Build Docker Image

```bash
task build:image
```

This builds a Docker image with tag `ghcr.io/hashgraph/solo-cheetah/cheetah:local`.

### Run Docker Container

```bash
task run:image
```

### Load into Local Kubernetes Cluster

To load the application into a local Kubernetes cluster:

```bash
task build:image
SOLO_CLUSTER_NAME=solo task load
```

This loads the image with tag `ghcr.io/hashgraph/solo-cheetah/cheetah:local`.

---

## Using a Local Docker Registry Proxy

It's recommended to use a local Docker registry proxy to speed up image pulls and cache images inside k8s cluster if you are testing it in a solo deployed network.

### Start the Proxy Server

**Note:** This doesn't yet work for gcr.io

```bash
export DOCKER_REGISTRY_PROXY=localhost:3128
export DOCKER_MIRROR_CACHE=$HOME/docker_mirror_cache
export DOCKER_MIRROR_CERTS=$HOME/docker_mirror_certs

mkdir -p $DOCKER_MIRROR_CACHE $DOCKER_MIRROR_CERTS

docker run --rm --name docker_registry_proxy -it \
       --net kind --hostname docker-registry-proxy \
       -p 0.0.0.0:3128:3128 -e ENABLE_MANIFEST_CACHE=true \
       -e REGISTRIES="docker.io registry.k8s.io quay.io ghcr.io" \
       -v $DOCKER_MIRROR_CACHE:/docker_mirror_cache \
       -v $DOCKER_MIRROR_CERTS:/ca \
       rpardini/docker-registry-proxy:0.6.5
```

### Configure Your Kind Cluster

1. Create your cluster if not already created (e.g., `solo-e2e`)

2. Set docker proxy for your kind cluster:
   ```bash
   export SOLO_CLUSTER_NAME=solo-e2e
   ./test/scripts/setup-docker-proxy.sh "${SOLO_CLUSTER_NAME}"
   ```

---

## Taskfile Commands

Solo Cheetah uses [Task](https://taskfile.dev/) for common development tasks:

| Command | Description |
|---------|-------------|
| `task build` | Build executables for all platforms |
| `task run` | Run cheetah locally |
| `task test` | Run unit tests |
| `task lint` | Run linters |
| `task build:image` | Build Docker image |
| `task run:image` | Run Docker container |
| `task run:minio-local` | Start MinIO for local testing |

### Common Task Patterns

**Run with custom config:**
```bash
task run -- upload --config path/to/config.yaml
```

**Run with custom flags:**
```bash
task run -- upload --config config.yaml --config-check-interval 10s
```

---

## Project Structure

```
solo-cheetah/
├── cmd/
│   └── cheetah/          # Main application entry point
│       ├── main.go
│       └── commands/     # CLI commands (upload, etc.)
├── internal/
│   ├── config/          # Configuration management
│   ├── core/            # Core models and interfaces
│   ├── matcher/         # File matching logic
│   ├── processor/       # File processing
│   ├── scanner/         # Directory scanning
│   ├── storage/         # Storage backends (S3, GCS, local)
│   └── utils/           # Utility functions
├── pkg/
│   ├── fsx/             # File system extensions
│   ├── logx/            # Logging utilities
│   └── sniff/           # File type detection
├── test/
│   ├── config/          # Test configurations
│   ├── data/            # Test data
│   └── e2e/             # End-to-end tests
├── docs/                # Documentation
└── vendor/              # Vendored dependencies
```

---

## Code Style and Guidelines

### Go Best Practices

- Follow standard Go conventions
- Use `gofmt` for formatting
- Run `golangci-lint` before committing
- Write tests for new features
- Document exported functions

### Commit Messages

```
<type>: <subject>

<body>

<footer>
```

**Types:**
- `feat`: New feature
- `fix`: Bug fix
- `docs`: Documentation changes
- `refactor`: Code refactoring
- `test`: Test updates
- `chore`: Build/tooling changes

**Example:**
```
feat: add config hot reload support

Implement configuration change detection using file hash and 
modification time. Pipelines automatically restart when config 
changes are detected.

Closes #123
```

---

## Debugging

### Enable Debug Logging

Set log level to `debug` in configuration:

```yaml
log:
  level: debug
  fileLogging: true
  directory: ./logs
```

### Use Delve Debugger

```bash
go install github.com/go-delve/delve/cmd/dlv@latest
dlv debug ./cmd/cheetah -- upload --config config.yaml
```

### Common Debugging Commands

- `break main.main` - Set breakpoint
- `continue` - Continue execution
- `next` - Step over
- `step` - Step into
- `print var` - Print variable
- `locals` - Show local variables

---

## Troubleshooting Development Issues

### Build Failures

**Issue:** `cannot find package`
```bash
go mod tidy
go mod vendor
```

**Issue:** Version conflicts
```bash
go clean -modcache
go mod tidy
```

### Test Failures

**Issue:** Tests fail due to missing MinIO
```bash
task run:minio-local
```

**Issue:** Port already in use
```bash
# Find process using port
lsof -i :9000
# Kill if needed
kill -9 <PID>
```

### Docker Issues

**Issue:** Permission denied
```bash
sudo usermod -aG docker $USER
newgrp docker
```

---

## Performance Optimization Tips

### For Development

- Use smaller `batchSize` (10-50) for faster iteration
- Reduce `maxProcessors` (1-2) for easier debugging
- Enable profiling to identify bottlenecks

### For Testing

- Use test data in `test/data/`
- Mock S3 with MinIO
- Use short scan intervals (100ms-1s)

---

## Contributing

### Before Submitting a PR

1. ✅ Run tests: `task test`
2. ✅ Run linters: `task lint`
3. ✅ Update documentation
4. ✅ Add tests for new features
5. ✅ Update CHANGELOG.md (if exists)

### PR Guidelines

- Keep PRs focused on a single feature/fix
- Include tests and documentation
- Reference related issues
- Ensure CI passes

---

## Related Documentation

- [Getting Started](./GETTING_STARTED.md) - Quick start for end users
- [Configuration](./CONFIGURATION.md) - Configuration reference
- [Command Line Options](./COMMAND_LINE_OPTIONS.md) - CLI flags
- [Troubleshooting](./TROUBLESHOOTING.md) - Common issues

---

## Getting Help

- 📖 **[Documentation](./README.md)** - Full documentation index
- 🐛 **[Issues](https://github.com/hashgraph/solo-cheetah/issues)** - Report bugs
- 💬 **[Discussions](https://github.com/hashgraph/solo-cheetah/discussions)** - Ask questions

