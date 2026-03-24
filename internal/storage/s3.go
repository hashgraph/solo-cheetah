package storage

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

const MaxStorageCreationAttempts = 300

type s3Handler struct {
	*handler
	client       s3Client
	bucketConfig config.BucketConfig
	retryConfig  config.RetryConfig
	bucketExists map[string]bool
}

// s3Client is an interface that defines the methods for interacting with S3-compatible storage.
// It is used to abstract the MinIO client to expose limited functionalities, which also allows for mocking in tests.
type s3Client interface {
	BucketExists(ctx context.Context, bucketName string) (bool, error)

	MakeBucket(ctx context.Context, bucketName string, opts minio.MakeBucketOptions) error

	StatObject(ctx context.Context, bucketName, objectName string, opts minio.StatObjectOptions) (minio.ObjectInfo, error)

	FPutObject(ctx context.Context, bucketName, objectName, filePath string, opts minio.PutObjectOptions) (minio.UploadInfo, error)
}

// minioClientWrapper is a wrapper around the MinIO client to implement the s3Client interface.
type minioClientWrapper struct {
	client *minio.Client
}

func (m *minioClientWrapper) BucketExists(ctx context.Context, bucketName string) (bool, error) {
	return m.client.BucketExists(ctx, bucketName)
}

func (m *minioClientWrapper) MakeBucket(ctx context.Context, bucketName string, opts minio.MakeBucketOptions) error {
	return m.client.MakeBucket(ctx, bucketName, opts)
}

func (m *minioClientWrapper) StatObject(ctx context.Context, bucketName, objectName string, opts minio.StatObjectOptions) (minio.ObjectInfo, error) {
	return m.client.StatObject(ctx, bucketName, objectName, opts)
}

func (m *minioClientWrapper) FPutObject(ctx context.Context, bucketName, objectName, filePath string, opts minio.PutObjectOptions) (minio.UploadInfo, error) {
	return m.client.FPutObject(ctx, bucketName, objectName, filePath, opts)
}

// ensureBucketExists checks if the bucket exists in S3. If it doesn't exist, it creates the bucket.
func (s *s3Handler) ensureBucketExists(ctx context.Context) error {
	if _, exists := s.bucketExists[s.bucketConfig.Bucket]; exists {
		logx.As().Trace().
			Str("storage_type", s.Type()).
			Str("bucket", s.bucketConfig.Bucket).
			Msg("Bucket existence confirmed from cache")
		return nil
	}

	logx.As().Trace().
		Str("storage_type", s.Type()).
		Str("bucket", s.bucketConfig.Bucket).
		Msg("Checking if bucket exists")

	exists, err := s.client.BucketExists(ctx, s.bucketConfig.Bucket)
	if err != nil {
		return err
	}

	if !exists {
		logx.As().Trace().
			Str("storage_type", s.Type()).
			Str("bucket", s.bucketConfig.Bucket).
			Msg("Bucket does not exist, creating it")
		if err := s.client.MakeBucket(ctx, s.bucketConfig.Bucket, minio.MakeBucketOptions{Region: s.bucketConfig.Region}); err != nil {
			logx.As().Error().
				Str("storage_type", s.Type()).
				Str("bucket", s.bucketConfig.Bucket).
				Err(err).
				Msg("Failed to create bucket")
			return fmt.Errorf("failed to create bucket: %w", err)
		}
		logx.As().Trace().
			Str("storage_type", s.Type()).
			Str("bucket", s.bucketConfig.Bucket).
			Msg("Bucket created successfully")
	}

	s.bucketExists[s.bucketConfig.Bucket] = true
	return nil
}

