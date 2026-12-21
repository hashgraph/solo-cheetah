package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"golang.hedera.com/solo-cheetah/pkg/sniff"
)

// Config holds the global configuration for the application.
type Config struct {
	Path        string
	Hash        string
	LastModTime time.Time

	// Log contains logging-related configuration.
	Log *logx.LoggingConfig
	// Pipelines is a list of pipeline configurations.
	Pipelines []*PipelineConfig
	// Stats contains the statistics configuration.
	Profiling *sniff.ProfilingConfig
}

// PipelineConfig holds the configuration for a single pipeline.
type PipelineConfig struct {
	Enabled bool
	// Name is the name of the pipeline.
	Name string
	// Description provides a brief description of the pipeline.
	Description string
	// Scanner contains the scanner configuration.
	Scanner *ScannerConfig
	// Processor contains the processor configuration.
	Processor *ProcessorConfig
	// StopOnError indicates whether to stop the pipeline on error. We can ignore errors with the hope that the next run will succeed.
	StopOnError bool
}

// ScannerConfig holds the configuration for the scanner.
type ScannerConfig struct {
	// Directory is the directory to scan.
	Directory string
	// Pattern is the file extension pattern to match.
	Pattern string
	// Interval specifies the scan interval (e.g., "5m").
	Interval string
	// BatchSize is the number of files to process in a batch.
	BatchSize int
}

// ProcessorConfig holds the configuration for the processor.
type ProcessorConfig struct {
	// MaxProcessors is the maximum number of concurrent processors.
	MaxProcessors int
	// Retry contains the retry configuration.
	Retry *RetryConfig
	// Storage contains the storage configuration.
	Storage *StorageConfig
	// FlushDelay specifies how long to wait to allow data files to flush before starting uploads (e.g., "150ms").
	FlushDelay string
	// BackoffDelay specifies the delay between retries for failed uploads (e.g., "100ms").
	BackoffDelay string
	// MarkerCheckConfig contains the configuration for checking marker files before starting to upload.
	MarkerCheckConfig *MarkerCheckConfig
	// FileMatcherConfigs is a list of file matcher config to apply to find files to be processed for a marker file
	FileMatcherConfigs []FileMatcherConfig
	// Conversion holds the settings for converting files before upload. It is used only when an enabled storage
	// target lists a converter (storage.<target>.converters).
	Conversion *ConversionConfig
}

// Converter IDs, as listed in storage.<target>.converters. Each one's options live under conversion.<id>.
const (
	// ConverterGzipToZstd re-compresses each ".gz" file as zstd, stored as "<name>.zstd". Its options are
	// conversion.gzipToZstd.
	ConverterGzipToZstd = "gzipToZstd"
)

// knownConverters lists every converter ID a target may name, in the order error messages show them.
var knownConverters = []string{ConverterGzipToZstd}

// Default conversion settings.
const (
	// DefaultZstdLevel is the zstd encoder level used when conversion.gzipToZstd.level is not set.
	DefaultZstdLevel = "default"
	// defaultStagingDirName is the directory, under the OS temp directory, used when conversion.stagingDir is not set.
	defaultStagingDirName = "cheetah-staging"
)

// DefaultStagingDir returns the staging directory used when conversion.stagingDir is not set: "cheetah-staging"
// under the OS temp directory ($TMPDIR, or /tmp).
func DefaultStagingDir() string {
	return filepath.Join(os.TempDir(), defaultStagingDirName)
}

// ConversionConfig holds the settings for converting files before they are uploaded.
//
// A converter is enabled per storage target, by listing its ID in storage.<target>.converters; these settings apply
// to every target in the pipeline that lists it. Each file is converted once per marker and converter, however many
// targets use the result.
type ConversionConfig struct {
	// StagingDir is the directory converted files are written to before upload. It must be outside the scanner
	// directory. Default: "cheetah-staging" under the OS temp directory ($TMPDIR, or /tmp).
	StagingDir string
	// GzipToZstd holds the options of the gzipToZstd converter.
	GzipToZstd *GzipToZstdConfig
}

