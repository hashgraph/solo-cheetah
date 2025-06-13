package utils

import (
	config2 "golang.hedera.com/solo-cheetah/internal/config"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateBucketConfig(t *testing.T) {
	tests := []struct {
		name        string
		config      config2.BucketConfig
		expectedErr string
	}{
		{
			name: "Valid configuration",
			config: config2.BucketConfig{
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
			config: config2.BucketConfig{
				SecretKey: "test-secret-key",
				Bucket:    "test-bucket",
				Region:    "test-region",
				Endpoint:  "test-endpoint",
			},
			expectedErr: "missing AccessKey in configuration",
		},
		{
			name: "Missing SecretKey",
			config: config2.BucketConfig{
				AccessKey: "test-access-key",
				Bucket:    "test-bucket",
				Region:    "test-region",
				Endpoint:  "test-endpoint",
			},
			expectedErr: "missing SecretKey in configuration",
		},
		{
			name: "Missing Bucket",
			config: config2.BucketConfig{
				AccessKey: "test-access-key",
				SecretKey: "test-secret-key",
				Region:    "test-region",
				Endpoint:  "test-endpoint",
			},
			expectedErr: "missing Bucket in configuration",
		},
		{
			name: "Missing Region",
			config: config2.BucketConfig{
				AccessKey: "test-access-key",
				SecretKey: "test-secret-key",
				Bucket:    "test-bucket",
				Endpoint:  "test-endpoint",
			},
			expectedErr: "missing Region in configuration",
		},
		{
			name: "Missing Endpoint",
			config: config2.BucketConfig{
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

func TestIsValidExtension(t *testing.T) {
	tests := []struct {
		name     string
		ext      string
		expected bool
	}{
		{
			name:     "Valid extension with dot",
			ext:      ".txt",
			expected: true,
		},
		{
			name:     "Invalid extension without dot",
			ext:      "txt",
			expected: false,
		},
		{
			name:     "Invalid extension with glob pattern",
			ext:      "*.txt",
			expected: false,
		},
		{
			name:     "Empty extension",
			ext:      "",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsFileExtension(tt.ext)
			assert.Equal(t, tt.expected, result)
		})
	}
}