// syncWithBucket uploads a file to the S3 bucket. It skips the upload if the file already exists with the same checksum.
func (s *s3Handler) syncWithBucket(ctx context.Context, src, objectName string) (*core.UploadInfo, error) {
	logx.As().Info().
		Str("id", s.Info()).
		Str("src", src).
		Str("object", objectName).
		Str("bucket", s.bucketConfig.Bucket).
		Msg("Attempting to sync file with the bucket")

	localChecksum, err := fsx.FileMD5(src)
	if err != nil {
		logx.As().Error().
			Str("id", s.Info()).
			Str("src", src).
			Err(err).
			Msg("Failed to calculate local file checksum")
		return nil, fmt.Errorf("failed to calculate local checksum: %w", err)
	}

	attr, err := s.client.StatObject(ctx, s.bucketConfig.Bucket, objectName, minio.StatObjectOptions{})
	if err == nil && localChecksum == attr.ETag {
		logx.As().Info().
			Str("id", s.Info()).
			Str("src", src).
			Str("object", objectName).
			Str("md5", attr.ETag).
			Str("bucket", s.bucketConfig.Bucket).
			Time("last_modified", attr.LastModified).
			Msg("File already exists in bucket, skipping upload")
		return &core.UploadInfo{
			Src:          src,
			Dest:         attr.Key,
			ChecksumType: "md5",
			Checksum:     attr.ETag,
			Size:         attr.Size,
			LastModified: attr.LastModified,
		}, nil
	}

	logx.As().Debug().
		Str("id", s.Info()).
		Str("src", src).
		Str("object", objectName).
		Str("local_checksum", localChecksum).
		Str("bucket", s.bucketConfig.Bucket).
		Msg("Uploading file to bucket")

	info, err := s.client.FPutObject(ctx, s.bucketConfig.Bucket, objectName, src, minio.PutObjectOptions{
		SendContentMd5:        true,
		ConcurrentStreamParts: false,
	})
	if err != nil {
		logx.As().Error().
			Str("id", s.Info()).
			Str("src", src).
			Str("object", objectName).
			Str("bucket", s.bucketConfig.Bucket).
			Err(err).
			Msg("Failed to upload file to bucket")
		return nil, fmt.Errorf("failed to upload file to S3: %w", err)
	}

	if info.ETag != localChecksum {
		// re-calculate checksum after upload since file might have modified during upload
		latestChecksum, err := fsx.FileMD5(src)
		if err != nil {
			logx.As().Error().
				Str("id", s.Info()).
				Str("src", src).
				Str("objectName", objectName).
				Err(err).
				Msg("Failed to calculate local file checksum")
			return nil, fmt.Errorf("failed to calculate local checksum: %w", err)
		}

		if info.ETag != latestChecksum {
			logx.As().Warn().
				Str("id", s.Info()).
				Str("src", src).
				Str("objectName", objectName).
				Str("expected_md5", latestChecksum).
				Str("actual_md5", info.ETag).
				Msg("Checksum mismatch after upload")

			// Get local file info to compare sizes and log details
			localInfo, err := os.Stat(src)
			if err != nil {
				logx.As().Error().
					Str("id", s.Info()).
					Str("src", src).
					Str("objectName", objectName).
					Err(err).
					Msg("Failed to get local file info")
				return nil, fmt.Errorf("failed to get local file info: %w", err)
			}
			return nil, fmt.Errorf("checksum mismatch after upload: expected %s, got %s "+
				"(file_size_in_bucket = %d, file_size_local = %d)", latestChecksum, info.ETag, info.Size, localInfo.Size())
		}
	}

	logx.As().Info().
		Str("id", s.Info()).
		Str("src", src).
		Str("object", objectName).
		Str("checksum", info.ETag).
		Str("bucket", s.bucketConfig.Bucket).
		Time("last_modified", info.LastModified).
		Str("size", fmt.Sprintf("%d bytes", info.Size)).
		Str("storage_type", s.Type()).
		Str("id", s.Info()).
		Msg("File uploaded successfully to the bucket")

	return &core.UploadInfo{
		Src:          src,
		Dest:         info.Key,
		ChecksumType: "md5",
		Checksum:     info.ETag,
		Size:         info.Size,
		LastModified: info.LastModified,
	}, nil
}

// Initialize ensures that the S3 bucket exists before any file uploads.
// It should be called before starting to process any marker files to ensure that the bucket is ready for uploads.
// It implements a retry mechanism to handle cases where the S3 service may not be immediately available (e.g., in a Kubernetes cluster).
func (s *s3Handler) Initialize(ctx context.Context, maxAttempts int) error {
	var err error
	for i := 0; i < maxAttempts; i++ {
		err = s.ensureBucketExists(ctx)
		if err == nil {
			logx.As().Info().
				Str("storage_type", s.storageType).
				Int("attempt", i).
				Int("max_attempts", maxAttempts).
				Str("bucket", s.bucketConfig.Bucket).
				Str("id", s.Info()).
				Msg("Bucket exists or created successfully")
			break
		}

		logx.As().Warn().
			Int("attempt", i).
			Int("max_attempts", maxAttempts).
			Str("bucket", s.bucketConfig.Bucket).
			Str("storage_type", s.storageType).
			Str("id", s.Info()).
			Err(err).
			Msg("Bucket doesn't exist, trying in 1s...")

		core.ApplyDelay(ctx, time.Second)

		select {
		case <-ctx.Done():
			logx.As().Trace().
				Str("storage_type", s.storageType).
				Str("id", s.Info()).
				Msg("Initialization stopping due to context cancellation")
			return ctx.Err()
		default:
			// continue
		}
	}

	if err != nil {
		return err
	}

	logx.As().Trace().
		Str("id", s.Info()).
		Str("storage_type", s.storageType).
		Msg("S3 storage handler initialized successfully")

	return nil
}

