package config

import (
	"github.com/stretchr/testify/require"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInitialize(t *testing.T) {
	// Create a temporary configuration file
	tempDir := t.TempDir()
	configFile := filepath.Join(tempDir, "config.yaml")
	err := os.WriteFile(configFile, []byte(`
log:
  level: "Debug"
pipelines:
  - name: "TestPipeline"
    description: "A test pipeline"
    scanner:
      directory: "/test/dir"
      pattern: ".txt"
      interval: "5m"
      batchSize: 10
    processor:
      maxProcessors: 5
      fileExtensions: [".txt", ".data"]
      storage:
        s3:
          enabled: "true"
          bucket: "S3_BUCKET"
          endpoint: "S3_ENDPOINT"
          prefix: "S3_BUCKET_PREFIX"
          region: "S3_REGION"
          accessKey: "S3_ACCESS_KEY"
          secretKey: "S3_SECRET_KEY"
        gcs:
          enabled: true
          bucket: "gcs-bucket"
          endpoint: "storage.google.com"
          prefix: "GCS_BUCKET_PREFIX"
          region: "S3_REGION"
          accessKey: "S3_ACCESS_KEY"
          secretKey: "S3_SECRET_KEY"
`), 0644)
	assert.NoError(t, err)

	// Test valid initialization
	err = Initialize(configFile)
	require.NoError(t, err)
	assert.Equal(t, "Debug", config.Log.Level)
	assert.Equal(t, 1, len(config.Pipelines))
	assert.Equal(t, "TestPipeline", config.Pipelines[0].Name)
	assert.Equal(t, "/test/dir", config.Pipelines[0].Scanner.Directory)
	assert.Equal(t, "S3_ACCESS_KEY", config.Pipelines[0].Processor.Storage.S3.AccessKey)

	_ = os.Setenv("S3_BUCKET", "bucket")
	_ = os.Setenv("S3_BUCKET_PREFIX", "bucket-prefix")
	_ = os.Setenv("CHEETAH_LOG_LEVEL", "Warn")
	_ = os.Setenv("S3_BUCKET_PREFIX2", "bucket-prefix")
	_ = os.Setenv("S3_ENDPOINT", "localhost:9000")
	_ = os.Setenv("S3_REGION", "region")
	_ = os.Setenv("S3_ACCESS_KEY", "test")
	_ = os.Setenv("S3_SECRET_KEY", "secret")
	assert.NoError(t, err)
	err = Initialize(configFile)
	assert.NoError(t, err)
	assert.Equal(t, "Warn", config.Log.Level)
	assert.Equal(t, "bucket", config.Pipelines[0].Processor.Storage.S3.Bucket)
	assert.Equal(t, "bucket-prefix", config.Pipelines[0].Processor.Storage.S3.Prefix)
	assert.Equal(t, "region", config.Pipelines[0].Processor.Storage.S3.Region)
	assert.Equal(t, "localhost:9000", config.Pipelines[0].Processor.Storage.S3.Endpoint)
	assert.Equal(t, "test", config.Pipelines[0].Processor.Storage.S3.AccessKey)
	assert.Equal(t, "secret", config.Pipelines[0].Processor.Storage.S3.SecretKey)
	assert.Equal(t, true, config.Pipelines[0].Processor.Storage.S3.Enabled)
	assert.Equal(t, true, config.Pipelines[0].Processor.Storage.GCS.Enabled)
	assert.Equal(t, "gcs-bucket", config.Pipelines[0].Processor.Storage.GCS.Bucket)
	assert.Equal(t, "GCS_BUCKET_PREFIX", config.Pipelines[0].Processor.Storage.GCS.Prefix)
	assert.Equal(t, "storage.google.com", config.Pipelines[0].Processor.Storage.GCS.Endpoint)

	// Test invalid initialization
	err = Initialize("/invalid/path")
	assert.Error(t, err)
}

func TestGet(t *testing.T) {
	// Set a mock configuration
	mockConfig := Config{
		Log: &logx.LoggingConfig{
			Level: "Info",
		},
		Pipelines: []*PipelineConfig{
			{
				Name: "MockPipeline",
			},
		},
	}
	Set(&mockConfig)

	// Test Get function
	result := Get()
	assert.Equal(t, "Info", result.Log.Level)
	assert.Equal(t, 1, len(result.Pipelines))
	assert.Equal(t, "MockPipeline", result.Pipelines[0].Name)
}

func TestSet(t *testing.T) {
	// Create a new configuration
	newConfig := Config{
		Log: &logx.LoggingConfig{
			Level: "Error",
		},
		Pipelines: []*PipelineConfig{
			{
				Name: "NewPipeline",
			},
		},
	}

	// Set the new configuration
	Set(&newConfig)

	// Verify the configuration was updated
	assert.Equal(t, "Error", config.Log.Level)
	assert.Equal(t, 1, len(config.Pipelines))
	assert.Equal(t, "NewPipeline", config.Pipelines[0].Name)
}