// GzipToZstdConfig holds the options of the gzipToZstd converter (conversion.gzipToZstd).
type GzipToZstdConfig struct {
	// Level is the zstd encoder level: "fastest", "default", "better" or "best". Default: "default".
	Level string
}

// Key layout names and options, as set under storage.<target>.keyLayout.
const (
	// KeyLayoutHieroBlockStream is the name of the Hiero block stream key layout, storage.<target>.keyLayout.hieroBlockStream.
	KeyLayoutHieroBlockStream = "hieroBlockStream"
	// HieroBlockFolderBlock stores blocks under "<prefix>/block/", the canonical folder the mirror node reads first.
	HieroBlockFolderBlock = "block"
	// HieroBlockFolderConsensusNode stores blocks under "<prefix>/consensus-node/<nodeId>/", the per-node folder the
	// mirror node falls back to.
	HieroBlockFolderConsensusNode = "consensusNode"
)

// KeyLayoutConfig selects how a storage target names the objects it stores (storage.<target>.keyLayout). Without
// one, a file is stored under its path relative to the scanner directory. At most one layout may be set.
type KeyLayoutConfig struct {
	// HieroBlockStream stores each block file where the Hiero mirror node's importer reads it.
	HieroBlockStream *HieroBlockStreamLayoutConfig
}

// HieroBlockStreamLayoutConfig holds the options of the Hiero block stream key layout
// (storage.<target>.keyLayout.hieroBlockStream).
//
// Each file must be a converted block file, "<block number>.blk.zstd" (so the target must list the gzipToZstd
// converter). It is stored as "<prefix>/block/<split name>" or "<prefix>/consensus-node/<nodeId>/<split name>", where
// the split name is the block number zero-padded to 19 digits with a '/' after every 4 digits, then ".blk.zstd":
// block 123 is "0000/0000/0000/0000/123.blk.zstd".
type HieroBlockStreamLayoutConfig struct {
	// Folder is "block" (the canonical folder) or "consensusNode" (the per-node folder). Default: "block".
	Folder string
	// NodeId is the consensus node's numeric node ID (not its account ID), required when Folder is "consensusNode".
	NodeId *int64
}

type MarkerCheckConfig struct {
	// CheckInterval is delay between attempts to check a marker file.
	CheckInterval string
	// Maximum number of attempts to check a marker file before giving up.
	MaxAttempts int
	// Minimum size of marker files to process, in bytes. Default is 0, meaning all files are processed.
	MinSize int64
}

// RetryConfig holds the configuration for retrying failed operations.
type RetryConfig struct {
	// Limit is the maximum number of retry attempts.
	Limit int
}

// StorageConfig holds the configuration for storage backends.
type StorageConfig struct {
	// S3 contains the S3 bucket configuration.
	S3 *BucketConfig
	// GCS contains the Google Cloud Storage bucket configuration.
	GCS *BucketConfig
	// Blob contains the gocloud.dev/blob configuration for multicloud support (S3, GCS, Azure).
	Blob *BlobConfig
	// LocalDir contains the local directory configuration.
	LocalDir *LocalDirConfig
}

// storageTarget is one storage target's key under processor.storage, the converters it lists and its key layout.
type storageTarget struct {
	key        string
	enabled    bool
	converters []string
	keyLayout  *KeyLayoutConfig
}

// targets returns every configured storage target, in a fixed order.
func (s *StorageConfig) targets() []storageTarget {
	if s == nil {
		return nil
	}
	var ts []storageTarget
	if s.S3 != nil {
		ts = append(ts, storageTarget{key: "s3", enabled: s.S3.Enabled, converters: s.S3.Converters})
	}
	if s.GCS != nil {
		ts = append(ts, storageTarget{key: "gcs", enabled: s.GCS.Enabled, converters: s.GCS.Converters})
	}
	if s.Blob != nil {
		ts = append(ts, storageTarget{key: "blob", enabled: s.Blob.Enabled, converters: s.Blob.Converters,
			keyLayout: s.Blob.KeyLayout})
	}
	if s.LocalDir != nil {
		ts = append(ts, storageTarget{key: "localDir", enabled: s.LocalDir.Enabled, converters: s.LocalDir.Converters,
			keyLayout: s.LocalDir.KeyLayout})
	}
	return ts
}

