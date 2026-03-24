package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
