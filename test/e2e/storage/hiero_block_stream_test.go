package storage

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"
	_ "gocloud.dev/blob/s3blob"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/matcher"
	"golang.hedera.com/solo-cheetah/internal/processor"
	"golang.hedera.com/solo-cheetah/internal/storage"
)

// TestBlob_HieroBlockStream runs a processor over fake block files, named and laid out as a consensus node writes
// them, through the gzipToZstd converter and the hieroBlockStream key layout into a blob bucket, then lists the bucket
// and checks every object key is exactly the one the Hiero mirror node's importer reads.
//
// Uses BLOB_URL (defaults to local MinIO: task run:minio-local, then task setup:minio).
func TestBlob_HieroBlockStream(t *testing.T) {
	blobURL := os.Getenv("BLOB_URL")
	if blobURL == "" {
		blobURL = "s3://cheetah?region=us-east-1&endpoint=http://localhost:9000&use_path_style=true&disable_https=true"
	}
	// A prefix of its own, standing in for the mirror node's network folder, so the listing sees only this run.
	network := "e2e-blocks-" + strconv.FormatInt(time.Now().UnixNano(), 10)

	for _, tt := range []struct {
		name   string
		layout *config.HieroBlockStreamLayoutConfig
		folder string
	}{
		{"canonical folder", &config.HieroBlockStreamLayoutConfig{Folder: config.HieroBlockFolderBlock}, "block"},
		{"consensus node folder", &config.HieroBlockStreamLayoutConfig{Folder: config.HieroBlockFolderConsensusNode,
			NodeId: func() *int64 { v := int64(0); return &v }()}, "consensus-node/0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			numbers := []int64{0, 123, 1234567890123}
			blockDir := filepath.Join(t.TempDir(), "block-0.0.3")
			markers := writeBlocks(t, blockDir, numbers)

			blobCfg := config.BlobConfig{
				Enabled:    true,
				URL:        blobURL,
				Prefix:     network,
				Converters: []string{config.ConverterGzipToZstd},
				KeyLayout:  &config.KeyLayoutConfig{HieroBlockStream: tt.layout},
			}
			b, err := storage.NewBlob(ctx, "blob-blocks", blobCfg, blockDir)
			require.NoError(t, err)
			require.NoError(t, b.Initialize(ctx, 1))
			defer func() { _ = b.Close() }()

			p, err := processor.NewProcessor("processor-0-blocks",
				[]processor.Target{{Storage: b, Converters: blobCfg.Converters, KeyLayout: blobCfg.KeyLayout}},
				&config.ProcessorConfig{
					FlushDelay:        "0ms",
					BackoffDelay:      "1ms",
					MarkerCheckConfig: &config.MarkerCheckConfig{CheckInterval: "1ms", MaxAttempts: 1},
					FileMatcherConfigs: []config.FileMatcherConfig{
						{MatcherType: matcher.FileMatcherBasic, Patterns: []string{".blk.gz"}},
					},
					Conversion: &config.ConversionConfig{
						StagingDir: t.TempDir(),
						GzipToZstd: &config.GzipToZstdConfig{Level: config.DefaultZstdLevel},
					},
				})
			require.NoError(t, err)

			ch := make(chan core.ScannerResult, len(markers))
			for _, m := range markers {
				info, err := os.Stat(m)
				require.NoError(t, err)
				ch <- core.ScannerResult{Path: m, Info: info}
			}
			close(ch)
			ech := make(chan error, 10)
			p.Process(ctx, ch, ech)
			close(ech)
			for err := range ech {
				require.NoError(t, err)
			}
			require.NoError(t, p.Close())

			bucket, err := blob.OpenBucket(ctx, blobURL)
			require.NoError(t, err)
			defer func() { _ = bucket.Close() }()

			prefix := network + "/" + tt.folder + "/"
			keys := listKeys(t, ctx, bucket, prefix)
			t.Cleanup(func() {
				for _, k := range keys {
					_ = bucket.Delete(context.Background(), k)
				}
			})

			assert.Equal(t, []string{
				prefix + "0000/0000/0000/0000/000.blk.zstd",
				prefix + "0000/0000/0000/0000/123.blk.zstd",
				prefix + "0000/0012/3456/7890/123.blk.zstd",
			}, keys)

			// The object is the zstd re-compression of the node's gzipped block.
			obj, err := bucket.ReadAll(ctx, prefix+"0000/0012/3456/7890/123.blk.zstd")
			require.NoError(t, err)
			dec, err := zstd.NewReader(bytes.NewReader(obj))
			require.NoError(t, err)
			defer dec.Close()
			got, err := io.ReadAll(dec)
			require.NoError(t, err)
			assert.Equal(t, fakeBlock(1234567890123), got)

			entries, err := os.ReadDir(blockDir)
			require.NoError(t, err)
			assert.Empty(t, entries, "the block files and markers are removed after upload")
		})
	}
}

// writeBlocks writes, in dir, "<36-digit number>.blk.gz" and an empty "<36-digit number>.mf" marker per block number,
// as a consensus node does, and returns the markers.
func writeBlocks(t *testing.T, dir string, numbers []int64) []string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o750))
	var markers []string
	for _, n := range numbers {
		s := strconv.FormatInt(n, 10)
		base := filepath.Join(dir, strings.Repeat("0", 36-len(s))+s)

		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, err := zw.Write(fakeBlock(n))
		require.NoError(t, err)
		require.NoError(t, zw.Close())
		require.NoError(t, os.WriteFile(base+".blk.gz", buf.Bytes(), 0o600))
		require.NoError(t, os.WriteFile(base+".mf", nil, 0o600))
		markers = append(markers, base+".mf")
	}
	return markers
}

// fakeBlock is a fake block's contents.
func fakeBlock(n int64) []byte {
	return []byte("block " + strconv.FormatInt(n, 10) + " " + strings.Repeat("item ", 64))
}

// listKeys returns every object key under prefix, sorted.
func listKeys(t *testing.T, ctx context.Context, bucket *blob.Bucket, prefix string) []string {
	t.Helper()
	var keys []string
	it := bucket.List(&blob.ListOptions{Prefix: prefix})
	for {
		obj, err := it.Next(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		keys = append(keys, obj.Key)
	}
	sort.Strings(keys)
	return keys
}
