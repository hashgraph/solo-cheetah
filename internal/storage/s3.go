package storage

import (
	"context"
	"fmt"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/fsx"
	"golang.hedera.com/solo-cheetah/internal/logx"
)

// s3Handler is a storage handler for managing file operations with an S3-compatible service.
//
// Fields:
//   - handler: Embeds the base handler for common storage operations.
//   - client: The MinIO client used for interacting with the S3 service.
//   - bucketConfig: Configuration for the S3 bucket.
//   - retryConfig: Configuration for retrying failed operations.
type s3Handler struct {
	*handler
	client       *minio.Client
	bucketConfig config.BucketConfig
	retryConfig  config.RetryConfig
	bucketExists map[string]bool // a cache to track bucket existence and avoid repeated checks.
}

// ensureBucketExists checks if the S3 bucket exists and creates it if necessary.
//
// Parameters:
//   - ctx: The context for managing request deadlines and cancellations.
//
// Returns:
//   - An error if the bucket cannot be checked or created, otherwise nil.
func (s *s3Handler) ensureBucketExists(ctx context.Context) error {
	if _, exists := s.bucketExists[s.bucketConfig.Bucket]; exists {
		logx.As().Debug().
			Str("storage_type", s.Type()).
			Str("bucket", s.bucketConfig.Bucket).
			Msg("Bucket exists and already checked")
		return nil
	}

	exists, err := s.client.BucketExists(ctx, s.bucketConfig.Bucket)
	if err != nil {
		return fmt.Errorf("failed to check if bucket exists: %w", err)
	}

	logx.As().Info().
		Str("storage_type", s.Type()).
		Str("bucket", s.bucketConfig.Bucket).
		Bool("exists", exists).
		Msg("Bucket existence check")

	if !exists {
		logx.As().Info().
			Str("storage_type", s.Type()).
			Str("bucket", s.bucketConfig.Bucket).
			Msg("creating bucket")
		if err := s.client.MakeBucket(ctx, s.bucketConfig.Bucket, minio.MakeBucketOptions{Region: s.bucketConfig.Region}); err != nil {
			return fmt.Errorf("failed to create bucket: %w", err)
		}
	}

	s.bucketExists[s.bucketConfig.Bucket] = true
	return nil
}

// syncWithBucket uploads a file to the S3 bucket and verifies its checksum.
//
// Parameters:
//   - ctx: The context for managing request deadlines and cancellations.
//   - src: The source file path to upload.
//   - objectName: The destination object name in the S3 bucket.
//
// Returns:
//   - A pointer to UploadInfo containing details of the uploaded file.
//   - An error if the upload fails or the checksum does not match.
func (s *s3Handler) syncWithBucket(ctx context.Context, src, objectName string) (*core.UploadInfo, error) {
	localChecksum, err := fsx.FileMD5(src)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate local checksum: %w", err)
	}

	attr, err := s.client.StatObject(ctx, s.bucketConfig.Bucket, objectName, minio.StatObjectOptions{})
	if err == nil && localChecksum == attr.ETag {
		logx.As().Info().
			Str("src", src).
			Str("object", objectName).
			Str("md5", attr.ETag).
			Str("storage_type", s.Type()).
			Str("bucket", s.bucketConfig.Bucket).
			Time("last_modified", attr.LastModified).
			Msg("File already exists, skipping upload")
		return &core.UploadInfo{
			Src:          src,
			Dest:         attr.Key,
			ChecksumType: "md5",
			Checksum:     attr.ETag,
			Size:         attr.Size,
			LastModified: attr.LastModified,
		}, nil
	}

	info, err := s.client.FPutObject(ctx, s.bucketConfig.Bucket, objectName, src, minio.PutObjectOptions{
		ConcurrentStreamParts: false,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to upload file to S3: %w", err)
	}

	if info.ETag != localChecksum {
		return nil, fmt.Errorf("checksum mismatch after upload: expected %s, got %s", localChecksum, info.ETag)
	}

	logx.As().Info().
		Str("src", src).
		Str("object", objectName).
		Str("Etag", info.ETag).
		Str("storage_type", s.Type()).
		Str("bucket", s.bucketConfig.Bucket).
		Time("last_modified", info.LastModified).
		Msg("File uploaded to the bucket")

	return &core.UploadInfo{
		Src:          src,
		Dest:         info.Key,
		ChecksumType: "md5",
		Checksum:     info.ETag,
		Size:         info.Size,
		LastModified: info.LastModified,
	}, nil
}

func newS3Handler(id string, storageType string, bucketConfig config.BucketConfig, retryConfig config.RetryConfig, fileExtensions []string) (core.Storage, error) {
	if err := config.ValidateBucketConfig(bucketConfig); err != nil {
		return nil, err
	}

	client, err := minio.New(bucketConfig.Endpoint, &minio.Options{
		Creds:      credentials.NewStaticV4(bucketConfig.AccessKey, bucketConfig.SecretKey, ""),
		Secure:     bucketConfig.UseSSL,
		MaxRetries: retryConfig.Limit,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create minio client: %w", err)
	}

	s3 := &s3Handler{
		handler: &handler{
			id:             id,
			storageType:    storageType,
			fileExtensions: fileExtensions,
			pathPrefix:     bucketConfig.Prefix,
		},
		client:       client,
		bucketConfig: bucketConfig,
		retryConfig:  retryConfig,
		bucketExists: make(map[string]bool),
	}

	// Initialize the handler functions
	s3.handler.preSync = s3.ensureBucketExists
	s3.handler.syncFile = s3.syncWithBucket

	return s3, nil
}

// NewS3 creates a new instance of s3Handler to support a native S3 storage
//
// Parameters:
//   - id: A unique identifier for the handler.
//   - bucketConfig: Configuration for the S3 bucket.
//   - retryConfig: Configuration for retrying failed operations.
//   - fileExtensions: A list of file extensions to handle.
//
// Returns:
//   - A core.Storage instance for interacting with the S3 service.
//   - An error if the handler cannot be created.
func NewS3(id string, bucketConfig config.BucketConfig, retryConfig config.RetryConfig, fileExtensions []string) (core.Storage, error) {
	return newS3Handler(id, TypeS3, bucketConfig, retryConfig, fileExtensions)
}

// NewGCSWithS3 creates a new instance of s3Handler to support GCS with S3 compatible API
//
// Parameters:
//   - id: A unique identifier for the handler.
//   - bucketConfig: Configuration for the S3 bucket.
//   - retryConfig: Configuration for retrying failed operations.
//   - fileExtensions: A list of file extensions to handle.
//
// Returns:
//   - A core.Storage instance for interacting with the S3 service.
//   - An error if the handler cannot be created.
func NewGCSWithS3(id string, bucketConfig config.BucketConfig, retryConfig config.RetryConfig, fileExtensions []string) (core.Storage, error) {
	return newS3Handler(id, TypeGCS, bucketConfig, retryConfig, fileExtensions)
}