// ConverterEnabled reports whether any enabled storage target lists the converter id.
func (s *StorageConfig) ConverterEnabled(id string) bool {
	for _, t := range s.targets() {
		if t.enabled && slices.Contains(t.converters, id) {
			return true
		}
	}
	return false
}

// AnyConverterEnabled reports whether any enabled storage target lists a converter.
func (s *StorageConfig) AnyConverterEnabled() bool {
	for _, t := range s.targets() {
		if t.enabled && len(t.converters) > 0 {
			return true
		}
	}
	return false
}

// BlobConfig holds the configuration for gocloud.dev/blob storage.
// The URL scheme determines the cloud provider:
//   - "s3://bucket?region=us-east-1" for AWS S3
//   - "gs://bucket" for Google Cloud Storage
//   - "azblob://container" for Azure Blob Storage
//
// Credentials are resolved automatically via each provider's default chain,
// including workload identity (EKS IRSA, GKE Workload Identity, Azure Managed Identity).
type BlobConfig struct {
	// Enabled indicates whether blob storage is enabled.
	Enabled bool
	// URL is the gocloud.dev bucket URL (e.g., "s3://my-bucket?region=us-east-1", "gs://my-bucket", "azblob://my-container").
	URL string
	// Prefix is the prefix for objects in the bucket.
	Prefix string
	// Converters lists the IDs of the converters applied to files before they are uploaded to this target (e.g.
	// ["gzipToZstd"]). Each file is converted by the first converter in the list that matches it, and uploaded as
	// found if none does. Empty by default.
	Converters []string
	// KeyLayout, when set, names this target's objects by a layout instead of by their path under the scanner
	// directory (e.g. keyLayout.hieroBlockStream). Not set by default.
	KeyLayout *KeyLayoutConfig
}

// BucketConfig holds the configuration for an S3 or GCS bucket.
type BucketConfig struct {
	// Enabled indicates whether the bucket is enabled.
	Enabled bool
	// Bucket is the name of the bucket.
	Bucket string
	// Region is the region of the bucket.
	Region string
	// Prefix is the prefix for objects in the bucket.
	Prefix string
	// Endpoint is the endpoint for the bucket.
	Endpoint string
	// AccessKey is the access key for the bucket.
	AccessKey string
	// SecretKey is the secret key for the bucket.
	SecretKey string
	// UseSSL enables SSL for the bucket connection.
	UseSSL bool
	// Converters lists the IDs of the converters applied to files before they are uploaded to this target (e.g.
	// ["gzipToZstd"]). Each file is converted by the first converter in the list that matches it, and uploaded as
	// found if none does. Empty by default.
	Converters []string
}

// LocalDirConfig holds the configuration for a local directory.
type LocalDirConfig struct {
	// Enabled indicates whether the local directory is enabled.
	Enabled bool
	// Path is the path to the local directory.
	Path string
	// Mode is the file mode for the directory.
	Mode os.FileMode
	// Converters lists the IDs of the converters applied to files before they are uploaded to this target (e.g.
	// ["gzipToZstd"]). Each file is converted by the first converter in the list that matches it, and uploaded as
	// found if none does. Empty by default.
	Converters []string
	// KeyLayout, when set, names this target's objects by a layout instead of by their path under the scanner
	// directory (e.g. keyLayout.hieroBlockStream). Not set by default.
	KeyLayout *KeyLayoutConfig
}

type FileMatcherConfig struct {
	MatcherType string
	// Patterns is a list of file patterns to process when a marker file is found.
	Patterns []string
}

