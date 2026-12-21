package processor

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/matcher"
	"golang.hedera.com/solo-cheetah/internal/storage"
)

func int64Ptr(v int64) *int64 { return &v }

// blockLayoutConfig returns a hieroBlockStream key layout config.
func blockLayoutConfig(folder string, nodeID *int64) *config.KeyLayoutConfig {
	return &config.KeyLayoutConfig{HieroBlockStream: &config.HieroBlockStreamLayoutConfig{Folder: folder, NodeId: nodeID}}
}

// mirrorBucketFilename is a port of the Hiero mirror node's naming (hiero-mirror-node v0.169.1): BlockFile.getFilename
// left-pads the number to 19 digits and adds ".blk.zstd", and StreamType.toBucketFilename runs
// replaceAll("(\\d{4})", "$1/") over the result. hieroBlockBucketFilename must agree with it for every block number.
func mirrorBucketFilename(number int64) string {
	name := strings.Repeat("0", 19-len(strconv.FormatInt(number, 10))) + strconv.FormatInt(number, 10) + ".blk.zstd"
	return regexp.MustCompile(`(\d{4})`).ReplaceAllString(name, "$1/")
}

func TestHieroBlockBucketFilename(t *testing.T) {
	// The vectors from the mirror node's own tests: StreamTypeTest.toBucketFilename (block 0) and
	// StreamFilenameTest (block 0 under "previewnet/block"), plus the numbers the mirror's naming is easiest to get
	// wrong at.
	tests := []struct {
		number int64
		want   string
	}{
		{0, "0000/0000/0000/0000/000.blk.zstd"},
		{1, "0000/0000/0000/0000/001.blk.zstd"},
		{123, "0000/0000/0000/0000/123.blk.zstd"},
		{999, "0000/0000/0000/0000/999.blk.zstd"},
		{1000, "0000/0000/0000/0001/000.blk.zstd"},
		{1234567890123, "0000/0012/3456/7890/123.blk.zstd"},
		{math.MaxInt64, "9223/3720/3685/4775/807.blk.zstd"},
	}
	for _, tt := range tests {
		t.Run(strconv.FormatInt(tt.number, 10), func(t *testing.T) {
			assert.Equal(t, tt.want, hieroBlockBucketFilename(tt.number))
			assert.Equal(t, mirrorBucketFilename(tt.number), hieroBlockBucketFilename(tt.number))
		})
	}

	t.Run("StreamFilenameTest previewnet path", func(t *testing.T) {
		assert.Equal(t, "previewnet/block/0000/0000/0000/0000/000.blk.zstd",
			"previewnet/"+hieroCanonicalFolder+"/"+hieroBlockBucketFilename(0))
	})

	t.Run("agrees with the mirror's regex across magnitudes", func(t *testing.T) {
		rng := rand.New(rand.NewSource(1))
		for digits := 1; digits <= 19; digits++ {
			for range 50 {
				n := rng.Int63()
				if digits < 19 {
					n %= int64(math.Pow10(digits))
				}
				require.Equal(t, mirrorBucketFilename(n), hieroBlockBucketFilename(n), "block %d", n)
			}
		}
	})
}

