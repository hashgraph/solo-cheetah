package storage

import (
	"context"
	"fmt"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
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

// getExisting checks if the file already exists in the S3 bucket and if its checksum matches the local file's checksum.
func (s *s3Handler) getExisting(ctx context.Context, src string, objectName string) (string, *core.UploadInfo, error) {
	srcChecksum, err := ComputeChecksum(src, s.checksumType)
	if err != nil {
		logx.As().Error().
			Str("src", src).
			Err(err).
			Msg("Failed to calculate local file checksum")
		return srcChecksum, nil, fmt.Errorf("failed to calculate local checksum: %w", err)
	}

	attr, err := s.client.StatObject(ctx, s.bucketConfig.Bucket, objectName, minio.StatObjectOptions{
		Checksum: true,
	})
	if err != nil {
		return srcChecksum, nil, err
	}

	// If the object exists, check if the checksum match.
	if attr.ChecksumSHA256 != "" {
		s3Checksum, err2 := fsx.Base64ToHex(attr.ChecksumSHA256)
		if err2 != nil {
			return srcChecksum, nil, fmt.Errorf("failed to convert S3 checksum to hex: %w", err2)
		}

		if srcChecksum == s3Checksum {
			logx.As().Info().
				Str("src", src).
				Str("object", objectName).
				Str("etag", attr.ETag).
				Str("checksum_type", s.checksumType.String()).
				Str("local_checksum", srcChecksum).
				Str("remote_checksum", s3Checksum).
				Str("bucket", s.bucketConfig.Bucket).
				Time("last_modified", attr.LastModified).
				Int64("size", attr.Size).
				Msg("File already exists in bucket")
			return srcChecksum, &core.UploadInfo{
				Src:          src,
				Dest:         attr.Key,
				ChecksumType: s.bucketConfig.ChecksumType,
				Checksum:     attr.ChecksumSHA256,
				Size:         attr.Size,
				LastModified: attr.LastModified,
			}, nil
		} else {
			logx.As().Warn().
				Str("src", src).
				Str("object", objectName).
				Str("etag", attr.ETag).
				Str("checksum_type", s.checksumType.String()).
				Str("local_checksum", srcChecksum).
				Str("remote_checksum", s3Checksum).
				Str("bucket", s.bucketConfig.Bucket).
				Time("last_modified", attr.LastModified).
				Int64("size", attr.Size).
				Msg("File exists in bucket but checksum does not match, need to re-upload")
		}
	}

	return srcChecksum, nil, nil // If the object does not exist or the checksum does not match, return nil to indicate that an upload is needed.
}

// syncWithBucket uploads a file to the S3 bucket. It skips the upload if the file already exists with the same checksum.
func (s *s3Handler) syncWithBucket(ctx context.Context, src, objectName string) (*core.UploadInfo, error) {
	localChecksum, existing, err := s.getExisting(ctx, src, objectName)
	if err == nil { // if err is nil, it means the file already exists with the same checksum
		return existing, nil
	}

	if minio.ToErrorResponse(err).Code != minio.NoSuchKey {
		return nil, fmt.Errorf("failed to stat object in S3: %w", err)
	}

	logx.As().Debug().
		Str("src", src).
		Str("object", objectName).
		Str("checksum_type", s.checksumType.String()).
		Str("local_checksum", localChecksum).
		Str("bucket", s.bucketConfig.Bucket).
		Msg("Uploading file to bucket")

	uploaded, err := s.client.FPutObject(ctx, s.bucketConfig.Bucket, objectName, src, minio.PutObjectOptions{
		SendContentMd5:        true,
		ConcurrentStreamParts: false,
		Checksum:              s.checksumType,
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

	remoteChecksum, err := fsx.Base64ToHex(uploaded.ChecksumSHA256)
	if err != nil {
		return nil, fmt.Errorf("failed to convert S3 checksum to hex: %w", err)
	}

	if localChecksum != remoteChecksum {
		// re-calculate checksum after upload since file might have modified during upload
		latestChecksum, err2 := ComputeChecksum(src, s.checksumType)
		if err2 != nil {
			logx.As().Error().
				Str("src", src).
				Str("objectName", objectName).
				Err(err).
				Msg("Failed to calculate local file checksum")
			return nil, fmt.Errorf("failed to calculate local checksum: %w", err2)
		}

		if latestChecksum != remoteChecksum {
			logx.As().Warn().
				Str("src", src).
				Str("objectName", objectName).
				Str("checksum_type", s.checksumType.String()).
				Str("local_checksum", latestChecksum).
				Str("remote_checksum", remoteChecksum).
				Msg("Checksum mismatch after upload")

			// Get local file info to log details for debugging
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
				"(file_size_in_bucket = %d, file_size_local = %d)", s.bucketConfig.ChecksumType,
				latestChecksum, remoteChecksum, uploaded.Size, localInfo.Size())
		}
	}

	logx.As().Info().
		Str("src", src).
		Str("object", objectName).
		Str("etag", uploaded.ETag).
		Str("checksum", uploaded.ChecksumSHA256).
		Str("checksum_type", s.checksumType.String()).
		Str("local_checksum", localChecksum).
		Str("remote_checksum", remoteChecksum).
		Str("bucket", s.bucketConfig.Bucket).
		Time("last_modified", uploaded.LastModified).
		Str("size", fmt.Sprintf("%d bytes", uploaded.Size)).
		Str("storage_type", s.Type()).
		Str("id", s.Info()).
		Msg("File uploaded successfully to the bucket")

	return &core.UploadInfo{
		Src:          src,
		Dest:         uploaded.Key,
		ChecksumType: s.bucketConfig.ChecksumType,
		Checksum:     uploaded.ChecksumSHA256,
		Size:         uploaded.Size,
		LastModified: uploaded.LastModified,
	}, nil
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

	// convert checksum type to MinIO's ChecksumType, return an error if the type is not supported
	minioChecksumType, err := ToMinioChecksumType(bucketConfig.ChecksumType)
	if err != nil {
		logx.As().Error().
			Str("checksum_type", bucketConfig.ChecksumType).
			Err(err).
			Msg("Failed to convert checksum type for MinIO")
		return nil, fmt.Errorf("failed to convert checksum type: %w", err)
	}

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
