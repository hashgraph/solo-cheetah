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

// MaxPipelineNameLength is the maximum length, in characters, of a pipeline name.
const MaxPipelineNameLength = 63

// Sentinel errors returned (wrapped with the pipeline index and name) when a pipeline name is rejected.
// Match them with errors.Is.
var (
	// ErrPipelineNameEmpty means the pipeline name is missing or empty.
	ErrPipelineNameEmpty = errors.New("pipeline name must not be empty")
	// ErrPipelineNameTooLong means the pipeline name is longer than MaxPipelineNameLength characters.
	ErrPipelineNameTooLong = fmt.Errorf("pipeline name must be at most %d characters", MaxPipelineNameLength)
	// ErrPipelineNameInvalidChars means the pipeline name has a character outside [A-Za-z0-9._-].
	ErrPipelineNameInvalidChars = errors.New("pipeline name may only contain letters, digits, '.', '_' and '-'")
	// ErrPipelineNameInvalidStart means the pipeline name does not start with a letter or a digit.
	ErrPipelineNameInvalidStart = errors.New("pipeline name must start with a letter or a digit")
	// ErrPipelineNameDotDot means the pipeline name contains "..".
	ErrPipelineNameDotDot = errors.New("pipeline name must not contain '..'")
	// ErrPipelineNameDuplicate means two pipelines share the same name.
	ErrPipelineNameDuplicate = errors.New("pipeline name must be unique")
)

// ValidatePipelineName checks a single pipeline name against the naming rule: non-empty, at most
// MaxPipelineNameLength characters, matching ^[A-Za-z0-9][A-Za-z0-9._-]*$, and not containing "..".
// Pipeline names end up in component IDs, log fields and the processor staging directory, so the
// rule keeps them safe as path segments and free of characters that would collide once sanitized.
//
// Returns one of the ErrPipelineName* sentinel errors, unwrapped, or nil.
func ValidatePipelineName(name string) error {
	if name == "" {
		return ErrPipelineNameEmpty
	}
	if len(name) > MaxPipelineNameLength {
		return ErrPipelineNameTooLong
	}
	for i := 0; i < len(name); i++ {
		if !isPipelineNameChar(name[i]) {
			return ErrPipelineNameInvalidChars
		}
	}
	if !isASCIIAlphanumeric(name[0]) {
		return ErrPipelineNameInvalidStart
	}
	if strings.Contains(name, "..") {
		return ErrPipelineNameDotDot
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

// ValidatePipelineNames checks every pipeline name with ValidatePipelineName and checks that names
// are unique (case-sensitive). Enabled and disabled pipelines are checked alike, so enabling a
// pipeline later cannot introduce a collision.
//
// The returned error wraps one of the ErrPipelineName* sentinels with the pipeline index and name,
// e.g. `pipeline[1].name "a/b": pipeline name may only contain letters, digits, '.', '_' and '-'`.
func ValidatePipelineNames(pipelines []*PipelineConfig) error {
	seen := make(map[string]int, len(pipelines))
	for i, pipeline := range pipelines {
		if pipeline == nil {
			continue
		}
		if err := ValidatePipelineName(pipeline.Name); err != nil {
			return fmt.Errorf("pipeline[%d].name %q: %w", i, pipeline.Name, err)
		}
		if first, ok := seen[pipeline.Name]; ok {
			return fmt.Errorf("pipeline[%d].name %q: %w, already used by pipeline[%d]", i, pipeline.Name, ErrPipelineNameDuplicate, first)
		}
		seen[pipeline.Name] = i
	}
	return nil
}

// isPipelineNameChar reports whether c is allowed anywhere in a pipeline name.
func isPipelineNameChar(c byte) bool {
	return isASCIIAlphanumeric(c) || c == '.' || c == '_' || c == '-'
}

// isASCIIAlphanumeric reports whether c is an ASCII letter or digit.
func isASCIIAlphanumeric(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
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
