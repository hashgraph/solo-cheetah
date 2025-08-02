package storage

import (
	"context"
	"fmt"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"os"
	"time"
)

type s3Handler struct {
	*handler
	client       s3Client
	checksumType minio.ChecksumType
	bucketConfig config.BucketConfig
	retryConfig  config.RetryConfig
	bucketExists map[string]bool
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

// checkExisting checks if the file already exists in the S3 bucket and return its metadata
func (s *s3Handler) checkExisting(ctx context.Context, src string, srcChecksum string, objectName string) (*core.UploadInfo, error) {
	attr, err := s.client.StatObject(ctx, s.bucketConfig.Bucket, objectName, minio.StatObjectOptions{})
	if err != nil {
		return nil, err
	}

	return &core.UploadInfo{
		Src:          src,
		Dest:         attr.Key,
		ETag:         attr.ETag,
		ChecksumType: attr.UserMetadata[KeyChecksumType],
		Checksum:     attr.UserMetadata[KeyChecksum],
		Size:         attr.Size,
		LastModified: attr.LastModified,
	}, nil
}

// syncWithBucket uploads a file to the S3 bucket. It skips the upload if the file already exists with the same checksum.
func (s *s3Handler) syncWithBucket(ctx context.Context, src, objectName string) (*core.UploadInfo, error) {
	localChecksum, err := ComputeChecksum(src, s.checksumType)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate local checksum: %w", err)
	}

	existing, err := s.checkExisting(ctx, src, localChecksum, objectName)
	if err != nil && minio.ToErrorResponse(err).Code != minio.NoSuchKey {
		return nil, fmt.Errorf("failed to stat object in S3: %w", err)
	}

	if err == nil {
		if s.checksumType.String() == existing.ChecksumType && localChecksum == existing.Checksum {
			logx.As().Info().
				Str("src", src).
				Str("object", objectName).
				Str("etag", existing.ETag).
				Str("checksum_type", existing.ChecksumType).
				Str("local_checksum", localChecksum).
				Str("remote_checksum", existing.Checksum).
				Str("bucket", s.bucketConfig.Bucket).
				Time("last_modified", existing.LastModified).
				Int64("size", existing.Size).
				Msg("File already exists in bucket, skipping upload")
			return existing, nil
		} else {
			logx.As().Warn().
				Str("src", src).
				Str("object", objectName).
				Str("etag", existing.ETag).
				Str("checksum_type", existing.ChecksumType).
				Str("local_checksum", localChecksum).
				Str("remote_checksum", existing.Checksum).
				Str("bucket", s.bucketConfig.Bucket).
				Time("last_modified", existing.LastModified).
				Int64("size", existing.Size).
				Msg("File exists in bucket but checksum does not match")
		}
	}

	logx.As().Debug().
		Str("src", src).
		Str("object", objectName).
		Str("checksum_type", s.checksumType.String()).
		Str("local_checksum", localChecksum).
		Str("bucket", s.bucketConfig.Bucket).
		Msg("Uploading file to bucket...")

	uploaded, err := s.client.FPutObject(ctx, s.bucketConfig.Bucket, objectName, src, minio.PutObjectOptions{
		SendContentMd5:        true,
		ConcurrentStreamParts: false,
		UserMetadata: map[string]string{
			KeyChecksumType: s.checksumType.String(),
			KeyChecksum:     localChecksum,
		},
	})

	if err != nil {
		logx.As().Error().
			Str("src", src).
			Str("object", objectName).
			Str("bucket", s.bucketConfig.Bucket).
			Err(err).
			Msg("Failed to upload file to bucket")
		return nil, fmt.Errorf("failed to upload file to S3: %w", err)
	}

	logx.As().Info().
		Str("src", src).
		Str("object", objectName).
		Str("etag", uploaded.ETag).
		Str("bucket", s.bucketConfig.Bucket).
		Time("last_modified", uploaded.LastModified).
		Str("size", fmt.Sprintf("%d bytes", uploaded.Size)).
		Str("storage_type", s.Type()).
		Str("id", s.Info()).
		Msg("File uploaded successfully to the bucket")

	// file uploaded successfully, now we need to verify the upload by checking the checksum
	latestChecksum, err := ComputeChecksum(src, s.checksumType)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate local checksum: %w", err)
	}

	// We need to fetch the object metadata again to verify the upload because the upload info doesn't include UserMetadata
	existing, err = s.checkExisting(ctx, src, latestChecksum, objectName)
	if err != nil && minio.ToErrorResponse(err).Code != minio.NoSuchKey {
		return nil, fmt.Errorf("failed to verify object after upload: %w", err)
	}

	// if no error and checksum matches, return the existing object info
	if err == nil && s.checksumType.String() == existing.ChecksumType && localChecksum == existing.Checksum {
		logx.As().Info().
			Str("src", src).
			Str("object", objectName).
			Str("etag", existing.ETag).
			Str("checksum_type", existing.ChecksumType).
			Str("local_checksum", localChecksum).
			Str("remote_checksum", existing.Checksum).
			Str("bucket", s.bucketConfig.Bucket).
			Time("last_modified", existing.LastModified).
			Int64("size", existing.Size).
			Msg("Successfully verified file after upload")
		return existing, nil
	}

	// checksum mismatch after upload, log details and return error
	localInfo, err := os.Stat(src)
	if err != nil {
		logx.As().Error().
			Str("src", src).
			Str("objectName", objectName).
			Err(err).
			Msg("Failed to get local file info")
		return nil, fmt.Errorf("failed to get local file info: %w", err)
	}

	return nil, fmt.Errorf("checksum (%s) mismatch after upload: expected %q, got %q "+
		"(file_size_in_bucket = %d, file_size_local = %d)", s.checksumType.String(),
		latestChecksum, existing.Checksum, uploaded.Size, localInfo.Size())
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

	if bucketConfig.ChecksumType == "" {
		logx.As().Info().
			Str("storage_type", storageType).
			Msg("Checksum type is not set, defaulting to SHA256")
		bucketConfig.ChecksumType = minio.ChecksumSHA256.String()
	}

	// convert checksum type to MinIO's ChecksumType, return an error if the type is not supported
	minioChecksumType, err := ToMinioChecksumType(bucketConfig.ChecksumType)
	if err != nil {
		logx.As().Error().
			Str("checksum_type", bucketConfig.ChecksumType).
			Err(err).
			Msg("Failed to convert checksum type for MinIO")
		return nil, fmt.Errorf("failed to convert checksum type: %w", err)
	}
	logx.As().Info().
		Str("endpoint", bucketConfig.Endpoint).
		Str("bucket", bucketConfig.Bucket).
		Str("storage_type", storageType).
		Str("checksum_type", minioChecksumType.String()).
		Bool("use_ssl", bucketConfig.UseSSL).
		Msg("Preparing MinIO client")

	client, err := minio.New(bucketConfig.Endpoint, &minio.Options{
		Creds:           credentials.NewStaticV4(bucketConfig.AccessKey, bucketConfig.SecretKey, ""),
		Secure:          bucketConfig.UseSSL,
		MaxRetries:      retryConfig.Limit,
		TrailingHeaders: true,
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
		checksumType: minioChecksumType,
		bucketConfig: bucketConfig,
		retryConfig:  retryConfig,
		bucketExists: make(map[string]bool),
	}

	s3.handler.syncFile = s3.syncWithBucket

	// create bucket so that multiple goroutines do not compete to create the same bucket
	// try up to 5 minutes rather than failing immediately, as S3 api (minio) may take some time to be ready in a k8s cluster
	err = nil
	ctx := context.Background()
	for i := 0; i < 300; i++ {
		err = s3.ensureBucketExists(ctx)
		if err == nil {
			logx.As().Info().
				Str("storage_type", storageType).
				Int("attempt", i).
				Int("max_attempts", 300).
				Str("bucket", bucketConfig.Bucket).
				Str("storage_type", storageType).
				Str("id", s3.Info()).
				Msg("Bucket exists or created successfully")
			break
		}

		logx.As().Warn().
			Int("attempt", i).
			Int("max_attempts", 300).
			Str("bucket", bucketConfig.Bucket).
			Str("storage_type", storageType).
			Str("id", s3.Info()).
			Err(err).
			Msg("Bucket doesn't exist, trying in 1s...")

		core.ApplyDelay(ctx, time.Second)
	}

	if err != nil {
		return nil, err
	}

	logx.As().Trace().
		Str("id", s3.Info()).
		Str("storage_type", TypeLocalDir).
		Msg("S3 storage handler created successfully")

	return s3, nil
}

// NewS3 creates a new S3 storage handler.
func NewS3(id string, bucketConfig config.BucketConfig, retryConfig config.RetryConfig, rootDir string) (core.Storage, error) {
	return newS3Handler(id, TypeS3, bucketConfig, retryConfig, rootDir)
}

// NewGCSWithS3 creates a new GCS storage handler using the S3-compatible API.
func NewGCSWithS3(id string, bucketConfig config.BucketConfig, retryConfig config.RetryConfig, rootDir string) (core.Storage, error) {
	return newS3Handler(id, TypeGCS, bucketConfig, retryConfig, rootDir)
}
