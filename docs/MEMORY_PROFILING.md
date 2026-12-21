# Memory Profiling Guide

This document describes how to reproduce the memory profile comparison between the blob storage
implementation (gocloud.dev CDK) and the legacy minio-go S3 implementation. It also contains the
profiling results that motivated the switch from `NewWriter` + `io.Pipe` to `bucket.Upload()` +
`bytes.Reader`.

---

## Prerequisites

| Tool | Version | Purpose |
|------|---------|---------|
| Go | 1.27.5+ | Build binaries, `go tool pprof` |
| Docker | 20+ | Run MinIO |
| Task | 3.x | Task runner (`brew install go-task`) |

## 1. Start MinIO

```bash
task run:minio-local
```

In a separate terminal, create the required buckets:

```bash
task setup:minio
```

## 2. Generate Test Data

Create ~5000 test record-stream files (empty files with `.rcd_sig` / `.rcd.gz` extensions):

```bash
mkdir -p /tmp/solo-cheetah/data/hgcapp/recordStreams
test/scripts/gen.sh /tmp/solo-cheetah/data/hgcapp/recordStreams rcd_sig rcd.gz 10 0.1 500 50
```

Verify:

```bash
ls /tmp/solo-cheetah/data/hgcapp/recordStreams/ | wc -l
# Expected: ~5000 files
```

## 3. Build the Binary Under Test

```bash
go generate ./...
go build -ldflags='-w -s' -trimpath -o /tmp/cheetah-profile ./cmd/cheetah
```

To compare against a previous version, use a git worktree:

```bash
git worktree add /tmp/solo-cheetah-prev v0.4.5
cd /tmp/solo-cheetah-prev
go generate ./...
go build -ldflags='-w -s' -trimpath -o /tmp/cheetah-prev ./cmd/cheetah
cd -
git worktree remove /tmp/solo-cheetah-prev
```

## 4. Prepare Config

Create a config file at `/tmp/cheetah-profile.yaml`:

```yaml
log:
  fileLogging: true
  level: info
  directory: /tmp/solo-cheetah-profile/logs
  fileName: cheetah.log
  maxSize: 100
  maxBackups: 10
  maxAge: 30
profiling:
  enabled: true
  interval: 5s
  directory: /tmp/solo-cheetah-profile/stats
  serverHost: 127.0.0.1
  serverPort: 6060
  maxSize: 100
  enablePprofServer: true
  pprofPort: 6061
pipelines:
  - name: record-stream-uploader
    enabled: true
    stopOnError: true
    scanner:
      directory: /tmp/solo-cheetah/data/hgcapp/recordStreams
      pattern: ".rcd_sig"
      interval: 100ms
      batchSize: 1000
    processor:
      maxProcessors: 30
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".rcd.gz", ".rcd_sig"]
        - matcherType: sequential
          patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
      retry:
        limit: 5
      storage:
        blob:
          enabled: true
          url: BLOB_URL
          prefix: profile-test/record-streams
        localDir:
          enabled: false
```

> For the legacy minio-go comparison, replace the `storage` block with:
>
> ```yaml
> storage:
>   s3:
>     enabled: true
>     bucket: cheetah-s3
>     region: us-east-1
>     prefix: profile-test/record-streams
>     endpoint: localhost:9000
>     accessKey: S3_ACCESS_KEY
>     secretKey: S3_SECRET_KEY
>     useSsl: false
> ```

## 5. Run with Profiling

```bash
mkdir -p /tmp/solo-cheetah-profile/{logs,stats}

# For blob (current):
export AWS_ACCESS_KEY_ID=solo-cheetah AWS_SECRET_ACCESS_KEY=changeme
export BLOB_URL="s3://cheetah?region=us-east-1&endpoint=http://localhost:9000&use_path_style=true&disable_https=true"
/tmp/cheetah-profile upload --config /tmp/cheetah-profile.yaml &
CHEETAH_PID=$!

# For legacy minio (previous version):
# export S3_ACCESS_KEY=solo-cheetah S3_SECRET_KEY=changeme
# /tmp/cheetah-prev upload --config /tmp/cheetah-profile.yaml &
# CHEETAH_PID=$!
```