// Initialize loads the configuration from the specified file and returns a new Config instance.
//
// Parameters:
//   - path: The path to the configuration file.
//
// Returns:
//   - *Config: The loaded configuration instance
//   - error: An error if the configuration cannot be loaded
func Initialize(path string) (*Config, error) {
	// Create a new config with default values
	cfg := &Config{
		Log: &logx.LoggingConfig{
			Level:          "Info",
			ConsoleLogging: true,
			ConsoleFormat:  logx.ConsoleFormatText,
			FileLogging:    false,
		},
		Pipelines: []*PipelineConfig{},
		Profiling: &sniff.ProfilingConfig{
			Enabled: false,
		},
	}

	viper.Reset()
	viper.SetConfigFile(path)
	viper.SetEnvPrefix("cheetah")
	viper.AutomaticEnv()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	if err := viper.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("failed to read configuration file: %w", err)
	}

	if err := viper.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal configuration: %w", err)
	}

	initializeNestedStructs(cfg)

	// Set values for the pipeline configuration using env vars.
	// We need this because currently viper won't override the array configuration elements using the env vars.
	err := overridePipelineConfigWithEnvVars(cfg)
	if err != nil {
		return nil, err
	}

	if err := Validate(cfg); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	stat, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("failed to stat config file: %w", err)
	}

	hash, err := fsx.FileSha256(path)
	if err != nil {
		return nil, fmt.Errorf("failed to compute config file hash: %w", err)
	}

	// Store config file metadata
	cfg.Path = path
	cfg.LastModTime = stat.ModTime()
	cfg.Hash = hash

	return cfg, nil
}

// Validate checks the configuration for any invalid values and returns an error if any issues are found.
// The log block is checked first (ValidateLogConfig), then pipeline names (ValidatePipelineNames), for every pipeline,
// enabled or not.
func Validate(cfg *Config) error {
	if err := ValidateLogConfig(cfg.Log); err != nil {
		return err
	}
	if err := ValidatePipelineNames(cfg.Pipelines); err != nil {
		return err
	}

	for i, pipeline := range cfg.Pipelines {
		if pipeline.Scanner != nil {
			// validate scanner pattern is a valid file extension
			if pipeline.Scanner.Pattern != "" && (!core.IsFileExtension(pipeline.Scanner.Pattern) || strings.ContainsAny(pipeline.Scanner.Pattern, "*?[]{}()|+^$\\")) {
				return fmt.Errorf("pipeline[%d].scanner.pattern: invalid file extension '%s'; enter extension without * or regex characters; i.e. '.rcd.gz'", i, pipeline.Scanner.Pattern)
			}

			// Validate interval is a valid duration
			if pipeline.Scanner.Interval != "" {
				if _, err := time.ParseDuration(pipeline.Scanner.Interval); err != nil {
					return fmt.Errorf("pipeline[%d].scanner.interval: invalid duration '%s': %w", i, pipeline.Scanner.Interval, err)
				}
			}

			// Validate batch_size is positive
			if pipeline.Scanner.BatchSize <= 0 {
				return fmt.Errorf("pipeline[%d].scanner.batchSize: must be positive, got %d", i, pipeline.Scanner.BatchSize)
			}
		}

		if pipeline.Processor != nil {
			// Validate max_processors is positive
			if pipeline.Processor.MaxProcessors <= 0 {
				return fmt.Errorf("pipeline[%d].processor.maxProcessors: must be positive, got %d", i, pipeline.Processor.MaxProcessors)
			}

			// Validate flush_delay is a valid duration
			if pipeline.Processor.FlushDelay != "" {
				if _, err := time.ParseDuration(pipeline.Processor.FlushDelay); err != nil {
					return fmt.Errorf("pipeline[%d].processor.flushDelay: invalid duration '%s': %w", i, pipeline.Processor.FlushDelay, err)
				}
			}

			// Validate backoff_delay is a valid duration
			if pipeline.Processor.BackoffDelay != "" {
				if _, err := time.ParseDuration(pipeline.Processor.BackoffDelay); err != nil {
					return fmt.Errorf("pipeline[%d].processor.backoffDelay: invalid duration '%s': %w", i, pipeline.Processor.BackoffDelay, err)
				}
			}

			// Validate marker check config
			if pipeline.Processor.MarkerCheckConfig != nil {
				if pipeline.Processor.MarkerCheckConfig.CheckInterval != "" {
					if _, err := time.ParseDuration(pipeline.Processor.MarkerCheckConfig.CheckInterval); err != nil {
						return fmt.Errorf("pipeline[%d].processor.markerCheckConfig.checkInterval: invalid duration '%s': %w", i, pipeline.Processor.MarkerCheckConfig.CheckInterval, err)
					}
				}

				if pipeline.Processor.MarkerCheckConfig.MaxAttempts <= 0 {
					return fmt.Errorf("pipeline[%d].processor.markerCheckConfig.maxAttempts: must be positive, got %d", i, pipeline.Processor.MarkerCheckConfig.MaxAttempts)
				}

				if pipeline.Processor.MarkerCheckConfig.MinSize < 0 {
					return fmt.Errorf("pipeline[%d].processor.markerCheckConfig.minSize: must be non-negative, got %d", i, pipeline.Processor.MarkerCheckConfig.MinSize)
				}
			}

			// Validate retry config
			if pipeline.Processor.Retry != nil && pipeline.Processor.Retry.Limit < 0 {
				return fmt.Errorf("pipeline[%d].processor.retry.limit: must be non-negative, got %d", i, pipeline.Processor.Retry.Limit)
			}

			// Validate conversion config
			if err := ValidateConversionConfig(pipeline); err != nil {
				return fmt.Errorf("pipeline[%d].processor.%w", i, err)
			}

			// Validate key layouts
			if err := ValidateKeyLayoutConfig(pipeline); err != nil {
				return fmt.Errorf("pipeline[%d].processor.%w", i, err)
			}
		}
	}

	return nil
}

