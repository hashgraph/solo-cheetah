package processor

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/matcher"
	"golang.hedera.com/solo-cheetah/internal/storage"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

// streamContent is sample data, repetitive enough to compress and longer than one encoder block.
var streamContent = bytes.Repeat([]byte("record stream file contents 0123456789\n"), 4096)

// writeGzip writes content to path as gzip.
func writeGzip(t *testing.T, path string, content []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(content)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
}

// readZstd returns the decompressed contents of the zstd file at path.
func readZstd(t *testing.T, path string) []byte {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	dec, err := zstd.NewReader(f)
	require.NoError(t, err)
	defer dec.Close()
	var out bytes.Buffer
	_, err = out.ReadFrom(dec)
	require.NoError(t, err)
	return out.Bytes()
}

// stagedFiles lists the staged files in dir.
func stagedFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, stagedFilePattern))
	require.NoError(t, err)
	return files
}

func newTestConverter(t *testing.T, level string) (*converter, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "staging")
	c, err := newConverter(dir, level)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c, dir
}

func TestConverter_GzipToZstd_RoundTrip(t *testing.T) {
	for _, level := range []string{"fastest", "default", "better", "best"} {
		t.Run(level, func(t *testing.T) {
			c, dir := newTestConverter(t, level)
			src := filepath.Join(t.TempDir(), "2026-12-17T00_00_00Z.rcd.gz")
			writeGzip(t, src, streamContent)

			dst, err := c.gzipToZstd(context.Background(), src)
			require.NoError(t, err)

			assert.Equal(t, dir, filepath.Dir(dst))
			assert.True(t, strings.HasSuffix(dst, zstdExtension))
			assert.Equal(t, streamContent, readZstd(t, dst))
			assert.FileExists(t, src, "the source is left in place")
		})
	}
}

// TestConverter_Reuse checks that the reused gzip reader and encoder give identical output for identical input; the
// blob backend's skip-if-MD5-matches check depends on it.
func TestConverter_Reuse(t *testing.T) {
	c, _ := newTestConverter(t, "default")
	src := filepath.Join(t.TempDir(), "a.rcd.gz")
	writeGzip(t, src, streamContent)
	other := filepath.Join(t.TempDir(), "b.rcd.gz")
	writeGzip(t, other, []byte("something else entirely"))

	first, err := c.gzipToZstd(context.Background(), src)
	require.NoError(t, err)
	_, err = c.gzipToZstd(context.Background(), other)
	require.NoError(t, err)
	second, err := c.gzipToZstd(context.Background(), src)
	require.NoError(t, err)

	firstBytes, err := os.ReadFile(first)
	require.NoError(t, err)
	secondBytes, err := os.ReadFile(second)
	require.NoError(t, err)
	assert.Equal(t, firstBytes, secondBytes)
}

func TestConverter_GzipToZstd_Errors(t *testing.T) {
	srcDir := t.TempDir()

	truncated := filepath.Join(srcDir, "truncated.rcd.gz")
	writeGzip(t, truncated, streamContent)
	data, err := os.ReadFile(truncated)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(truncated, data[:len(data)-8], 0o600)) // drop the CRC-32 and size trailer

	notGzip := filepath.Join(srcDir, "plain.rcd.gz")
	require.NoError(t, os.WriteFile(notGzip, []byte("not gzip"), 0o600))

	valid := filepath.Join(srcDir, "valid.rcd.gz")
	writeGzip(t, valid, streamContent)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name    string
		ctx     context.Context
		src     string
		wantErr string
	}{
		{name: "missing", ctx: context.Background(), src: filepath.Join(srcDir, "missing.rcd.gz"), wantErr: "open"},
		{name: "not gzip", ctx: context.Background(), src: notGzip, wantErr: "read gzip header"},
		{name: "truncated", ctx: context.Background(), src: truncated, wantErr: "convert"},
		{name: "cancelled", ctx: cancelled, src: valid, wantErr: "context canceled"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, dir := newTestConverter(t, "default")
			_, err := c.gzipToZstd(tt.ctx, tt.src)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
			assert.Empty(t, stagedFiles(t, dir), "no partial staged file is left")
		})
	}
}

