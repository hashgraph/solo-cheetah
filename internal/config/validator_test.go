package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateBlobConfig(t *testing.T) {
	tests := []struct {
		name        string
		config      BlobConfig
		expectedErr string
	}{
		{
			name:        "Valid S3 URL",
			config:      BlobConfig{URL: "s3://my-bucket?region=us-east-1"},
			expectedErr: "",
		},
		{
			name:        "Valid GCS URL",
			config:      BlobConfig{URL: "gs://my-bucket"},
			expectedErr: "",
		},
		{
			name:        "Valid Azure URL",
			config:      BlobConfig{URL: "azblob://my-container"},
			expectedErr: "",
		},
		{
			name:        "Missing URL",
			config:      BlobConfig{},
			expectedErr: "missing URL in blob configuration",
		},
		{
			name:        "Unsupported scheme",
			config:      BlobConfig{URL: "ftp://my-bucket"},
			expectedErr: `unsupported blob URL scheme "ftp": must be one of s3, gs, azblob`,
		},
		{
			name:        "Empty scheme",
			config:      BlobConfig{URL: "my-bucket"},
			expectedErr: `unsupported blob URL scheme "": must be one of s3, gs, azblob`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateBlobConfig(tt.config)
			if tt.expectedErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tt.expectedErr)
			}
		})
	}
}

func TestValidateBucketConfig(t *testing.T) {
	tests := []struct {
		name        string
		config      BucketConfig
		expectedErr string
	}{
		{
			name: "Valid configuration",
			config: BucketConfig{
				AccessKey: "test-access-key",
				SecretKey: "test-secret-key",
				Bucket:    "test-bucket",
				Region:    "test-region",
				Endpoint:  "test-endpoint",
			},
			expectedErr: "",
		},
		{
			name: "Missing AccessKey",
			config: BucketConfig{
				SecretKey: "test-secret-key",
				Bucket:    "test-bucket",
				Region:    "test-region",
				Endpoint:  "test-endpoint",
			},
			expectedErr: "missing AccessKey in configuration",
		},
		{
			name: "Missing SecretKey",
			config: BucketConfig{
				AccessKey: "test-access-key",
				Bucket:    "test-bucket",
				Region:    "test-region",
				Endpoint:  "test-endpoint",
			},
			expectedErr: "missing SecretKey in configuration",
		},
		{
			name: "Missing Bucket",
			config: BucketConfig{
				AccessKey: "test-access-key",
				SecretKey: "test-secret-key",
				Region:    "test-region",
				Endpoint:  "test-endpoint",
			},
			expectedErr: "missing Bucket in configuration",
		},
		{
			name: "Missing Region",
			config: BucketConfig{
				AccessKey: "test-access-key",
				SecretKey: "test-secret-key",
				Bucket:    "test-bucket",
				Endpoint:  "test-endpoint",
			},
			expectedErr: "missing Region in configuration",
		},
		{
			name: "Missing Endpoint",
			config: BucketConfig{
				AccessKey: "test-access-key",
				SecretKey: "test-secret-key",
				Bucket:    "test-bucket",
				Region:    "test-region",
			},
			expectedErr: "missing Endpoint in configuration",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateBucketConfig(tt.config)
			if tt.expectedErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tt.expectedErr)
			}
		})
	}
}

