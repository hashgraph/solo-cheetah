package storage

import (
	"context"
	"errors"
	"fmt"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/fsx"
	"golang.hedera.com/solo-cheetah/internal/logx"
)

type s3Handler struct {
	*handler
	client       *minio.Client
	bucketConfig config.BucketConfig
	retryConfig  config.RetryConfig
}

func (s *s3Handler) ensureBucketExists(ctx context.Context, bucket string) error {
	exists, err := s.client.BucketExists(ctx, bucket)
	if err != nil {
		return fmt.Errorf("failed to check if bucket exists: %w", err)
	}

	if !exists {
		if err := s.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{Region: s.bucketConfig.Region}); err != nil {
			return fmt.Errorf("failed to create bucket: %w", err)
		}
	}

	return nil
}

func (s *s3Handler) syncWithBucket(ctx context.Context, src string, bucket string, objectName string) (*core.UploadInfo, error) {
	localChecksum, err := fsx.FileMD5(src)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate local checksum: %w", err)
	}

	attr, err := s.client.GetObjectAttributes(ctx, bucket, objectName, minio.ObjectAttributesOptions{})
	if err == nil && localChecksum == attr.Checksum.ChecksumSHA256 {
		logx.As().Debug().
			Str("src", src).
			Str("sha256", localChecksum).
			Time("last_modified", attr.LastModified).
			Msg("File already exists, skipping upload")
		return nil, nil
	}

	info, err := s.client.FPutObject(ctx, bucket, objectName, src, minio.PutObjectOptions{
		ConcurrentStreamParts: false, // FIXME if we enable this then localChecksum needs to be calculated in a different way
	})
	if err != nil {
		return nil, fmt.Errorf("failed to upload file to S3: %w", err)
	}

	if info.ETag != localChecksum {
		return nil, fmt.Errorf("checksum mismatch after upload: expected %s, got %s", localChecksum, info.ETag)
	}

	return &core.UploadInfo{
		Src:          src,
		Dest:         info.Key,
		ChecksumType: "md5",
		Checksum:     info.ETag,
		Size:         info.Size,
		LastModified: info.LastModified,
	}, nil
}

func NewS3(id string, bucketConfig config.BucketConfig, retryConfig config.RetryConfig, fileExtensions []string) (core.Storage, error) {
	if bucketConfig.AccessKey == "" {
		return nil, errors.New("missing S3 AccessKey in configuration")
	}
	if bucketConfig.SecretKey == "" {
		return nil, errors.New("missing S3 SecretKey in configuration")
	}
	if bucketConfig.Bucket == "" {
		return nil, errors.New("missing S3 Bucket in configuration")
	}
	if bucketConfig.Region == "" {
		return nil, errors.New("missing S3 Region in configuration")
	}
	if bucketConfig.Endpoint == "" {
		return nil, errors.New("missing S3 Endpoint in configuration")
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
			storageType:    TypeS3,
			fileExtensions: fileExtensions,
			pathPrefix:     bucketConfig.Prefix,
		},
		client:       client,
		bucketConfig: bucketConfig,
		retryConfig:  retryConfig,
	}

	// initialize the handler functions
	s3.handler.preSync = func(ctx context.Context) error {
		return s3.ensureBucketExists(ctx, bucketConfig.Bucket)
	}

	s3.handler.syncFile = func(ctx context.Context, src string, dest string) (*core.UploadInfo, error) {
		return s3.syncWithBucket(ctx, src, bucketConfig.Bucket, dest)
	}

	return s3, nil
}
