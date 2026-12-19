package processor

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"

	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

const (
	// gzipExtension marks a file for gzip-to-zstd conversion. The match is case-sensitive, as stream files are
	// written in lower case.
	gzipExtension = ".gz"
	// zstdExtension replaces gzipExtension in the name a converted file is stored under.
	zstdExtension = ".zstd"
)

func init() {
	RegisterConverter(config.ConverterGzipToZstd, newGzipToZstdConverter)
}

// gzipToZstdConverter re-compresses gzip files as zstd. It converts each file ending in ".gz", which is stored under
// its original name with ".gz" replaced by ".zstd".
//
// It reuses one gzip reader and one zstd encoder, so it is not safe for concurrent use (see Converter). The encoder
// runs single-threaded, which keeps its memory bounded and its output deterministic for a given input and level; the
// blob backend relies on that to skip re-uploading an object whose MD5 already matches.
//
// The output is deterministic only for one version of github.com/klauspost/compress: the library does not promise
// identical bytes across releases, so a version bump can change a converted file's bytes and its MD5. A marker that is
// retried across a bump is then re-uploaded instead of skipped, overwriting the object with the same decompressed
// content. Markers uploaded before the bump are not affected: their originals are already removed.
type gzipToZstdConverter struct {
	dir     string
	level   zstd.EncoderLevel
	encoder *zstd.Encoder
	gz      *gzip.Reader
}

// newGzipToZstdConverter creates a gzip-to-zstd converter staging in dir, at the level in conversion.gzipToZstd
// (config.DefaultZstdLevel when unset).
func newGzipToZstdConverter(dir string, cfg *config.ConversionConfig) (Converter, error) {
	level := config.DefaultZstdLevel
	if cfg.GzipToZstd != nil && cfg.GzipToZstd.Level != "" {
		level = cfg.GzipToZstd.Level
	}
	ok, encoderLevel := zstd.EncoderLevelFromString(level)
	if !ok {
		return nil, fmt.Errorf("invalid zstd level %q", level)
	}

	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(encoderLevel), zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, fmt.Errorf("create zstd encoder: %w", err)
	}

	return &gzipToZstdConverter{dir: dir, level: encoderLevel, encoder: encoder}, nil
}

// ID returns config.ConverterGzipToZstd.
func (c *gzipToZstdConverter) ID() string { return config.ConverterGzipToZstd }

// Matches reports whether path ends in ".gz".
func (c *gzipToZstdConverter) Matches(path string) bool {
	return strings.HasSuffix(path, gzipExtension)
}

// Convert re-compresses the gzip file at path as zstd into the staging directory. The candidate reads the staged
// file and is stored under path with ".gz" replaced by ".zstd".
func (c *gzipToZstdConverter) Convert(ctx context.Context, path string) (core.UploadCandidate, error) {
	staged, err := c.gzipToZstd(ctx, path)
	if err != nil {
		return core.UploadCandidate{}, err
	}
	return core.UploadCandidate{
		Src:  staged,
		Name: strings.TrimSuffix(path, gzipExtension) + zstdExtension,
	}, nil
}

// Close closes the gzip reader and releases the encoder. The converter must not be used afterward.
//
// The gzip reader's Close only returns the last stream's read error (it doesn't close the file, which gzipToZstd
// closes itself), and gzipToZstd has already returned that error for the file it belongs to, so it is ignored here
// rather than reported again as a failure to close.
func (c *gzipToZstdConverter) Close() error {
	if c.gz != nil {
		_ = c.gz.Close()
	}
	if c.encoder != nil {
		return c.encoder.Close()
	}
	return nil
}

// gzipToZstd decompresses the gzip file src and writes it, zstd-compressed, to a new file in the staging directory,
// returning that file's path. The gzip trailer's CRC-32 and size are checked, so a truncated or corrupt source fails
// instead of producing a staged file. On error the partial staged file is removed.
func (c *gzipToZstdConverter) gzipToZstd(ctx context.Context, src string) (_ string, err error) {
	in, err := os.Open(src)
	if err != nil {
		return "", fmt.Errorf("open %s for conversion: %w", src, err)
	}
	defer fsx.CloseFile(in)

	r := newContextReader(ctx, in)
	if c.gz == nil {
		c.gz, err = gzip.NewReader(r)
	} else {
		err = c.gz.Reset(r)
	}
	if err != nil {
		return "", fmt.Errorf("read gzip header of %s: %w", src, err)
	}

	out, err := CreateStagedFile(c.dir, zstdExtension)
	if err != nil {
		return "", fmt.Errorf("create staged file for %s: %w", src, err)
	}
	// Keep the path in its own variable: `return "", err` clears the named result before the deferred cleanup runs.
	stagedPath := out.Name()
	defer func() {
		if err != nil {
			_ = out.Close()
			_ = os.Remove(stagedPath)
		}
	}()

	c.encoder.Reset(out)
	if _, err = io.Copy(c.encoder, c.gz); err != nil {
		return "", fmt.Errorf("convert %s to zstd: %w", src, err)
	}
	if err = c.encoder.Close(); err != nil {
		return "", fmt.Errorf("finish zstd stream for %s: %w", src, err)
	}
	if err = out.Close(); err != nil {
		return "", fmt.Errorf("close staged file for %s: %w", src, err)
	}

	logx.As().Debug().
		Str("src", src).
		Str("staged", stagedPath).
		Str("zstd_level", c.level.String()).
		Msg("Converted gzip file to zstd")

	return stagedPath, nil
}
