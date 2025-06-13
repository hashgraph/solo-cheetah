package utils

import (
	"github.com/pkg/errors"
	"golang.hedera.com/solo-cheetah/internal/config"
)

// ValidateBucketConfig validates the S3 bucket configuration.
//
// Parameters:
//   - bucketConfig: The configuration to validate.
//
// Returns:
//   - An error if any required field is missing, otherwise nil.
func ValidateBucketConfig(bucketConfig config.BucketConfig) error {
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

// IsFileExtension checks if the provided string is a valid file extension.
// for now, we only support extension begin with dot. We may support glob pattern or regex later
func IsFileExtension(ext string) bool {
	if len(ext) > 0 && ext[0] != '.' {
		return false
	}

	return true
}