func TestNewConverter(t *testing.T) {
	t.Run("removes stale staged files only", func(t *testing.T) {
		dir := t.TempDir()
		stale := filepath.Join(dir, "cheetah-123.zstd")
		unrelated := filepath.Join(dir, "keep.txt")
		require.NoError(t, os.WriteFile(stale, []byte("x"), 0o600))
		require.NoError(t, os.WriteFile(unrelated, []byte("x"), 0o600))

		c, err := newConverter(dir, "default")
		require.NoError(t, err)
		require.NoError(t, c.Close())

		assert.NoFileExists(t, stale)
		assert.FileExists(t, unrelated)
	})

	t.Run("invalid level", func(t *testing.T) {
		_, err := newConverter(t.TempDir(), "max")
		assert.ErrorContains(t, err, `invalid zstd level "max"`)
	})

	t.Run("staging directory cannot be created", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))
		_, err := newConverter(filepath.Join(file, "staging"), "default")
		assert.ErrorContains(t, err, "create staging directory")
	})
}

func TestConverter_ConvertCandidates(t *testing.T) {
	root := t.TempDir()
	gz := filepath.Join(root, "sub", "2026-12-17T00_00_00Z.rcd.gz")
	sig := filepath.Join(root, "sub", "2026-12-17T00_00_00Z.rcd_sig")
	writeGzip(t, gz, streamContent)
	require.NoError(t, os.WriteFile(sig, []byte("sig"), 0o600))

	t.Run("converts gzip files and passes the rest through", func(t *testing.T) {
		c, dir := newTestConverter(t, "default")
		candidates, staged, err := c.convertCandidates(context.Background(), []string{sig, gz})
		require.NoError(t, err)
		require.Len(t, candidates, 2)
		require.Len(t, staged, 1)

		assert.Equal(t, core.NewUploadCandidate(sig), candidates[0])
		assert.Equal(t, staged[0], candidates[1].Src)
		assert.Equal(t, dir, filepath.Dir(candidates[1].Src))
		assert.Equal(t, filepath.Join(root, "sub", "2026-12-17T00_00_00Z.rcd.zstd"), candidates[1].Name)
		assert.Equal(t, gz, candidates[1].Origin)
	})

	t.Run("a failure removes files already staged", func(t *testing.T) {
		c, dir := newTestConverter(t, "default")
		bad := filepath.Join(root, "bad.rcd.gz")
		require.NoError(t, os.WriteFile(bad, []byte("not gzip"), 0o600))

		_, _, err := c.convertCandidates(context.Background(), []string{gz, bad})
		require.Error(t, err)
		assert.Empty(t, stagedFiles(t, dir))
	})
}

func TestSanitizeDirName(t *testing.T) {
	tests := map[string]string{
		"processor-0-record-streams": "processor-0-record-streams",
		"processor-1-a/b":            "processor-1-a_b",
		"../../etc":                  ".._.._etc",
		"..":                         "processor",
		"":                           "processor",
		"proc ess":                   "proc_ess",
	}
	for id, want := range tests {
		assert.Equal(t, want, sanitizeDirName(id), id)
	}
}

func TestStagingSubdir(t *testing.T) {
	// The sanitized id, then the first 8 hex characters of the raw id's SHA-256.
	assert.Equal(t, "processor-0-record-streams-ce84c048", stagingSubdir("processor-0-record-streams"))

	// Ids that sanitize to the same name get different directories.
	a, b := stagingSubdir("processor-0-a:b"), stagingSubdir("processor-0-a@b")
	assert.NotEqual(t, a, b)
	assert.True(t, strings.HasPrefix(a, "processor-0-a_b-"), a)
	assert.True(t, strings.HasPrefix(b, "processor-0-a_b-"), b)

	// The result is always a single, safe path element.
	for _, id := range []string{"../../etc", "..", "", "a/b"} {
		dir := stagingSubdir(id)
		assert.Equal(t, dir, filepath.Base(dir), id)
		assert.NotEqual(t, "..", dir, id)
		assert.NotEqual(t, ".", dir, id)
	}
}

