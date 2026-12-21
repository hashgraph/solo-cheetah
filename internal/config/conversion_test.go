package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// conversionPipeline returns a pipeline whose blob target lists the gzipToZstd converter, scanning scannerDir and
// staging in stagingDir at level.
func conversionPipeline(scannerDir, stagingDir, level string) *PipelineConfig {
	return &PipelineConfig{
		Scanner: &ScannerConfig{Directory: scannerDir, BatchSize: 1},
		Processor: &ProcessorConfig{
			MaxProcessors: 1,
			Conversion: &ConversionConfig{
				StagingDir: stagingDir,
				GzipToZstd: &GzipToZstdConfig{Level: level},
			},
			Storage: &StorageConfig{
				Blob: &BlobConfig{Enabled: true, URL: "s3://bucket", Converters: []string{ConverterGzipToZstd}},
			},
		},
	}
}

func TestValidateConversionConfig(t *testing.T) {
	root := t.TempDir()
	scannerDir := filepath.Join(root, "streams")

	tests := []struct {
		name        string
		pipeline    *PipelineConfig
		expectedErr string
	}{
		{
			name:     "valid outside scanner directory",
			pipeline: conversionPipeline(scannerDir, filepath.Join(root, "staging"), "default"),
		},
		{
			name:     "level is case-insensitive",
			pipeline: conversionPipeline(scannerDir, filepath.Join(root, "staging"), "Best"),
		},
		{
			name:     "sibling with a shared name prefix is outside",
			pipeline: conversionPipeline(scannerDir, scannerDir+"-staging", "fastest"),
		},
		{
			name: "nothing checked when no target converts",
			pipeline: func() *PipelineConfig {
				p := conversionPipeline(scannerDir, scannerDir, "bogus")
				p.Processor.Storage.Blob.Converters = nil
				return p
			}(),
		},
		{
			name: "nothing checked when the converting target is disabled",
			pipeline: func() *PipelineConfig {
				p := conversionPipeline(scannerDir, scannerDir, "bogus")
				p.Processor.Storage.Blob.Enabled = false
				return p
			}(),
		},
		{
			name:     "nil pipeline",
			pipeline: nil,
		},
		{
			name: "missing conversion block",
			pipeline: func() *PipelineConfig {
				p := conversionPipeline(scannerDir, "", "")
				p.Processor.Conversion = nil
				return p
			}(),
			expectedErr: "conversion: missing configuration",
		},
		{
			name:        "invalid level",
			pipeline:    conversionPipeline(scannerDir, filepath.Join(root, "staging"), "max"),
			expectedErr: `conversion.gzipToZstd.level: invalid level "max"; must be one of fastest, default, better, best`,
		},
		{
			name: "missing gzipToZstd options",
			pipeline: func() *PipelineConfig {
				p := conversionPipeline(scannerDir, filepath.Join(root, "staging"), "")
				p.Processor.Conversion.GzipToZstd = nil
				return p
			}(),
			expectedErr: "conversion.gzipToZstd: missing configuration",
		},
		{
			name: "unknown converter",
			pipeline: func() *PipelineConfig {
				p := conversionPipeline(scannerDir, filepath.Join(root, "staging"), "default")
				p.Processor.Storage.Blob.Converters = []string{ConverterGzipToZstd, "gzip-to-zstd"}
				return p
			}(),
			expectedErr: `storage.blob.converters[1]: unknown converter "gzip-to-zstd"; must be one of gzipToZstd`,
		},
		{
			name: "unknown converter on a disabled target",
			pipeline: func() *PipelineConfig {
				p := conversionPipeline(scannerDir, filepath.Join(root, "staging"), "default")
				p.Processor.Storage.LocalDir = &LocalDirConfig{Converters: []string{"brotli"}}
				return p
			}(),
			expectedErr: `storage.localDir.converters[0]: unknown converter "brotli"; must be one of gzipToZstd`,
		},
		{
			name: "converter listed twice",
			pipeline: func() *PipelineConfig {
				p := conversionPipeline(scannerDir, filepath.Join(root, "staging"), "default")
				p.Processor.Storage.Blob.Converters = []string{ConverterGzipToZstd, ConverterGzipToZstd}
				return p
			}(),
			expectedErr: `storage.blob.converters[1]: converter "gzipToZstd" is listed more than once`,
		},
		{
			name:        "empty staging directory",
			pipeline:    conversionPipeline(scannerDir, "", "default"),
			expectedErr: "conversion.stagingDir: must not be empty",
		},
		{
			name:     "staging directory is the scanner directory",
			pipeline: conversionPipeline(scannerDir, scannerDir, "default"),
			expectedErr: `conversion.stagingDir: "` + scannerDir + `" must be outside the scanner directory "` +
				scannerDir + `"`,
		},
		{
			name:     "staging directory inside the scanner directory",
			pipeline: conversionPipeline(scannerDir, filepath.Join(scannerDir, "staging"), "default"),
			expectedErr: `conversion.stagingDir: "` + filepath.Join(scannerDir, "staging") +
				`" must be outside the scanner directory "` + scannerDir + `"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateConversionConfig(tt.pipeline)
			if tt.expectedErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tt.expectedErr)
			}
		})
	}
}

func TestStorageConfig_ConverterEnabled(t *testing.T) {
	gz := []string{ConverterGzipToZstd}
	tests := []struct {
		name    string
		storage *StorageConfig
		want    bool
	}{
		{name: "nil", storage: nil, want: false},
		{name: "empty", storage: &StorageConfig{}, want: false},
		{name: "s3", storage: &StorageConfig{S3: &BucketConfig{Enabled: true, Converters: gz}}, want: true},
		{name: "gcs", storage: &StorageConfig{GCS: &BucketConfig{Enabled: true, Converters: gz}}, want: true},
		{name: "blob", storage: &StorageConfig{Blob: &BlobConfig{Enabled: true, Converters: gz}}, want: true},
		{name: "localDir", storage: &StorageConfig{LocalDir: &LocalDirConfig{Enabled: true, Converters: gz}}, want: true},
		{name: "listed on a disabled target", storage: &StorageConfig{Blob: &BlobConfig{Converters: gz}}, want: false},
		{name: "enabled without converters", storage: &StorageConfig{Blob: &BlobConfig{Enabled: true}}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.storage.ConverterEnabled(ConverterGzipToZstd))
			assert.Equal(t, tt.want, tt.storage.AnyConverterEnabled())
			assert.False(t, tt.storage.ConverterEnabled("other"))
		})
	}
}

func TestInitialize_Conversion(t *testing.T) {
	dir := t.TempDir()
	configFile := filepath.Join(dir, "config.yaml")
	stagingDir := filepath.Join(dir, "staging")

	require.NoError(t, os.WriteFile(configFile, []byte(`
pipelines:
  - name: converting
    scanner:
      directory: `+filepath.Join(dir, "streams")+`
      pattern: .rcd_sig
      batchSize: 1
    processor:
      maxProcessors: 1
      conversion:
        stagingDir: `+stagingDir+`
        gzipToZstd:
          level: better
      storage:
        blob:
          enabled: true
          url: s3://bucket
          converters: [gzipToZstd]
        localDir:
          enabled: true
          path: `+filepath.Join(dir, "backup")+`
  - name: defaults
    scanner:
      directory: `+filepath.Join(dir, "other")+`
      batchSize: 1
    processor:
      maxProcessors: 1
`), 0o600))

	cfg, err := Initialize(configFile)
	require.NoError(t, err)
	require.Len(t, cfg.Pipelines, 2)

	converting := cfg.Pipelines[0].Processor
	assert.Equal(t, []string{ConverterGzipToZstd}, converting.Storage.Blob.Converters)
	assert.Empty(t, converting.Storage.LocalDir.Converters, "no converters by default")
	assert.Equal(t, stagingDir, converting.Conversion.StagingDir)
	assert.Equal(t, "better", converting.Conversion.GzipToZstd.Level)

	defaults := cfg.Pipelines[1].Processor
	assert.False(t, defaults.Storage.AnyConverterEnabled())
	assert.Equal(t, DefaultStagingDir(), defaults.Conversion.StagingDir)
	assert.Equal(t, DefaultZstdLevel, defaults.Conversion.GzipToZstd.Level)
}

func TestInitialize_ConversionInvalid(t *testing.T) {
	dir := t.TempDir()
	configFile := filepath.Join(dir, "config.yaml")
	scannerDir := filepath.Join(dir, "streams")

	require.NoError(t, os.WriteFile(configFile, []byte(`
pipelines:
  - name: converting
    scanner:
      directory: `+scannerDir+`
      batchSize: 1
    processor:
      maxProcessors: 1
      conversion:
        stagingDir: `+filepath.Join(scannerDir, "staging")+`
      storage:
        localDir:
          enabled: true
          path: `+filepath.Join(dir, "backup")+`
          converters: [gzipToZstd]
`), 0o600))

	_, err := Initialize(configFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pipeline[0].processor.conversion.stagingDir")
}

func TestInitialize_UnknownConverter(t *testing.T) {
	dir := t.TempDir()
	configFile := filepath.Join(dir, "config.yaml")

	require.NoError(t, os.WriteFile(configFile, []byte(`
pipelines:
  - name: converting
    scanner:
      directory: `+filepath.Join(dir, "streams")+`
      batchSize: 1
    processor:
      maxProcessors: 1
      storage:
        blob:
          enabled: true
          url: s3://bucket
          converters: [gzip-to-zstd]
`), 0o600))

	_, err := Initialize(configFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `pipeline[0].processor.storage.blob.converters[0]: unknown converter "gzip-to-zstd"`)
}
