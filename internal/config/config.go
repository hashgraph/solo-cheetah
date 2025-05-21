package config

import (
	"fmt"
	"github.com/spf13/viper"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"golang.hedera.com/solo-cheetah/pkg/sniff"
	"os"
	"strings"
)

// Config holds the global configuration for the application.
type Config struct {
	// Log contains logging-related configuration.
	Log *logx.LoggingConfig
	// Pipelines is a list of pipeline configurations.
	Pipelines []*PipelineConfig
	// Stats contains the statistics configuration.
	Profiling *sniff.ProfilingConfig
}

// PipelineConfig holds the configuration for a single pipeline.
type PipelineConfig struct {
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
	// FileExtensions is a list of file extensions to process.
	FileExtensions []string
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
	// LocalDir contains the local directory configuration.
	LocalDir *LocalDirConfig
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
}

// LocalDirConfig holds the configuration for a local directory.
type LocalDirConfig struct {
	// Enabled indicates whether the local directory is enabled.
	Enabled bool
	// Path is the path to the local directory.
	Path string
	// Mode is the file mode for the directory.
	Mode os.FileMode
}

var config = Config{
	Log: &logx.LoggingConfig{
		Level:          "Info",
		ConsoleLogging: true,
		FileLogging:    false,
	},
	Pipelines: []*PipelineConfig{},
	Profiling: &sniff.ProfilingConfig{
		Enabled: false,
	},
}

// Initialize loads the configuration from the specified file.
//
// Parameters:
//   - path: The path to the configuration file.
//
// Returns:
//   - An error if the configuration cannot be loaded.
func Initialize(path string) error {
	viper.Reset()
	viper.SetConfigFile(path)
	viper.SetEnvPrefix("cheetah")
	viper.AutomaticEnv()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	if err := viper.ReadInConfig(); err != nil {
		return fmt.Errorf("failed to read configuration file: %w", err)
	}

	if err := viper.Unmarshal(&config); err != nil {
		return fmt.Errorf("failed to unmarshal configuration: %w", err)
	}

	initializeNestedStructs()
	overrideWithEnvVars()

	return nil
}

// initializeNestedStructs ensures all nested structs are initialized.
func initializeNestedStructs() {
	for _, pipeline := range config.Pipelines {
		if pipeline.Scanner == nil {
			pipeline.Scanner = &ScannerConfig{}
		}
		if pipeline.Processor == nil {
			pipeline.Processor = &ProcessorConfig{}
		}
		if pipeline.Processor.Storage == nil {
			pipeline.Processor.Storage = &StorageConfig{}
		}
		if pipeline.Processor.Storage.S3 == nil {
			pipeline.Processor.Storage.S3 = &BucketConfig{}
		}
		if pipeline.Processor.Storage.GCS == nil {
			pipeline.Processor.Storage.GCS = &BucketConfig{}
		}
		if pipeline.Processor.Storage.LocalDir == nil {
			pipeline.Processor.Storage.LocalDir = &LocalDirConfig{}
		}
	}
}

// overrideWithEnvVars loops through pipelines and delegates the task of overriding
// bucket-specific storage configurations (S3 and GCS) with environment variables.
func overrideWithEnvVars() {
	for _, pipeline := range config.Pipelines {
		overrideBucketConfigWithEnv(pipeline.Processor.Storage.S3)
		overrideBucketConfigWithEnv(pipeline.Processor.Storage.GCS)
	}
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
}

// overrideWithEnv overrides a single configuration value with an environment variable if it is set.
func overrideWithEnv(value string) string {
	if envValue := os.Getenv(value); envValue != "" {
		return envValue
	}
	return value
}

// Get returns the loaded configuration.
//
// Returns:
//   - The global configuration.
func Get() Config {
	return config
}

func Set(c *Config) {
	config = *c
}