// newS3Handler initializes a new S3 handler with the provided configuration and retry settings.
func newS3Handler(id string, storageType string, bucketConfig config.BucketConfig, retryConfig config.RetryConfig, rootDir string) (*s3Handler, error) {
	if err := config.ValidateBucketConfig(bucketConfig); err != nil {
		logx.As().Error().
			Str("storage_type", storageType).
			Err(err).
			Msg("Invalid bucket configuration")
		return nil, err
	}

	client, err := minio.New(bucketConfig.Endpoint, &minio.Options{
		Creds:      credentials.NewStaticV4(bucketConfig.AccessKey, bucketConfig.SecretKey, ""),
		Secure:     bucketConfig.UseSSL,
		MaxRetries: retryConfig.Limit,
	})
	if err != nil {
		logx.As().Error().
			Str("storage_type", storageType).
			Err(err).
			Msg("Failed to create MinIO client")
		return nil, fmt.Errorf("failed to create minio client: %w", err)
	}

	logx.As().Trace().
		Str("storage_type", storageType).
		Str("endpoint", bucketConfig.Endpoint).
		Msg("MinIO client created successfully")

	s3 := &s3Handler{
		handler: &handler{
			id:          id,
			storageType: storageType,
			pathPrefix:  bucketConfig.Prefix,
			rootDir:     rootDir,
		},
		client:       &minioClientWrapper{client: client},
		bucketConfig: bucketConfig,
		retryConfig:  retryConfig,
		bucketExists: make(map[string]bool),
	}

	s3.handler.syncFile = s3.syncWithBucket

	return s3, nil
}

// NewS3 creates a new S3 storage handler for AWS S3 or S3-compatible storage services.
//
// Deprecated: Use NewBlob instead for S3 support with workload identity via go-cloud.
//
// The handler supports:
//   - AWS S3
//   - MinIO
//   - Wasabi
//   - DigitalOcean Spaces
//   - Any S3-compatible object storage
//
// The handler automatically:
//   - Resolves credentials from environment variables (S3_ACCESS_KEY, S3_SECRET_KEY)
//   - Creates buckets if they don't exist
//   - Implements retry logic with exponential backoff
//   - Maintains relative path structure from rootDir
//
// Parameters:
//   - id: Unique identifier for this storage handler (used for logging)
//   - bucketConfig: S3 bucket configuration (bucket name, region, endpoint, credentials, prefix)
//   - retryConfig: Retry configuration (max attempts, delays, backoff multiplier)
//   - rootDir: Root directory for calculating relative paths of files to upload
//
// Returns:
//   - core.Storage: Initialized S3 storage handler ready to upload files
//   - error: Any error encountered during initialization (e.g., invalid credentials)
//
// Environment Variables:
//   - S3_ACCESS_KEY: Access key ID (if bucketConfig.AccessKey references it)
//   - S3_SECRET_KEY: Secret access key (if bucketConfig.SecretKey references it)
//   - S3_ENDPOINT: Custom endpoint URL (if bucketConfig.Endpoint references it)
//
// Example:
//
//	s3Handler, err := NewS3("s3-1", bucketConfig, retryConfig, "/data/streams")
//	if err != nil {
//	    return err
//	}
func NewS3(id string, bucketConfig config.BucketConfig, retryConfig config.RetryConfig, rootDir string) (core.Storage, error) {
	return newS3Handler(id, TypeS3, bucketConfig, retryConfig, rootDir)
}

// NewGCSWithS3 creates a new Google Cloud Storage (GCS) handler using the S3-compatible API.
//
// Deprecated: Use NewBlob with a "gs://" URL instead for native GCS support with workload identity.
//
// GCS provides S3-compatible access through the interoperability API, allowing the use of
// S3 SDKs and tools with GCS buckets. This function creates a handler configured specifically
// for GCS endpoints.
//
// Requirements:
//   - GCS bucket with S3-compatible access enabled
//   - HMAC keys generated for the service account
//   - GCS endpoint: storage.googleapis.com
//
// The handler automatically:
//   - Resolves HMAC credentials from environment variables (GCS_ACCESS_KEY, GCS_SECRET_KEY)
//   - Creates buckets if they don't exist
//   - Implements retry logic with exponential backoff
//   - Maintains relative path structure from rootDir
//
// Parameters:
//   - id: Unique identifier for this storage handler (used for logging)
//   - bucketConfig: GCS bucket configuration (bucket name, region, endpoint, HMAC keys, prefix)
//   - retryConfig: Retry configuration (max attempts, delays, backoff multiplier)
//   - rootDir: Root directory for calculating relative paths of files to upload
//
// Returns:
//   - core.Storage: Initialized GCS storage handler ready to upload files
//   - error: Any error encountered during initialization (e.g., invalid HMAC keys)
//
// Environment Variables:
//   - GCS_ACCESS_KEY: HMAC access key (if bucketConfig.AccessKey references it)
//   - GCS_SECRET_KEY: HMAC secret (if bucketConfig.SecretKey references it)
//
// Example:
//
//	gcsHandler, err := NewGCSWithS3("gcs-1", bucketConfig, retryConfig, "/data/streams")
//	if err != nil {
//	    return err
//	}
func NewGCSWithS3(id string, bucketConfig config.BucketConfig, retryConfig config.RetryConfig, rootDir string) (core.Storage, error) {
	return newS3Handler(id, TypeGCS, bucketConfig, retryConfig, rootDir)
}