func TestHieroBlockStreamLayout_Key(t *testing.T) {
	canonical, err := newKeyLayout(blockLayoutConfig(config.HieroBlockFolderBlock, nil))
	require.NoError(t, err)
	perNode, err := newKeyLayout(blockLayoutConfig(config.HieroBlockFolderConsensusNode, int64Ptr(3)))
	require.NoError(t, err)
	nodeZero, err := newKeyLayout(blockLayoutConfig(config.HieroBlockFolderConsensusNode, int64Ptr(0)))
	require.NoError(t, err)
	defaulted, err := newKeyLayout(blockLayoutConfig("", nil))
	require.NoError(t, err)

	assert.Equal(t, config.KeyLayoutHieroBlockStream, canonical.ID())

	accepted := []struct {
		name   string
		layout KeyLayout
		file   string
		want   string
	}{
		{"36-digit name as the node writes it", canonical,
			"/opt/hgcapp/blockStreams/block-0.0.3/000000000000000000000000000000000123.blk.zstd",
			"block/0000/0000/0000/0000/123.blk.zstd"},
		{"19-digit name", canonical, "0000000000000000000.blk.zstd", "block/0000/0000/0000/0000/000.blk.zstd"},
		{"unpadded", canonical, "5.blk.zstd", "block/0000/0000/0000/0000/005.blk.zstd"},
		{"large number, 36 digits", canonical, "000000000000000000000001234567890123.blk.zstd",
			"block/0000/0012/3456/7890/123.blk.zstd"},
		{"largest signed 64-bit value, padded", canonical, "0009223372036854775807.blk.zstd",
			"block/9223/3720/3685/4775/807.blk.zstd"},
		{"default folder is block", defaulted, "123.blk.zstd", "block/0000/0000/0000/0000/123.blk.zstd"},
		{"consensus node folder", perNode, "123.blk.zstd", "consensus-node/3/0000/0000/0000/0000/123.blk.zstd"},
		{"node 0", nodeZero, "0.blk.zstd", "consensus-node/0/0000/0000/0000/0000/000.blk.zstd"},
	}
	for _, tt := range accepted {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.layout.Key(tt.file)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	rejected := []struct {
		file string
		want string
	}{
		{"000000000000000000000000000000000123.blk.gz", "is not a block file"}, // not converted
		{"000000000000000000000000000000000123.mf", "is not a block file"},     // the marker
		{"000000000000000000000000000000000123.pnd.zstd", "is not a block file"},
		{"000000000000000000000000000000000123.open.zstd", "is not a block file"},
		{"123.blk", "is not a block file"},
		{"123.blk.zstd.tmp", "is not a block file"},
		{"123.BLK.ZSTD", "is not a block file"},
		{".blk.zstd", "is not a block file"},
		{"-1.blk.zstd", "is not a block file"},
		{"+1.blk.zstd", "is not a block file"},
		{" 1.blk.zstd", "is not a block file"},
		{"1 .blk.zstd", "is not a block file"},
		{"12a.blk.zstd", "is not a block file"},
		{"０１２.blk.zstd", "is not a block file"}, // non-ASCII digits
		{"2026-12-17T00_00_00Z.rcd.zstd", "is not a block file"},
		{"9223372036854775808.blk.zstd", "does not fit in a signed 64-bit integer"},  // largest + 1
		{"10000000000000000000.blk.zstd", "does not fit in a signed 64-bit integer"}, // 20 digits
		{"000000000000000099999999999999999999.blk.zstd", "does not fit in a signed 64-bit integer"},
	}
	for _, tt := range rejected {
		t.Run("rejects "+tt.file, func(t *testing.T) {
			got, err := canonical.Key(filepath.Join("/streams/block-0.0.3", tt.file))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.Empty(t, got)
		})
	}
}

func TestNewKeyLayout(t *testing.T) {
	tests := []struct {
		name    string
		cfg     *config.KeyLayoutConfig
		wantNil bool
		wantErr string
	}{
		{name: "no layout config", cfg: nil, wantNil: true},
		{name: "no layout set", cfg: &config.KeyLayoutConfig{}, wantErr: "no layout set"},
		{name: "invalid folder", cfg: blockLayoutConfig("blocks", nil), wantErr: `invalid folder "blocks"`},
		{name: "per-node folder without nodeId", cfg: blockLayoutConfig(config.HieroBlockFolderConsensusNode, nil),
			wantErr: "needs a non-negative nodeId"},
		{name: "negative nodeId", cfg: blockLayoutConfig(config.HieroBlockFolderConsensusNode, int64Ptr(-1)),
			wantErr: "needs a non-negative nodeId"},
		{name: "nodeId with the canonical folder", cfg: blockLayoutConfig(config.HieroBlockFolderBlock, int64Ptr(3)),
			wantErr: "nodeId is only used with folder"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout, err := newKeyLayout(tt.cfg)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			if tt.wantNil {
				assert.Nil(t, layout)
			}
		})
	}

	t.Run("NewProcessor rejects a target's invalid layout", func(t *testing.T) {
		_, err := NewProcessor("processor-0-test",
			[]Target{{Storage: &mockStorage{}, Converters: gzipToZstdOnly, KeyLayout: &config.KeyLayoutConfig{}}},
			conversionProcessorConfig(t.TempDir()))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "target 0: key layout: no layout set")
	})
}

// blockFixture writes, under a "block-0.0.3" directory, a gzipped block file and its empty ".mf" marker for each
// block number, named as a consensus node names them (36-digit block numbers). It returns the directory and the
// markers, in the order of numbers.
func blockFixture(t *testing.T, numbers ...int64) (dir string, markers []string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "block-0.0.3")
	for _, n := range numbers {
		base := filepath.Join(dir, strings.Repeat("0", 36-len(strconv.FormatInt(n, 10)))+strconv.FormatInt(n, 10))
		writeGzip(t, base+".blk.gz", blockContent(n))
		require.NoError(t, os.WriteFile(base+".mf", nil, 0o600))
		markers = append(markers, base+".mf")
	}
	return dir, markers
}

// blockContent is a fake block's contents.
func blockContent(n int64) []byte {
	return []byte("block " + strconv.FormatInt(n, 10) + " " + strings.Repeat("item ", 64))
}