// recordingStorage records the candidates each Put received and reports them all as uploaded.
type recordingStorage struct {
	mockStorage
	mu  sync.Mutex
	got [][]core.UploadCandidate
}

func (r *recordingStorage) Put(ctx context.Context, item core.ScannerResult, candidates []core.UploadCandidate, stored chan<- core.StorageResult) {
	r.mu.Lock()
	r.got = append(r.got, candidates)
	r.mu.Unlock()

	var results []*core.UploadInfo
	for _, c := range candidates {
		_, err := os.Stat(c.Src) // the staged file must exist while the upload runs
		if err != nil {
			stored <- core.StorageResult{Error: err, MarkerPath: item.Path, Type: r.storageType, Handler: r.id}
			return
		}
		results = append(results, &core.UploadInfo{Src: c.Src, Origin: c.Origin})
	}
	stored <- core.StorageResult{MarkerPath: item.Path, UploadResults: results, Type: r.storageType, Handler: r.id}
}

// streamFixture writes a marker and its gzip record file under a new scanner directory.
func streamFixture(t *testing.T, gzContent []byte) (rootDir, marker, gz string, info os.FileInfo) {
	t.Helper()
	rootDir = t.TempDir()
	marker = filepath.Join(rootDir, "2026-12-17T00_00_00Z.rcd_sig")
	gz = filepath.Join(rootDir, "2026-12-17T00_00_00Z.rcd.gz")
	require.NoError(t, os.WriteFile(marker, []byte("sig"), 0o600))
	if gzContent == nil {
		writeGzip(t, gz, streamContent)
	} else {
		require.NoError(t, os.WriteFile(gz, gzContent, 0o600))
	}
	info, err := os.Stat(marker)
	require.NoError(t, err)
	return rootDir, marker, gz, info
}

func conversionProcessorConfig(stagingDir string) *config.ProcessorConfig {
	return &config.ProcessorConfig{
		FlushDelay:   "0ms",
		BackoffDelay: "1ms",
		MarkerCheckConfig: &config.MarkerCheckConfig{
			CheckInterval: "1ms",
			MaxAttempts:   1,
		},
		FileMatcherConfigs: []config.FileMatcherConfig{
			{MatcherType: matcher.FileMatcherBasic, Patterns: []string{".rcd_sig", ".rcd.gz"}},
		},
		Conversion: &config.ConversionConfig{StagingDir: stagingDir, ZstdLevel: "default"},
	}
}

func TestProcess_Upload_GzipToZstd(t *testing.T) {
	_, marker, gz, info := streamFixture(t, nil)
	stagingDir := t.TempDir()

	plain := &recordingStorage{mockStorage: mockStorage{id: "plain", storageType: "LocalDir"}}
	converting := &recordingStorage{mockStorage: mockStorage{id: "converting", storageType: "Blob"}}

	p, err := NewProcessor("processor-0-test", []Target{
		{Storage: plain},
		{Storage: converting, GzipToZstd: true},
	}, conversionProcessorConfig(stagingDir))
	require.NoError(t, err)
	defer func() { _ = p.Close() }()

	markers := make(chan core.ScannerResult, 1)
	markers <- core.ScannerResult{Path: marker, Info: info}
	close(markers)

	var results []core.ProcessorResult
	for r := range p.(*processor).upload(context.Background(), markers) {
		results = append(results, r)
	}
	require.Len(t, results, 1)
	require.NoError(t, results[0].Error)

	require.Len(t, plain.got, 1)
	assert.ElementsMatch(t, []core.UploadCandidate{core.NewUploadCandidate(marker), core.NewUploadCandidate(gz)},
		plain.got[0], "a target without gzipToZstd gets the files as found")

	require.Len(t, converting.got, 1)
	var zst core.UploadCandidate
	for _, c := range converting.got[0] {
		if c.Origin == gz {
			zst = c
		} else {
			assert.Equal(t, core.NewUploadCandidate(marker), c)
		}
	}
	assert.Equal(t, strings.TrimSuffix(gz, ".gz")+".zstd", zst.Name)
	assert.Equal(t, filepath.Join(stagingDir, stagingSubdir("processor-0-test")), filepath.Dir(zst.Src))

	assert.NoFileExists(t, zst.Src, "staged files are removed once uploads finish")
	assert.Equal(t, []string{gz, marker}, p.(*processor).prepareRemovalCandidates(results[0]),
		"the original gzip file is removed, not the staged copy")
}

