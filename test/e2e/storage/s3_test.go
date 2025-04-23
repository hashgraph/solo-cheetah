package storage

import (
	"context"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/stretchr/testify/require"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/fsx"
	"golang.hedera.com/solo-cheetah/internal/storage"
	"os"
	"path"
	"testing"
)

func TestS3Handler_Put(t *testing.T) {
	dataDir := "../../data"
	configFile := path.Join(dataDir, ".cheetah", "cheetah.yaml")
	err := config.Initialize(configFile)
	require.NoError(t, err)

	bucketConfig := config.Get().Pipelines[0].Processor.Storage.S3
	retryConfig := config.Get().Pipelines[0].Processor.Retry

	// Setup S3 client
	client, err := minio.New(bucketConfig.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(bucketConfig.AccessKey, bucketConfig.SecretKey, ""),
		Secure: bucketConfig.UseSSL,
	})
	require.NoError(t, err)

	// Create a temporary file
	tempFile, err := os.CreateTemp(path.Join(dataDir, "tmp"), "test-file-*.txt")
	require.NoError(t, err)
	defer fsx.RemoveFile(tempFile.Name())

	content := []byte("This is a test file for S3 integration testing.")
	_, err = tempFile.Write(content)
	require.NoError(t, err)
	fsx.CloseFile(tempFile)

	// Create the S3 handler
	handler, err := storage.NewS3("s3", *bucketConfig, *retryConfig, []string{".txt"})
	require.NoError(t, err)

	// Prepare the ScannerResult
	item := core.ScannerResult{Path: tempFile.Name()}
	stored := make(chan core.StorageResult, 1)

	// Test Put method
	handler.Put(context.Background(), item, stored)

	// Verify the result
	result := <-stored
	require.NoError(t, result.Error)
	require.Equal(t, tempFile.Name(), result.Src)

	// Verify the uploaded file exists in the bucket
	_, fileName, _ := fsx.SplitFilePath(tempFile.Name())
	objectName := fsx.CombineFilePath(bucketConfig.Prefix, fileName, ".txt")
	attr, err := client.GetObjectAttributes(context.Background(), bucketConfig.Bucket, objectName, minio.ObjectAttributesOptions{})
	require.NoError(t, err)

	localChecksum, err := fsx.FileMD5(tempFile.Name())
	require.NoError(t, err)
	require.Equal(t, localChecksum, attr.ETag)

	// Cleanup
	err = client.RemoveObject(context.Background(), bucketConfig.Bucket, objectName, minio.RemoveObjectOptions{})
	require.NoError(t, err)
}