func initializeNestedStructs(cfg *Config) {
	if cfg.Profiling == nil {
		cfg.Profiling = &sniff.ProfilingConfig{Enabled: false}
	}

	for _, pipeline := range cfg.Pipelines {
		if pipeline.Scanner == nil {
			pipeline.Scanner = &ScannerConfig{
				Directory: ".",
				Pattern:   "",
				Interval:  "5m", // default scan interval
				BatchSize: 10,   // default batch size
			}
		}
		if pipeline.Processor == nil {
			pipeline.Processor = &ProcessorConfig{
				MaxProcessors:      1, // default to 1 processor if not specified
				FileMatcherConfigs: []FileMatcherConfig{},
				FlushDelay:         "150ms", // default flush delay
				BackoffDelay:       "100ms", // default backoff delay
				MarkerCheckConfig: &MarkerCheckConfig{
					MinSize:       0,
					MaxAttempts:   3,
					CheckInterval: "100ms",
				},
				Retry: &RetryConfig{
					Limit: 3, // default retry limit
				},
			}
		}

		if pipeline.Processor.Retry == nil {
			pipeline.Processor.Retry = &RetryConfig{
				Limit: 3, // default retry limit
			}
		}

		if pipeline.Processor.MarkerCheckConfig == nil {
			pipeline.Processor.MarkerCheckConfig = &MarkerCheckConfig{
				MinSize:       0,
				MaxAttempts:   3,
				CheckInterval: "100ms",
			}
		}

		if pipeline.Processor.Conversion == nil {
			pipeline.Processor.Conversion = &ConversionConfig{}
		}
		if pipeline.Processor.Conversion.StagingDir == "" {
			pipeline.Processor.Conversion.StagingDir = DefaultStagingDir()
		}
		if pipeline.Processor.Conversion.GzipToZstd == nil {
			pipeline.Processor.Conversion.GzipToZstd = &GzipToZstdConfig{}
		}
		if pipeline.Processor.Conversion.GzipToZstd.Level == "" {
			pipeline.Processor.Conversion.GzipToZstd.Level = DefaultZstdLevel
		}

		if pipeline.Processor.Storage == nil {
			pipeline.Processor.Storage = &StorageConfig{}
		}
		for _, t := range pipeline.Processor.Storage.targets() {
			if t.keyLayout != nil && t.keyLayout.HieroBlockStream != nil && t.keyLayout.HieroBlockStream.Folder == "" {
				t.keyLayout.HieroBlockStream.Folder = HieroBlockFolderBlock
			}
		}
		if pipeline.Processor.Storage.S3 == nil {
			pipeline.Processor.Storage.S3 = &BucketConfig{}
		}
		if pipeline.Processor.Storage.GCS == nil {
			pipeline.Processor.Storage.GCS = &BucketConfig{}
		}
		if pipeline.Processor.Storage.Blob == nil {
			pipeline.Processor.Storage.Blob = &BlobConfig{}
		}
		if pipeline.Processor.Storage.LocalDir == nil {
			pipeline.Processor.Storage.LocalDir = &LocalDirConfig{}
		}
	}
}