func TestProcess_Upload_GzipToZstd_ConversionFailure(t *testing.T) {
	_, marker, _, info := streamFixture(t, []byte("not gzip"))
	stagingDir := t.TempDir()
	converting := &recordingStorage{mockStorage: mockStorage{id: "converting", storageType: "Blob"}}

	p, err := NewProcessor("processor-0-test", []Target{{Storage: converting, GzipToZstd: true}},
		conversionProcessorConfig(stagingDir))
	require.NoError(t, err)
	defer func() { _ = p.Close() }()

	markers := make(chan core.ScannerResult, 1)
	markers <- core.ScannerResult{Path: marker, Info: info}
	close(markers)

	var results []core.ProcessorResult
	for r := range p.(*processor).upload(context.Background(), markers) {
		results = append(results, r)
	}
	require.Len(t, results, 1)
	assert.ErrorContains(t, results[0].Error, "failed to convert files for marker")
	assert.Empty(t, converting.got, "nothing is uploaded when conversion fails")
}

func TestNewProcessor_Conversion(t *testing.T) {
	t.Run("no converter unless a target asks", func(t *testing.T) {
		p, err := NewProcessor("p", []Target{{Storage: &mockStorage{}}}, conversionProcessorConfig(t.TempDir()))
		require.NoError(t, err)
		assert.Nil(t, p.(*processor).converter)
	})

	t.Run("defaults when the conversion block is missing", func(t *testing.T) {
		t.Setenv("TMPDIR", t.TempDir())
		pc := conversionProcessorConfig("")
		pc.Conversion = nil
		p, err := NewProcessor("p", []Target{{Storage: &mockStorage{}, GzipToZstd: true}}, pc)
		require.NoError(t, err)
		defer func() { _ = p.Close() }()
		assert.Equal(t, filepath.Join(config.DefaultStagingDir(), stagingSubdir("p")), p.(*processor).converter.dir)
	})

	t.Run("invalid level", func(t *testing.T) {
		pc := conversionProcessorConfig(t.TempDir())
		pc.Conversion.ZstdLevel = "max"
		_, err := NewProcessor("p", []Target{{Storage: &mockStorage{}, GzipToZstd: true}}, pc)
		assert.ErrorContains(t, err, "failed to create gzip-to-zstd converter")
	})
}