func TestValidatePipelineName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr error
	}{
		// rejected inputs, one sentinel each
		{name: "empty", input: "", wantErr: ErrPipelineNameEmpty},
		{name: "64 characters", input: strings.Repeat("a", 64), wantErr: ErrPipelineNameTooLong},
		{name: "slash", input: "mainnet/node1", wantErr: ErrPipelineNameInvalidChars},
		{name: "space", input: "mainnet node1", wantErr: ErrPipelineNameInvalidChars},
		{name: "colon", input: "a:b", wantErr: ErrPipelineNameInvalidChars},
		{name: "at sign", input: "a@b", wantErr: ErrPipelineNameInvalidChars},
		{name: "backslash", input: `a\b`, wantErr: ErrPipelineNameInvalidChars},
		{name: "non-ASCII letter", input: "caf\u00e9", wantErr: ErrPipelineNameInvalidChars},
		{name: "leading dot", input: ".hidden", wantErr: ErrPipelineNameInvalidStart},
		{name: "leading dash", input: "-flag", wantErr: ErrPipelineNameInvalidStart},
		{name: "leading underscore", input: "_private", wantErr: ErrPipelineNameInvalidStart},
		{name: "dot-dot inside", input: "a..b", wantErr: ErrPipelineNameDotDot},
		{name: "dot-dot at end", input: "a..", wantErr: ErrPipelineNameDotDot},

		// valid boundaries
		{name: "single letter", input: "a"},
		{name: "single digit", input: "7"},
		{name: "exactly 63 characters", input: strings.Repeat("a", 63)},
		{name: "dot, underscore and dash inside", input: "record.stream_uploader-1"},
		{name: "trailing dot", input: "a."},
		{name: "trailing dash", input: "a-"},
		{name: "mixed case", input: "RecordStreamUploader"},
		{name: "example config name", input: "record-stream-uploader"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePipelineName(tt.input)
			if tt.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestValidatePipelineNames(t *testing.T) {
	pipelines := func(specs ...PipelineConfig) []*PipelineConfig {
		out := make([]*PipelineConfig, 0, len(specs))
		for i := range specs {
			out = append(out, &specs[i])
		}
		return out
	}

	tests := []struct {
		name      string
		pipelines []*PipelineConfig
		wantErr   error
		wantMsg   string
	}{
		{
			name:      "no pipelines",
			pipelines: nil,
		},
		{
			name:      "unique names",
			pipelines: pipelines(PipelineConfig{Name: "logs", Enabled: true}, PipelineConfig{Name: "data", Enabled: true}),
		},
		{
			name:      "names differing only in case are distinct",
			pipelines: pipelines(PipelineConfig{Name: "uploader", Enabled: true}, PipelineConfig{Name: "Uploader", Enabled: true}),
		},
		{
			name:      "duplicate enabled names",
			pipelines: pipelines(PipelineConfig{Name: "uploader", Enabled: true}, PipelineConfig{Name: "uploader", Enabled: true}),
			wantErr:   ErrPipelineNameDuplicate,
			wantMsg:   `pipeline[1].name "uploader": pipeline name must be unique, already used by pipeline[0]`,
		},
		{
			name:      "duplicate with a disabled pipeline",
			pipelines: pipelines(PipelineConfig{Name: "uploader", Enabled: true}, PipelineConfig{Name: "other"}, PipelineConfig{Name: "uploader", Enabled: false}),
			wantErr:   ErrPipelineNameDuplicate,
			wantMsg:   `pipeline[2].name "uploader": pipeline name must be unique, already used by pipeline[0]`,
		},
		{
			name:      "invalid name in a disabled pipeline",
			pipelines: pipelines(PipelineConfig{Name: "ok", Enabled: true}, PipelineConfig{Name: "a:b", Enabled: false}),
			wantErr:   ErrPipelineNameInvalidChars,
			wantMsg:   `pipeline[1].name "a:b": pipeline name may only contain letters, digits, '.', '_' and '-'`,
		},
		{
			name:      "empty name reports its index",
			pipelines: pipelines(PipelineConfig{Name: "ok"}, PipelineConfig{Name: ""}),
			wantErr:   ErrPipelineNameEmpty,
			wantMsg:   `pipeline[1].name "": pipeline name must not be empty`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePipelineNames(tt.pipelines)
			if tt.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.EqualError(t, err, tt.wantMsg)
		})
	}
}

func TestValidate_PipelineNames(t *testing.T) {
	cfg := &Config{Pipelines: []*PipelineConfig{{Name: "mainnet/node 1"}}}

	err := Validate(cfg)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrPipelineNameInvalidChars), "got %v", err)
}

// TestExampleConfigsValidate loads every example config shipped in test/config/.cheetah through the
// same Initialize path used at startup and on hot reload, so a config schema or validation change
// cannot silently break them.
func TestExampleConfigsValidate(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "test", "config", ".cheetah", "*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, files, "no example configs found")

	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			cfg, err := Initialize(file)
			require.NoError(t, err)
			require.NotEmpty(t, cfg.Pipelines)
			for _, p := range cfg.Pipelines {
				assert.NoError(t, ValidatePipelineName(p.Name))
			}
		})
	}
}
