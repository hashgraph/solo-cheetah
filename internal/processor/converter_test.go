package processor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/storage"
)

// copyConverter is a test-only converter: it copies each file ending in ext into the staging directory, stored under
// the original name plus ".copy". It counts its conversions and records whether it was closed.
type copyConverter struct {
	id       string
	ext      string
	dir      string
	converts map[string]int
	closed   bool
	// result, when set, replaces the candidate Convert returns.
	result func(path string) core.UploadCandidate
}

func (c *copyConverter) ID() string               { return c.id }
func (c *copyConverter) Matches(path string) bool { return strings.HasSuffix(path, c.ext) }
func (c *copyConverter) Close() error             { c.closed = true; return nil }

func (c *copyConverter) Convert(_ context.Context, path string) (core.UploadCandidate, error) {
	c.converts[path]++
	if c.result != nil {
		return c.result(path), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return core.UploadCandidate{}, err
	}
	out, err := CreateStagedFile(c.dir, ".copy")
	if err != nil {
		return core.UploadCandidate{}, err
	}
	defer func() { _ = out.Close() }()
	if _, err := out.Write(data); err != nil {
		return core.UploadCandidate{}, err
	}
	return core.UploadCandidate{Src: out.Name(), Name: path + ".copy"}, nil
}

// registerCopyConverter registers a copyConverter under id for the rest of the test, and returns a func that yields
// the instance the processor created (nil until then).
func registerCopyConverter(t *testing.T, id, ext string) func() *copyConverter {
	t.Helper()
	var created *copyConverter
	RegisterConverter(id, func(dir string, _ *config.ConversionConfig) (Converter, error) {
		created = &copyConverter{id: id, ext: ext, dir: dir, converts: map[string]int{}}
		return created, nil
	})
	t.Cleanup(func() { unregisterConverter(id) })
	return func() *copyConverter { return created }
}

func TestRegisterConverter(t *testing.T) {
	noop := func(string, *config.ConversionConfig) (Converter, error) { return nil, nil }

	t.Run("invalid IDs panic", func(t *testing.T) {
		for _, id := range []string{"", "../x", "a/b", ".hidden", "-x", "a b"} {
			assert.Panics(t, func() { RegisterConverter(id, noop) }, id)
		}
	})

	t.Run("nil factory panics", func(t *testing.T) {
		assert.Panics(t, func() { RegisterConverter("test-nil", nil) })
	})

	t.Run("duplicate panics", func(t *testing.T) {
		RegisterConverter("test-dup", noop)
		t.Cleanup(func() { unregisterConverter("test-dup") })
		assert.Panics(t, func() { RegisterConverter("test-dup", noop) })
	})

	t.Run("lookup", func(t *testing.T) {
		RegisterConverter("test-lookup", noop)
		t.Cleanup(func() { unregisterConverter("test-lookup") })
		assert.Contains(t, RegisteredConverters(), "test-lookup")

		_, err := lookupConverter("test-lookup")
		assert.NoError(t, err)
		_, err = lookupConverter("test-missing")
		assert.ErrorContains(t, err, `unknown converter "test-missing"`)
	})
}

func TestNewProcessor_UnknownConverter(t *testing.T) {
	_, err := NewProcessor("p", []Target{{Storage: &mockStorage{}, Converters: []string{"test-missing"}}},
		conversionProcessorConfig(t.TempDir()))
	assert.ErrorContains(t, err, `failed to create converters: unknown converter "test-missing"`)
}

func TestNewConverters_ClosesCreatedOnError(t *testing.T) {
	first := registerCopyConverter(t, "test-first", ".txt")
	RegisterConverter("test-failing", func(string, *config.ConversionConfig) (Converter, error) {
		return nil, errors.New("boom")
	})
	t.Cleanup(func() { unregisterConverter("test-failing") })

	_, err := newConverters([]Target{{Converters: []string{"test-first", "test-failing"}}}, t.TempDir(), nil)
	require.ErrorContains(t, err, "create converter test-failing: boom")
	require.NotNil(t, first())
	assert.True(t, first().closed)
}

func TestPrepareStagingDir(t *testing.T) {
	t.Run("removes stale staged files only", func(t *testing.T) {
		dir := t.TempDir()
		stale := filepath.Join(dir, "cheetah-123.zstd")
		unrelated := filepath.Join(dir, "keep.txt")
		require.NoError(t, os.WriteFile(stale, []byte("x"), 0o600))
		require.NoError(t, os.WriteFile(unrelated, []byte("x"), 0o600))

		require.NoError(t, prepareStagingDir(dir))

		assert.NoFileExists(t, stale)
		assert.FileExists(t, unrelated)
	})

	t.Run("staging directory cannot be created", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))
		assert.ErrorContains(t, prepareStagingDir(filepath.Join(file, "staging")), "create staging directory")
	})
}