## 6. Capture Heap Profiles

Wait ~30 seconds for processing to start, then take snapshots:

```bash
# Heap profile (in-use memory)
curl -s http://localhost:6061/debug/pprof/heap > /tmp/heap.pb.gz

# Total allocations
curl -s http://localhost:6061/debug/pprof/allocs > /tmp/allocs.pb.gz

# Text-based memstats
curl -s 'http://localhost:6061/debug/pprof/heap?debug=1' > /tmp/heap-debug.txt
```

### Key Metrics to Extract

From `heap-debug.txt`:

```bash
grep -E "HeapAlloc|HeapSys|MaxRSS|TotalAlloc|GCCPUFraction|NumGC " /tmp/heap-debug.txt
```

### Interactive Analysis

```bash
# Heap (in-use)
go tool pprof -http=:8080 /tmp/heap.pb.gz

# Top allocators (text)
go tool pprof -text -inuse_space /tmp/heap.pb.gz

# Total allocations (text)
go tool pprof -text -alloc_space /tmp/allocs.pb.gz
```

### Diff Two Profiles

Compare two heap profiles (e.g., old vs new):

```bash
go tool pprof -text -inuse_space \
  -diff_base /tmp/heap-old.pb.gz \
  /tmp/heap-new.pb.gz
```

## 7. Stop the Binary

```bash
kill $CHEETAH_PID
```

## 8. Clean Up

```bash
# Remove test data
rm -rf /tmp/solo-cheetah/data/hgcapp/recordStreams
rm -rf /tmp/solo-cheetah-profile

# Stop MinIO
docker stop minio
```

---

## Profiling Results

Profiled with ~5000 test files and 30 concurrent processors against local MinIO.

### Memory comparison

| Metric | v0.4.5 (minio) | v0.5.0 (blob, before fix) | v0.5.0 (blob, after fix) | v0.5.0 (blob, verify+retry) |
|---|---|---|---|---|
| HeapAlloc | 5.2 MB | 393 MB | 6.0 MB | 8.3 MB |
| HeapSys | 29 MB | 653 MB | 35.5 MB | 33.1 MB |
| MaxRSS | 45.6 MB | 678 MB | 70.2 MB | 65.7 MB |
| TotalAlloc | 2.4 GB | 50.8 GB | 2.4 GB | 2.4 GB |
| GC CPU% | 0.12% | 3.69% | 0.17% | 0.43% |
| NumGC | 522 | 277 | 547 | 520 |

The "verify+retry" column (2026-03-26) includes post-upload remote attributes verification
and retry-on-mismatch logic. The ~2 MB HeapAlloc increase over the previous fix is from the
additional `Attributes` call per upload and is negligible.

### Root Cause

The v0.5.0 blob implementation used `blob.NewWriter` + `io.Copy`, which internally creates an
`io.Pipe`. The AWS SDK S3 upload manager treats non-seekable readers (like a pipe) by allocating
5 MB buffer slices in a `maxSlicePool` (capacity = `Concurrency + 1` per upload). With 30
concurrent processors and the default concurrency of 5, this pool retained ~200 MB of heap.

### Top Heap Consumer (before fix)

```
200.01 MB  aws-sdk-go-v2/feature/s3/manager.(*maxSlicePool).newSlice
  2.50 MB  runtime.mallocgc
  0.50 MB  internal/processor.upload.func1
```

### Fix

Replaced `NewWriter` + `io.Copy` with `bucket.Upload()` + `*os.File` (seekable). Since `*os.File`
implements `io.ReaderAt` + `io.Seeker`, the AWS SDK uses `io.NewSectionReader` instead of the
buffer pool, completely eliminating the `maxSlicePool` allocation.

Post-upload integrity is verified by fetching remote attributes and comparing size and MD5
against the local file. On mismatch (e.g. file modified during upload), the full hash+upload
cycle is retried up to 2 times before failing.

### Verification

The fix was verified with e2e tests against:

| Provider | Result |
|---|---|
| AWS S3 (us-east-1) | PASS |
| GCS (us-east1) | PASS |
| MinIO (local) | PASS |
