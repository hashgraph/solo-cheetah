package config

import (
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pkg/errors"
)

// ValidateBucketConfig validates the S3 bucket configuration.
//
// Parameters:
//   - bucketConfig: The configuration to validate.
//
// Returns:
//   - An error if any required field is missing, otherwise nil.
func ValidateBucketConfig(bucketConfig BucketConfig) error {
	if bucketConfig.AccessKey == "" {
		return errors.New("missing AccessKey in configuration")
	}
	if bucketConfig.SecretKey == "" {
		return errors.New("missing SecretKey in configuration")
	}
	if bucketConfig.Bucket == "" {
		return errors.New("missing Bucket in configuration")
	}
	if bucketConfig.Region == "" {
		return errors.New("missing Region in configuration")
	}
	if bucketConfig.Endpoint == "" {
		return errors.New("missing Endpoint in configuration")
	}
	return nil
}

// validBlobSchemes defines the URL schemes supported by gocloud.dev/blob.
var validBlobSchemes = map[string]bool{
	"s3":     true,
	"gs":     true,
	"azblob": true,
}

// ValidateBlobConfig validates the gocloud.dev/blob configuration.
func ValidateBlobConfig(blobConfig BlobConfig) error {
	if blobConfig.URL == "" {
		return errors.New("missing URL in blob configuration")
	}

	u, err := url.Parse(blobConfig.URL)
	if err != nil {
		return fmt.Errorf("invalid blob URL %q: %w", blobConfig.URL, err)
	}

	if !validBlobSchemes[u.Scheme] {
		return fmt.Errorf("unsupported blob URL scheme %q: must be one of s3, gs, azblob", u.Scheme)
	}

	return nil
}

// validZstdLevels are the zstd encoder levels accepted by conversion.gzipToZstd.level.
var validZstdLevels = map[string]bool{
	"fastest": true,
	"default": true,
	"better":  true,
	"best":    true,
}

// ValidateConversionConfig validates a pipeline's converter lists and conversion settings. Every target's
// converters list is checked, even on a disabled target, so enabling the target later can't introduce an error. The
// conversion block is checked only when an enabled target lists a converter, and a converter's options only when an
// enabled target lists that converter, so an unused or defaulted block never fails a config. Errors name the key under
// "processor.".
//
// The staging directory must be outside the scanner directory: converted files written inside it could be matched by
// the file matchers and uploaded or removed as if they were stream files.
func ValidateConversionConfig(pipeline *PipelineConfig) error {
	if pipeline == nil || pipeline.Processor == nil {
		return nil
	}
	storage := pipeline.Processor.Storage

	for _, t := range storage.targets() {
		if err := validateConverterList(t.converters); err != nil {
			return fmt.Errorf("storage.%s.%w", t.key, err)
		}
	}

	if !storage.AnyConverterEnabled() {
		return nil
	}

	conv := pipeline.Processor.Conversion
	if conv == nil {
		return errors.New("conversion: missing configuration")
	}

	if conv.StagingDir == "" {
		return errors.New("conversion.stagingDir: must not be empty")
	}

	if pipeline.Scanner != nil && pipeline.Scanner.Directory != "" {
		inside, err := isWithin(pipeline.Scanner.Directory, conv.StagingDir)
		if err != nil {
			return fmt.Errorf("conversion.stagingDir: %w", err)
		}
		if inside {
			return fmt.Errorf("conversion.stagingDir: %q must be outside the scanner directory %q",
				conv.StagingDir, pipeline.Scanner.Directory)
		}
	}

	if storage.ConverterEnabled(ConverterGzipToZstd) {
		if conv.GzipToZstd == nil {
			return errors.New("conversion.gzipToZstd: missing configuration")
		}
		if !validZstdLevels[strings.ToLower(conv.GzipToZstd.Level)] {
			return fmt.Errorf("conversion.gzipToZstd.level: invalid level %q; must be one of fastest, default, better, best",
				conv.GzipToZstd.Level)
		}
	}

	return nil
}

// validateConverterList checks that a target's converters list names known converters, each at most once.
func validateConverterList(ids []string) error {
	seen := make(map[string]bool, len(ids))
	for i, id := range ids {
		if !slices.Contains(knownConverters, id) {
			return fmt.Errorf("converters[%d]: unknown converter %q; must be one of %s",
				i, id, strings.Join(knownConverters, ", "))
		}
		if seen[id] {
			return fmt.Errorf("converters[%d]: converter %q is listed more than once", i, id)
		}
		seen[id] = true
	}
	return nil
}

// isWithin reports whether path is dir or a descendant of it, comparing absolute, cleaned paths.
func isWithin(dir, path string) (bool, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false, fmt.Errorf("resolve %q: %w", dir, err)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false, fmt.Errorf("resolve %q: %w", path, err)
	}

	rel, err := filepath.Rel(absDir, absPath)
	if err != nil {
		return false, nil // no relative path (e.g. different volumes on Windows): not within
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))), nil
}