// TestCandidatesForTargets_SharedConversion checks that targets listing the same converter share one conversion per
// file, and that a target's first matching converter wins.
func TestCandidatesForTargets_SharedConversion(t *testing.T) {
	txt := registerCopyConverter(t, "test-txt", ".txt")
	catchAll := registerCopyConverter(t, "test-any", "")

	dir := t.TempDir()
	a, b, other := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"), filepath.Join(dir, "c.bin")
	for _, f := range []string{a, b, other} {
		require.NoError(t, os.WriteFile(f, []byte(f), 0o600))
	}

	p, err := NewProcessor("processor-0-test", []Target{
		{Storage: &mockStorage{id: "one"}, Converters: []string{"test-txt"}},
		{Storage: &mockStorage{id: "two"}, Converters: []string{"test-txt", "test-any"}},
		{Storage: &mockStorage{id: "three"}},
	}, conversionProcessorConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = p.Close() }()

	perTarget, staged, err := p.(*processor).candidatesForTargets(context.Background(), []string{a, b, other})
	require.NoError(t, err)
	require.Len(t, perTarget, 3)

	assert.Equal(t, map[string]int{a: 1, b: 1}, txt().converts, "one conversion per file, shared by both targets")
	assert.Equal(t, map[string]int{other: 1}, catchAll().converts, "the first matching converter wins")
	assert.Len(t, staged, 3)

	assert.Equal(t, perTarget[0][0], perTarget[1][0], "both targets upload the same staged file")
	assert.Equal(t, core.NewUploadCandidate(other), perTarget[0][2], "no converter matches: uploaded as found")
	assert.Equal(t, other+".copy", perTarget[1][2].Name)
	assert.Equal(t, []core.UploadCandidate{core.NewUploadCandidate(a), core.NewUploadCandidate(b),
		core.NewUploadCandidate(other)}, perTarget[2])
	for _, c := range perTarget[1] {
		assert.NotEqual(t, c.Src, c.Origin)
		assert.Equal(t, strings.TrimSuffix(c.Name, ".copy"), c.Origin, "Origin is always the original path")
	}
}

func TestConvertFile_ChecksResult(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.txt")
	require.NoError(t, os.WriteFile(src, []byte("x"), 0o600))

	t.Run("missing name is an error and the staged file is removed", func(t *testing.T) {
		staged := filepath.Join(t.TempDir(), "cheetah-1.copy")
		require.NoError(t, os.WriteFile(staged, []byte("x"), 0o600))
		c := &copyConverter{id: "test", converts: map[string]int{}, result: func(string) core.UploadCandidate {
			return core.UploadCandidate{Src: staged}
		}}

		_, err := convertFile(context.Background(), c, src)
		var convErr *conversionError
		require.ErrorAs(t, err, &convErr)
		assert.Equal(t, "test", convErr.Converter)
		assert.NoFileExists(t, staged)
	})

	t.Run("Origin is overridden with the source path", func(t *testing.T) {
		c := &copyConverter{id: "test", converts: map[string]int{}, result: func(string) core.UploadCandidate {
			return core.UploadCandidate{Src: "/staged", Name: "n", Origin: "/somewhere/else"}
		}}

		candidate, err := convertFile(context.Background(), c, src)
		require.NoError(t, err)
		assert.Equal(t, src, candidate.Origin)
	})
}

// TestCandidatesForTargets_OriginalNeverStaged checks that a converter returning the original file as its source
// doesn't get the original deleted as a staged file.
func TestCandidatesForTargets_OriginalNeverStaged(t *testing.T) {
	get := registerCopyConverter(t, "test-passthrough", ".txt")
	src := filepath.Join(t.TempDir(), "a.txt")
	require.NoError(t, os.WriteFile(src, []byte("x"), 0o600))

	p, err := NewProcessor("p", []Target{{Storage: &mockStorage{}, Converters: []string{"test-passthrough"}}},
		conversionProcessorConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = p.Close() }()
	get().result = func(path string) core.UploadCandidate { return core.UploadCandidate{Src: path, Name: path} }

	_, staged, err := p.(*processor).candidatesForTargets(context.Background(), []string{src})
	require.NoError(t, err)
	assert.Empty(t, staged)
}

// TestIntegration_TestConverter_LocalDir runs a test-only converter through a processor into a real LocalDir target,
// with no processor code specific to it.
func TestIntegration_TestConverter_LocalDir(t *testing.T) {
	get := registerCopyConverter(t, "test-copy", ".rcd.gz")
	rootDir, marker, gz, _ := streamFixture(t, nil)
	destDir := t.TempDir()
	stagingDir := t.TempDir()

	localDir, err := storage.NewLocalDir("dir-0-test", config.LocalDirConfig{Enabled: true, Path: destDir, Mode: 0o750},
		config.RetryConfig{Limit: 1}, rootDir)
	require.NoError(t, err)
	require.NoError(t, localDir.Initialize(context.Background(), 1))

	p, err := NewProcessor("processor-0-test", []Target{{Storage: localDir, Converters: []string{"test-copy"}}},
		conversionProcessorConfig(stagingDir))
	require.NoError(t, err)
	gzBytes, err := os.ReadFile(gz)
	require.NoError(t, err)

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
	require.NoError(t, p.Close())

	stored, err := os.ReadFile(filepath.Join(destDir, "2026-12-17T00_00_00Z.rcd.gz.copy"))
	require.NoError(t, err)
	assert.Equal(t, gzBytes, stored)
	assert.FileExists(t, filepath.Join(destDir, "2026-12-17T00_00_00Z.rcd_sig"))
	assert.Equal(t, map[string]int{gz: 1}, get().converts)
	assert.True(t, get().closed)
	assert.NoFileExists(t, gz, "the original is removed after a successful upload")
	assert.Empty(t, stagedFiles(t, filepath.Join(stagingDir, stagingSubdir("processor-0-test"), "test-copy")))
}