// TestIntegration_GzipToZstd_LocalDir runs a marker through a processor into a real LocalDir target and checks the
// stored file's name and content, and that the local files are removed afterward.
func TestIntegration_GzipToZstd_LocalDir(t *testing.T) {
	rootDir, marker, gz, _ := streamFixture(t, nil)
	destDir := t.TempDir()

	localDir, err := storage.NewLocalDir("dir-0-test", config.LocalDirConfig{Enabled: true, Path: destDir, Mode: 0o750},
		config.RetryConfig{Limit: 1}, rootDir)
	require.NoError(t, err)
	require.NoError(t, localDir.Initialize(context.Background(), 1))

	p, err := NewProcessor("processor-0-test", []Target{{Storage: localDir, GzipToZstd: true}},
		conversionProcessorConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = p.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, err := os.Stat(marker)
	require.NoError(t, err)
	markers := make(chan core.ScannerResult, 1)
	markers <- core.ScannerResult{Path: marker, Info: info}
	close(markers)

	ech := make(chan error, 10)
	p.Process(ctx, markers, ech)
	close(ech)
	for err := range ech {
		require.NoError(t, err)
	}

	stored := filepath.Join(destDir, "2026-12-17T00_00_00Z.rcd.zstd")
	assert.Equal(t, streamContent, readZstd(t, stored))
	assert.FileExists(t, filepath.Join(destDir, "2026-12-17T00_00_00Z.rcd_sig"))
	assert.NoFileExists(t, filepath.Join(destDir, "2026-12-17T00_00_00Z.rcd.gz"))
	assert.NoFileExists(t, gz, "the original is removed after a successful upload")
	assert.NoFileExists(t, marker)
}

// captureLogs points the logger at a file for the rest of the test, and returns a func that reads the logged events.
// It reconfigures the global logger, so tests that use it must not run in parallel.
func captureLogs(t *testing.T) func() []map[string]any {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, logx.Initialize(logx.LoggingConfig{
		Level: "debug", FileLogging: true, Directory: dir, Filename: "test.log", MaxSize: 1,
	}))
	t.Cleanup(func() { _ = logx.Initialize(logx.LoggingConfig{ConsoleLogging: true}) })
	return func() []map[string]any {
		data, err := os.ReadFile(filepath.Join(dir, "test.log"))
		require.NoError(t, err)

		var events []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var event map[string]any
			require.NoError(t, json.Unmarshal([]byte(line), &event))
			// The file writer may wrap the event's JSON in an outer object's "message"; unwrap it if so.
			if msg, ok := event["message"].(string); ok && strings.HasPrefix(msg, "{") {
				var inner map[string]any
				if json.Unmarshal([]byte(msg), &inner) == nil {
					event = inner
				}
			}
			events = append(events, event)
		}
		return events
	}
}

// findEvent returns the first logged event with the given message, or nil.
func findEvent(events []map[string]any, message string) map[string]any {
	for _, e := range events {
		if e["message"] == message {
			return e
		}
	}
	return nil
}

func TestProcessor_LogConversionFailure(t *testing.T) {
	p := &processor{id: "processor-0-test"}
	marker := core.ScannerResult{Path: "/streams/x.rcd_sig", TraceId: "trace-1"}

	t.Run("a failed file is logged at error with its path", func(t *testing.T) {
		logs := captureLogs(t)
		err := fmt.Errorf("failed to convert files for marker: %w",
			&conversionError{Src: "/streams/x.rcd.gz", Err: errors.New("gzip: invalid header")})

		p.logConversionFailure(marker, err)

		event := findEvent(logs(), ConversionFailedMessage)
		require.NotNil(t, event)
		assert.Equal(t, "error", event["level"])
		assert.Equal(t, "/streams/x.rcd.gz", event["file"])
		assert.Equal(t, "/streams/x.rcd_sig", event["marker"])
		assert.Equal(t, "trace-1", event["trace_id"])
	})

	t.Run("a cancelled context is not an error", func(t *testing.T) {
		logs := captureLogs(t)

		p.logConversionFailure(marker, &conversionError{Src: "/streams/x.rcd.gz", Err: context.Canceled})

		events := logs()
		assert.Nil(t, findEvent(events, ConversionFailedMessage))
		event := findEvent(events, "Conversion stopped by context cancellation")
		require.NotNil(t, event)
		assert.Equal(t, "debug", event["level"])
	})
}

func TestConverter_ConvertCandidates_ReportsFailingFile(t *testing.T) {
	c, _ := newTestConverter(t, "default")
	bad := filepath.Join(t.TempDir(), "bad.rcd.gz")
	require.NoError(t, os.WriteFile(bad, []byte("not gzip"), 0o600))

	_, _, err := c.convertCandidates(context.Background(), []string{bad})

	var convErr *conversionError
	require.ErrorAs(t, err, &convErr)
	assert.Equal(t, bad, convErr.Src)
	assert.ErrorContains(t, err, "read gzip header")
}
