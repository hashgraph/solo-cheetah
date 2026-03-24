package config

import (
	"fmt"
	"net/url"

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