// overridePipelineConfigWithEnvVars overrides pipeline configuration values with environment variables.
// We need this because currently viper won't override the array configuration elements using the env vars.
func overridePipelineConfigWithEnvVars(cfg *Config) error {
	if len(cfg.Pipelines) > 0 {
		for _, pipeline := range cfg.Pipelines {

			// set boolean fields using well-defined env vars
			booleanFields := map[string]*bool{
				"S3_ENABLED":   &pipeline.Processor.Storage.S3.Enabled,
				"S3_USE_SSL":   &pipeline.Processor.Storage.S3.UseSSL,
				"GCS_ENABLED":  &pipeline.Processor.Storage.GCS.Enabled,
				"GCS_USE_SSL":  &pipeline.Processor.Storage.GCS.UseSSL,
				"BLOB_ENABLED": &pipeline.Processor.Storage.Blob.Enabled,
			}
			for envVar, field := range booleanFields {
				if envValue := os.Getenv(envVar); envValue != "" {
					envValueBool, err := strconv.ParseBool(envValue)
					if err != nil {
						return fmt.Errorf("invalid value for %s: %s", envVar, envValue)
					} else {
						*field = envValueBool
					}
				}
			}

			overrideBucketConfigWithEnv(pipeline.Processor.Storage.S3)
			overrideBucketConfigWithEnv(pipeline.Processor.Storage.GCS)
			overrideBlobConfigWithEnv(pipeline.Processor.Storage.Blob)
		}
	}

	return nil
}

// overrideBucketConfigWithEnv overrides bucket configuration values with environment variables.
func overrideBucketConfigWithEnv(bucket *BucketConfig) {
	if bucket == nil {
		return
	}

	bucket.Bucket = overrideWithEnv(bucket.Bucket)
	bucket.Region = overrideWithEnv(bucket.Region)
	bucket.Prefix = overrideWithEnv(bucket.Prefix)
	bucket.Endpoint = overrideWithEnv(bucket.Endpoint)
	bucket.AccessKey = overrideWithEnv(bucket.AccessKey)
	bucket.SecretKey = overrideWithEnv(bucket.SecretKey)

	// convert http or https in Endpoint to use_ssl boolean
	if bucket.Endpoint != "" {
		if strings.HasPrefix(bucket.Endpoint, "https://") {
			bucket.Endpoint = strings.TrimPrefix(bucket.Endpoint, "https://")
			bucket.UseSSL = true
		} else if strings.HasPrefix(bucket.Endpoint, "http://") {
			bucket.Endpoint = strings.TrimPrefix(bucket.Endpoint, "http://")
			bucket.UseSSL = false
		}
	}
}

// overrideWithEnv overrides configuration values with environment variables.
func overrideWithEnv(value string) string {
	if envValue := os.Getenv(value); envValue != "" {
		return envValue
	}
	return value
}

// overrideBlobConfigWithEnv overrides blob configuration values with environment variables.
func overrideBlobConfigWithEnv(blob *BlobConfig) {
	if blob == nil {
		return
	}

	blob.URL = overrideWithEnv(blob.URL)
	blob.Prefix = overrideWithEnv(blob.Prefix)
}
