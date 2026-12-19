package processor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"

	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

const (
	// gzipExtension marks a candidate file for gzip-to-zstd conversion. The match is case-sensitive, as stream files
	// are written in lower case.
	gzipExtension = ".gz"
	// zstdExtension replaces gzipExtension in the name a converted file is stored under.
	zstdExtension = ".zstd"
	// stagedFilePattern names converted files in the staging directory (os.CreateTemp pattern). Only files matching it
	// are removed as stale when a processor starts.
	stagedFilePattern = "cheetah-*" + zstdExtension
	// stagingDirMode is the mode of the per-processor staging directory.
	stagingDirMode = 0o750
)

// converter re-compresses gzip files as zstd into a staging directory before upload.
//
// A converter reuses one gzip reader and one zstd encoder, so it is not safe for concurrent use: each processor owns
// one, and the processor's upload loop converts one file at a time. The encoder runs single-threaded, which keeps its
// memory bounded and its output deterministic for a given input and level; the blob backend relies on that to skip
// re-uploading an object whose MD5 already matches.
//
// The output is deterministic only for one version of github.com/klauspost/compress: the library does not promise
// identical bytes across releases, so a version bump can change a converted file's bytes and its MD5. A marker that is
// retried across a bump is then re-uploaded instead of skipped, overwriting the object with the same decompressed
// content. Markers uploaded before the bump are not affected: their originals are already removed.
type converter struct {
	dir     string
	level   zstd.EncoderLevel
	encoder *zstd.Encoder
	gz      *gzip.Reader
}

// newConverter creates a converter writing to dir, which it creates if needed. Staged files left in dir by a previous
// run (a crash, or a shutdown mid-upload) are removed. dir must belong to a single processor.
func newConverter(dir string, level string) (*converter, error) {
	ok, encoderLevel := zstd.EncoderLevelFromString(level)
	if !ok {
		return nil, fmt.Errorf("invalid zstd level %q", level)
	}

	if err := os.MkdirAll(dir, stagingDirMode); err != nil {
		return nil, fmt.Errorf("create staging directory %s: %w", dir, err)
	}

	stale, err := filepath.Glob(filepath.Join(dir, stagedFilePattern))
	if err != nil {
		return nil, fmt.Errorf("list stale staged files in %s: %w", dir, err)
	}
	for _, f := range stale {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("remove stale staged file %s: %w", f, err)
		}
	}

	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(encoderLevel), zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, fmt.Errorf("create zstd encoder: %w", err)
	}

	return &converter{dir: dir, level: encoderLevel, encoder: encoder}, nil
}

// Close closes the gzip reader and releases the encoder. The converter must not be used afterward.
//
// The gzip reader's Close only returns the last stream's read error (it doesn't close the file, which gzipToZstd
// closes itself), and gzipToZstd has already returned that error for the file it belongs to, so it is ignored here
// rather than reported again as a failure to close.
func (c *converter) Close() error {
	if c.gz != nil {
		_ = c.gz.Close()
	}
	if c.encoder != nil {
		return c.encoder.Close()
	}
	return nil
}

// convertCandidates returns the candidates to upload to a target that converts gzip to zstd, and the staged files
// the caller must remove once every upload has finished.
//
// Each path ending in ".gz" is converted into the staging directory: its candidate reads the staged file, is stored
// under the original name with ".gz" replaced by ".zstd", and keeps the original as its Origin, so the original is
// removed after a successful upload. Any other path is uploaded as found. On error, every file staged so far is
// removed and none is returned.
func (c *converter) convertCandidates(ctx context.Context, paths []string) ([]core.UploadCandidate, []string, error) {
	candidates := make([]core.UploadCandidate, 0, len(paths))
	var staged []string

	for _, path := range paths {
		if !strings.HasSuffix(path, gzipExtension) {
			candidates = append(candidates, core.NewUploadCandidate(path))
			continue
		}

		dst, err := c.gzipToZstd(ctx, path)
		if err != nil {
			removeStaged(staged)
			return nil, nil, &conversionError{Src: path, Err: err}
		}

		staged = append(staged, dst)
		candidates = append(candidates, core.UploadCandidate{
			Src:    dst,
			Name:   strings.TrimSuffix(path, gzipExtension) + zstdExtension,
			Origin: path,
		})
	}

	return candidates, staged, nil
}

// gzipToZstd decompresses the gzip file src and writes it, zstd-compressed, to a new file in the staging directory,
// returning that file's path. The gzip trailer's CRC-32 and size are checked, so a truncated or corrupt source fails
// instead of producing a staged file. On error the partial staged file is removed.
func (c *converter) gzipToZstd(ctx context.Context, src string) (_ string, err error) {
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

	out, err := os.CreateTemp(c.dir, stagedFilePattern)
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

// conversionError reports the source file a conversion failed on, so the processor can log it as its own field.
type conversionError struct {
	// Src is the file that could not be converted.
	Src string
	// Err is the cause.
	Err error
}

// Error returns the cause's message, which already names the file.
func (e *conversionError) Error() string { return e.Err.Error() }

// Unwrap returns the cause.
func (e *conversionError) Unwrap() error { return e.Err }

// removeStaged deletes staged files, logging (not returning) failures: a leftover file is removed when the
// processor next starts.
func removeStaged(paths []string) {
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			logx.As().Warn().Err(err).Str("staged", p).Msg("Failed to remove staged file")
		}
	}
}

// contextReader wraps an io.Reader and checks for context cancellation before each read, so a long conversion stops
// when the pipeline does.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func newContextReader(ctx context.Context, r io.Reader) *contextReader {
	return &contextReader{ctx: ctx, r: r}
}

// Read returns the context's error once it is done, and otherwise reads from the wrapped reader.
func (cr *contextReader) Read(p []byte) (int, error) {
	select {
	case <-cr.ctx.Done():
		return 0, cr.ctx.Err()
	default:
		return cr.r.Read(p)
	}
}