// blockProcessorConfig is a processor config for block streams: only ".blk.gz" files are uploaded for a marker.
func blockProcessorConfig(stagingDir string) *config.ProcessorConfig {
	pc := conversionProcessorConfig(stagingDir)
	pc.FileMatcherConfigs = []config.FileMatcherConfig{{MatcherType: matcher.FileMatcherBasic, Patterns: []string{".blk.gz"}}}
	return pc
}

func TestCandidatesForTargets_KeyLayout(t *testing.T) {
	dir, _ := blockFixture(t, 123)
	gz := filepath.Join(dir, "000000000000000000000000000000000123.blk.gz")
	stagingDir := t.TempDir()

	p, err := NewProcessor("processor-0-test", []Target{
		{Storage: &mockStorage{id: "mirror"}, Converters: gzipToZstdOnly, KeyLayout: blockLayoutConfig("", nil)},
		{Storage: &mockStorage{id: "per-node"}, Converters: gzipToZstdOnly,
			KeyLayout: blockLayoutConfig(config.HieroBlockFolderConsensusNode, int64Ptr(0))},
		{Storage: &mockStorage{id: "plain"}},
	}, blockProcessorConfig(stagingDir))
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Close() })

	perTarget, staged, err := p.(*processor).candidatesForTargets(context.Background(), []string{gz})
	require.NoError(t, err)
	t.Cleanup(func() { removeStaged(staged) })
	require.Len(t, perTarget, 3)
	require.Len(t, staged, 1, "both layout targets share one conversion")

	mirror, perNode, plain := perTarget[0][0], perTarget[1][0], perTarget[2][0]
	assert.Equal(t, "block/0000/0000/0000/0000/123.blk.zstd", mirror.Key)
	assert.Equal(t, "consensus-node/0/0000/0000/0000/0000/123.blk.zstd", perNode.Key)
	assert.Equal(t, staged[0], mirror.Src)
	assert.Equal(t, staged[0], perNode.Src)
	assert.Equal(t, gz, mirror.Origin)
	assert.Equal(t, core.NewUploadCandidate(gz), plain, "a target without a layout or converter is unchanged")
}

func TestCandidatesForTargets_KeyLayoutRejectsFile(t *testing.T) {
	dir, _ := blockFixture(t, 7)
	good := filepath.Join(dir, "000000000000000000000000000000000007.blk.gz")
	bad := filepath.Join(dir, "000000000000000000000000000000000007.pnd.gz")
	writeGzip(t, bad, []byte("pending"))
	stagingDir := t.TempDir()

	p, err := NewProcessor("processor-0-test", []Target{
		{Storage: &mockStorage{}, Converters: gzipToZstdOnly, KeyLayout: blockLayoutConfig("", nil)},
	}, blockProcessorConfig(stagingDir))
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Close() })

	perTarget, staged, err := p.(*processor).candidatesForTargets(context.Background(), []string{good, bad})
	require.Error(t, err)
	assert.Nil(t, perTarget)
	assert.Nil(t, staged)

	var layoutErr *keyLayoutError
	require.True(t, errors.As(err, &layoutErr))
	assert.Equal(t, config.KeyLayoutHieroBlockStream, layoutErr.Layout)
	assert.Equal(t, bad, layoutErr.File)
	assert.Contains(t, err.Error(), `key layout hieroBlockStream: "000000000000000000000000000000000007.pnd.zstd" is not a block file`)
	assert.Empty(t, stagedFiles(t, filepath.Join(stagingDir, stagingSubdir("processor-0-test"), config.ConverterGzipToZstd)),
		"the staged copies are removed")
}

func TestProcessor_LogKeyLayoutFailure(t *testing.T) {
	logs := captureLogs(t)
	p := &processor{id: "processor-0-test"}

	p.logKeyLayoutFailure(core.ScannerResult{Path: "/streams/block-0.0.3/7.mf", TraceId: "trace-1"},
		&keyLayoutError{Layout: config.KeyLayoutHieroBlockStream, File: "/streams/block-0.0.3/7.pnd.gz",
			Err: errors.New(`"7.pnd.zstd" is not a block file`)})

	event := findEvent(logs(), KeyLayoutFailedMessage)
	require.NotNil(t, event)
	assert.Equal(t, "error", event["level"])
	assert.Equal(t, config.KeyLayoutHieroBlockStream, event["key_layout"])
	assert.Equal(t, "/streams/block-0.0.3/7.pnd.gz", event["file"])
	assert.Equal(t, "/streams/block-0.0.3/7.mf", event["marker"])
	assert.Equal(t, "trace-1", event["trace_id"])
	assert.Nil(t, findEvent(logs(), ConversionFailedMessage), "not reported as a conversion failure")
}

// processMarkers runs p over markers until it finishes, and returns the errors it reported.
func processMarkers(t *testing.T, p core.Processor, markers ...string) []error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ch := make(chan core.ScannerResult, len(markers))
	for _, m := range markers {
		info, err := os.Stat(m)
		require.NoError(t, err)
		ch <- core.ScannerResult{Path: m, Info: info}
	}
	close(ch)

	ech := make(chan error, 10*len(markers))
	p.Process(ctx, ch, ech)
	close(ech)
	var errs []error
	for err := range ech {
		errs = append(errs, err)
	}
	return errs
}

// filesUnder returns every regular file under dir, as slash-separated paths relative to it, sorted.
func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		files = append(files, filepath.ToSlash(rel))
		return err
	}))
	sort.Strings(files)
	return files
}

// TestIntegration_HieroBlockStream_LocalDir runs a processor over block files as a consensus node writes them, through
// the gzipToZstd converter and the hieroBlockStream layout, into a local directory, and checks every stored path and
// its contents, and that the node's files are removed.
func TestIntegration_HieroBlockStream_LocalDir(t *testing.T) {
	numbers := []int64{0, 123, 1234567890123}

	for _, tt := range []struct {
		name   string
		layout *config.KeyLayoutConfig
		folder string
	}{
		{"canonical folder", blockLayoutConfig(config.HieroBlockFolderBlock, nil), "block"},
		{"consensus node folder", blockLayoutConfig(config.HieroBlockFolderConsensusNode, int64Ptr(0)), "consensus-node/0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir, markers := blockFixture(t, numbers...)
			destDir := t.TempDir()

			localDir, err := storage.NewLocalDir("dir-0-test", config.LocalDirConfig{Enabled: true, Path: destDir, Mode: 0o750},
				config.RetryConfig{Limit: 1}, dir)
			require.NoError(t, err)
			require.NoError(t, localDir.Initialize(context.Background(), 1))

			p, err := NewProcessor("processor-0-test",
				[]Target{{Storage: localDir, Converters: gzipToZstdOnly, KeyLayout: tt.layout}},
				blockProcessorConfig(t.TempDir()))
			require.NoError(t, err)

			require.Empty(t, processMarkers(t, p, markers...))
			require.NoError(t, p.Close())

			assert.Equal(t, []string{
				tt.folder + "/0000/0000/0000/0000/000.blk.zstd",
				tt.folder + "/0000/0000/0000/0000/123.blk.zstd",
				tt.folder + "/0000/0012/3456/7890/123.blk.zstd",
			}, filesUnder(t, destDir), "only the converted blocks are stored, each at the mirror node's key")
			assert.Equal(t, blockContent(123), readZstd(t, filepath.Join(destDir, tt.folder, "0000/0000/0000/0000/123.blk.zstd")))
			assert.Equal(t, blockContent(1234567890123), readZstd(t, filepath.Join(destDir, tt.folder, "0000/0012/3456/7890/123.blk.zstd")))
			assert.Empty(t, filesUnder(t, dir), "the block files and their markers are removed after upload")
		})
	}
}

// TestIntegration_HieroBlockStream_RejectedFileIsKept checks that a marker with a file the layout rejects uploads
// nothing, keeps every file, and is logged as a key layout failure.
func TestIntegration_HieroBlockStream_RejectedFileIsKept(t *testing.T) {
	logs := captureLogs(t)
	dir, markers := blockFixture(t, 9)
	pending := filepath.Join(dir, "000000000000000000000000000000000009.pnd.gz")
	writeGzip(t, pending, []byte("pending"))
	destDir := t.TempDir()

	localDir, err := storage.NewLocalDir("dir-0-test", config.LocalDirConfig{Enabled: true, Path: destDir, Mode: 0o750},
		config.RetryConfig{Limit: 1}, dir)
	require.NoError(t, err)
	require.NoError(t, localDir.Initialize(context.Background(), 1))

	pc := blockProcessorConfig(t.TempDir())
	pc.FileMatcherConfigs[0].Patterns = []string{".blk.gz", ".pnd.gz"} // a misconfigured matcher
	p, err := NewProcessor("processor-0-test",
		[]Target{{Storage: localDir, Converters: gzipToZstdOnly, KeyLayout: blockLayoutConfig("", nil)}}, pc)
	require.NoError(t, err)

	errs := processMarkers(t, p, markers...)
	require.NoError(t, p.Close())

	require.NotEmpty(t, errs)
	assert.Contains(t, errs[0].Error(), "failed to compute object keys")
	assert.Empty(t, filesUnder(t, destDir), "nothing is uploaded")
	assert.Equal(t, []string{
		"000000000000000000000000000000000009.blk.gz",
		"000000000000000000000000000000000009.mf",
		"000000000000000000000000000000000009.pnd.gz",
	}, filesUnder(t, dir), "every file is kept")
	event := findEvent(logs(), KeyLayoutFailedMessage)
	require.NotNil(t, event)
	assert.Equal(t, pending, event["file"])
}
